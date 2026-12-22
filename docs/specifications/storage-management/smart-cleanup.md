# Smart Cleanup Specification

**Status:** Draft specification — cleanup is not implemented and remains **NO-GO**.
**Related:** [Storage Management Overview](overview.md) · [Storage Analyzer](storage-analyzer.md) · [Cache Providers](cache-providers.md) · [Protected Paths](protected-paths.md) · [Acceptance Criteria](acceptance-criteria.md) · [Cleanup Safety Policy](../../security/cleanup-safety-policy.md) · [ADR-0002](../../decisions/ADR-0002-cleanup-safety-model.md) · [ADR-0003](../../decisions/ADR-0003-cache-provider-registry.md)

## 1. Purpose and Scope

Smart Cleanup reclaims disk space from **known, regenerable caches** using reviewed, provider-specific rules and a workflow that keeps the user informed and in control at every destructive step.

It exists to avoid two common failure modes of cleanup tools:

1. **Heuristic deletion** — treating anything large or named `cache` as disposable. Large directories can hold source code, databases, profiles, or project assets that are expensive or impossible to recreate.
2. **Opaque, privileged deletion** — running broad recursive commands as root or Administrator without a precise, reviewable target list.

Smart Cleanup is **not** a general file deletion feature. There is no API or UI path for deleting an arbitrary path. Cleanup applies only to candidates produced by the reviewed provider registry.

In scope:

- Provider-specific cache discovery.
- Classification into Tier 1, Tier 2, Tier 3, and Unknown.
- Reclaimable-space estimation.
- Preview generation.
- Dry-run execution with zero filesystem modification.
- Explicit confirmation.
- Target revalidation.
- Guarded execution.
- Actual reclaimed-space measurement.
- Recovery through trash where technically appropriate, and honest disclosure when it is not possible.
- Cleanup history and audit records.
- On-demand, narrowly scoped elevation where genuinely required.

Out of scope: deleting arbitrary files or directories, direct cleanup of Docker/Podman/Lerd storage files, database data directories, browser profiles, development projects, swapfiles, system directories, or unattended cleanup.

## 2. Definitions

| Term | Definition |
|------|------------|
| **Candidate** | A possible cleanup target discovered by a provider rule. Being a candidate does not mean it will be deleted. |
| **Provider** | A reviewed, versioned definition of where a specific cache lives, how to validate it, and how to clean it. |
| **Target / item** | A candidate after classification, with a concrete path or set of entries and the provider operation that would act on it. |
| **Effective tier** | The most restrictive classification that applies after combining provider, safety-policy, and runtime checks. |
| **Preview** | A backend-generated snapshot of proposed items, sizes, warnings, and selection, bound to an identifier. |
| **Dry run** | A full simulation of validation and execution planning that makes no filesystem changes. |
| **Confirmation** | An explicit user approval of a specific dry-run-verified selection, represented to the backend by a bound token and selection. |
| **Revalidation** | Re-checking path, file identity, preconditions, and policy immediately before each destructive action. |
| **Reclaimed space** | Space actually freed or made free on the filesystem, measured, not inferred from logical sizes. |
| **Recovery** | Restoring a cleaned item through the OS trash/recycle bin or another declared recovery mechanism. |
| **Audit record** | An append-only record of a cleanup operation and its outcomes. |

## 3. Classification

Every candidate is assigned exactly one classification:

| Classification | Meaning | Examples (illustrative) | Eligible for cleanup? |
|----------------|---------|-------------------------|-----------------------|
| **Tier 1 — Known Safe Cache** | Regenerable cache data at a location and under conditions defined by a reviewed provider rule. Removing it does not remove user-authored data, configuration, credentials, databases, or installed applications. | Package-manager download caches declared by a provider (for example npm, uv, Composer, mise), HTTP caches, index caches | Yes, only after preview, dry run, explicit user approval, and revalidation |
| **Tier 2 — Review Required** | Potentially reclaimable, but the user should inspect and decide; consequences or preconditions need review. | Items providers explicitly classify as review-required; future larger or shared caches where regeneration cost is significant | Yes, only with per-item review and explicit approval; never auto-selected or bulk-approved by default |
| **Tier 3 — Protected / Sensitive** | Data that must not be cleaned by GearGeeks cleanup operations. | System directories, databases, Docker volumes/container data, Podman storage, Lerd storage, development projects, browser profiles, swapfile | **Never** — shown as protected or excluded from selection; enforcement is server-side |
| **Unknown — Unclassified** | Not matched by any reviewed provider rule, including directories merely named `cache` or unusually large files/directories. | An arbitrary `~/.cache/foo` without a provider rule; `node_modules`; build directories | **Never** — may be displayed for information, but cannot be proposed or executed for deletion |

