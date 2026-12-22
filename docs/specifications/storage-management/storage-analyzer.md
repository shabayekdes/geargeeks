# Storage Analyzer Specification

**Status:** Draft specification. A narrow read-only Linux `amd64` volume-discovery and bounded metadata-scan baseline exists; the full analyzer/query surface is not implemented.
**Related:** [Storage Management Overview](overview.md) · [Smart Cleanup](smart-cleanup.md) · [Acceptance Criteria](acceptance-criteria.md) · [Storage Module Architecture](../../architecture/storage-module-architecture.md) · [ADR-0001](../../decisions/ADR-0001-storage-scanning-architecture.md) · [ADR-0004](../../decisions/ADR-0004-cross-platform-filesystem-abstraction.md)

## 1. Purpose

The Storage Analyzer lets a user understand what occupies storage on their computer. It discovers volumes, reads filesystem-level usage, walks selected scopes with explicit permission handling, and produces accurate, clearly labeled views of directory sizes, large files, file-type distribution, and storage layout.

The analyzer is **read-only**. It never opens file contents, never creates or modifies files, never deletes files, and never elevates privileges as part of normal scanning. Analysis results are informational; they do not make anything eligible for cleanup.

## 2. Scope

In scope:

- Disk and volume discovery.
- Filesystem usage overview.
- Directory size analysis.
- Large-files finder.
- File-type distribution.
- Treemap/storage visualization data.
- Permission-aware scanning.
- Symlinks and reparse points.
- Hard links.
- Sparse, compressed, and cloned files (logical versus allocated size).
- Mount boundaries.
- Exclusion rules.
- Progress, streaming, cancellation, partial-scan reporting, and scan history.

Out of scope: partition management, filesystem repair, content indexing, duplicate detection, malware scanning, cleanup decisions, and elevated scans as an ordinary feature.

## 3. Normative Language and Measurement Definitions

The terms **MUST**, **MUST NOT**, **SHOULD**, **SHOULD NOT**, and **MAY** are used normatively. "Requirement" text describes behavior the implementation must satisfy once approved; this document does not claim that any requirement is implemented.

### 3.1 Size measures

| Measure | Definition | Source |
|---------|------------|--------|
| **Logical size** | The file's apparent byte length. | File metadata `size` field. |
| **Allocated size** | Bytes physically allocated/reserved for the file on its filesystem. | Platform allocation metadata (for example filesystem block counts; Windows allocation/compression information). |
| **Filesystem used / available / total** | Space accounting reported by the filesystem for a mounted volume. | Filesystem statistics for that mount. |
| **Analyzed total** | Sum of entries observed during traversal of a scan scope, after deduplication rules. | Scanner results. |
| **Reclaimable estimate** | Estimated space that could be freed by cleaning a candidate. | Cleanup planner; always an estimate. |

Additional rules:

- A displayed size **MUST** identify whether it is logical or allocated size, unless the context unambiguously defines it (for example, a treemap metric selector).
- Totals **MUST NOT** mix logical and allocated bytes.
- Volume capacity/usage from filesystem statistics and directory totals from traversal are different measurements. The analyzer **MUST NOT** derive volume capacity or free space by summing scan results, and **MUST NOT** add filesystem usage to analyzed totals.
- `used + available` may differ from `total` on filesystems with reserved or metadata space. Where the platform exposes reserved or otherwise unavailable space, it **MUST** be reported separately rather than hidden by adjusting other fields. Derived figures **MUST NOT** imply accounting identities that the filesystem does not provide.
- A size that is unavailable **MUST** be reported as unavailable or unknown, never as zero. A size that may be incomplete because of errors or cancellation **MUST** be labeled as incomplete/lower bound.
- A scan result describes what was observed during traversal; it is not a point-in-time snapshot of a live filesystem. Concurrent changes may cause entries to vanish, grow, shrink, or appear after they were visited. Vanished or unreadable entries **MUST** be reported as errors, not silently discarded.
- Byte values are displayed consistently (for example using binary or decimal units with an explicit convention). The display convention is an open question; raw byte counts remain the canonical values in the data model.

