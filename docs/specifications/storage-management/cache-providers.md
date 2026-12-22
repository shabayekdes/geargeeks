# Cache Providers

**Status:** Draft specification and seed catalog — pre-implementation. No cleanup providers are implemented; cleanup remains **NO-GO**. Path candidates must be validated on each platform before approval.

**Related:** [Smart Cleanup](smart-cleanup.md) · [Storage Analyzer](storage-analyzer.md) · [Protected Paths](protected-paths.md) · [Acceptance Criteria](acceptance-criteria.md) · [Cleanup Safety Policy](../../security/cleanup-safety-policy.md) · [ADR-0003](../../decisions/ADR-0003-cache-provider-registry.md)

## 1. What Is a Cache Provider?

A **cache provider** is a reviewed, versioned definition that teaches GearGeeks about one specific source of regenerable cache data:

- Where that cache may live (roots, path templates, declared configuration inputs).
- Which platform(s) and application versions the rule applies to.
- How to validate that a discovered path really is that cache (ownership, markers, containment, non-symlink, non-mount-point).
- Which subpaths or entries are excluded and must be preserved.
- What preconditions must hold before cleaning (for example, the owning application is closed).
- Which classification tier applies.
- Exactly which cleanup operation is permitted over the provider's owned cache locations.
- How recovery works, or why it is impossible.
- How the provider's behavior is tested.

### Why Providers Instead of Heuristics

The real-world cleanup reference showed that large, familiar directories such as `~/.local`, `~/dev`, a browser profile, and JetBrains user data are not waste, while specific caches inside them could be cleaned safely. Generic heuristics ("delete directories named `cache`", "delete files older than 30 days", "delete everything over 1 GB") are therefore prohibited as Tier 1 discovery rules.

A directory only becomes a Tier 1 candidate because a **reviewed provider rule** identifies it, validates it, and declares exactly what may be removed.

## 2. Provider Lifecycle in the Cleanup Flow

```
discover -> validate -> classify -> estimate -> preview -> dry run -> revalidate -> execute -> measure -> audit
```

Every provider participates in the full [Smart Cleanup workflow](smart-cleanup.md). Provider-specific rules never bypass classification, protected-path checks, explicit confirmation, or revalidation.

At runtime, for each candidate, the safety layer:

1. Resolves the candidate from provider rules only; no user-supplied paths are accepted for deletion.
2. Verifies the resolved path is inside the provider's declared allowed root, which itself is an expected, user-owned location.
3. Verifies the path is not a symlink/reparse point, not a mount point, not a protected path, and does not enclose or alias a protected path.
4. Applies protected-path and policy checks; a conflict blocks or forces Tier 3 / Unknown.
5. Applies provider preconditions and exclusions.
6. Computes an estimate based on metadata.
7. Binds the item and its file identities into the preview.
8. Revalidates immediately before execution and skips changed items.

An error in any validation step **MUST** fail closed (block the item), not skip the check.

## 3. Proposed Provider Definition Contract

This is a proposal for the registry's data model, not an approved Go API. The final schema will be settled during implementation planning (see [ADR-0003](../../decisions/ADR-0003-cache-provider-registry.md)).

| Field | Purpose |
|-------|---------|
| `id`, `name`, `version` | Stable provider identity, display name, and semantic version of the rule. Changes to paths or deletion behavior require a version change and review. |
| `description`, `rationale` | What the cache holds, why it is regenerable, and what the user might lose (time/bandwidth, not user data). |
| `platforms` | Explicit list of supported platforms. A provider is unavailable on platforms it has not been validated for. |
| `tier` | Declared classification: Tier 1 or Tier 2 for executable providers. Tier 3/Unknown are results of policy/validation, not provider-cleanable declarations. |
| `discovery` | Declarative rules: fixed known roots, path templates for profiles/versions, and an explicit allowlist of configuration/environment inputs. No shell invocation. |
| `allowed_roots` | The canonical boundaries within which targets must fall. |
| `validators` | Checks that establish the path is the expected cache: directory type, ownership, expected markers/structure, containment, not symlink/mount, preconditions. |
| `preserve` | Subpaths or entry types that must never be removed even when they reside under the cache root (for example settings, credentials, authentication caches, user metadata). |
| `preconditions` | Conditions that must hold before cleaning, such as "owning application is not running" or "directory exists and matches expected layout." |
| `estimate_scope` | Exactly which entries are counted in the estimate. |
| `cleaning_operation` | One of the reviewed operation types over the declared cache scope (for example "remove entries inside this provider-owned cache directory while preserving declared subpaths"), with entry-handling rules for symlinks, hard links, unexpected entries, and the root directory itself. |
| `recovery` | Expected recovery mechanism (trash where supported, or irreversible) and any conditions. |
| `tests` | References to deterministic fixtures and platform validation evidence for the provider's rules. |
| `sources` | Documentation/references used to establish the cache locations and behavior; must be reviewed and kept current. |