### 3.1 Classification Rules

1. A provider's declared tier is an upper bound on safety. The **effective tier** is the most restrictive result of:
   - the provider rule's tier,
   - protected-path and safety-policy checks (which force Tier 3 / block cleanup),
   - runtime validation (which may block an item or downgrade it to Tier 2 or Unknown, but never upgrade it).
2. **Only Tier 1 and Tier 2 items can ever become executable**, and both require the full workflow including explicit approval. Tier 3 and Unknown items **MUST NOT** be selectable or executable through any cleanup API, including crafted requests.
3. Directory names, observed size, and "it looks like a cache" are **never** sufficient for Tier 1. Only a reviewed provider rule can establish Tier 1 (see [Cache Providers](cache-providers.md)).
4. Absence of a classification is **Unknown**, not Tier 1. Failure to evaluate a rule safely results in blocking the item (fail closed), never assuming it is safe.
5. Classification applies to a specific candidate path/operation, not as a blanket statement about an entire directory tree. A directory may be a Tier 1 cache root while specific subpaths inside it are explicitly excluded and preserved by the provider.
6. Classification is informative to the user, not authorization to skip gates. Even Tier 1 items require explicit user approval.

## 4. Protected Data

At minimum, the following **MUST** be protected from cleanup (not necessarily from read-only scanning):

- `/usr`
- `/etc`
- `/boot`
- `/var/lib`
- PostgreSQL data directories
- MySQL data directories
- Docker volumes and container data
- Podman storage
- Lerd storage
- Development projects
- Browser profiles (only narrowly scoped cache subdirectories explicitly declared by a provider, such as HTTP/CRX caches, may be eligible; full profiles never are)
- Swapfile (and platform swap/page/hibernation equivalents)

Additional platform-specific system and sensitive locations are defined in [Protected Paths](protected-paths.md). Protected-path enforcement is a hard safety boundary, not a UI-only filter. It applies to candidate discovery, classification, preview, dry run, confirmation validation, and execution.

## 5. Cleanup Workflow

The workflow has ten stages. Each stage has a distinct purpose, and later stages cannot be skipped or inferred from earlier ones.

| # | Stage | Output | Key Gate |
|---|-------|--------|----------|
| 1 | Discover | Raw candidates from provider rules | No inference beyond provider scope; protected paths rejected |
| 2 | Classify | Effective tier and rationale per candidate | Unknown/Tier 3 never executable |
| 3 | Estimate reclaimable space | Labeled estimate with basis | Estimates never presented as guarantees |
| 4 | Generate preview | Bound preview with items, warnings, selection | Backend-generated; no arbitrary paths |
| 5 | Execute dry run | Simulated per-item outcomes | Zero filesystem modification |
| 6 | Obtain explicit confirmation | Confirmation bound to preview + selection | No implicit/default approval |
| 7 | Revalidate targets | Fresh validation of each item | Changed/unsafe items skipped |
| 8 | Execute cleanup | Provider-defined operations only | Fail closed, no symlink following, errors surfaced |
| 9 | Record actual reclaimed space | Measured outcome with caveats | Real measurement, not estimate |
| 10 | Write audit history | Append-only record of the operation | Covers success, partial, failure, cancellation |

The remainder of this section specifies each stage normatively.

### SC-01 Candidate Discovery

