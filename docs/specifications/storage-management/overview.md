# Storage Management — Overview

**Status:** Draft specification. A narrow read-only Linux `amd64` volume-discovery and bounded metadata-scan baseline exists; cleanup and the remaining analyzer surfaces are not implemented.
**Scope:** Modules M03 (Storage Management) and M04 (System Cleanup).
**First delivery:** Storage Analyzer + Smart Cleanup.

## 1. Purpose

Storage Management is the first major development scope for GearGeeks. It combines two capabilities that are safer and more useful together than apart:

- **Storage Analyzer** — understand what occupies disk space: volumes, directories, large files, file types, and storage distribution.
- **Smart Cleanup** — reclaim space from known, regenerable caches through a provider-specific, previewed, dry-run, explicitly confirmed, revalidated, and audited workflow.

Analysis without action answers "what is using my disk?" but leaves users to delete files by hand. Cleanup without analysis encourages blind deletion. The first user experience therefore joins them: discover pressure, explain what is there, identify only known and understood cache candidates, show what would happen, and act only with informed consent.

## 2. Specification Map

| Document | Covers |
|----------|--------|
| [Storage Analyzer](storage-analyzer.md) | Volume discovery, scanning, sizing, visualization, permissions, symlinks, hard links, sparse files, mount boundaries, exclusions, progress, cancellation, partial results, history |
| [Smart Cleanup](smart-cleanup.md) | Classification tiers, preview, dry run, confirmation, revalidation, execution, measurement, audit, recovery, elevation |
| [Cache Providers](cache-providers.md) | Provider-specific discovery and cleaning rules for the seed provider catalog |
| [Protected Paths](protected-paths.md) | Paths and categories that cleanup must never target, and how protection is enforced |
| [Acceptance Criteria](acceptance-criteria.md) | Measurable criteria for analyzer and cleanup behavior |
| [Storage Module Architecture](../../architecture/storage-module-architecture.md) | Proposed Go package layout, dependency rules, and Wails API/event proposals |
| [Cleanup Safety Policy](../../security/cleanup-safety-policy.md) | Normative safety requirements for all deletion-capable functionality |
| [ADR-0001](../../decisions/ADR-0001-storage-scanning-architecture.md) | Proposed scanning architecture |
| [ADR-0002](../../decisions/ADR-0002-cleanup-safety-model.md) | Proposed cleanup safety model |
| [ADR-0003](../../decisions/ADR-0003-cache-provider-registry.md) | Proposed cache provider registry |
| [ADR-0004](../../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) | Proposed cross-platform filesystem abstraction |
| [Ubuntu Cleanup Reference Scenarios](../../testing/ubuntu-cleanup-reference-scenarios.md) | Real-world design reference and derived test scenarios |

## 3. Scope

### 3.1 In Scope

- Discovering mounted volumes and filesystems and displaying filesystem-level capacity, usage, and availability.
- Read-only analysis of directory sizes, large files, file-type distribution, and treemaps within user-accessible locations.
- Honest handling of permission errors, cancellation, exclusions, mount boundaries, symlinks, hard links, sparse files, and partial scans.
- A registry of reviewed cache providers with provider-specific discovery, validation, and cleaning strategies.
- Four-way classification of candidates: Tier 1, Tier 2, Tier 3, and Unknown.
- A cleanup workflow with preview, estimate, dry run, explicit confirmation, revalidation, guarded execution, actual-space measurement, recovery where appropriate, and audit history.
- A native-permission elevation model for the rare cases where it is genuinely required.

### 3.2 Out of Scope for the First Delivery

