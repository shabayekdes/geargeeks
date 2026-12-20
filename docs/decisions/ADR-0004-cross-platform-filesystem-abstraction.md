# ADR-0004: Cross-Platform Filesystem Abstraction

- **Status:** Proposed — owner decisions recorded; platform validation and formal ratification pending
- **Date:** 2026-12-20
- **Deciders:** Project owner (decision log 2026-12-21); engineering ratification pending
- **Related:** [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md) · [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md) · [Protected Paths](../specifications/storage-management/protected-paths.md) · [Storage Module Architecture](../architecture/storage-module-architecture.md) · [ADR-0001](ADR-0001-storage-scanning-architecture.md)

## Context

GearGeeks targets Linux, Windows, and macOS. The storage analyzer and cleanup safety model depend on filesystem behavior that differs substantially across these platforms and is not fully exposed by Go's standard `os` and `path/filepath` packages:

- **Volume/mount enumeration and usage:** mount tables, drive letters/mount-point folders, APFS volume groups, filesystem statistics including inode/file counts where available.
- **File identity:** device + inode on Unix-like systems; volume serial + file ID (and associated 128-bit IDs) on Windows. Needed for hard-link deduplication and protection alias detection.
- **Allocated size:** filesystem block allocation (sparse files, compressed files, APFS clones/reflinks, snapshots) versus logical file length.
- **Symlinks and reparse points:** Unix symlinks; Windows junctions and other reparse tags; macOS aliases versus symlinks; no-follow traversal and lstat-style metadata; handle-relative operations to mitigate TOCTOU.
- **Mount boundaries and aliases:** bind mounts, submounts, Windows volume mount points/junctions, APFS mounts/firmlinks; detecting crossing and aliasing.
- **Permissions and ownership:** POSIX mode/uid/gid and ACLs, Windows ACLs/owners, macOS permissions; mapping to "owned by current user"/"accessible".
- **Trash/recovery:** freedesktop trash implementations/Linux desktop environments, Windows Recycle Bin, macOS Trash; cross-volume limitations and recoverability.
- **Path semantics:** case sensitivity (per filesystem on Linux; case-insensitive by default on Windows/macOS), Unicode normalization (macOS), Windows long paths and namespace prefixes, reserved names.
- **Elevation (future):** Polkit on Linux, UAC on Windows, macOS authorization mechanisms, with narrowly scoped helpers and revalidation.

Go's standard library provides portable primitives but does not expose enough of the above, especially for allocated size, file identity, reparse points, and trash. Platform-specific code is unavoidable. The question is how to structure it so domain logic stays clean, testable, and safe, and so platform differences are not falsely smoothed over.

## Decision Drivers

1. Correct, testable behavior on each platform without leaking OS specifics into domain logic.
2. Fail-closed safety semantics when a capability or metadata source is unavailable.
3. Cleanup must never follow symlinks/reparse points and must minimize TOCTOU windows with the best native primitives available.
4. No support claims without platform-specific implementation and tests.
5. Minimal, reviewable dependencies; rootless execution; no privileged daemon.
6. Testability via small interfaces and fakes, plus contract tests against real OS behavior.

## Considered Options

### Option A — Use Go standard library `os`/`path/filepath` only

**Strengths:** portable, zero extra dependencies, familiar. **Weaknesses:** no portable allocated-size API, limited file identity exposure, incomplete reparse/junction handling, no mount boundary/alias model, no trash APIs, path semantics still differ by OS. Would force guessing or omitting key accuracy/safety guarantees. Rejected.

### Option B — Adopt a broad third-party cross-platform filesystem library

**Strengths:** potentially covers stat metadata, disk usage, and some platform quirks out of the box; less native code to write. **Weaknesses:** abstractions may hide platform-specific safety semantics or not expose the exact primitives needed (no-follow dir handles, reparse tags, trash, mount identity); dependency footprint and maintenance/security review burden; risk of lowest-common-denominator behavior or unsupported edge cases; still need platform code for cleanup. Not chosen as the primary abstraction; targeted libraries/OS bindings may be considered per capability with review.

### Option C — Capability-oriented platform adapters behind small interfaces (proposed)