1. Cleanup candidates **MUST** originate only from enabled, reviewed providers in the compiled-in provider registry. APIs, UI, configuration, and automation **MUST NOT** accept arbitrary filesystem paths as deletion targets.
2. Discovery **MUST** use provider-specific rules (roots, markers, validation, exclusions). It **MUST NOT** scan the filesystem for directories named `cache` or classify by size.
3. Discovery **MUST** consider the relevant scan scope/volume selection and report candidates outside the selected scope as out of scope rather than silently including them.
4. Candidates that fall within, equal, or are ancestors of a protected path **MUST** be rejected or marked Tier 3 before any preview.
5. Candidates whose root is a symlink, reparse point, mount point, or otherwise fails provider validation **MUST NOT** be proposed.
6. Discovery is read-only. It may read metadata and provider-defined marker/config files but **MUST NOT** modify files, execute provider-managed programs, or read file contents outside what a documented provider rule requires.

### SC-02 Classification

1. Each candidate **MUST** receive an effective classification and a human-readable reason, computed as described in Section 3.
2. The API **MUST NOT** rely on the frontend to enforce classification. Tier 3 and Unknown items **MUST** be rejected by the backend if submitted in preview, dry-run, or execution requests.
3. A provider rule **MUST** declare the paths/subpaths it owns and any contents it must preserve (for example configuration or credentials). Files inside a cache location that do not match the provider's cleanup contract **MUST** be preserved and reported if relevant.
4. Classification **MUST** fail closed: an error validating protection, ownership, identity, or provider preconditions blocks executable classification for that item.

### SC-03 Estimate Reclaimable Space

1. Each candidate/item **MUST** carry an estimated reclaimable amount, clearly labeled as an estimate, with the basis (for example sum of allocated bytes of provider-targeted entries, or provider-declared estimate method).
2. Estimates **MUST** use allocated size where available and **MUST NOT** present logical size as reclaimable space. Logical size may be shown as additional context, clearly labeled.
3. Overlapping candidate entries **MUST** be deduplicated so the same file is not counted twice in preview totals.
4. Hard links, sparse files, compressed data, clones/reflinks, and snapshots can make summed allocated sizes differ from space actually freed. The UI/API **MUST** state that estimates may differ from actual reclaimed space and why; estimates **MUST NOT** be worded as guaranteed savings.
5. If reliable allocation information is unavailable, the estimate **MUST** be marked unavailable or explicitly approximate by a documented method; it must not silently fall back to logical size.
6. Estimates are computed without modifying the filesystem. They may read metadata only.

### SC-04 Generate Cleanup Preview

1. A preview **MUST** be generated and owned by the backend from current candidates. It **MUST** be bound to a preview identifier, creation time, expiry, exact item set, and item identities (path + file identity/metadata where available).
2. Each preview item **MUST** display at least:
   - Human-readable name and exact path(s) to be affected (or an expandable exact list for multi-path providers).
   - Provider name/version and classification tier with rationale.
   - Estimated reclaimable space and its basis.
   - What operation will occur (for example "remove cache contents, keep directory", "remove specific cache files").
   - Preconditions/warnings (for example "close the application before cleaning").
   - Recovery expectation: trash/recoverable, or irreversible, with reasons.
   - Any items that are blocked/skipped and why.
3. Preview totals **MUST** reconcile with itemized items and show counts by classification.
4. A preview **MUST NOT** contain arbitrary user-supplied paths. Provider rule evaluation is the only source of items.
5. Previews expire and become invalid if underlying policy/provider versions change. An expired preview **MUST NOT** be executable; the user must regenerate it.
6. Changing the planned item selection requires regenerating/updating the preview and performing a dry run for the resulting selection; a confirmation applies only to the selection that was previewed and dry-run.

### SC-05 Dry Run