### 3.1 Discovery Inputs

- Provider discovery **MUST NOT** execute shell commands or invoke the owning application to ask where its cache is. Discovery uses fixed known locations and declared, read-only configuration inputs that are themselves validated.
- Relocatable caches (custom cache directories, environment variables, tool configuration files) are handled only when the provider explicitly declares how to obtain and validate the override. Whether reading tool configuration files or environment variables is in scope for the first delivery is an open question.
- Directory contents **MUST NOT** be used to infer a broader cache scope than the provider declares.

### 3.2 Cleaning Operation Constraints

- A provider's cleaning operation is limited to its declared cache roots and declared entry rules. It cannot express "delete arbitrary directory recursively".
- Symlinks and redirecting reparse points **MUST NOT** be followed. Whether a symlink entry itself inside a cache directory is removed or skipped is specified per provider; its target is never touched.
- Entries with unexpected hard-link counts or unexpected file types are skipped and reported unless the provider explicitly documents and safely handles them.
- Entries that do not match the provider's expected cache structure are preserved or cause the item to be skipped; the executor does not blanket-delete unknown files.
- Files are removed through direct validated no-follow operations. Invoking external cleanup commands or shell strings is not part of the first-delivery contract.

## 4. Seed Provider Catalog

The following providers come from the real-world Ubuntu cleanup reference (see [Ubuntu Cleanup Reference Scenarios](../../testing/ubuntu-cleanup-reference-scenarios.md)). They are **seed proposals**, not implemented or verified rules. All paths and behaviors must be researched, documented, and validated per platform before approval.

Tier assignments below are proposed. A provider's effective tier may be downgraded or blocked at runtime by validation; it is never upgraded by heuristics.

| Provider ID | Display Name | Proposed Tier | Platform Scope (initial proposal) | Summary |
|-------------|--------------|---------------|-----------------------------------|---------|
| `npm-cache` | npm download cache | Tier 1 | Linux, macOS, Windows | Content-addressable download cache; never global packages or config |
| `uv-cache` | uv cache | Tier 1 | Linux, macOS, Windows | Python tool/package cache; never virtualenvs, installed tools, or projects |
| `composer-cache` | Composer cache | Tier 1 | Linux, macOS, Windows | Dependency download cache; never legacy `~/.composer` wholesale or project files |
| `mise-cache` | mise cache | Tier 1 | Linux, macOS, Windows | Tool download/build cache; never installed toolchains or config |
| `aws-cli-cache` | AWS CLI cache | Tier 1 | Linux, macOS, Windows | Only declared CLI cache subdirectories; never credentials, config, or SSO token caches |
| `tracker-cache` | GNOME Tracker / LocalSearch cache | Tier 1 (Linux only) | Linux | Regenerable search index cache only; never user metadata/settings |
| `chrome-http-crx-cache` | Chrome HTTP/CRX cache | Tier 1 | Linux, macOS, Windows | Only declared HTTP/code/CRX cache subdirectories of real profiles; never profile data; browser must be closed |
| `vscode-cache` | VS Code cache | Tier 1 | Linux, macOS, Windows | Only declared cache subdirectories; never user settings, workspace storage, or installed extensions |
| `jetbrains-cache` | JetBrains IDE caches | Tier 2 — Review Required (candidate for Tier 1 after per-product validation) | Linux, macOS, Windows | Only IDE cache/index directories; never settings, plugins, or project data; IDE must be closed |

