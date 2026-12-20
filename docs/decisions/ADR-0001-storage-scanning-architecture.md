# ADR-0001: Storage Scanning Architecture

- **Status:** Proposed — owner decisions recorded; engineering ratification and feasibility evidence pending
- **Date:** 2026-12-20
- **Deciders:** Project owner (decision log 2026-12-21); engineering ratification pending
- **Related:** [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md) · [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) · [Storage Module Architecture](../architecture/storage-module-architecture.md) · [ADR-0004](ADR-0004-cross-platform-filesystem-abstraction.md)

## Context

GearGeeks needs a read-only Storage Analyzer that works on large, real-world filesystems on Linux, Windows, and macOS. It must:

- Discover volumes and report filesystem-level usage separately from traversal-derived directory totals.
- Analyze directory sizes, large files, file-type distribution, and treemap data across scopes that may contain hundreds of thousands to millions of entries.
- Operate as a normal user, report permission and I/O errors honestly, never follow symlinks by default, respect mount boundaries, and account correctly for hard links, sparse files, and allocated versus logical size.
- Remain responsive and cancellable, with bounded memory and configurable, bounded concurrency.
- Avoid a mandatory privileged daemon and avoid relying on fragile parsing of external tools.
- Produce consistent results from a single scan session across all views.

The initial product brief proposed Go packages for scanning and analysis and required bounded worker pools, streaming results, context cancellation, configurable concurrency, controlled memory usage, and explicit permission error reporting. This ADR evaluates how to realize those needs and records a proposed decision.

## Decision Drivers

1. Safety and correctness over speed of delivery: no heuristic shortcuts that produce misleading storage numbers.
2. Responsiveness: scanning must not freeze the desktop UI or forbid cancellation.
3. Cross-platform consistency with honest platform-specific behavior.
4. Bounded resources on huge directory trees.
5. Testability and modularity.
6. Rootless operation and no privileged background service.

## Considered Options

### Option A — Bounded worker-pool traversal with streaming analysis (proposed)

A coordinator validates and sets up a scan session, then drives a bounded pool of worker tasks over the filesystem through a platform filesystem adapter. Workers emit normalized entry/error/progress records into bounded queues. Incremental analyzer components consume the stream to maintain directory aggregates, top-K large files, file-type totals, and treemap data. Cancellation propagates via a context to all workers. Results are queryable per session.

**Strengths:** parallel I/O for metadata-heavy trees, bounded memory/event channels, cancellation, streaming partial results, single traversal feeding consistent views, platform differences isolated in adapters. **Costs:** concurrency complexity around aggregates and hard-link identity tracking; more design/testing than a recursive loop.

### Option B — Single-threaded recursive traversal

One sequential walk using standard library filesystem calls.

**Strengths:** simplest to reason about, lowest concurrency risk, easy cancellation at directory boundaries. **Weaknesses:** slow on large trees and network filesystems, uses only whichever metadata the standard library exposes, and still needs platform adapters for identity/allocation/mounts. Does not scale well for the target use case.

### Option C — Shell out to OS tools (`du`, `find`, PowerShell, etc.) and parse output

Delegate traversal to established tools.

**Strengths:** less initial traversal code, potentially optimized native tools. **Weaknesses:** inconsistent semantics across platforms and versions, fragile parsing (localized sizes, filenames with newlines/non-UTF-8), inconsistent permission-error reporting and symlink/mount behavior, risk of command injection, dependency on external binaries, and difficulty correlating results into consistent multi-view analysis. Cannot meet the specification's deterministic behavior across platforms. Rejected.

### Option D — Persistent index or background indexing daemon

Maintain a continuously updated search index or scanning service.

**Strengths:** instant repeat queries; historical trends. **Weaknesses:** violates the no-mandatory-privileged-daemon principle, introduces stale-index correctness issues, significant complexity and disk usage, raised privacy concerns, and is unnecessary for on-demand analysis. Rejected for the first delivery (and any future indexer would need separate approval).

### Option E — Purely on-demand per-directory scanning (lazy walk)