1. A dry run **MUST** exercise the same planning, policy validation, provider preconditions, path checks, and execution preparation as a real cleanup for the selected preview items, while making **zero filesystem modifications**.
2. A dry run **MUST NOT** create, write, truncate, rename, chmod, delete, or move any file or directory; **MUST NOT** create trash entries; **MUST NOT** invoke commands that can mutate state; and **MUST NOT** trigger elevation prompts.
3. Dry-run output **MUST** report, per item: would-be-cleaned, would-be-skipped (with reason), or error, plus the estimated effect and any warnings.
4. Dry runs **MUST** be repeatable with consistent results while the filesystem and policy are unchanged.
5. A dry run is a safety preview, not permission to execute. Performing a dry run does not satisfy confirmation or revalidation requirements.
6. Whether dry-run executions are recorded in history/audit is an open question; if recorded, they must be distinguishable from mutating cleanup operations.

### SC-06 Explicit Confirmation

1. No cleanup may execute without an **explicit, affirmative user confirmation** after the user has been presented with the preview and dry-run outcome. Pre-existing settings, earlier confirmations, automation, default selections, or the mere opening of a cleanup screen **MUST NOT** count as confirmation.
2. Even **Tier 1** items require explicit user approval. Tier 1 is a classification, not consent.
3. The backend **MUST** require the confirmation request to reference the preview, the exact dry-run-verified selection, and a backend-issued confirmation token/attestation with an expiry. Requests that omit these, reference a different selection, or use expired/consumed tokens **MUST** be rejected.
4. Confirmation tokens **MUST** be single-use and bound to the preview item identities. A token consumed by an execution attempt **MUST NOT** be reusable for another execution, whether the first succeeded, partially succeeded, failed, or was cancelled.
5. Before confirmation, the UI **MUST** clearly present:
   - Total estimated space and the fact that it is an estimate.
   - The exact selection scope (which items are included and excluded).
   - Irreversibility/recovery information for each included item.
   - Prominent warnings for any item whose provider requires a specific precondition.
6. The product's proposed default is that no items are pre-selected for cleaning; at minimum, confirmation must be an affirmative act, not acceptance of pre-checked defaults. Whether Tier 1 items may be offered with a convenience selection mechanism is an open question subject to the safety policy.
7. If the user changes any selection after dry run or confirmation, the system **MUST** regenerate the preview/dry run for the changed selection and require a new confirmation before executing.

### SC-07 Revalidation

Immediately before each destructive operation (and again inside any elevated helper), the executor/safety layer **MUST** revalidate:

- The target still resolves (without following symlinks) to the same path and is still within the provider's allowed root.
- The path and its relevant ancestors have not been replaced by symlinks, junctions, reparse points, or mount points, and no protected path is involved.
- File identity (device/inode, volume file ID, or platform equivalent) matches the preview for each target entry; file type is as expected.
- Relevant metadata and provider preconditions still hold (for example expected directory marker, ownership, link count, expected cache structure).
- Protected-path rules are still satisfied with the current policy and mount layout.
- No mount boundary change or new mount occurred across the target root.
- Any application precondition (such as "application is not running") remains true.

Rules:

1. A target that has changed in any material way since preview/dry run **MUST be skipped**, not cleaned, and the skip reason **MUST** be reported and audited.
2. Validation **MUST** fail closed on errors (including permission errors and unexpected metadata). An unverifiable target is skipped, never assumed safe.
3. Revalidation is not a one-time check at the start of the cleanup. It **MUST** occur immediately before each item's destructive action (and per entry where the execution model permits), because state can change during a long operation.
4. Where the platform supports handle-based/dirfd-relative operations, the executor **SHOULD** use them to reduce TOCTOU exposure between validation and action. Platform limitations must be documented.

### SC-08 Execution