## 4. Functional Requirements

### SA-01 Volume Discovery

The system **MUST** discover mounted volumes/filesystems accessible to the current user and expose, for each:

- A stable session identifier and mount point/access path.
- Display label/name where available.
- Filesystem type where available.
- Total, used, and available capacity, plus reserved or unavailable space where the platform reports it separately.
- Inode total/used/available (or platform-equivalent file-count accounting) where exposed by the filesystem.
- Read-only, removable, network, and pseudo/virtual flags where determinable.
- A mount-boundary identity suitable for mount-boundary checks (see SA-12).

Rules:

1. Capacity, used, free, and inode figures **MUST** come from filesystem statistics for the volume, not from directory traversal.
2. Pseudo/virtual filesystems (such as Linux `/proc`, `/sys`, `/dev`, and `/run`; equivalents on other platforms) **MUST** be excluded from scan targets by default. They **MAY** be shown separately for transparency, clearly marked as not scannable by default.
3. Multiple mounts or aliases of the same underlying filesystem (bind mounts, snapshots, submounts, network aliases) **MUST NOT** be summed together in aggregate capacity/usage displays. Each mount may be listed, but aggregate figures must deduplicate underlying filesystem usage or clearly present per-volume values without an invalid sum.
4. Unavailable metrics (for example inode counts on a filesystem that does not expose them) **MUST** be shown as unavailable, with the reason where known.
5. Volume discovery **MUST NOT** require scanning directory contents and **MUST NOT** initiate scans implicitly beyond what is needed to read filesystem metadata.
6. The volume list is refreshed on demand and carries a timestamp so the UI can show data freshness.

*Platform note:* The concrete mechanisms (for example Linux mount tables and filesystem statistics, Windows volume enumeration, macOS mounted-volume enumeration) are adapter responsibilities under [ADR-0004](../../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) and must be tested per platform.

### SA-02 Disk Usage Overview

The overview **MUST** present per-volume:

- Capacity, used space, available space, and used percentage, derived consistently from filesystem statistics.
- Reserved space separately when the filesystem reports it, rather than folding it into "used" or "free".
- Inode/file-count usage where available, because a volume can have free bytes while its inode table is exhausted.
- Read-only, removable, and network status when known.
- The timestamp of the last refresh.

The overview **MUST** distinguish filesystem usage from storage-analysis results. It **MUST NOT** imply that all used space is reclaimable or that all analyzed directories are cleanup candidates. Thresholds for "low disk space" warnings are a UI/product decision and **MUST** not alter the reported numbers.

### SA-03 Directory Size Analysis

Given a scan scope (a volume, mount, or directory), the analyzer **MUST** provide per-directory aggregate information, including:

- Logical size and allocated size.
- File count and subdirectory count.
- Error/inaccessible counts applicable to that subtree.
- Accounting for whether the displayed figure is complete or a lower bound.

Rules:

1. Directory totals **MUST** be derived from the same scan session that produced the other views, so summary, treemap, large-file, and file-type views are mutually consistent.
2. The analyzer **MUST** support at least both logical and allocated directory totals and must not display one while labeling it the other.
3. A file with multiple hard links **MUST NOT** inflate scan-wide totals (see SA-09). Directory views **MUST** identify shared files or apply a documented attribution rule; the scan-wide total is authoritative.
4. A directory containing inaccessible entries **MUST** be represented as incomplete/lower-bound, not as a precise smaller size (see SA-07 and SA-16).
5. The result for a directory that cannot be entered **MUST** be an explicit error; its size **MUST** be unknown, not zero.
6. Directory details **MUST** be retrievable for a selected path within the scan scope, including direct child entries, sizes, and error status, without re-walking the filesystem during the query.

### SA-04 Large Files Finder

The large-files finder **MUST**:

- Accept a configurable minimum size threshold (in bytes, with UI-friendly units) and a scan scope.
- Return all accessible regular files at or above the threshold within the scanned scope, subject to documented result limits/pagination, without silently dropping matches.
- Report both logical and allocated sizes, path, file type/extension, link count, and modification time where available.
- Support sorting and ranking that is explicit about which measure is used. Ranking by allocated size is the proposed default; the final default is an open question.
- Clearly label results from a partial or cancelled scan as partial; it must not claim completeness it does not have.
- Not fabricate file matches from inaccessible directories: the contents of an unreadable directory are unknown and are reported as errors, not as large-file results.
- Operate within bounded memory (see SA-19): a top-K or paginated/streaming approach is required rather than retaining an unbounded list of every file above a small threshold.

The analyzer **MUST NOT** open file contents to determine large-file candidacy, and the finder is read-only. It **MUST NOT** offer direct deletion; any cleanup action must go through the provider-scoped Smart Cleanup workflow.

### SA-05 File Type Distribution

The file-type distribution **MUST** aggregate scanned regular files by type category and report, for each category:

- File count, logical size, and allocated size.
- The category taxonomy and version used for the scan (for example extension-based categories with an explicit unclassified/other bucket).

Rules:

1. Type classification **MUST NOT** read file contents by default. Extension- or metadata-based classification **MUST** expose unknown/extensionless files explicitly. Whether cheap content sniffing may ever be used is an open question, not a requirement.
2. The sum of category totals plus explicitly reported unaccounted/excluded/inaccessible amounts **MUST** reconcile with the scan-wide accessible totals, or the view **MUST** clearly state that it does not and why.
3. Inaccessible entries **MUST NOT** be included as zero-size files or silently omitted without an error summary.
4. Percentages **MUST** be computed against a stated denominator (accessible scanned bytes), and the view must state when that denominator excludes inaccessible content.
5. Files with multiple hard links are counted consistently with SA-09.

### SA-06 Storage Visualization and Treemap

The treemap and related visualizations **MUST** be generated from the same scan data as the numerical views:

- Area **MUST** be proportional to the selected metric: allocated size (proposed default) or logical size, clearly labeled.
- The hierarchy depth and the number of rendered nodes **MUST** be bounded to protect UI performance; unrendered content **MUST** be aggregated into a clearly labeled "other" node so area shares are not distorted.
- Inaccessible content **MUST** be represented as an explicit error/unknown node or region, not as empty space and not as a zero-size item.
- Partial or cancelled scans **MUST** be visually/verbally labeled as partial.
- Treemap nodes **MUST** correspond to real analyzed paths (except explicit aggregate nodes such as "other" or "inaccessible") and support drilling into directory details.
- The visualization **MUST NOT** imply that large regions are safe to delete.

### SA-07 Permission-Aware Scanning

Rules:

1. Routine scanning **MUST NOT** elevate privileges. It operates with the user's existing access rights.
2. When an entry cannot be accessed, the scanner **MUST** record the path, the operation that failed, the error class (for example permission denied, I/O error, vanished, unsupported), and a platform error code/message where safe.
3. Permission errors **MUST** be explicitly reported in progress/results summaries. They **MUST NOT** be silently skipped or converted to zero size.
4. An unreadable directory's contents are unknown. Its subtree size **MUST** be marked incomplete/lower bound, and the directory itself **MUST** remain visible as an inaccessible entry.
5. Scanning **SHOULD** continue past individual permission errors so that accessible data is still analyzed, and the final scan completeness must reflect the errors.
6. Error reporting **MUST NOT** leak file contents. Paths may be sensitive; the UI must display them only to the local user, and history/export must respect privacy settings.
7. Whether an optional elevated scan will ever be offered is an open question; if introduced, it requires a separate explicit user action, minimal scope, and must not become a prerequisite for the analyzer's core behavior.

### SA-08 Symlink and Reparse-Point Handling

Rules:

1. The scanner **MUST NOT** follow symbolic links or platform equivalents (Windows junctions/reparse points, macOS aliases where treated as links) by default.
2. A symlink encountered during traversal **MUST** be recorded as an entry of type symlink, with its link path and target text when readable. The target **MUST NOT** be traversed, counted toward the link's directory size, or attributed to the symlink.
3. Broken symlinks, cyclic links, and links pointing outside the scan scope **MUST** be handled without error loops or traversal outside scope.
4. Reading a link target **MUST NOT** require traversing it, and failure to read a target **MUST** be reported as an entry-level error without aborting the scan.
5. Windows junctions and other reparse points that redirect to another location **MUST** be treated as non-traversed boundaries by default, so they cannot create cycles or escape the scope.
6. An opt-in "follow symlinks" mode is **not** part of the first delivery. If it is ever considered, it requires a separate design decision because of cycle, duplication, and scope-escape risks.
7. Cleanup is subject to stricter rules: it never follows symlinks at all. See [Smart Cleanup](smart-cleanup.md) and the [Cleanup Safety Policy](../../security/cleanup-safety-policy.md).

### SA-09 Hard Links

Rules:

1. The scanner **MUST** identify files by filesystem file identity where the platform exposes it (for example device + inode on Unix-like systems, volume + file ID on Windows) and must account for hard links so that one underlying file is not counted multiple times in scan totals.
2. When multiple directory entries reference the same file identity, the file's logical and allocated size **MUST** contribute at most once to scan-wide totals. Each entry **MUST** expose its link count, and the data model **MUST** indicate which entry was counted so attribution is explainable.
3. Directory views that include a linked file **MUST** either show the full entry with a "shared/hard-linked" indicator and explain attribution, or attribute size only to the counted occurrence; in either case, the sum of displayed directory totals **MUST NOT** exceed the scan-wide deduplicated total.
4. If the platform cannot provide reliable file identity, the scanner **MUST** report that deduplication was unavailable rather than pretend hard links were counted correctly.
5. Identity tracking is state that can grow with the number of multiply-linked files; its memory strategy must respect SA-19 and is an open design question.
6. Cleanup must separately account for hard links: removing one directory entry does not necessarily free the file's blocks. See [Smart Cleanup](smart-cleanup.md).

### SA-10 Sparse, Compressed, and Cloned Files

Rules:

1. For every regular file, the analyzer **MUST** distinguish logical size from allocated size.
2. Sparse files **MUST** report their logical length and the blocks actually allocated. The difference is not "free space" and **MUST NOT** be presented as reclaimable by deletion.
3. Compressed files and filesystems may report allocated size smaller than logical size. The analyzer reports what the filesystem exposes and **MUST NOT** guess unexposed compression savings.
4. Files sharing physical blocks through reflinks/clones (for example copy-on-write clones on APFS or reflink-capable filesystems) or snapshots can make the sum of per-file allocated sizes exceed the space that deleting those files actually frees. The analyzer **MUST NOT** claim that summed allocated sizes equal guaranteed reclaimable space; this limitation **MUST** be documented in user-facing size explanations and is an open accounting question for cleanup estimates.
5. Where the platform/filesystem does not expose reliable allocated size, the analyzer **MUST** report allocated size as unavailable rather than substitute logical size.

### SA-11 Logical versus Allocated Size — Cross-Cutting Rules

This requirement complements SA-03 through SA-10 and applies to every size in API payloads, events, and UI:

- Field names and labels **MUST** distinguish `logical` and `allocated` measures.
- Sort orders and totals **MUST** state which measure they use.
- Reclaimable/cleanup measurements are based on actual filesystem space recovered, not on logical byte counts; preview estimates must state their basis and uncertainty. See [Smart Cleanup](smart-cleanup.md).
- Disk usage overview values (filesystem statistics) **MUST NOT** be presented as the sum of directory sizes, or vice versa.

### SA-12 Mount Boundaries

Rules:

1. By default, a scan **MUST NOT** cross out of the filesystem/mount on which its scope started. A nested mount encountered within the scope **MUST** be recorded as a mount boundary and not traversed.
2. The user **MAY** explicitly include one or more nested mounts in a scan. When included, entries from each mount remain attributable to their mount, and the scan metadata records that crossing occurred.
3. Bind mounts, submounts, and aliases that expose the same underlying filesystem **MUST NOT** cause duplicate counting in scan totals or aggregate capacity displays. Detection uses mount identity/file identity as available per platform; when the platform cannot detect an alias, the limitation is documented.
4. Pseudo/virtual filesystems are excluded by default (see SA-01 and SA-13).
5. Scope boundaries are enforced for scoped searches (large files, type distribution, directory details): results outside the chosen scope or included mounts must not silently appear.
6. Cleanup applies stricter boundary rules: a cleanup target must not cross mount boundaries, and mount points themselves must never be removed. See [Smart Cleanup](smart-cleanup.md).

### SA-13 Exclusion Rules

Rules:

1. The scanner **MUST** support built-in default exclusions (at minimum pseudo/virtual filesystems and platform-specific non-user data locations as determined by adapters) and user-defined exclusions for a scan.
2. Exclusion configuration **MUST** be captured at scan start and recorded in scan metadata, so results and history are explainable and reproducible.
3. Excluded paths **MUST NOT** be descended during traversal and **MUST NOT** be included in totals. They **MUST** be listed/reported as excluded, distinct from inaccessible (error) and distinct from empty.
4. Excluded paths are outside the scan's completeness claim. A scan that visited every non-excluded entry without error may be reported as complete within scope with exclusions listed.
5. Exclusions affect scanning only. They do **NOT** make a path eligible for cleanup, and they do **NOT** remove the need for protected-path checks. Conversely, adding a protected path to exclusions does not replace policy enforcement.
6. Exclusion matching **MUST** use canonical path semantics appropriate to the platform (see [Protected Paths](protected-paths.md) for canonicalization concerns) and must not be bypassable through `..` segments, alternate separators, case variants, or symlink aliases.
7. Changing exclusions after a scan does not retroactively alter that scan; a new scan is required. The UI must make the scope/exclusions for a displayed result evident.
8. Deciding whether a path is excluded **MUST NOT** require reading file contents.

### SA-14 Scan Progress and Streaming

Rules:

1. A scan **MUST** be identifiable by a scan session ID and progress **MUST** carry that ID.
2. Progress **MUST** include the current phase (for example discovering, scanning, finalizing) and observed counters such as entries visited, bytes observed (labeled by measure), errors encountered, and elapsed time.
3. Progress percentages **MUST NOT** be fabricated. If the total amount of work cannot be estimated reliably, the scan **MUST** report indeterminate progress with live counters rather than a misleading bar.
4. Results **MUST** be streamed/aggregated incrementally so that analysis can become available before the entire scan completes, without requiring the frontend to receive every individual file.
5. Progress events **MUST** be rate-limited/coalesced so that fast filesystems do not overwhelm the UI or event channel. Event throttling must never suppress the single terminal event.
6. Exactly one terminal event/state (completed, cancelled, or failed) **MUST** be produced per scan session. Consumers must be able to query authoritative session state rather than rely solely on events.
7. Counters shown in progress are preliminary until finalized; final results are authoritative.

### SA-15 Cancellation

Rules:

1. An in-progress scan **MUST** be cancellable by the user through the API/UI.
2. Cancellation **MUST** propagate through a context/cancellation mechanism to the coordinator, all workers, and blocking operations where the platform permits, so no new directories are scheduled after cancellation is observed.
3. Cancellation **MUST** release worker goroutines, file descriptors, and queue resources promptly. The timing target on local filesystems is defined in the acceptance criteria and is provisional pending benchmarking.
4. Results already produced **MUST** be retained and marked cancelled/partial; they are not silently discarded and are not presented as complete.
5. Cancellation **MUST** be idempotent: requesting cancellation repeatedly or after completion is safe and yields the authoritative terminal state.
6. If a scan completes at the same time cancellation is requested, the session **MUST** record exactly one terminal state and report it consistently.
7. Cancelling a scan is not a cleanup operation and never modifies files.