### 4.1 `npm-cache`

- **What it is:** npm's content-addressable package download cache. Removing it forces re-download of packages; it does not uninstall global packages or alter project `node_modules`.
- **Candidate Linux/macOS path:** `~/.npm/_cacache` (the default npm cache root on Unix-like systems).
- **Candidate Windows path:** `%LOCALAPPDATA%\npm-cache\_cacache` (verify against current npm versions).
- **Relocation:** npm's cache location can be configured to another directory. Whether the first delivery honors `npm config get cache` output or only the default root is an open question; invoking npm is not assumed.
- **Must preserve:** npm configuration/credentials (`~/.npmrc` or user config), `~/.npm/_logs` (unless separately approved), `_npx` and other non-cache directories, global package directories, project files.
- **Validation:** the resolved cache root is a real directory under the user's home/allowed root, owned by the user, not a symlink/reparse point or mount point; the target lies inside `_cacache`.
- **Recovery:** trash where available (default policy question); cache regenerates on demand.
- **References to research:** npm documentation for default cache location and `_cacache` layout.

### 4.2 `uv-cache`

- **What it is:** the `uv` Python package/tool cache. Removing it causes re-downloads and rebuilds; it does not remove virtual environments, Python installations, or projects.
- **Candidate paths:** Linux `~/.cache/uv`; macOS `~/Library/Caches/uv`; Windows `%LOCALAPPDATA%\uv\cache` (verify against current uv documentation).
- **Relocation:** `UV_CACHE_DIR` and configuration can relocate the cache; support for declared overrides is an open question.
- **Must preserve:** virtualenvs, installed tools, project source and lockfiles, uv configuration, Python installations.
- **Validation:** expected cache root, user ownership, real directory, within allowed root, not symlink/mount, contents limited to the provider-owned root.
- **Recovery:** trash where available; regenerates on demand.
- **References to research:** uv documentation on cache location and cache management.

### 4.3 `composer-cache`

- **What it is:** Composer's package download cache. Removing it forces dependency re-downloads; it does not alter `composer.json`, `composer.lock`, `vendor/`, or installed project state beyond future downloads.
- **Candidate paths:** Linux `$XDG_CACHE_HOME/composer` or `~/.cache/composer`; macOS `~/Library/Caches/composer`; Windows `%LOCALAPPDATA%\Composer` (verify against current Composer documentation).
- **Legacy caveat:** `~/.composer` has historically contained configuration, authentication, and cache. A provider **MUST NOT** delete `~/.composer` or its parent directories wholesale; only declared cache subdirectories after validation.
- **Must preserve:** Composer configuration/auth (including global `auth.json` and `config.json`), global installed binaries in `vendor/bin` outside the cache, project files, PHP installations.
- **Recovery:** trash where available; regenerates on demand.
- **References to research:** Composer documentation for cache directory, legacy locations, and cache commands.

### 4.4 `mise-cache`

- **What it is:** download/build cache used by mise for language runtimes and tools. Removing it causes re-downloads/rebuilds but does not uninstall tools or modify `mise.toml`/project configuration.
- **Candidate paths:** Linux `~/.cache/mise`; macOS `~/Library/Caches/mise`; Windows `%LOCALAPPDATA%\mise\cache` (verify against current mise documentation).
- **Must preserve:** installed toolchains and shims (for example under `~/.local/share/mise`), configuration (for example `~/.config/mise`), project files, trust/config metadata.
- **Recovery:** trash where available.
- **References to research:** mise documentation for cache directory and cache clean behavior.

### 4.5 `aws-cli-cache`