1. The executor is the only component permitted to perform cleanup mutations. It **MUST** perform only provider-defined operations for items that passed all prior gates and current revalidation.
2. **No arbitrary recursive deletion.** The executor **MUST NOT** expose or implement a generic "delete this directory recursively" operation. Each provider defines the allowed cleanup operation over its owned locations, with explicit boundaries and preserved subpaths.
3. **No generic `sudo rm -rf` or shell invocation.** Cleanup **MUST NOT** be implemented by shelling out to recursive removal commands or interpolating paths into command strings. File removals use direct, no-follow, validated filesystem operations through platform adapters. If any future provider needs an external tool, that requires explicit approval and a security design.
4. **Never follow symlinks.** During cleanup, symbolic links and redirecting reparse points encountered at or inside a target **MUST NOT** be followed. A candidate whose root/ancestor resolves to a symlink is rejected. Symlinks inside a cache root are not traversed; whether the link entry itself may be removed is defined by the provider contract, and link targets are never affected.
5. **Mount boundaries.** The executor **MUST NOT** cross filesystem/mount boundaries from the validated target root and **MUST NOT** remove a mount point or filesystem root.
6. **Permissions.** Permission errors **MUST NOT** be silently bypassed or suppressed. An item that cannot be cleaned with current rights is reported as failed/skipped with the error. The executor **MUST NOT** automatically re-run the whole operation elevated after a permission failure.
7. **Provider preconditions.** If a provider requires an application to be closed or a file to be unused, that condition must be revalidated. The executor must not kill processes to satisfy a precondition unless a future, separately approved feature explicitly provides that action with its own consent.
8. **Hard links.** Deleting a directory entry that has other hard links does not free its data blocks. The executor **SHOULD** skip or flag entries with unexpected link counts that are not part of the provider's documented contract, especially where a link could point to protected user data; it must not claim space as reclaimed when blocks remain referenced.
9. **Failure handling.** Failures are isolated and reported per item where safe. The executor must never continue past a state it cannot validate (for example if a parent path unexpectedly becomes a mount or symlink). Outcome of every item is one of: cleaned, skipped (with reason), failed (with error), or not attempted (for example after cancellation).
10. **Stop conditions.** An unexpected filesystem layout, safety validation failure, protected-path conflict, or unrecoverable error **MUST** halt execution safely; remaining items are reported as not attempted/skipped, and the partial result is audited.
11. Execution **MUST** preserve everything outside the provider's declared cleanup scope. Unrecognized files inside a cache location are preserved unless the provider contract explicitly and safely covers them; deletion is never by wildcard over an arbitrary directory.

### SC-09 Actual Reclaimed Space Measurement

1. After execution, the system **MUST** record measured reclaimed space rather than copying the estimate forward. Measurement **MUST** distinguish:
   - Per-item bytes removed, based on allocated sizes of entries actually removed (where reliably attributable).
   - Volume free-space change (available bytes before vs. after), acknowledging that concurrent system activity and filesystem behavior can affect it.
   - Items moved to trash versus permanently removed: content moved to trash may not free meaningful space until the trash is emptied; the result **MUST NOT** claim space was freed when it was only relocated.
2. Reports **MUST** show estimated versus measured outcomes and explain material differences (for example hard links, shared blocks, trash retention, concurrent changes, filesystem metadata).
3. If a measurement cannot be obtained reliably, it **MUST** be marked unavailable/approximate, never invented.
4. Reclaimed space **MUST** be reported in allocated/freed bytes, with unit display following the product convention; logical bytes may be shown separately as context.

### SC-10 Audit History

1. Every cleanup **execution attempt** that passes confirmation and begins execution — whether fully successful, partially successful, failed, or cancelled — **MUST** produce an append-only audit record. Failed confirmation/validation attempts that never start execution must be rejected without touching files; whether rejected attempts are logged is an open question.
2. Audit records **MUST** include at minimum:
   - Operation ID, related scan/preview/dry-run IDs, timestamps (start, end), application version, policy and provider registry versions.
   - Host/platform summary (OS family/version; avoid unnecessary personal identifiers).
   - The confirmed item set with path(s), provider, classification tier, and estimated size.
   - Dry-run outcome summary that was presented before confirmation.
   - Revalidation outcomes, including items skipped because they changed.
   - Execution outcome per item: cleaned / skipped / failed / not attempted, with error class/codes where applicable.
   - Whether elevation was used and through which mechanism (if any).
   - Recovery disposition (trash location or not recoverable) where applicable.
   - Estimated and measured reclaimed space, with measurement basis/caveats.
   - Confirmation metadata (time, token/operation binding — never secrets).