### SA-16 Partial Scan Reporting

Rules:

1. Every scan session **MUST** have an explicit completeness state distinguishing at least: **complete** (all non-excluded entries in scope processed without errors), **partial** (completed traversal with one or more permission/I/O/vanished-entry errors), **cancelled** (stopped by user request), and **failed** (terminated by an unrecoverable error).
2. Results **MUST** include an error summary with error classes and counts, and a structured list of inaccessible/errored paths (subject to privacy/retention rules), so the user can see what was not analyzed.
3. Aggregates that exclude unknown content **MUST** be labeled as lower bounds/incomplete wherever they are displayed, persisted, or returned by API queries. Directory, type-distribution, and treemap views must carry the partial status.
4. A partial scan **MUST NOT** be shown with wording that implies the whole scope was analyzed (for example, "0 bytes in `/home/user`" when a subdirectory was unreadable).
5. Re-running a scan is the way to refresh results; there is no "fill in errors silently" behavior.

### SA-17 Scan History

Rules:

1. The system **MUST** maintain accessible scan history records containing at minimum: scan ID, start/end time, scope, options (mount-crossing setting, concurrency setting if relevant), exclusions, completeness state, result summary, and error summary.
2. History entries **MUST** reflect cancelled, partial, and failed scans as well as completed ones.
3. History **MUST** be read-only with respect to the filesystem: clearing history deletes history records only, never scanned files or directories.
4. History records **MUST NOT** contain file contents.
5. Retention, maximum count/size, storage location, and whether full detailed results (large-file lists, directory trees) survive application restart are open questions. Until decided, the requirement is that the history model and UI do not assume an unbounded store, and retention must be controllable.
6. Existing history records **MUST NOT** be silently rewritten when a new scan runs. Each scan is a separate entry.

### SA-18 Bounded Worker Pool and Configurable Concurrency

Rules:

1. Traversal **MUST** use a bounded worker pool coordinated by a single scan coordinator; it **MUST NOT** spawn one unbounded goroutine/task per directory or file.
2. The degree of concurrency **MUST** be configurable within documented safe bounds, with a documented default. The exact default and range are open questions to be settled with benchmarks.
3. Work queues **MUST** be bounded and apply backpressure so that a fast producer cannot exhaust memory.
4. Concurrency **MUST** be safe for shared scan state: aggregates, hard-link identity tracking, error collection, and event emission require synchronization or single-owner designs.
5. On resource-constrained, network, or slow storage, lowering concurrency should limit thrashing; concurrency must not change the semantic deduplication rules or safety behavior.
6. The scanner **MUST NOT** use external shell commands (`du`, `find`, PowerShell, etc.) or parse their human-readable output as its core engine. Platform adapters may use native APIs; see [ADR-0001](../../decisions/ADR-0001-storage-scanning-architecture.md).

### SA-19 Controlled Memory Usage

Rules:

1. The scanner **MUST NOT** require holding an unbounded in-memory representation of every visited entry. Results are aggregated/streamed incrementally.
2. Large-file results, treemap nodes, event queues, and error lists **MUST** be bounded or paginated as specified. If result caps are reached, the response must say so rather than silently truncating.
3. A slow frontend/event consumer **MUST NOT** cause unbounded memory growth; bounded buffers and coalescing are required, and the authoritative query path must not depend on the UI having consumed every event.
4. Aggregates **MUST** remain accurate under the stated limits (for example top-K algorithms must return the true top K by the requested measure within the scanned scope).
5. A measurable memory ceiling under a defined large-tree workload is required as an acceptance criterion; the numeric ceiling is provisional until benchmarked. Tracking every hard-link identity is a known tension between exact deduplication and bounded memory and must be resolved in design.

### SA-20 Scan Session State and Result Consistency

Rules:

1. Scan sessions are server-owned. Commands that start a scan return an identifier; results and status are queryable independently of event delivery.
2. The summary, directory details, large-file list, file-type distribution, and treemap for a scan **MUST** be derived from the same session and mutually consistent within the definitions of this specification.
3. Large result sets (large files and directory children) **MUST** be retrievable in pages/filtered queries with stable ordering within a session.
4. A completed/cancelled/failed scan's stored results are immutable; displaying updated filesystem state requires a new scan.
5. Session state and event delivery **MUST** handle UI reload/reconnection: a consumer must be able to query current status/terminal state and fetched results even if it missed earlier progress events.
6. Concurrent scans **MAY** be supported subject to resource limits; the concurrency policy (how many scans, whether same-scope scans are allowed) is an open question.

### SA-21 File Kinds and Non-Destructive Inspection

Rules:

1. The scanner inspects filesystem metadata only. It **MUST NOT** open regular files to read their contents.
2. Special files (directories, symlinks, sockets, named pipes/FIFOs, block/character devices, and platform equivalents) **MUST** be recorded by metadata without opening, reading, or executing them, preventing blocking or side effects.
3. Filesystem boundaries and permissions are authoritative: a path that the user cannot access is reported as an error, not bypassed.
4. Scanning is strictly read-only: no file creation, modification, timestamp changes beyond normal access semantics, locking that blocks other processes, or deletion.

## 5. Platform Considerations

Platform adapters must supply and normalize the primitives the scanner needs. The exact adapter API is proposed in [ADR-0004](../../decisions/ADR-0004-cross-platform-filesystem-abstraction.md).

| Concern | Linux | Windows | macOS |
|---------|-------|---------|-------|
| Volume enumeration | Mount table + filesystem statistics | Volume/drive enumeration APIs | Mounted volume enumeration |
| File identity | Device + inode | Volume serial + file ID | Device + inode |
| Allocated size | Filesystem allocation blocks | Allocation/compression metadata | Allocation metadata; APFS clones share blocks |
| Link/reparse handling | Symlinks via `lstat`-style metadata | Junctions and reparse points | Symlinks; aliases are distinct from Unix symlinks |
| Path semantics | Case-sensitive (filesystem-dependent), `/` separators | Case-insensitive by default, drive letters, junction points, long paths | Usually case-insensitive, Unicode normalization considerations |
| Mount boundaries | Device/mount identity, bind mounts | Volume mount points and reparse points | APFS volume groups and mounts |
| Trash (cleanup) | Desktop-environment trash specification | Recycle Bin | Trash |

No platform may be claimed as supported until the analyzer behavior and acceptance criteria are verified there.

## 6. Out of Scope

- Deleting or modifying any file.
- Reading file contents or searching inside files (M18 Advanced Search is a separate module).
- Partition management, filesystem formatting, repair, or resizing.
- Elevated scanning as an ordinary capability.
- Background/indexing daemons or mandatory persistent services.
- Cleanup eligibility decisions (see [Smart Cleanup](smart-cleanup.md)).
- Promising that directory sizes equal reclaimable space.

## 7. Open Questions