- Partition editing, formatting, filesystem repair, or resizing.
- Backup, file recovery from deleted data, or undelete tooling beyond using the operating system's trash where appropriate.
- Direct deletion of Docker, Podman, or Lerd-managed storage files. Docker-aware image/build-cache pruning is a future module (M09) and must use Docker's own interfaces; volumes and container data remain protected.
- Generic deletion of arbitrary directories, `node_modules`, build outputs, or "everything under `~/.cache`".
- Unattended or scheduled destructive cleanup.
- A privileged background daemon.
- Scanning other users' private data with elevated privileges as an ordinary feature.
- Content search, duplicate-file detection, or media analysis.
- Cross-platform support claims without implementation and testing on each platform.

## 4. User Workflow

The first user experience combines storage analysis with safe cleanup:

1. **Discover volumes.** Show mounted volumes with capacity, used/free space, and inode usage where available.
2. **Scan a scope.** Let the user select a volume or directory and analyze it with visible progress and honest error reporting.
3. **Understand usage.** Present directory sizes, large files, file-type distribution, and a treemap.
4. **Discover caches.** Run provider-specific discovery to find known cache candidates inside allowed scopes.
5. **Classify.** Assign each candidate Tier 1 (known safe cache), Tier 2 (review required), Tier 3 (protected/sensitive, not selectable), or Unknown (not selectable).
6. **Generate a preview.** Show what would be cleaned, where, how much may be reclaimed, how it would be removed, and whether recovery is possible.
7. **Run a dry run.** Simulate the operation without modifying the filesystem and show what would be cleaned, skipped, or fail.
8. **Confirm.** The user explicitly selects/approves the items and confirms the operation. Tier 1 items still require this approval.
9. **Revalidate and execute.** Immediately before acting, revalidate each target's path and file identity. Skip anything that changed. Execute only provider-defined operations, without following symlinks.
10. **Measure and record.** Measure actual reclaimed space and write an audit record covering every outcome, including partial, failed, and cancelled operations.

The cleanup workflow is specified in detail in [Smart Cleanup](smart-cleanup.md).

## 5. Shared Terminology

| Term | Definition |
|------|------------|
| **Volume / filesystem** | A mounted storage filesystem exposed to the current user, such as a mounted partition, APFS volume, or Windows drive/volume. |
| **Scan session** | One bounded analysis run over a selected scope (a volume, mount, or directory), identified by a scan ID and captured with its exclusions and options. |
| **Logical size** | The apparent byte length of a file (`stat` size). It may exceed the space physically occupied. |
| **Allocated size** | The bytes physically reserved for a file on its filesystem. It may be smaller (sparse/compressed files) or shared (hard links, reflinks/clones). |
| **Reclaimable space** | An estimate of space that could become free after removing a candidate. It is always an estimate until measured; logical and allocated bytes must not be conflated. |
| **Scan completeness** | Whether the scan covered its whole scope: complete, partial (for example permission or I/O errors), or cancelled. Partial results are never presented as complete. |
| **Cache provider** | A reviewed definition that knows where a specific application or tool stores regenerable cache data, how to validate those locations, and how to clean them safely. |
| **Candidate / target** | An item proposed by a provider for possible cleanup. A candidate is not a deletion instruction; it must pass classification, protected-path checks, preview, dry run, confirmation, and revalidation. |
| **Classification tier** | Tier 1 Known Safe Cache, Tier 2 Review Required, Tier 3 Protected/Sensitive, or Unknown. |
| **Protected path** | A path or category that cleanup must never target. Protection from cleanup does not necessarily prevent read-only scanning. |
| **Preview** | A server-generated snapshot of proposed cleanup items, estimates, warnings, and the exact selection they cover, bound to an identifier and expiry. |
| **Dry run** | A simulation of cleanup that performs all planning and validation checks but makes no filesystem modifications. |
| **Confirmation** | The user's explicit approval of a specific preview/selection after reviewing it, represented to the backend by a bound confirmation token or equivalent. |
| **Revalidation** | Re-checking, immediately before a destructive action, that the target still matches what was previewed and still satisfies all safety rules. |
| **Audit record** | A permanent, append-only record of a cleanup operation and its outcomes. |
| **Plan** | The orchestrated set of actions for a preview, dry run, or execution. |
| **Executor** | The only component permitted to perform cleanup mutations, and only through provider-defined operations after all safety gates pass. |