3. Audit records **MUST NOT** contain file contents, credentials, or tokens. Path names are part of the record; retention and local privacy controls must be considered.
4. Audit records **MUST** be append-only through the application's interfaces: cleanup operations cannot edit or delete prior audit records. The UI may allow retention-based pruning or export only under a documented policy; the exact tamper-resistance and retention approach is an open question.
5. Audit history **MUST** be queryable (the proposed `GetCleanupHistory` command) and survive application restart according to the persistence decision.
6. Audit writing **MUST** happen reliably even when execution is partial or fails. If the audit store itself fails, the operation must surface that failure and must not silently omit the record; how to behave before an operation if audit cannot be written (fail closed is the proposed default) is an open question.

## 6. Recovery and Trash

1. GearGeeks **SHOULD** use the operating system's trash/recycle bin for cleanup where technically appropriate and supported by the platform adapter, so the user can recover accidental removals. Exact defaults per provider are an open question.
2. Recovery **MUST NOT** be promised when:
   - The provider's cleanup method permanently removes data (for example, contents that must be removed in place or where trashing would not free space and is not appropriate).
   - The item is on a filesystem/volume without usable trash support, or trash would cross a mount boundary.
   - The item is too large for available trash space or trash is disabled.
   - The data is inherently regenerable but not "restorable" as a prior state.
3. The preview and confirmation UI **MUST** state, per item and in the total summary, whether recovery is expected to be possible, where items will go (trash versus permanent removal), and when recovery is impossible.
4. If an item is moved to trash, the audit record **MUST** note that displacement and the cleanup result **MUST** describe it as moved-to-trash rather than space immediately reclaimed.
5. Restoring from trash is a manual user action in the first delivery; an in-app restore feature is out of scope unless separately approved.

## 7. Cancellation and Failure

### SC-11 Cancellation

1. A running cleanup **MUST** be cancellable.
2. Cancellation **MUST** stop scheduling further destructive work as soon as safely possible and prevent the next item/action from starting. An action already in progress (for example a single file removal or provider operation unit) may complete; the system **MUST** report exactly what completed.
3. Cancellation **MUST NOT** leave the user believing the operation is atomic or rolled back. Partial cleanup outcomes are recorded per item, and the audit record reflects the cancelled state.
4. Cancel requests are idempotent and must yield a single authoritative terminal outcome (completed, completed-with-skips/errors, cancelled, or failed).
5. Cancellation of cleanup is distinct from cancelling a scan and must be handled by its own session state.

### SC-12 Failure Handling and Partial Results

1. Errors are never hidden. Each item's final outcome and error summary appear in results, UI, and audit history.
2. State changed since preview → skip and report. Permission denied → report and do not bypass. Unexpected layout/policy conflict → halt safely. Audit failure → surface error.
3. A failed item does not authorize cleaning anything outside its provider scope, and does not bypass revalidation for other items.
4. The system **MUST** be able to distinguish between "nothing needed cleaning", "cleaned successfully", "cleaned with skipped items", "partially failed", "cancelled", and "failed".

## 8. Permissions and Elevation

### SC-13 On-Demand, Narrowly Scoped Elevation

1. The desktop application **MUST NOT** run as root or Administrator. A mandatory privileged daemon **MUST NOT** be introduced to enable cleanup.
2. Scanning, discovery, preview, dry run, and cleanup of user-owned cache locations **MUST** work without elevation. Elevation is requested only when a specific approved operation genuinely requires it.
3. When elevation is required, it **MUST** use the platform-native mechanism — Polkit on Linux, UAC on Windows, and an appropriate system authorization mechanism on macOS — and **MUST** be requested at the moment of the specific operation, on demand.
4. The elevated request **MUST** be narrowly scoped to the validated targets and the specific provider-defined operation. An elevated helper **MUST NOT** accept arbitrary commands or arbitrary paths, and **MUST** re-perform all safety validation (provider ownership, protected paths, symlink/mount checks, identity revalidation) inside the elevated context before touching anything.
5. Denial of elevation is a normal outcome: the affected item is reported as skipped/not permitted, and the application **MUST NOT** loop prompts or silently retry through another mechanism.
6. The user **MUST** understand, before the native prompt, what operation requires elevation and why. Elevation must never be requested for operations that do not actually need it.

