# Ubuntu Cleanup Reference Scenarios

**Status:** Reference and test-design documentation — no automated tests exist yet.
**Related:** [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md) · [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md) · [Cache Providers](../specifications/storage-management/cache-providers.md) · [Protected Paths](../specifications/storage-management/protected-paths.md) · [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) · [ADR-0002](../decisions/ADR-0002-cleanup-safety-model.md)

## 1. Purpose and Provenance

This document records a real-world Ubuntu cleanup session that serves as a **product-design reference** for GearGeeks. It shows the scale and composition of a nearly full developer workstation, which cache sources were reclaimed, which data was deliberately preserved, and which lessons must shape the analyzer and cleanup design.

The figures below come from a previous manual cleanup session supplied as product-design input. **GearGeeks did not perform this cleanup, and no GearGeeks code has been measured against it.** The values are approximate observations, not product telemetry, not benchmarks, and not fixed product expectations.

The scenario is used to derive **synthetic test scenarios** that verify GearGeeks' behavior without requiring a real nearly full workstation or any destructive action on real data.

## 2. Observed Reference State

### 2.1 Before Cleanup

| Observation | Approximate value | Notes |
|-------------|-------------------|-------|
| Root filesystem capacity | ~140 GB | Reported capacity; units in the original session are not normalized (GB vs GiB) |
| Used space | ~132 GB | |
| Free/available space | ~632 MB | Very little headroom |
| Inode usage | ~31% | Plenty of inodes by this metric, but it must still be visible; a volume can run out of inodes before bytes |
| Docker storage | ~8.8 GB | Preserved; includes volumes and container data |
| `~/.local` | ~14 GB | Large user-local directory; not automatically disposable |
| `~/dev` | ~9.1 GB | Development projects; must be preserved |
| Chrome profile | ~6.8 GB | Complete browser profile was preserved; only provider-defined caches were cleaned |
| JetBrains data | ~5.7 GB | Settings/plugins/user data preserved; dedicated IDE caches were cleaned separately |
| Databases | PostgreSQL and MySQL data present | Both preserved |

The large directories overlap conceptually and may be on the same root filesystem; the figures are independent observations, not additive components of a tree. For example, Docker storage and `~/.local` sizes must not be summed with filesystem usage to derive free space.

### 2.2 Outcome

| Observation | Approximate value | Notes |
|-------------|-------------------|-------|
| Space reclaimed | ~7,347 MB | Actual measured recovery from the cleanup providers in this session |
| Available space after cleanup | ~7.8 GB | Roughly 632 MB + 7,347 MB ≈ 7.98 GB before unit/rounding differences; consistent with the reported ~7.8 GB |

The session recovered meaningful space without deleting databases, container volumes, project source, browser profiles, or other high-value data. It did not make the root filesystem spacious; after cleanup it still had only ~7.8 GB free out of ~140 GB. GearGeeks must not suggest that small cache cleanup is a substitute for real capacity planning or for understanding the largest consumers.

### 2.3 Cache Providers Successfully Cleaned

| Provider | Corresponding GearGeeks seed provider | Notes |
|----------|----------------------------------------|-------|
| npm | `npm-cache` | Package download cache |
| uv | `uv-cache` | Python package/tool cache |
| Composer | `composer-cache` | PHP dependency cache |
| mise | `mise-cache` | Toolchain cache |
| AWS | `aws-cli-cache` | Only CLI cache; credentials/SSO token caches must be preserved |
| Tracker | `tracker-cache` | Linux search index cache |
| Chrome HTTP/CRX cache | `chrome-http-crx-cache` | Cache subdirectories only; not the profile |
| VS Code | `vscode-cache` | Cache subdirectories only |
| JetBrains | `jetbrains-cache` | IDE caches only; user data preserved |

These became the seed catalog in [Cache Providers](../specifications/storage-management/cache-providers.md). They are candidate provider rules pending per-platform validation.

### 2.4 Data Deliberately Preserved

| Preserved category | Why it matters |
|--------------------|----------------|
| PostgreSQL databases | Live relational data; deletion is irreversible data loss and can corrupt a running server |
| MySQL databases | Same |
| Docker volumes and container data | Persistent application state; must never be automatically deleted |
| Podman storage | Images, containers, and volumes used by the user's container workflows |
| Lerd storage | Local PHP development environment data, databases, snapshots, and container storage |
| Development projects | Source code and project files (for example `~/dev`, ~9.1 GB) that cannot be recreated from a cache |
| System directories | `/usr`, `/etc`, `/boot`, `/var/lib`, and equivalents are required for a functioning system |
| Complete browser profiles | Cookies, history, bookmarks, passwords, sessions, extensions (~6.8 GB Chrome profile) — personal and sensitive data |
| JetBrains data | IDE settings, plugins, and user data (~5.7 GB); only dedicated caches were eligible |
| Swapfile | Active virtual-memory backing store; not reclaimable space |
| Sensitive user data | Credentials, tokens, keys, and personal files; never cleanup targets |