## 6. Design Invariants

These invariants apply across the specification. They are summarized here and made normative where relevant.

1. **Analysis is read-only.** Scanning never creates, modifies, or deletes user files.
2. **No arbitrary file deletion.** Cleanup candidates come only from the reviewed provider registry. APIs must not accept an arbitrary path to delete.
3. **Protected data wins.** If a protected-path rule and a provider rule conflict, the protected path blocks cleanup. Minimum protections cannot be disabled through settings.
4. **Tier 1 is not auto-delete.** Even known safe caches require explicit user approval.
5. **Preview, dry run, confirmation, and revalidation are distinct gates.** None can be skipped or inferred from an earlier step.
6. **No symlink following.** Scans do not traverse symlinks or reparse points by default; cleanup must never follow them.
7. **Unknown is not empty.** Inaccessible paths are reported as errors/unknown, never as zero bytes or as absent.
8. **Filesystem usage and scan totals are separate measurements.** `df`-style capacity data comes from filesystem statistics; `du`-style directory totals come from traversal. They must not be added together or substituted for one another.
9. **Report what is true.** Estimates are labeled estimates; partial scans are labeled partial; actual reclaimed space is measured; failures are surfaced.
10. **Rootless by default.** Scanning does not elevate. Cleanup elevates only on demand for narrowly scoped operations using platform-native mechanisms.
11. **Everything destructive is audited.** Successful, partial, failed, and cancelled cleanup executions produce audit records.
12. **Cross-platform claims require tests.** Platform-specific behavior is implemented in adapters and must be verified on each platform before support is claimed.

## 7. Key Design Constraints and Rationale

These constraints come from a real Ubuntu cleanup session documented in [Ubuntu Cleanup Reference Scenarios](../../testing/ubuntu-cleanup-reference-scenarios.md):

| Lesson | Consequence for the specification |
|--------|-----------------------------------|
| A large directory is not automatically safe to delete | Size never influences classification as safe. Large directories such as project trees and IDE data are analyzed and displayed, not auto-selected. |
| Never classify every directory named `cache` as safe | Only provider-specific rules create Tier 1 candidates. Name-based matches are unclassified. |
| Inaccessible paths must not be reported as empty | Permission and I/O errors are captured per entry and force partial-scan reporting. |
| `df` and `du` results must not be added together | Volume overview uses filesystem statistics; scan results use traversal. They are displayed separately with definitions. |
| Cache discovery must use provider-specific rules | Providers define exact roots, validators, excluded subpaths, and preconditions. |
| File identity and safety must be revalidated before deletion | Preview is bound to identities; revalidation happens immediately before each destructive step; changed targets are skipped. |
| Docker volumes must never be automatically deleted | Docker/Podman/Lerd storage are protected from filesystem cleanup; future Docker pruning uses Docker's API and explicit confirmation. |

## 8. Proposed High-Level Components

The architecture is evaluated in [Storage Module Architecture](../../architecture/storage-module-architecture.md). The conceptual pieces are:

- **Platform adapters** — volume enumeration, file metadata, file identity, allocated size, symlink/reparse handling, trash, permissions, elevation.
- **Scanner** — bounded, cancellable traversal that streams normalized entries and explicit errors.
- **Analyzer** — turns streamed entries into directory aggregates, large-file results, file-type distributions, and treemap data within bounded memory.
- **Exclusions and safety** — scan exclusions, protected-path policy, path canonicalization, permission decisions, and validation.
- **Classifier and provider registry** — file categories, tier classification, and reviewed provider definitions.
- **Cleanup planner** — builds previews and dry-run plans from candidates without modifying the filesystem.
- **Cleanup executor** — performs only validated, provider-defined operations, revalidates before acting, and measures outcomes.
- **Recovery** — uses OS trash or provider-appropriate recovery where technically appropriate and explains when it is not possible.
- **Audit** — append-only history and export.
- **Wails API/event boundary** — commands and events between the Go backend and React frontend, with no filesystem access from the frontend.