## 9. Concurrency and Session Safety

### SC-14 Concurrent Operations

1. Only one cleanup execution may act on a given target/overlapping scope at a time; the backend must serialize or reject conflicting cleanup operations.
2. Cleanup must not race with another cleanup, its own duplicate execution request (for example double-click or retried IPC), or a preview/dry run for overlapping targets. Confirmation tokens are single-use, and execution is idempotent-safe with respect to duplicate requests: a second request cannot re-execute the same confirmed items.
3. Read-only scans and previews may proceed while a cleanup runs, but their results may observe a changing filesystem; they must not be treated as validation of cleanup targets.
4. A cleanup operation must remain serialized per preview/selection; the concurrency policy for independent non-overlapping cleanups is an open question and should default conservatively.

## 10. Cleanup History

The user-facing cleanup history is derived from audit records and includes at least:

- Date/time, duration, overall outcome status.
- Items attempted/cleaned/skipped/failed.
- Estimated and measured reclaimed space, and whether items were moved to trash or permanently removed.
- Whether elevation was used.
- Drill-down to per-item outcomes and errors.

History is append-only from the application's perspective. Clearing history requires an explicit user action and must be governed by the retention decision; it never touches filesystem data or the trash.

## 11. Out of Scope

- Arbitrary path deletion, "shredding", secure erase, or disk wiping.
- Cleaning system-owned caches requiring root/Administrator in the initial provider set. Any such provider must be separately approved with elevation design and tests.
- Direct manipulation of container runtime storage (Docker/Podman volumes, images, layers, container data) or Lerd-managed storage.
- Database cache/temp files or database data directories.
- Deleting build directories inside development projects, `node_modules`, or project-local caches as part of the first delivery.
- Automatic/unattended cleanup.
- Restoring items from trash inside GearGeeks (manual restore in the OS is expected).
- Uninstall or process termination as a step to enable cleanup.

## 12. Open Questions

| # | Question | Implication |
|---|----------|-------------|
| SC-Q1 | Is trash the default recovery mechanism where supported, or should certain large caches be permanently removed after explicit warning? | Affects whether space is immediately reclaimed, disk-space accounting, and preview copy. |
| SC-Q2 | What are the storage location, retention period, and tamper-resistance requirements for audit history? | Needed before persistence design; must balance privacy and durability. |
| SC-Q3 | Should dry runs and rejected execution attempts appear in history? | Affects audit completeness vs. noise and privacy. |
| SC-Q4 | What is the confirmation token lifetime, and how does the UI handle slow user review? | Too short is frustrating; too long increases stale-preview risk (revalidation still applies). |
| SC-Q5 | May users edit the selection after preview/dry run without regenerating? | This spec requires a new preview/dry run for the changed selection; confirm this is acceptable UX. |
| SC-Q6 | Should Tier 1 items ever be pre-selected? | Safety policy requires affirmative explicit approval; spec proposes no pre-selection. |
| SC-Q7 | What should happen if the audit store cannot be written before execution? | Proposed fail-closed behavior needs product/engineering confirmation. |
| SC-Q8 | Should multiple independent, non-overlapping cleanups be allowed concurrently? | Conservative default is serialization/one active cleanup; affects API and locking design. |
| SC-Q9 | Should providers be allowed to invoke an application's own cache-clean command instead of direct file operations? | If yes, needs a separate design for process invocation, output parsing, and privilege scope; this spec favors direct no-follow operations in the first delivery. |
| SC-Q10 | Can a user override a protected-path block? | This spec proposes no user override of the minimum protected set; adding custom protected paths is allowed, weakening them is not. Requires owner approval. |
| SC-Q11 | What confirmation UX is required to make "explicit" unambiguous across platforms and accessibility contexts? | Needs UI design work consistent with the security requirements. |
| SC-Q12 | What is the exact cleanup behavior when an application using a cache is running? | Provider-specific preconditions must be validated; whether GearGeeks blocks, warns, or offers to close the app needs decision. |
| SC-Q13 | How should cleanup behave on low disk space when history/audit or trash needs space? | Needs storage design that doesn't require large temporary space. |