Compute only the selected directory's immediate/summary sizes when the user navigates, without a full-scope scan.

**Strengths:** quick initial screen and low upfront work. **Weaknesses:** does not provide complete volume analysis, top-K large files, or a coherent treemap without repeated traversal; produces inconsistent totals and poor cancellation/progress semantics. Not suitable as the primary scanning architecture, though the UI may use volume stats first and let users choose a scope before a full scan.

## Proposed Decision

Adopt **Option A**: a coordinator plus bounded worker pool streaming normalized records to incremental analyzers, implemented in Go with platform filesystem adapters.

Key elements of the proposal:

1. **Scan session ownership.** Each scan is an identifiable, cancellable session owned by the backend. `StartStorageScan` returns an ID; status/results are queryable independently of events. A session captures scope, options, exclusions, and provider/taxonomy versions relevant to interpretation.
2. **Coordinator and bounded workers.** A coordinator validates the scope, enforces scan limits, schedules work, and finalizes state. A bounded worker pool traverses entries; no goroutine-per-directory/file design. Concurrency is configurable within documented bounds (defaults to be set by benchmark).
3. **Streaming, not bulk accumulation.** Workers emit entry records, explicit errors, and progress into bounded channels. Analyzers incrementally maintain aggregates, top-K large files, type distribution, and bounded treemap data. The full per-file list is never held unbounded in memory.
4. **Single traversal, consistent views.** Directory totals, large-file results, type distribution, treemap data, and summary are derived from the same scan session and mutually consistent. A scan describes observed state, not an atomic filesystem snapshot; concurrent changes are reported as errors where observed.
5. **Adapters, not shell commands.** Traversal uses platform adapters for metadata, identity, allocated size, symlink/reparse handling, and mount boundaries ([ADR-0004](ADR-0004-cross-platform-filesystem-abstraction.md)). External commands are not the scan engine and their output is not parsed for results.
6. **Metadata only, no link following by default.** Regular file contents are never opened. Symlinks and redirecting reparse points are recorded as entries and not traversed by default. Special files are not opened.
7. **Deduplication and boundaries.** Hard-linked files are counted once per session using file identity where available. Sparse/compressed/cloned files report logical and allocated sizes distinctly. Scanning stays on the originating filesystem unless the user explicitly includes nested mounts; pseudo-filesystems are excluded by default.
8. **Explicit errors and completeness.** Permission/I/O/vanished entries become structured error records. Every session ends with a completeness state (`complete`, `partial`, `cancelled`, `failed`); partial results remain available and are labeled incomplete/lower bound.
9. **Cancellation.** A context cancels scheduling and propagates to workers/blocking operations where the platform allows. In-flight operations are bounded; produced results are retained; the session records one terminal state; resources are released promptly.
10. **Read-only and rootless.** Scanning performs no writes/deletes and does not elevate. Any future elevated scan would require a separate decision and explicit consent.
11. **Event emission.** Progress/completion/error notifications are throttled, advisory events correlated by scan ID; authoritative state is held/queryable in the backend.

The concrete Go signatures, queue sizes, worker counts, analyzer data structures, and persistence format are implementation-plan decisions, not fixed by this ADR.

## Consequences

### Positive

- Meets streaming, cancellation, bounded-resource, and consistency goals.
- One source of truth for all analyzer views.
- Platform differences are isolated and testable.
- Backend-authoritative sessions support UI reload/reconnect and future automation.
- No dependency on external CLI output formats.

### Negative / Costs

- Concurrency correctness requires careful synchronization and race testing.
- Exact hard-link deduplication can require tracking many file identities; bounded-memory strategy is unresolved (open question).
- Streaming analyzers are more complex than collecting a tree in memory.
- A result/scan persistence design is needed for history, with privacy/retention trade-offs.
- Performance targets (memory, cancellation timing, default concurrency) require benchmarking.

### Follow-up Work (when approved)

- Prototype/benchmark worker pool, memory behavior, and 1M-entry fixture.
- Decide hard-link identity tracking strategy under the memory ceiling.
- Decide scan result/history persistence (full vs summary, retention, location).
- Define scanner/analyzer interfaces and contract tests with fake filesystem adapters.
- Architecture checks to prevent forbidden dependencies and shell usage.