Domain packages depend on narrow, capability-oriented interfaces (defined by the consuming package or a small shared contract package). Build-tagged packages (`platform/linux`, `platform/windows`, `platform/darwin`) implement these capabilities using native OS APIs and reviewed bindings. Capability detection reports what is supported; unavailable data is returned as unavailable/unsupported and safety checks fail closed. Generic, platform-neutral helpers (e.g., scanner traversal orchestration, analysis) live in storage packages and use the interfaces.

**Strengths:** clear seams, testable fakes, native fidelity where it matters, platform differences visible and testable, no forced normalization that hides important semantics. **Costs:** more up-front interface design and per-platform implementation/tests; multiple OS-specific code paths to maintain.

### Option D — Direct OS-specific code in scanner, cleanup, and safety

**Strengths:** fastest to write individual syscalls; no abstraction overhead. **Weaknesses:** build-tagged conditionals spread across safety-critical logic, hard to test platform behavior, duplicate code, high risk that a scanner path bypasses safety validation or a platform check is missed. Rejected.

## Proposed Decision

Adopt **Option C**: a small set of capability-oriented platform adapters behind interfaces owned by their consumers (or a minimal contract package), with concrete implementations in `platform/linux`, `platform/windows`, and `platform/darwin`. The architecture details remain subject to the approval of [Storage Module Architecture](../architecture/storage-module-architecture.md).

### Capability Areas (conceptual, not final Go signatures)

| Capability | What domain code needs | Notes |
|------------|------------------------|-------|
| Volume enumeration & filesystem statistics | List mounted real volumes/filesystems, access paths, fs type/capabilities, total/used/available/reserved bytes, inode/file counts where available, read-only/removable/network/pseudo flags, mount identity; refresh | Metrics unavailable are explicit, not zero. Alias detection/dedup is a joint adapter + app concern. |
| Entry metadata & inspection | For a path/entry without following links: type, logical size, allocated size (or unavailable), link count, identity, owner/group or ownership check, mode/ACL summary, modification time, symlink/reparse target text, mount identity | Regular file contents are never read. Special files are not opened. |
| Safe traversal primitives | Open/iterate directory with explicit no-follow semantics, per-entry metadata, child iteration, handle-relative operations where supported; platform errors mapped to normalized classes (permission denied, not found/vanished, I/O, unsupported) | Enables scanner and executor to minimize races and avoid following links. |
| Identity & path resolution | File identity for dedupe/protection, canonical/real path resolution honoring platform case/Unicode rules, containment/ancestor checks, detection of symlinks/reparse points in ancestors | Safety policy owns the decision rules; adapters supply platform facts. |
| Mount boundary/alias resolution | Determine the mount containing a path, whether a path is a mount point, whether crossing a boundary would occur, whether two paths alias the same filesystem object/mount (bind mount/volume alias) | Needed for scan boundaries and cleanup refusal to cross/remove mounts. |
| Recovery/trash | Capability: can this path be moved to OS trash, where does it go, can it be restored manually; perform trash move through the executor; report unavailable/cross-volume limitations | Recovery is explicitly capability-gated and honest about irreversibility. |
| Elevation broker (future, only if approved) | Perform a narrowly scoped validated operation using native consent; revalidate inside elevated context | Not required for user-owned seed caches; separate design/approval needed. |
| Permission model | Ownership check for current user, access-error classification, behavior under elevation | Should not silently broaden rights. |

### Rules