## 13. References

- [Cleanup Safety Policy](../../security/cleanup-safety-policy.md)
- [Cache Providers](cache-providers.md)
- [Protected Paths](protected-paths.md)
- [Acceptance Criteria](acceptance-criteria.md)
- [Storage Analyzer](storage-analyzer.md)
- [ADR-0002 — Cleanup Safety Model](../../decisions/ADR-0002-cleanup-safety-model.md)
- [ADR-0003 — Cache Provider Registry](../../decisions/ADR-0003-cache-provider-registry.md)
- [Ubuntu Cleanup Reference Scenarios](../../testing/ubuntu-cleanup-reference-scenarios.md)


---

## 14. Owner Decision and Safety Addendum — 2026-12-21

See [Product Owner Decision Log](../../reviews/owner-decision-log.md). This addendum supersedes conflicting open-question proposals for D-12, D-14, D-17, D-26, D-30 and the mandatory safety contracts.

### Confirmation token (D-14)
Every cleanup requires a separate single-use token bound to the exact preview ID, immutable manifest hash, provider/scope, and issue/expiry timestamps. Token expiry is five minutes. Generate with a CSPRNG; retain in memory only; never log or persist it. Claim atomically before mutation. Invalidate on expiry, reuse, cancellation, application/session close, or relevant provider/scope/selection/policy change. Expiry after execution has started does not interrupt that in-flight operation. A failed/cancelled token is never reactivated.

### Audit durability (D-12)
P0 audit covers cleanup attempts only and retains the latest 100 operations. Use local SQLite WAL with synchronous FULL and a hash chain/checkpoint. Persist In Progress intent before the first mutation and persist confirmed per-item outcomes and a terminal state. Reconcile orphaned In Progress records to Interrupted at startup. Do not store paths or filenames. Corrupt/tampered/untrusted audit state blocks cleanup; do not auto-repair. Failure to durably store pre-execution intent means no mutation begins. A hash chain is tamper-evident, not protection from a local administrator rewriting the entire store.

### Cleanup scope, protected paths, and elevation
- No general Force Cleanup or user override of protected paths in P0. Only trusted built-in providers may use narrowly enumerated reviewed exceptions.
- Protection is hierarchical, identity-aware, and default-deny. Symlinks are not followed; mount boundaries are not crossed; unknown/unverifiable targets are protected.
- No sudo, Polkit, UAC, privileged helper, or privileged daemon in P0. Any provider that needs elevation is disabled. Future elevation requires a separate threat model and ADR.

### Concurrency and session safety (D-30)
One cleanup at a time; conflicting/overlapping target scopes are serialized or rejected. Use OS-level locks for single-instance and operation coordination; do not rely on PID files alone. Backend is authoritative. Use unique session/operation IDs and monotonic event sequence numbers. Exactly one terminal outcome per session; terminal state cannot later change. Cancellation stops scheduling new destructive work, waits for in-flight safe actions, and records accurate partial outcomes. Do not start a second operation until the prior operation has stopped.

### Mandatory safe mutation (C-01)
Cleanup may be enabled only where the adapter uses stable handles and handle-relative validation/mutation, no-follow semantics, mount/identity revalidation, and fail-closed behavior. A path-only check-then-delete sequence is not sufficient. The adapter must have adversarial race and negative tests; unsupported combinations remain scan-only.

### Recursive provider execution (C-02)
Do not use generic recursive directory deletion. Build an immutable per-entry manifest; bind its hash to preview and token. Revalidate each entry immediately before mutation. New, changed, unexpected, protected, linked, or unverifiable entries are skipped or safely stop execution under the provider contract. Provider scope cannot expand during execution. Record per-item outcomes without personal paths.

### Explicit release gate
These policy decisions do not authorize the cleanup executor to ship. Cleanup remains disabled until the safe-mutation contract, recursive manifest behavior, protected-root resolver, token atomicity, audit durability, and race/crash tests are implemented and pass on the exact supported platform/filesystem combination.