- **What it is:** Cache files written by the AWS CLI, such as cached API/credential metadata under the declared CLI cache directory. Removing them may cause the CLI to refresh cached data; it must never remove authentication material.
- **Candidate paths:** `~/.aws/cli/cache` (and only other cache subdirectories explicitly documented as non-sensitive cache; verify against current AWS CLI documentation). Windows uses `%USERPROFILE%\.aws\cli\cache`.
- **Must preserve (critical):** `~/.aws/credentials`, `~/.aws/config`, `~/.aws/sso/cache` (contains SSO/access tokens), any login/token caches, and all other paths under `~/.aws`. Do **not** treat the whole `~/.aws` directory as a cache.
- **Validation:** target is confined to exactly `~/.aws/cli/cache` (or another reviewed cache path) and is not reached through a symlinked `.aws` directory unless the provider's declared validation permits and verifies it. The presence of sensitive files must never make them part of the target.
- **Classification:** Tier 1 only for the narrow reviewed cache path; the rest of `~/.aws` is protected sensitive data (see [Protected Paths](protected-paths.md)).
- **Recovery:** trash where available; CLI-specific cache regenerates.
- **References to research:** AWS CLI documentation on cache locations and sensitive credential files.

### 4.6 `tracker-cache`

- **What it is:** On Linux GNOME systems, Tracker (LocalSearch) maintains a search index cache. Deleting the cache forces re-indexing. It must not delete user metadata, settings, or non-cache Tracker data.
- **Candidate paths:** `~/.cache/tracker3` (current) and possibly legacy `~/.cache/tracker` (older versions), subject to validation against the installed Tracker version and distribution.
- **Platform scope:** Linux only. On systems without Tracker, the provider reports not applicable.
- **Must preserve:** `~/.local/share/tracker*`, configuration, and any database/metadata directories that hold state other than the regenerable index; only directories confirmed by the provider contract to be regenerable caches are eligible.
- **Caveat:** Re-indexing consumes CPU/I/O and may take time; the preview should state that search results may be incomplete until re-indexing finishes.
- **References to research:** Tracker/LocalSearch documentation and distribution packaging for cache vs. data directories.

### 4.7 `chrome-http-crx-cache`

- **What it is:** HTTP cache, code cache, and component/extension CRX download caches used by Google Chrome. These speed up browsing and update checks and are regenerated on demand. This provider intentionally does **not** clean the browser profile.
- **Candidate cache locations (to verify per platform and Chrome version):**
  - Linux: cache directories under `~/.cache/google-chrome/` (per the XDG cache layout) for each profile.
  - macOS: cache directories under `~/Library/Caches/Google/Chrome/` for each profile.
  - Windows: `Cache`, `Code Cache`, `GPUCache`, `component_crx_cache`/`extensions_crx_cache` (as applicable) inside `%LOCALAPPDATA%\Google\Chrome\User Data\<Profile>`; profile data lives under the same root, so validation must isolate only declared cache subdirectories.
- **Must preserve (critical):** the complete browser profile — cookies, history, bookmarks, passwords, autofill, sessions, extensions and extension state, local storage, IndexedDB, login data, preferences, `Local State` — and any non-Chrome browser profiles. Chrome profile directories are protected; only explicitly enumerated cache subdirectories are eligible as narrow exceptions.
- **Preconditions:** Chrome (and child/background processes using the profile) must be closed before cleaning cache directories, or use another validated mechanism that guarantees safety; the provider must revalidate this before execution. Do not kill Chrome to satisfy this condition.
- **Discovery:** provider enumerates real Chrome profiles using a reviewed rule (for example profile directory markers) and validates each cache subdirectory individually. Whether to support imported/alternate user-data directories is an open question.
- **Classification:** Tier 1 for declared cache subdirectories only, with the profile closed precondition. Any candidate that resolves to a profile root or non-cache subdirectory is rejected.
- **Recovery:** trash where available; caches regenerate. Some browser state may be slower on next launch.
- **References to research:** Chromium/Chrome documentation on user data vs. cache directories per platform and profile locking behavior.

### 4.8 `vscode-cache`