## Verification

This decision is realized and checked by the Storage Analyzer acceptance criteria, in particular: AC-SA-03 (accurate directory analysis), AC-SA-04 (large files), AC-SA-05 (file types), AC-SA-06 (permission errors), AC-SA-07/08 (symlink/hard-link safety), AC-SA-10 (mount boundaries), AC-SA-11 (exclusions), AC-SA-12 (treemap), AC-SA-13 (cancellation), AC-SA-14 (bounded memory/streaming), AC-SA-15 (partial reporting), AC-SA-16 (history), and AC-SA-18 (configurable concurrency within bounds). See [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md).

## Open Questions

| # | Question | Implication |
|---|----------|-------------|
| Q1 | What default worker concurrency and allowed range should apply? | Needs benchmarks on local/network/slow storage. |
| Q2 | How should hard-link identities be tracked within a strict memory ceiling? | May require sharded/disk-backed state or accepting a bounded trade-off; must preserve dedupe accuracy or report limits. |
| Q3 | Should scan results/history persist across restarts, and in what form? | Affects architecture, storage, privacy, and AC-SA-16. |
| Q4 | Should multiple scans run concurrently in one app instance? | Affects session registry, resource limits, and cancellation policy. |
| Q5 | What exact progress estimation (if any) is feasible without a pre-pass? | A pre-pass doubles traversal cost; indeterminate progress with counters is acceptable per spec. |
| Q6 | How should `FindLargeFiles` be served for very large result sets: streaming top-K maintained during scan, query-time filtering, or both? | The threshold is a query parameter; design must stay bounded and complete. |
| Q7 | Which Go version and platform minimums are supported? | Affects available filesystem APIs and testing. |

## References

- [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md)
- [Storage Management Overview](../specifications/storage-management/overview.md)
- [Storage Module Architecture](../architecture/storage-module-architecture.md)
- [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md)
- [ADR-0004 — Cross-Platform Filesystem Abstraction](ADR-0004-cross-platform-filesystem-abstraction.md)
- [Ubuntu Cleanup Reference Scenarios](../testing/ubuntu-cleanup-reference-scenarios.md)


---

## Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../reviews/owner-decision-log.md). This ADR remains Proposed pending engineering ratification and feasibility evidence.

### Scan result retention (D-11)
- Retain the latest 30 scan summaries per user in local SQLite (WAL, transactions, restrictive permissions); remove older summaries automatically and allow manual deletion.
- Persist summaries/statistics only. Per-file paths, names, sizes, and detailed directory/file results are session-scoped and removed when the application closes.
- Store UTC timestamps, scan ID, duration, status, scanned file/directory counts, analyzed size, category counts, errors/warnings, stable category IDs, and a schema version.
- P0 summary comparison and summary-only JSON/CSV/HTML export are supported. Export is local, user-initiated, path/name-free, and requires destination/overwrite confirmation. Import is deferred.
- Startup integrity checks attempt recovery; if recovery fails, quarantine the damaged database and create a new one without silently deleting the damaged database.

### Hard-link accounting (D-28)
- Count physical allocation once within a Scan Root while retaining all discovered paths for display. Overlapping roots must not double-count.
- Report Logical Size and Allocated Size separately. Reclaimed-space measurement is independent of logical size.
- Use a bounded strategy; if exact deduplication cannot be completed within resource limits, report it as incomplete rather than silently publishing inaccurate totals. Benchmark and fixture evidence is required.

### Session consistency
- One active scan per user/application instance. Each scan has a unique ID and monotonically increasing event sequence numbers.
- The backend is authoritative. The frontend ignores stale/duplicate events and recovers sequence gaps from a backend snapshot.
- Cancellation is cooperative; a new scan cannot start until the prior scan has fully stopped and released its resources.
- Detailed scan data is ephemeral; durable history contains summaries only.
- Numeric resource budgets, detailed file taxonomy/exclusions, and final Go package/interface layout remain engineering work.