1. **Platform packages are leaves.** `platform/{linux,windows,darwin}` implement capabilities; they do not import storage, safety, cleanup, classifier, audit, app, or Wails. Wiring happens in `internal/app` (composition root).
2. **Interfaces are consumer-owned (or in a minimal contract package).** The exact placement is an open question; interfaces must be small and expressed in terms domain code needs, not raw OS calls.
3. **No hiding safety-relevant differences.** If a platform cannot provide allocated size, identity, or safe no-follow operations, the adapter reports that fact. The domain layer labels data unavailable and blocks/fails closed where safety depends on it; it never substitutes a guess.
4. **Build-tagged implementations.** Each OS implementation compiles only for its platform; shared contract tests run on each target OS. Generic code must not contain `runtime.GOOS` branches that silently change cleanup safety semantics; platform differences go through capabilities/adapters.
5. **Native primitives for safety.** Cleanup uses the safest available no-follow/handle-relative primitives per platform, and security review documents residual TOCTOU exposure where an OS cannot provide atomic check-and-act.
6. **No external shell tools for core behavior.** Adapters use OS APIs/libraries, not parsing `du`/`find`/PowerShell output. No shell invocation with paths.
7. **Dependency governance.** Any third-party library used by an adapter (for Windows APIs, filesystem metadata, trash, etc.) must be justified, reviewed for maintenance/security, and kept behind the adapter interface. Whether to use one library or multiple small ones is undecided.
8. **Rootless operation.** Adapters perform normal operations as the current user. None requires the application to run elevated.
9. **Support is test-gated.** A platform/filesystem behavior is only claimed supported after implementation and contract/acceptance tests pass on that platform.

### Platform-Specific Considerations to Validate