## 9. Assumptions and Dependencies

- The application runs as a normal user and can read the user's own files.
- Filesystem metadata available to the user is sufficient for logical size, allocated size where the platform exposes it, and file identity.
- Elevated scans/cleanups are optional edge cases, not prerequisites for core functionality.
- Wails v3 and its Go/TypeScript binding model will be validated when implementation begins; the API proposal is conceptual.
- The documentation does not assume a database or external service. Persistence of scan history and audit records is an open design question.

## 10. Risks

| Risk | Impact | Mitigation |
|------|--------|------------|
| Path/identity race (TOCTOU) causes wrong file deletion | Data loss | Identity-bound previews, immediate revalidation, handle-relative operations where possible, skip-on-change |
| Heuristic classification deletes valuable data | Data loss | Provider-only candidates, explicit approval, Tier 3/Unknown never executable |
| Allocated size overestimates reclaimable space (hard links, clones, compression) | Misleading user decisions | Report both sizes, label estimates, measure actual free-space delta |
| Scanner exhausts memory or file descriptors on huge trees | Crash or unresponsive app | Bounded worker pool, bounded queues, streaming aggregation, cancellation |
| Permission errors make scans look empty | Wrong conclusions | Explicit error records, partial-scan status and lower-bound labeling |
| Elevation scope creep | Security exposure | No privileged daemon, no elevated app, narrowly scoped helper, security review |
| Platform semantics differ and are untested | Incorrect or unsafe behavior | Capability-based adapters, per-platform fixtures, no support claims without verification |
| Trash/recovery unavailable or misleading | Irreversible loss without warning | Provider/OS-specific recovery capability, explicit UI warnings before confirmation, accurate audit |

## 11. Open Questions

| # | Question | Implication |
|---|----------|-------------|
| OV-1 | How many platforms must pass tests before the first delivery is considered complete? | Affects effort and whether initial release is Linux-first or tri-platform. This is a product-owner decision. |
| OV-2 | Should scan results persist across application restarts, and for how long? | Affects storage model, retention, privacy, and history behavior. |
| OV-3 | Where are scan history and audit records stored, and what are their retention limits? | Must be decided before implementation; see [Smart Cleanup](smart-cleanup.md). |
| OV-4 | Should trash be the default recovery mechanism where supported, or should some cache removals bypass trash? | Affects disk-freed behavior and recovery expectations. |
| OV-5 | What level of elevation, if any, is required in the first delivery? | Ideally none for user-owned cache cleanup; system-wide caches are not in the seed provider scope. |
| OV-6 | Which Wails v3 API details and frontend build layout will be used? | Proposal only; must be validated before scaffolding. |
| OV-7 | What are the product's versioning, packaging, and supported-OS targets? | Needed for acceptance sign-off and release process. |


---

## 7. Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../../reviews/owner-decision-log.md).

P0 is Ubuntu 24.04 LTS Desktop and Ubuntu 26.04 LTS Desktop on x86_64. ext4 is the official P0 filesystem; XFS, Btrfs, NTFS, and exFAT are scan-only best-effort. External drives are scan-only; NFS/SMB, Ubuntu Server, WSL, ARM64, Windows, and macOS are outside P0 support claims. No automatic mounting or mount-boundary crossing.

P0 remains rootless and offline-first. No elevation, telemetry, usage tracking, or remote crash reporting. The first delivery is a storage-focused application using Go/Wails v3 and React 19/TypeScript/Tailwind CSS 4. Destructive cleanup remains gated by the mandatory safe-mutation, per-entry manifest, protected-path, confirmation-token, durable-audit, and adversarial-test requirements documented in the decision log and cleanup safety policy.