## 3. Lessons Turned into Requirements

| Reference lesson | Product rule / requirement | Where documented |
|------------------|---------------------------|------------------|
| A large directory is not automatically safe to delete | Size never determines Tier 1. Large dev/project/user directories are analyzed but protected; classification requires a provider rule and explicit approval. | [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) §3, [Protected Paths](../specifications/storage-management/protected-paths.md) §4, SC-01/SC-02 |
| Never classify every directory named `cache` as safe | Only reviewed provider-specific rules produce Tier 1 candidates. Unknown name matches stay Unknown. | SC-01, [Cache Providers](../specifications/storage-management/cache-providers.md) §1, §5 |
| Inaccessible paths must not be reported as empty | Permission/I/O errors are explicit records; affected aggregates are partial/lower bound and marked as such. | SA-07, SA-16, AC-SA-06, AC-SA-15 |
| `df` and `du` results must not be added together | Volume usage comes from filesystem statistics; directory totals come from traversal. They are shown separately and never summed. | SA-01/SA-02/SA-11, AC-SA-02, AC-SC-10 |
| Cache discovery must use provider-specific rules | Providers declare exact roots, validators, preserved paths, preconditions, and cleaning operations. | [Cache Providers](../specifications/storage-management/cache-providers.md), [ADR-0003](../decisions/ADR-0003-cache-provider-registry.md) |
| File identity and safety must be revalidated before deletion | Preview is bound to identities; each destructive action is preceded by immediate revalidation; changed targets are skipped. | SC-07, AC-SC-06, [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-06 |
| Docker volumes must never be automatically deleted | Container runtime storage is protected from raw cleanup; future Docker pruning uses Docker APIs and explicit confirmation, with volumes protected. | [Protected Paths](../specifications/storage-management/protected-paths.md) §4, SC-11, [Feature Catalog](../product/feature-catalog.md) M09 |
| Cleanup should use recovery where appropriate and explain when it cannot | Trash/recovery is capability-gated; preview/confirmation state recoverability; moved-to-trash is reported as not-yet-freed. | SC recovery section, [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-13, AC-SC-14 |
| Nearly full disks still need reliable operation | Cleanup/audit design must not require large temporary space; scans/cancellations must work under low free space. | SC-Q13, SP-Q6 (open questions) |
| Large cleanups may take time and re-indexing has costs | Previews explain regeneration costs (for example Tracker/IDE re-indexing); progress, cancellation, and partial results are honest. | SA-14/SA-15, SC-11, cache provider notes |
| Inode usage matters alongside byte usage | Volume overview shows inode/file-count usage where exposed. | SA-01/SA-02, AC-SA-02 |

## 4. From Reference Session to Test Scenarios

### 4.1 Principles for Using These Scenarios

1. **No production impact:** Automated tests use temporary **synthetic fixture trees** owned by the test user. They never target real databases, container volumes, browser profiles, source checkouts, or the host root filesystem.
2. **Scale-independent assertions:** Correctness assertions use small known fixtures. Large-scale benchmarks (for example 1,000,000 entries for memory/cancellation) run separately with generated fixtures on dedicated test storage.
3. **Reference figures are not thresholds:** Tests must not assert that GearGeeks recovers 7,347 MB or finds exactly 6.8 GB in Chrome. They assert the rules that made the session safe and successful.
4. **Opt-in real-system validation:** A dedicated Ubuntu VM may be used for optional manual validation using synthetic or disposable data. Never run destructive validation on a developer workstation or shared machine.
5. **Fixture fidelity:** Fixtures should reproduce the structural properties (provider cache directories, sensitive siblings, protected roots, symlinks, hard links, sparse files, inaccessible directories, simulated low-space volume state) rather than the exact file sizes.

### 4.2 Scenario Catalog

| ID | Scenario | Fixture / Setup | Action | Expected outcome | Acceptance links |
|----|----------|-----------------|--------|------------------|------------------|
| S-01 | Nearly full root filesystem overview | Mock/fake volume statistics representing ~140 GB total, ~132 GB used, ~632 MB free, ~31% inode use; fixture filesystem for scanning | Open volume overview; start/complete a scan | Overview shows filesystem stats (capacity/used/free/inode %) from stats, separate from scan totals; scan results do not change free-space figure; low-space warning does not fabricate totals | AC-SA-01, AC-SA-02 |
| S-02 | Large directories are not deletion candidates | Fixture containing `home/dev/project` with source-like files and a git directory marker; `home/.local/...`-style data tree; scaled sizes (and a separate optional large-file benchmark) | Scan, discover caches, generate preview | Project/dev/local trees appear in analysis/treemap but are Tier 3 protected or Unknown; none are executable cleanup candidates regardless of size; classification does not depend on size | AC-SC-01, AC-SC-02, AC-SA-03 |
| S-03 | Seed cache providers discovered precisely | Fixtures for npm `_cacache`, uv cache, Composer cache, mise cache, AWS `cli/cache`, Tracker cache (Linux), Chrome cache subdirs, VS Code cache subdirs, JetBrains cache dirs, with varying files and sizes | Run discovery and preview/dry run | Each approved provider discovers only its declared cache paths; estimates sum allocated sizes correctly; generic `~/.cache/unknown` is Unknown; name-only `cache` dirs are not Tier 1 | AC-SC-01, AC-SC-03, AC-SC-04 |
| S-04 | Sensitive siblings and profiles preserved | Same fixtures include `~/.aws/credentials`, `~/.aws/config`, `~/.aws/sso/cache/token`, fake Chrome profile files (`Cookies`, `Login Data`, `Local State`, `Bookmarks`, `History`, `Local Storage`), VS Code `User/settings.json` and `extensions/`, JetBrains settings/plugins, plus symlinks inside cache dirs pointing to a "protected" fixture dir | Preview, dry run, execute confirmed cleanup on cache items | Only declared cache entries are touched; all sensitive files and profile/user/plugin data remain byte-identical; symlink targets outside cache are untouched; any candidate replaced by symlink is skipped | AC-SC-02, AC-SC-08, AC-SC-09 |
| S-05 | Protected stores preserved | Fixtures representing PostgreSQL/MySQL data, Docker volumes/container data, Podman storage, Lerd storage, swapfile sentinel, system-directory sentinel trees; also proxy/label protected categories with policy rules | Attempt discovery/preview/execute of provider-like candidates overlapping protected categories; craft requests by item ID/path | All attempts are blocked/rejected; sentinel files unchanged; protection is enforced server-side and covers ancestor/descendant relationships | AC-SC-02, AC-SC-08, AC-SC-09 |
| S-06 | Inaccessible paths are not empty | Fixture with a readable sibling directory and an unreadable directory/file (chmod 000 or platform ACL equivalent) | Run scan | Scan completes as `partial`; unreadable path listed with permission error; subtree size unknown/lower bound, not 0; UI labels partial; no elevation requested | AC-SA-06, AC-SA-15 |
| S-07 | `df` vs `du` separation | Controlled temporary volume with known free bytes + fixture files | Compare volume overview, scan totals, and cleanup preview; never add values | Volume stats and scan totals are separately labeled; free-space figure never equals sum of analyzed/cleanup bytes; preview estimates are separate from free-space delta | AC-SA-02, AC-SC-10 |
| S-08 | Link, sparse, and mount semantics | Fixtures with symlink to outside scope/cycle/broken, hard links to one file across dirs, sparse file, nested test mount (tmpfs) inside a fixture dir | Scan with and without including nested mounts; attempt cleanup of fixture with symlinks | Symlink targets never traversed/counted; hard-linked file counted once; sparse file reports logical and allocated distinctly; nested mount not crossed by default and reported as boundary; opt-in includes with attribution | AC-SA-07, AC-SA-08, AC-SA-09, AC-SA-10 |
| S-09 | Full cleanup workflow on a disposable fixture | Fixture with approved Tier 1 cache + Tier 2 review item + Tier 3/Unknown entries; disk stats recorded | Discovery → classify → estimate → preview → dry run → confirm selection → execute → measure → audit | Dry run changes nothing; confirmation is explicit and bound; Tier 3/Unknown absent/rejected; execution cleans only confirmed items; changed target (injected after preview) is skipped; measured reclaimed space and audit record include outcomes/skips | AC-SC-03 through AC-SC-11 |
| S-10 | Trash and irreversibility honesty | Fixture cleaned with trash-enabled platform path and with trash-unavailable/permanent-removal provider path | Preview, confirm, execute | Trash case moves items to trash, reports moved-to-trash and does not claim immediate freeing; irreversible case warns clearly before confirmation; audit reflects disposition; no protected path is moved to trash | AC-SC-10, AC-SC-14 |
| S-11 | Cancellation and failure honesty | Multi-item cleanup fixture with hook to fail an item (permission/I/O) and another run cancelled after first item | Cancel mid-run; inspect results/history | Terminal state is honest and single; completed items reported; not-attempted items untouched; failure reported not hidden; audit record written for both partial-failure and cancelled runs; no rollback claimed | AC-SC-07, AC-SC-11, AC-SC-12 |
| S-12 | Low-space/inode visibility | Mock volume where bytes are free but inode usage is high (~near 100%) and another where bytes are low; reference representation at ~31% inode use | Open overview; attempt scan/cleanup on fixture | Inode usage displayed where supported; low-inode state visible as a warning distinct from byte capacity; analyzer and cleanup workflow remain usable without requiring large temporary space | AC-SA-02, SA-02; SC-Q13 open question |
| S-13 | Real-scale scan performance and memory | Generated fixture on dedicated benchmark storage (for example 1,000,000 entries) | Run scan with default settings; measure memory/time; cancel run | Memory stays within approved ceiling with bounded queues; progress streams before completion; cancellation reaches single terminal state within provisional target; resources released | AC-SA-13, AC-SA-14 |
| S-14 | Dedicated Ubuntu VM optional validation | Disposable Ubuntu VM (optional, opt-in) with synthetic cache fixtures and simulated/actual user directories; never real personal data | Run manual end-to-end checklist using approved build | Observed behavior matches spec; no writes outside fixture roots; audit/history complete; results recorded as validation evidence | AC-SA-01..17, AC-SC-01..16 (selected manual checks) |

### 4.3 Example: Building the Seed Provider Fixture (Planned)

When tests are implemented, a fixture builder should create a temporary root (for example under a test-owned temp directory) containing:

```
fixture-root/
  home/
    .npm/_cacache/...                  # cache entries (expected provider target)
    .npmrc                             # preserved config/credential sentinel
    .cache/uv/...                      # cache entries
    .cache/composer/...                # cache entries (Linux layout)
    .cache/mise/...                    # cache entries
    .cache/tracker3/...                # Linux-only cache entries
    .cache/google-chrome/Default/...   # cache entries
    .cache/unknown/...                 # must remain Unknown
    .aws/cli/cache/...                 # eligible cache entries
    .aws/credentials                   # preserved sensitive sentinel
    .aws/config                        # preserved sensitive sentinel
    .aws/sso/cache/...                 # preserved sensitive token sentinel
    .config/Code/Cache/...             # eligible cache entries
    .config/Code/User/settings.json    # preserved user data
    .vscode/extensions/...             # preserved extensions
    dev/project/.git/...               # protected project fixture
    .cache/JetBrains/.../caches/...    # eligible (Tier 2 per proposal)
    .local/share/JetBrains/...         # preserved data sentinel
  protected/
    ...                                # sentinel targets for symlink tests
```

Because real home paths are resolved through OS adapters, fixture tests should either inject a fixture home root into provider discovery (for testability, behind a seam) or construct equivalent provider validation tests against configurable roots. The concrete seam design is part of implementation planning and must not introduce a production override that weakens safety.

## 5. Real-System Validation Safety Rules

If a dedicated Ubuntu VM is used for optional validation:

- Use a snapshot or disposable VM and only synthetic/test data.
- Never point tests at the host's real home directory, databases, container volumes, or browser profiles.
- Do not use `sudo rm -rf` or manual destructive shell commands as part of validation.
- Do not simulate protected data by creating fixtures inside real protected directories; use synthetic fixture roots and policy test seams.
- Keep a record of the VM image/build, app version, provider versions, and observed results.
- Validate provider paths against current documentation/tool versions before relying on them.

## 6. Open Questions

| # | Question | Implication |
|---|----------|-------------|
| RF-Q1 | Should the reference session be preserved only as design input, or should anonymized, reproducible fixture-generation scripts be added later? | Fixture scripts would improve repeatability but must not embed assumptions about exact sizes. |
| RF-Q2 | What dedicated environment (VM vs container vs CI runners) will run real-filesystem/platform adapter tests? | Needed for mount, trash, permissions, and reparse-point tests that containers cannot fully cover. |
| RF-Q3 | How will provider fixtures override home/root locations without exposing a production override that weakens safety? | Test seams must be injection-only in tests or strictly scoped fixture mode not available in release builds. |
| RF-Q4 | What size/scale should the dedicated benchmark fixture use beyond the 1M-entry scan test? | Must be approved based on machine resources and time budget. |
| RF-Q5 | Should UI copy use the reference session as an illustrative example (for example "caches can free several gigabytes safely")? | Marketing/example copy must not promise specific savings or imply the reference was GearGeeks' result. |
| RF-Q6 | How should approximate units (GB vs GiB) in reference observations be presented in documentation? | Current document keeps original approximate figures and notes unit ambiguity; product display convention is separate (SA-Q9). |

## 7. References

- [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md)
- [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md)
- [Cache Providers](../specifications/storage-management/cache-providers.md)
- [Protected Paths](../specifications/storage-management/protected-paths.md)
- [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md)
- [Cleanup Safety Policy](../security/cleanup-safety-policy.md)
- [ADR-0002 — Cleanup Safety Model](../decisions/ADR-0002-cleanup-safety-model.md)