| Area | Linux | Windows | macOS |
|------|-------|---------|-------|
| Volume discovery | Mount table, filesystem stats; pseudo filesystems such as `/proc`, `/sys`, `/dev`, `/run`; bind mounts | Drive letters, mounted volumes/folders, network drives, volume types | Mounted volumes/APFS volume groups, read-only system volume, firmlinks |
| Identity | Device + inode; submount/bind aliases | Volume serial + file ID (128-bit IDs); junctions | Device + inode; case-insensitive/Unicode normalization; APFS clones share blocks |
| Allocated size | Allocation blocks; sparse files | Allocation/compressed size APIs; sparse/compressed files | Allocation metadata; APFS clones/snapshots can overstate freeable space |
| Links/reparse | Symlinks via lstat-style metadata | Junctions/reparse tags; must not follow by default | Unix symlinks; Finder aliases are not symlinks and need explicit handling if encountered |
| Deletion primitives | Handle-relative no-follow operations where available; permission errors explicit | Handle-based APIs with reparse-point-safe flags/long paths; sharing/lock semantics | Handle/path no-follow semantics; permissions/ACLs; trash capabilities |
| Trash | Desktop-environment trash specs vary; cross-filesystem limitations | Recycle Bin APIs; per-volume behavior; size limits | Trash API/Finder integration and volume limitations |
| Path semantics | Mostly case-sensitive (per filesystem); `/` separator | Case-insensitive; `\` and `/`; long paths; drive-relative paths; reserved names | Usually case-insensitive; Unicode normalization differs from other OSes |

## Consequences

### Positive

- Domain logic remains platform-neutral and testable; platform differences are explicit and covered by contract tests.
- Safety-critical checks can use platform facts (identity, mounts, reparse tags) rather than fragile path strings.
- New platforms or filesystem capabilities can be added behind stable interfaces.
- Cleanup and scanning reuse consistent primitives (for example no-follow metadata).
- Unsupported/unavailable capability paths fail safely and are reportable.

### Negative / Costs

- Significant up-front and ongoing work: three implementations, platform-specific tests, and CI on each claimed OS.
- Interface design must balance abstraction with access to native safety primitives; may need capability extensions over time.
- Platform-specific bugs will surface only on their platform; test infrastructure is essential.
- Dependency choices (OS API bindings) require review and maintenance.

### Follow-up Work (when approved)

- Finalize capability interfaces and contract test suite.
- Prototype per-platform volume enumeration, metadata, identity, allocated size, and mount resolution on test VMs.
- Decide trash support and limitations per platform/provider.
- Decide no-follow/handle-based deletion primitives and document residual TOCTOU risk by OS.
- Define supported OS versions, filesystem types, and test matrix.

## Verification

- Platform adapter contract tests on each claimed OS.
- AC-SA-01/02 (volume discovery/usage), AC-SA-03/08/09 (size/hard-link/allocated accuracy), AC-SA-07 (symlink/reparse safety), AC-SA-10 (mount boundaries), AC-SC-06/08 (revalidation, no-follow cleanup), AC-SC-14 (recovery), AC-SC-16 (cross-platform verification) in [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md).
- Architecture tests verifying platform packages do not import domain packages and no unsafe shell/generic deletion calls exist.

## Open Questions

| # | Question | Implication |
|---|----------|-------------|
| Q1 | Which minimum OS versions and architectures are supported on Linux, Windows, and macOS? | Determines API availability and test matrix. |
| Q2 | Which filesystem types are in scope for accurate scanning/cleanup (local ext4/xfs/btrfs, APFS, NTFS, exFAT, network shares, FUSE, WSL)? | Behavior and capability support vary significantly; unsupported types may be scan-only or blocked for cleanup. |
| Q3 | How should APFS clones/snapshots and reflinks (Linux CoW filesystems) be accounted for in allocated-size totals and reclaimable estimates? | Sum of allocated sizes can exceed physically freeable space; needs documented limitation or accounting approach. |
| Q4 | Which third-party libraries/bindings, if any, will be used for Windows APIs/trash/metadata, and what is the dependency policy? | Must be reviewed for maintenance/security and kept behind adapters. |
| Q5 | Should shared capability interfaces live in a small `platform` contract package or be defined by each consuming package? | Affects package structure, fakes, and wiring. |
| Q6 | What is the exact trash support and limitation model per platform (cross-volume, size limits, desktop-environment variance, disabled trash)? | Determines provider recovery expectations and UX warnings. |
| Q7 | Will Windows long-path/namespace handling be always enabled, and how are UNC/network paths treated? | Affects correctness and test fixtures. |
| Q8 | How should macOS Finder aliases be treated (not Unix symlinks)? | Must not accidentally follow them; detection/behavior needs validation. |
| Q9 | What modern Go filesystem APIs (e.g., handle-relative/rooted filesystem interfaces available in the chosen Go version) should be adopted? | Affects no-follow/TOCTOU design and minimum Go version. |
| Q10 | If any elevated operation is later approved, what native helper/authorization integration is used per platform? | Separate security design needed. |

## References

- [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md)
- [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md)
- [Protected Paths](../specifications/storage-management/protected-paths.md)
- [Storage Module Architecture](../architecture/storage-module-architecture.md)
- [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md)
- [ADR-0001 — Storage Scanning Architecture](ADR-0001-storage-scanning-architecture.md)
- [ADR-0002 — Cleanup Safety Model](ADR-0002-cleanup-safety-model.md)


---

## Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../reviews/owner-decision-log.md). This ADR remains Proposed pending the Linux feasibility spike, platform contract tests, and engineering ratification.

### P0 platform matrix (D-03)
- Official desktop support: Ubuntu 24.04 LTS Desktop and Ubuntu 26.04 LTS Desktop, x86_64.
- Ubuntu Server and WSL are out of P0. GNOME is officially tested; KDE/XFCE/other desktop environments are best-effort.
- ext4 is the official P0 filesystem. Scan/analysis is supported; cleanup is restricted to individually approved providers and paths.
- XFS, Btrfs, NTFS, and exFAT are read-only best-effort for scan/analysis; cleanup is disabled.
- Internal drives may be scanned; provider-scoped cleanup only. External drives are scan-only.
- NFS/SMB/network filesystems are out of scope. No automatic mount. No mount-boundary crossing; bind and nested mounts are excluded.
- A separately selected volume can be a scan root but does not gain cleanup authority. Volume/mount identity is required; path strings alone are insufficient.
- ARM64, Windows, and macOS are not P0 support claims.

### Go/dependency direction (D-04)
- Minimum Go 1.26; development/CI Go 1.27; test latest patch releases of both lines.
- Do not use features newer than the declared minimum. Dependencies are pinned, license/security-reviewed, and checked with govulncheck; prefer the standard library.
- Go/Wails compatibility and the actual handle-relative primitive set must be proven during the feasibility spike. This is approved direction, not verified compatibility.

A platform/filesystem may expose cleanup only if its adapter implements the mandatory safe-mutation contract in ADR-0002 and passes identity, no-follow, mount-boundary, race-injection, and negative protected-path tests. Otherwise that combination is scan-only or unsupported for cleanup.
