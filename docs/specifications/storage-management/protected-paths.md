# Protected Paths

**Status:** Draft specification — protected-path enforcement for cleanup is not implemented; cleanup remains **NO-GO**.
**Related:** [Smart Cleanup](smart-cleanup.md) · [Cache Providers](cache-providers.md) · [Cleanup Safety Policy](../../security/cleanup-safety-policy.md) · [Storage Analyzer](storage-analyzer.md) · [Acceptance Criteria](acceptance-criteria.md)

## 1. Purpose

Protected paths are locations and categories that GearGeeks cleanup operations **must never target**. The list exists because a user's most valuable data is often large, ordinary-looking, and stored in places a naive cleaner might consider reclaimable: database directories, container volumes, source repositories, browser profiles, IDE data, and swapfiles.

This document defines the minimum protected set, the protection semantics, and how protection must be enforced. It does not define scanning restrictions: **protection from cleanup does not necessarily mean protection from scanning.** Read-only analysis may inspect protected locations where the user has permission, so the user can understand their storage usage. Such locations must be labeled and must not become cleanup candidates.

## 2. Protection Semantics

### 2.1 Hard Rules

1. **Cleanup must never delete, move, truncate, chmod, or otherwise modify a protected path or anything inside it.** The only exception is a narrowly scoped, provider-owned cache location explicitly designated as an approved cache exception in the policy (for example Chrome's HTTP/CRX cache subdirectories inside a protected browser profile root, as described in Section 5). Exceptions are centrally reviewed and part of the policy — never created ad hoc by a provider, user setting, or API request.
2. A cleanup target that is an **ancestor** of a protected path is also blocked, because deleting that ancestor or its contents would affect the protected descendant. For example, deleting the contents of `~/.config` wholesale is forbidden if any protected path lies inside it.
3. Protection is enforced **server-side in the safety layer** at discovery, classification, preview, dry-run, confirmation validation, and immediately before execution. It is not a UI filter or a warning.
4. Protection **fails closed**: if the safety layer cannot determine whether a target conflicts with a protected path (path resolution error, unsupported filesystem behavior, permission error reading metadata), the target is blocked.
5. Minimum protections **must not be weakenable** through preference, configuration, provider definition, command-line flag, or API parameter. Users may add extra protected paths; weakening the minimum requires a reviewed policy change, not a setting (see open questions).
6. Protected items may be displayed in analysis/classification views as "protected" (Tier 3) with a reason, but they **must not** be selectable or executable for cleanup.

### 2.2 Why Path Names Alone Are Not Enough

String-prefix comparison is insufficient. A target may reach a protected location through:

- `..` segments, duplicate separators, trailing separators, or relative paths.
- Symbolic links, Windows junctions, or other reparse points placed in an ancestor or target.
- Bind mounts, mount aliases, or submounts exposing the same filesystem elsewhere.
- Case-insensitive or Unicode-normalizing filesystems (for example macOS and Windows).
- Windows drive-letter variants, short (8.3) names, or \\?\ long-path forms.
- Hard links referencing the same file identity as protected data.

Therefore protection matching uses **canonical paths and file identities**, not raw strings, as specified next.

## 3. Canonicalization and Matching Requirements

Before checking protection, the safety layer **MUST**:

1. Require an absolute, normalized path produced by the provider's validated discovery, with `.` and `..` segments resolved and redundant separators removed. Any path that escapes its allowed root during normalization is rejected.
2. Compare paths under the platform's real name semantics: case-insensitive comparison where the filesystem is case-insensitive (Windows, default APFS/HFS+), and Unicode normalization where applicable (macOS). When case/normalization behavior cannot be determined reliably, compare conservatively (fail closed).
3. Determine the **real path** of the candidate and each protected root using no-follow semantics component by component, and compare both the lexical normalized path and the resolved real path against protected roots' lexical and real paths. A candidate whose ancestor or root is a symlink or redirecting reparse point is rejected for cleanup (not merely resolved and allowed).
4. Compare **file identities** (device/inode, volume/file ID, or platform equivalent) of the candidate root and its ancestors with those of protected roots and their ancestors. This catches bind mounts, hard-linked directories where applicable, mount aliases, and paths that reach the same object through another name. A candidate that resolves to the same filesystem object as a protected path is protected.
5. Check mount boundaries: a cleanup target that is or crosses a mount point, is a filesystem root, or whose mount layout differs from validation time is blocked.
6. Apply the ancestor/descendant rule symmetrically:
   - Target inside protected path → blocked.
   - Target equals protected path → blocked.
   - Target is an ancestor of protected path (its removal or contents-clearing would recurse into or remove a protected path) → blocked.
7. Treat an unreadable or unavailable protected root as protected, not absent. If reading the list itself fails, cleanup is unavailable/blocked (fail closed).

These checks are repeated during revalidation because paths, mounts, and identities can change between preview and execution (see SC-07 in [Smart Cleanup](smart-cleanup.md)).

## 4. Minimum Protected Set

The following categories are the required minimum. Platform-specific equivalent paths and additional system locations are proposed extensions that must be validated by the platform adapters. The paths shown are examples, not verified support claims; exact per-platform locations must be confirmed before a platform is claimed as supported (see PP-Q4 and PP-Q9).

| Category | Protected paths / examples | Platforms | Rationale |
|----------|---------------------------|-----------|-----------|
| System directories (`/usr`) | `/usr` (and merged-`/usr` aliases `/bin`, `/sbin`, `/lib*` where applicable) | Linux; macOS `/usr` is part of read-only system volume | Operating system binaries and libraries; deleting them breaks the system |
| System configuration (`/etc`) | `/etc` (and macOS `/private/etc` canonical equivalent) | Linux, macOS | System and service configuration; often required for boot and login |
| Boot (`/boot`) | `/boot`, EFI system partitions, bootloader data | Linux; macOS boot volume; Windows system/boot partitions | System cannot boot without them |
| System state (`/var/lib`) | `/var/lib` (includes package databases, service state, many databases and container runtimes) | Linux | Persistent system state; broad category containing critical data |
| PostgreSQL data | `/var/lib/postgresql`, `/var/lib/pgsql`, and custom PostgreSQL data directories identified from configuration | Linux (and platform-specific PostgreSQL locations) | Live relational databases; deletion is unrecoverable data loss and can corrupt a running server |
| MySQL/MariaDB data | `/var/lib/mysql`, `/var/lib/mariadb`, and custom data directories identified from configuration | Linux (and platform-specific locations) | Live relational databases; must not be treated as cache |
| Docker volumes and container data | Rootful `/var/lib/docker`; rootless `~/.local/share/docker`; Docker Desktop VM/data stores; at minimum all volumes, containers, and image-layer storage | Linux, macOS, Windows | Container volumes hold persistent application/user data and are never automatically deleted; container-manager pruning belongs to a future Docker module using Docker APIs, with volumes protected |
| Podman storage | Rootful `/var/lib/containers`; rootless `~/.local/share/containers`; related container/volume storage roots | Linux, macOS, Windows (Podman machine) | Images, containers, and persistent volumes; never raw-filesystem cleanup targets |
| Lerd storage | Lerd configuration/data directories and all Lerd-managed databases, snapshots, sites, and Podman containers/volumes | Linux, macOS, Windows where Lerd runs | Lerd is a local development environment whose managed storage is project/development data, not cache |
| Development projects | Source repositories/working trees, common project roots (for example `~/dev`, `~/projects`), and directories containing VCS metadata or project manifests; build/target directories inside them | All | Project source, configuration, and build artifacts can be expensive or impossible to recreate; size alone is never a cleanup criterion |
| Browser profiles | Complete profile directories for Chrome, Chromium, Edge, Brave, Firefox, Safari, and other browsers (cookies, history, passwords, bookmarks, extensions, local storage, sessions). Narrow cache-only subdirectories may be provider exceptions (Section 5) | All | Personal and sensitive data; profiles are not caches even when they contain `Cache` directories |
| IDE and developer tool user data | Settings, plugins/extensions, workspace state, histories, and credentials for JetBrains IDEs, VS Code, and similar tools (for example `~/.config/Code/User`, `~/.vscode/extensions`, `~/.local/share/JetBrains`, `~/.config/JetBrains`). Narrow provider cache subdirectories may be exceptions (Section 5) | All | Settings, installed plugins/extensions, and workspace state are user data, not cache; only dedicated cache directories declared by approved providers are eligible |
| Installed software and toolchains | Installed applications, language runtimes, virtual environments, global package directories, and toolchain installations managed by tools such as mise, uv, or npm | All | Reinstalling software and toolchains is costly and may be impossible offline; only provider-declared caches are removable, not installed software |
| Swapfile and swap equivalents | `/swapfile`, `/swap.img`, all active swap devices, `/System/Volumes/VM` swap (macOS), `pagefile.sys`, `hiberfil.sys`, `swapfile.sys` (Windows) | All | Active virtual-memory backing stores; deletion risks crash, corruption, or data exposure; never cleanup space |
| Sensitive user data | SSH keys/config (`~/.ssh`), GPG data (`~/.gnupg`), cloud credentials/config (`~/.aws` except approved cache exception, `~/.config/gcloud`, `~/.azure`, `~/.kube`), password-manager/keychain stores, authentication token caches | All | Credentials and secrets; deleting them can cause account lockout or security issues and they are never "cache" to clean by default |

### 4.1 Proposed Additional System Protections

Platform adapters should extend the minimum set with equivalent system locations, for example:

- **Windows:** `C:\Windows`, `C:\Program Files`, `C:\Program Files (x86)`, `C:\ProgramData` (except any future approved provider-owned cache), `System Volume Information`, recovery partitions, the EFI system partition, and Windows component store directories. Per-drive equivalents apply to every mounted volume.
- **macOS:** `/System`, `/bin`, `/sbin`, `/private/etc`, `/private/var/db`, `/Library` (system-level), and the sealed system volume; note that `/etc`, `/tmp`, `/var` are canonical paths under `/private`.
- **Linux:** `/usr`, `/etc`, `/boot`, `/var/lib`, and platform-standard `/bin`, `/sbin`, `/lib*`; EFI system partitions and filesystem roots.

Exact path lists require adapter validation and are recorded as a proposed decision, not an assumption.

## 5. Narrow Cache Exceptions Inside Protected Roots

The requirement that browser profiles are protected from cleanup coexists with the seed `chrome-http-crx-cache` provider, which is meant to clean Chrome's HTTP/CRX caches. On some platforms and installations those cache directories physically live inside the profile/user-data root (for example on Windows), while on others they live under the user's cache directory.

To handle this safely:

1. The protection policy may declare **explicit, centralized cache exceptions**: specific provider-owned cache subdirectories with exact matching/validation rules, reviewed with the provider. These exceptions are not general permission to touch the parent root.
2. A provider **must not** self-declare an exception that overrides the protected set. The exception must be part of the approved policy and provider definition together.
3. The exception applies only to the exact named cache directory path(s) and only when all validation passes: resolved under the expected profile root, real directory, not a symlink/reparse point/mount point, does not contain or resolve to any preserved profile subpath or protected identity, and the browser-closed precondition holds.
4. Anything that resolves to the profile root, any non-exception subdirectory (cookies, `Login Data`, `Local State`, `Local Storage`, `IndexedDB`, extensions state, etc.), or any alias/ancestor of protected data remains blocked.
5. The protection evaluation always applies after exception resolution to the actual target; an exception never disables protected checks for paths inside or adjacent to it.

Similarly, the `aws-cli-cache` provider is a narrow cache exception within the sensitive `~/.aws` location: only the reviewed cache subdirectory (for example `~/.aws/cli/cache`) is eligible; credentials, config, and SSO/token caches remain protected.

## 6. Protection vs. Scan Exclusions

- **Protected paths** are a cleanup safety rule enforced by the safety layer. They are not automatically scan exclusions.
- **Scan exclusions** are user/configuration choices that prevent traversal during analysis. They are recorded in scan metadata and do not grant cleanup eligibility or replace protection checks.
- A user may want to scan a protected directory to see its size (or exclude it to speed up scanning); either choice leaves cleanup protection unchanged.
- Protected content that is scanned **must** be labeled as protected/policy-restricted in the UI so users do not expect a cleanup action for it.

## 7. User-Added Protection

- Users **should** be able to add their own protected paths (for example a personal archive or an additional database location). User-added protections are evaluated with the same canonical matching and can only make protection stricter.
- User-added protections **must not** be able to remove, weaken, or alias away the minimum protected list.
- The storage location and format of user-added protections is part of the settings design (M14) and is not yet specified.

## 8. Interaction with Providers and Recovery

- Provider discovery and validity checks run in addition to protection checks; passing a provider rule never overrides protection.
- Trash/recovery moves are cleanup modifications for protection purposes: a protected path must never be moved to trash or renamed by cleanup. The OS trash directory itself is not a cleanup target.
- Temporarily renaming or hiding a protected path to satisfy a validation or precondition is forbidden.
- Elevation does not relax protection checks; an elevated helper must re-run them itself.

## 9. Verification Requirements

Protection is verified by tests derived from [Acceptance Criteria](acceptance-criteria.md), including:

- Direct attempts to target each minimum protected category through preview/dry-run/execute APIs (including crafted requests) are rejected.
- Ancestor, symlink-alias, bind-mount-alias, hard-link-alias, case-variant, `..` traversal, and Windows junction/reparse tests are blocked.
- Browser/IDE/AWS narrow cache exceptions allow only exact cache subdirectories and preserve sensitive siblings, including when a symlink is substituted.
- A protected-path configuration read failure blocks cleanup rather than silently disabling protection.

## 10. Open Questions

| # | Question | Implication |
|---|----------|-------------|
| PP-Q1 | Should users ever be able to override a minimum protection, and if so under what exceptional audited process? | This document proposes no override; only adding protections. Override would be a major safety-model change. |
| PP-Q2 | How should custom PostgreSQL/MySQL data directories be discovered safely (config parsing versus manual user declaration)? | Wrong discovery risks either missing protection or parsing untrusted/misleading config; manual declaration plus well-known defaults is safer. |
| PP-Q3 | What are the exact Lerd config/data locations across platforms and versions? | Needed for adapter-driven protection; must be resolved from authoritative Lerd configuration and verified. |
| PP-Q4 | Which Docker Desktop/Podman machine data locations must be protected on macOS and Windows? | Exact paths vary by version and backend (for example WSL2); protection must fail closed when runtime storage is detected. |
| PP-Q5 | Should the entire Docker data root be protected from raw cleanup, or only volumes/containers? | This document proposes protecting the whole container runtime store in the first delivery; image/build pruning would go through Docker's API in M09. |
| PP-Q6 | How should "development projects" be detected beyond common roots and VCS metadata? | An incomplete detection rule could leave projects exposed; a conservative combination of user-added roots and detected VCS roots is proposed. |
| PP-Q7 | Should build/target directories inside projects ever be cleanable through a separate explicit project-aware feature? | Out of scope for first delivery; if considered later, needs a new provider/safety decision. |
| PP-Q8 | Which sensitive credential/token locations beyond the examples must be in the default minimum list? | Security review and platform research needed; incomplete lists are a risk, so generic cache rules must remain tight. |
| PP-Q9 | Are the proposed additional OS system locations approved? | Needs per-platform validation and owner approval. |
| PP-Q10 | Where and how are user-added protected paths stored, and can they be imported/exported? | Affects settings design and backup; not yet specified. |
| PP-Q11 | Should protection also block scanning of other users' data or system directories, or only cleanup? | Current policy separates scanning (permission-aware) from cleanup protection; scanning privacy design needs confirmation. |

## 11. References

- [Cleanup Safety Policy](../../security/cleanup-safety-policy.md)
- [Smart Cleanup](smart-cleanup.md)
- [Cache Providers](cache-providers.md)
- [Acceptance Criteria](acceptance-criteria.md)
- [ADR-0002 — Cleanup Safety Model](../../decisions/ADR-0002-cleanup-safety-model.md)
- [ADR-0004 — Cross-Platform Filesystem Abstraction](../../decisions/ADR-0004-cross-platform-filesystem-abstraction.md)
- [Ubuntu Cleanup Reference Scenarios](../../testing/ubuntu-cleanup-reference-scenarios.md)


---

## 12. Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../../reviews/owner-decision-log.md). This addendum records the approved P0 minimum catalogue and supersedes conflicting open-question proposals.

### Protection model
No general protected-path override in P0. Protection is hierarchical, default-deny, and identity-aware. Do not follow symlinks or cross mount boundaries. Use filesystem/device and inode identity where available. Unknown or unverifiable targets are protected. Only trusted built-in providers may use narrowly enumerated reviewed exceptions.

### P0 minimum protected catalogue

**User-critical**
- ~/Documents, ~/Desktop, ~/Downloads, ~/Pictures, ~/Videos, ~/Music
- ~/.ssh, ~/.gnupg, ~/.config, ~/.local/share

**System-critical**
- /etc, /boot, /usr, /bin, /sbin, /lib, /lib64, /root, /var/lib, /var/log

**Runtime-critical**
- /run, /proc, /sys, /dev, /var/run, /tmp

Additional P0 rules:
- Do not clean /tmp.
- Do not clean all of ~/.cache.
- ~/.local/share/Trash is deferred.
- ~/.thumbnails, ~/.npm/_cacache, ~/.cache/pip, and ~/.cache/thumbnails are candidates only through individually reviewed/verified providers.
- No generic directory-cleanup provider.
- The list applies to the approved Ubuntu P0 matrix. Canonical resolution and negative fixtures are still required before cleanup activation.