| # | Question | Implication |
|---|----------|-------------|
| SA-Q1 | What should the default ranking measure be for large files: allocated size (proposed) or logical size? | Affects default UI ordering and copy; both values remain available. |
| SA-Q2 | What is the default concurrency and its legal range? | Needs benchmarking across local, network, and slow storage. |
| SA-Q3 | Where and for how long are scan history and detailed results stored? | Affects persistence, privacy, disk usage, and whether full results survive restart. |
| SA-Q4 | How should hard-link identity tracking be bounded for huge numbers of linked files? | Exact deduplication may require memory or on-disk state; must satisfy SA-19. |
| SA-Q5 | What file-type category taxonomy should be used, and is metadata-only classification sufficient? | Affects classification consistency with cleanup and localization of labels. |
| SA-Q6 | What default exclusions should each platform ship (pseudo filesystems, system-only locations, network mounts)? | Adapter research needed; exclusions must remain visible in scan metadata. |
| SA-Q7 | Will an optional elevated scan ever be supported? | If yes, needs separate design and explicit user consent; otherwise scanning remains user-owned data only. |
| SA-Q8 | Should user-defined exclusions be per-scan, persisted preferences, or both? | Affects configuration model and reproducibility of history. |
| SA-Q9 | How should binary versus decimal size units be displayed? | Raw byte values remain canonical, but labels and conversions need a consistent convention. |
| SA-Q10 | How should APFS/reflink clones and snapshots be accounted for in visuals and totals? | Sum of allocated sizes may overstate physically occupied/freeable space; may require clearly labeled estimates or limitations. |
| SA-Q11 | Is a numeric memory ceiling acceptable before benchmarking, and what fixture size represents the acceptance workload? | Needed to make AC-SA memory criterion normative. |

## 8. References

- [Storage Management Overview](overview.md)
- [Smart Cleanup](smart-cleanup.md)
- [Acceptance Criteria](acceptance-criteria.md)
- [Storage Module Architecture](../../architecture/storage-module-architecture.md)
- [ADR-0001 — Storage Scanning Architecture](../../decisions/ADR-0001-storage-scanning-architecture.md)
- [ADR-0004 — Cross-Platform Filesystem Abstraction](../../decisions/ADR-0004-cross-platform-filesystem-abstraction.md)
- [Ubuntu Cleanup Reference Scenarios](../../testing/ubuntu-cleanup-reference-scenarios.md)


---

## 9. Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../../reviews/owner-decision-log.md). This addendum supersedes conflicting open-question proposals for D-11, D-28, and approved scan-session rules.

### Scan history and detailed-result lifetime (D-11)
- Persist the latest 30 scan summaries per user in local SQLite (WAL, transactions, restrictive user-private permissions); remove older summaries automatically and allow manual deletion.
- Persist summary/statistical data only. Do not persist per-file names, paths, or sizes as durable history.
- Per-file and directory details exist only for the active scan session and are deleted when the application closes.
- Summary fields: scan ID, UTC start/end timestamps, duration, status, files/directories scanned, analyzed size, category counts, and errors/warnings. Category IDs are stable and records are schema-versioned/migrated.
- At startup, integrity-check the history DB. Attempt recovery; if unsuccessful, quarantine the damaged DB and create a new one. Never silently delete the damaged DB.
- P0 comparison uses summaries/category distribution/counts/status/errors/warnings. P0 export supports JSON, CSV, and HTML summaries only; no paths or filenames. Export is local, user-initiated, warns about privacy, asks for destination, and confirms overwrite. Import is deferred.

### Hard links and size accounting (D-28)
- Count physical allocation once within a Scan Root while retaining all discovered paths for display.
- Do not double-count overlapping roots. Keep Logical Size and Allocated Size distinct.
- Reclaimed-space measurement is independent of logical size.
- If exact deduplication exceeds resource limits, mark deduplication incomplete and avoid publishing a misleading exact total.

### Session lifecycle and consistency
- One active scan per user/application instance. Each scan has a unique ID and monotonically increasing event sequence numbers.
- Backend state is authoritative. The frontend ignores stale/duplicate events and requests a backend snapshot to recover gaps.
- Cancellation is cooperative; a new scan cannot begin until the prior scan has fully stopped and released resources.
- Navigation/minimization does not end the scan. Normal application close ends the session and removes ephemeral details; crash/power-loss residue is cleaned at the next startup.
- Progress is staged (Discovery, Analysis, Hashing, Aggregation); do not report 100% until completion. Resource budgets and worker limits are finalized from benchmarks, not guessed.

Manual scans only; no scheduled/automatic scans. No automatic mounting or mount-boundary crossing. External/network volumes are scan-only or out of scope according to D-03. Duplicate detection is part of the scan, cancellable, streaming, and bounded; it does not create deletion suggestions.