- **What it is:** Cache directories used by Visual Studio Code, such as its HTTP/Cache storage, cached extensions VSIX downloads, and GPU caches. Removing them causes re-download/cache rebuilds; user settings, workspace state, and installed extensions remain.
- **Candidate locations (to verify per platform):**
  - Linux: cache subdirectories under `~/.config/Code/` (for example `Cache`, `CachedData`, `CachedExtensionVSIXs`, `GPUCache`) — only those explicitly declared by the provider.
  - macOS: corresponding cache subdirectories under `~/Library/Application Support/Code/`.
  - Windows: corresponding cache subdirectories under `%APPDATA%\Code\` (verify exact root).
- **Must preserve (critical):** `User/` settings, keybindings, snippets; `User/workspaceStorage` and `User/globalStorage` (workspace/extension state); `extensions/` installed extensions; `~/.vscode/extensions`; any credentials/secrets. The provider does not clean generic `~/.cache` and does not clean `~/.vscode` wholesale.
- **Preconditions:** VS Code must be closed before cleaning its cache directories; the provider revalidates and reports skipped/busy if not.
- **Validation:** only declared cache subdirectories are candidates. Each must be a real directory, not symlink/reparse/mount, inside the VS Code user root, and not enclosing any preserved subpath.
- **Recovery:** trash where available; regenerates.
- **References to research:** VS Code documentation/source for cache directory layout per platform.

### 4.9 `jetbrains-cache`

- **What it is:** Regenerable caches and indexes maintained by JetBrains IDEs (for example `caches`, `index`, and per-product cache directories). Removing them forces the IDE to re-index the next time it opens; settings, plugins, and projects are unaffected.
- **Proposed tier:** **Tier 2 — Review Required** in the seed catalog until JetBrains per-product/platform cache layouts are validated and tested. It may be reclassified to Tier 1 for validated cache-only directories once that evidence exists; the decision is recorded as an open question.
- **Candidate locations (to verify per IDE, version, and platform):**
  - Linux: cache directories under `~/.cache/JetBrains/<ProductVersion>/` such as `caches`, `index`, and clearly cache-only siblings as validated; some products may also use `~/.cache/JetBrains/Shared`.
  - macOS: corresponding cache directories under `~/Library/Caches/JetBrains/<ProductVersion>/`.
  - Windows: corresponding cache directories under the JetBrains user cache location (verify exact root for current Toolbox/standalone installs).
- **Must preserve (critical):** IDE settings/configuration (`~/.config/JetBrains` or platform equivalent), plugins (`plugins/`), installed tool data under `~/.local/share/JetBrains` (application data, installed plugins, project metadata), project source, credential stores, license/account state. The 5.7 GB "JetBrains data" observed in the Ubuntu reference was preserved; only dedicated cache directories are eligible.
- **Preconditions:** The specific IDE using those cache directories must not be running. Providers must identify product/version cache directories safely and skip anything not matching a known layout. Old IDE version cache directories may be shown for review but must still satisfy the same validation and confirmation.
- **Recovery:** trash where available; IDE rebuilds indexes. Long re-indexing is a user-visible cost that must be disclosed in the preview.
- **References to research:** JetBrains documentation on IDE cache/config/plugin/system directories per platform.

## 5. Explicit Non-Providers

The following are **not** Tier 1 cleanup candidates by virtue of their name, location, or size. They may be displayed by the analyzer for information, but cleanup cannot target them without a specific approved provider rule:

- A generic `~/.cache` directory or any directory named `cache` without a provider rule.
- `/var/cache` and system package-manager caches (system-owned; would require elevation and a dedicated provider design).
- `node_modules`, `target/`, `dist/`, `build/`, and other build outputs inside development projects.
- Complete browser profiles or portions other than provider-declared cache subdirectories.
- IDE settings, plugins, and user data.
- Database data directories, temp files, WAL/archive logs, or backups.
- Docker images, containers, build cache, volumes, or any file under Docker/container storage; container-aware pruning belongs to M09 through Docker's API.
- Podman storage and Lerd storage.
- Swapfiles, pagefiles, hibernation files, or system directories.
- User documents, downloads, media, backups, or VM images.

## 6. Adding or Changing a Provider

New providers and changes to existing providers require:

1. A written proposal covering the fields in Section 3, the safety rationale, what is preserved, and platform sources.
2. Security review against the [Cleanup Safety Policy](../../security/cleanup-safety-policy.md) and [Protected Paths](protected-paths.md).
3. Deterministic fixtures for discovery, validation, classification, dry run, revalidation, and execution, including negative cases (symlink roots, protected subpaths, credential files, changed targets).
4. Version bump for behavior/path changes and updates to this catalog and acceptance criteria.
5. Approval before implementation, per [ADR-0003](../../decisions/ADR-0003-cache-provider-registry.md).

Whether untrusted or user-authored providers will ever be supported is not approved. The proposed first-delivery model is a compiled-in, versioned registry with no runtime code loading and no remote provider updates.

## 7. Open Questions

| # | Question | Implication |
|---|----------|-------------|
| CP-Q1 | What are the verified cache paths and app-closed/locking semantics for every seed provider on Linux, macOS, and Windows? | Paths listed here are candidates only; provider approval requires platform evidence. |
| CP-Q2 | Should providers honor relocated cache directories (for example environment variables or tool config)? | Adds convenience but introduces untrusted input/config parsing and validation complexity. |
| CP-Q3 | Should the first delivery include every seed provider, or a smaller verified subset initially? | A narrower verified set reduces risk; the final list needs product-owner approval. |
| CP-Q4 | What is the final tier for JetBrains caches after validation: Tier 2 Review Required or Tier 1 with "IDE closed"? | Drives preview UX and selection behavior; must be based on validated cache-only paths. |
| CP-Q5 | Should npm `_logs` or similar non-essential regenerable directories be included? | Tier 1 scope should be limited to clearly cache data; extra dirs need justification. |
| CP-Q6 | How should Chrome multi-profile and alternate user-data directories be discovered? | Discovery must be exact and safe on Windows where cache lives inside the profile root. |
| CP-Q7 | Will providers ever be user-extensible or updated independently of the application? | Affects trust model, signing, review, and registry architecture (ADR-0003). |
| CP-Q8 | Should system-owned package caches (apt, winget, Homebrew, etc.) become providers later? | Would require elevation design and a separate security review; out of scope now. |
| CP-Q9 | What is the policy for hard-linked or symlinked entries found inside a provider cache root? | Providers should define expected layout; default is never follow, skip unexpected entries. |
| CP-Q10 | How often should provider path research be refreshed, and how are breaking app changes detected? | Maintenance burden and risk of stale rules; needs an ownership/review cadence. |

## 8. References

- [Smart Cleanup](smart-cleanup.md)
- [Protected Paths](protected-paths.md)
- [Cleanup Safety Policy](../../security/cleanup-safety-policy.md)
- [ADR-0003 — Cache Provider Registry](../../decisions/ADR-0003-cache-provider-registry.md)
- [Ubuntu Cleanup Reference Scenarios](../../testing/ubuntu-cleanup-reference-scenarios.md)
- [Acceptance Criteria](acceptance-criteria.md)


---

## 9. Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../../reviews/owner-decision-log.md). This addendum supersedes conflicting P0 provider-scope proposals.

- P0 provider registry is built-in and compiled-in only. No external plugins, community providers, remote rule updates, or user-defined providers.
- Scanner capability and cleanup capability are separate. Generic storage scanning is scan-only.
- Provider paths are fixed, reviewed, and cannot be edited or widened by users. Users may enable/disable a built-in provider.
- A provider is not enabled for cleanup until exact paths, OS/filesystem and application-version coverage, preserved entries, symlink/hard-link/unexpected-entry behavior, and positive/negative fixture evidence are recorded.
- If an application-closed precondition cannot be reliably verified, skip/block cleanup. Never kill an application.
- Provider failures are isolated and cannot trigger generic recursive deletion or scope expansion.
- A confirmed provider safety issue requires quarantine and disablement.

### Required provider evidence
For each provider record: provider ID/version; verified OS and filesystem; app version range where relevant; exact validated paths; preserved subpaths; positive/negative fixture results; symlink, hard-link, mount, and unexpected-entry behavior; verification date; reviewer/owner; source references. Unverified providers remain disabled for cleanup.
