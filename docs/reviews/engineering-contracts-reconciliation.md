# Engineering Contracts Reconciliation

**Date:** 2026-12-21  
**Status:** Owner decisions OQ-01–OQ-12 recorded on 2026-12-21; engineering reconciliation and verification remain pending. This document records those owner decisions and retains engineering proposals as proposals. It does not implement contracts, ratify ADRs, or claim verification.  
**Scope:** Production Storage Analyzer contracts, package boundaries, persistence, DTO/Wails binding behavior, error/status/phase semantics, hard-link and mount identity handling, and verification gates.  
**Related evidence:** [Feasibility Spike Report](../reports/feasibility-spike-report.md) · [Owner Decision Log](owner-decision-log.md) · [Implementation Readiness](implementation-readiness.md) · [Decision Register](decision-register.md) · [Architecture Review](architecture-review.md) · [Storage Module Architecture](../architecture/storage-module-architecture.md) · [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md) · [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) · [Cleanup Safety Policy](../security/cleanup-safety-policy.md) · [ADR-0001](../decisions/ADR-0001-storage-scanning-architecture.md) · [ADR-0002](../decisions/ADR-0002-cleanup-safety-model.md) · [ADR-0003](../decisions/ADR-0003-cache-provider-registry.md) · [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md)

> **Classification key:** Every recommendation or conclusion below is labeled **Existing Approved Decision**, **Engineering Recommendation**, **Owner Decision Required**, **Verification Required**, or **Deferred**. A label describes the status of that statement only; it does not imply implementation or formal ADR ratification. Go snippets are non-implemented proposals intended to make a boundary or contract concrete.

---

## 1. Executive Summary

The completed Wails v3.1.0 feasibility spike supports a **CONDITIONAL GO for read-only analyzer work** and **NO-GO for production/P0 release or cleanup**. The spike demonstrated a desktop build, generated Wails bindings, read-only metadata traversal, cooperative cancellation, race/vet/test execution, and a 1,001,106-entry benchmark. Those results are evidence for the proposed contracts, not an approved production architecture. (**Existing Approved Decision** as recorded in the feasibility/readiness documents.)

Owner decisions OQ-01–OQ-12 are now recorded. D-31 is **partially resolved — owner decisions recorded; engineering definition and verification pending**. The owner decisions settle product/contract questions, but do not ratify the proposed package layout, interface ownership/signatures, persistence port, typed error taxonomy, concrete Linux adapter, SQLite driver, or implementation plan. (**Owner Approved** for the recorded policies; engineering details remain **Engineering Recommendation** / **Verification Required**.)

The main reconciliation conflicts are:

| Conflict | Evidence | Proposed resolution | Classification |
|---|---|---|---|
| Status spelling | Specification uses `complete`; spike emits `completed` | Standardize on `complete` for the terminal success state; keep `partial`, `cancelled`, and `failed` | **Engineering Recommendation** |
| Phase vocabulary | Spec addendum lists hashing as a scan phase; SA-21 requires metadata-only | Use `discovery` → `analysis` → `aggregation` → `finalized`; no hashing phase in the first release | **Owner Approved**; transition verification pending |
| Persistent scope history | D-11 now defines an exact allowlist | Persist only Scan ID, timestamps, duration, terminal status, file/directory totals, logical size, size after hard-link accounting, dedup state, and error counts; no paths, names, detailed extensions, or raw OS errors | **Owner Approved**; schema/redaction verification pending |
| Schema source of truth | Go backend definitions and generated Wails bindings are the approved contract sources | Go backend contracts are authoritative; Wails-generated TypeScript bindings are canonical for Go↔React transport; no parallel JSON Schema source of truth | **Owner Approved**; reproducibility verification pending |
| Partial duplicate accounting | Owner accepted capped continuation | On cap hit continue with `DedupState=capped`, explicitly approximate accounting, and terminal `partial`; numeric cap remains to be benchmarked | **Owner Approved**; cap/resource verification pending |
| Bounded traversal | Spike queues pending directories in an unbounded slice; `os.ReadDir` loads an entire directory | Require bounded work queues and bounded per-directory reading in production; retain a measurable fan-out limit/backpressure gate | **Engineering Recommendation** / **Verification Required** |
| Mount crossing | Spike's device-ID check misses same-device bind mounts | Use Linux `statx(STATX_MNT_ID)` plus `openat2(RESOLVE_NO_XDEV \| RESOLVE_NO_SYMLINKS)` where available; retain portable fallback and capability reporting | **Engineering Recommendation** / **Verification Required** |
| Path-bearing errors | Spike exposes `ScanError.Message` derived from raw OS errors | Separate user-facing class/count from local-only path-bearing samples; sanitize/redact default messages and never persist samples | **Engineering Recommendation** |
| Data-volume results | Spike `ScanOptions.TopN` is simpler than the spec's threshold/pagination query surface | Keep traversal options minimal; make largest-file queries threshold/paginated DTO queries over bounded retained aggregates | **Engineering Recommendation** |
| Single-instance lock | Owner requires an OS-level application lock before P0 | Enforce one app instance with an OS-level lock; independently enforce one active scan; verify normal shutdown and crash recovery | **Owner Approved**; lifecycle verification pending |

**D-31 disposition.** D-31 is **partially resolved — owner decisions recorded; engineering definition and verification pending**. OQ-01–OQ-12 are owner-decided. The package layout, interface ownership/signatures, persistence port, typed error taxonomy, concrete Linux adapter, SQLite driver, and verification evidence remain engineering work. Do not mark D-31 fully approved or implemented.

**Immediate gate.** Before production implementation proceeds beyond a spike, require a focused contract implementation and verification phase that exercises bounded traversal, mount identity, history redaction, DTO/binding generation, cancellation, and memory/performance limits on the explicitly claimed platform matrix. (**Engineering Recommendation**)

---

## 2. Evidence Reviewed

The following materials were reviewed as evidence. Existing specifications and ADRs remain drafts/proposals; this reconciliation does not rewrite them. (**Existing Approved Decision** as a reading boundary.)

| Evidence | What it establishes | Limits / caveats |
|---|---|---|
| [README](../../README.md) | Project identity, safety posture, and documentation-only pre-implementation state | Does not approve production implementation |
| [Owner Decision Log](owner-decision-log.md) | Authoritative approvals: D-03, D-04, D-11, D-26, D-28, D-30, and the open/partial status of D-31 | Product decisions only; validation and implementation remain pending |
| [Implementation Readiness](implementation-readiness.md) | CONDITIONAL GO for feasibility/read-only prototype; NO-GO for cleanup and P0 release | No source or scaffolding approved |
| [Decision Register](decision-register.md) | Canonical D-01–D-38 map; D-31 is the remaining partially unresolved Blocking item | Other decisions remain subject to validation/ratification |
| [Architecture Review](architecture-review.md) | C-01–C-04 and H-01–H-08 findings; contract and boundary risks | Pre-implementation review, not code verification |
| [Storage Module Architecture](../architecture/storage-module-architecture.md) | Proposed module layout, dependency rules, Wails API shape, open questions | Draft proposal; not approved |
| [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md) | SA requirements, read-only guarantee, status vocabulary, phase addendum, and addendum/SA-21 conflict | Draft; must not silently override D-11 or SA-21 |
| [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) | AC-SA memory, cancellation, scale, and reporting targets (including provisional limits) | Numeric targets remain provisional pending benchmark approval |
| [Cleanup Safety Policy](../security/cleanup-safety-policy.md) | Non-negotiable no-delete/no-elevation/no-symlink-follow boundaries and owner addendum | Applies even to read-only analyzer boundaries; cleanup remains out of scope |
| [ADR-0001](../decisions/ADR-0001-storage-scanning-architecture.md) | Scanning architecture direction and D-11/D-28 addendum | Proposed; ratification pending |
| [ADR-0002](../decisions/ADR-0002-cleanup-safety-model.md) | Cleanup safety model | Proposed; no cleanup implementation is approved |
| [ADR-0003](../decisions/ADR-0003-cache-provider-registry.md) | Provider registry boundaries; cleanup scope deferred | Proposed; not an analyzer contract |
| [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) | Capability-adapter direction and P0 platform validation matrix | Platform validation pending |
| [Feasibility Spike Report](../reports/feasibility-spike-report.md) | Wails v3.1.0 + Go 1.27.5 desktop build/runtime, bindings/events, read-only metadata scan, cancellation, tests/race/vet, 1M-entry benchmark; CONDITIONAL GO / NO-GO | Ubuntu 26.04.1 only; Ubuntu 24.04 unverified; nine binding-generator warnings; missing scale/fan-out/soak/cross-platform coverage |
| Spike source and tests: [`scanner.go`](../../spike/wails-v3-readonly-scanner/GearGeeksSpike/scanner.go), [`stat_linux.go`](../../spike/wails-v3-readonly-scanner/GearGeeksSpike/stat_linux.go), [`scan_service.go`](../../spike/wails-v3-readonly-scanner/GearGeeksSpike/scan_service.go), [`scanner_test.go`](../../spike/wails-v3-readonly-scanner/GearGeeksSpike/scanner_test.go), [`bench_test.go`](../../spike/wails-v3-readonly-scanner/GearGeeksSpike/bench_test.go), [`go.mod`](../../spike/wails-v3-readonly-scanner/GearGeeksSpike/go.mod) | Demonstrates spike behavior: `MaxHardlinkIdentities = 100_000`, `DedupIncomplete`, status values `completed`/`partial`/`cancelled`/`failed`, pending-directory slice, `os.ReadDir`, device-ID-only mount check, one-active-scan service | Spike implementation is not production code |
| Generated bindings: [`models.ts`](../../spike/wails-v3-readonly-scanner/GearGeeksSpike/frontend/bindings/geargeeks.local/spike/models.ts), [`scanservice.ts`](../../spike/wails-v3-readonly-scanner/GearGeeksSpike/frontend/bindings/geargeeks.local/spike/scanservice.ts), [`events/index.ts`](../../spike/wails-v3-readonly-scanner/GearGeeksSpike/frontend/bindings/events/index.ts) | Wails v3.1.0 emits PascalCase model fields, `T[] \| null` for nil slices, numeric method IDs, and event-name constants; generated files must not be edited | Generated code must be regenerated after contract changes |

**Key measured spike facts (do not extrapolate beyond evidence).** The spike environment used Go 1.27.5 via `GOTOOLCHAIN` with `go.mod` declaring `go 1.26.0`, Wails v3.1.0, React 19.3.1, TypeScript 7.1.2, and Tailwind 4.3.5 on Ubuntu 26.04.1. The benchmark reported 1,001,106 entries (1,000,000 files, 1,006 directories, 100 symlinks, approximately 488.85 GiB logical size), warm-run timings of about 628 ms with 4 workers (heap ~2.72–2.73 MiB, RSS ~7.02–7.06 MiB) and about 433 ms with 16 workers (heap ~11.78 MiB, RSS ~17.30 MiB), and cancellation latency of 0.1–0.4 ms. No 1M-directory, huge-fan-out, hardlink-heavy, stalled-consumer, 10×/5M-entry, or soak tests were run. (**Verification Required** for extrapolation; these are spike facts, not production guarantees.)

---

## 3. Existing Decisions That Must Remain Unchanged

These decisions and boundaries are not reopened by this proposal. Where a proposed contract appears to conflict with them, the conflict is surfaced in Section 15 or 16 rather than silently resolved. (**Existing Approved Decision** unless otherwise noted.)

| Decision / boundary | Required invariant | Implication for this proposal |
|---|---|---|
| Read-only analyzer first (SA-1, cleanup policy, readiness) | Scans read metadata only; never open/modify/delete files, never elevate privileges, never invoke cleanup or a privileged helper | Production packages expose metadata operations only; no cleanup package or delete-capable interface is created |
| No arbitrary or recursive deletion (cleanup safety policy; ADR-0002) | No generic delete API, shell deletion command, or recursive removal in this phase | Persistence adapter only writes scan-history records in app-owned storage; it never deletes user filesystem entries |
| No symlink following (SA / safety policy) | Traversal and root validation must not follow symlinks | Use no-follow opens/stats and `RESOLVE_NO_SYMLINKS` where available; reject a symlink root |
| No mount crossing (SA / safety policy) | Traversal stays within the selected mounted filesystem/scope | Mount identity must be checked per entry/directory; same-device bind mounts must not be mistaken for the original mount |
| No telemetry | No network reporting, remote analytics, or hidden upload of scan data | History stays local; no telemetry hooks in contracts |
| No persistent paths/filenames in scan history (D-11) | Scan history must not store raw filesystem paths or filenames | Persist aggregates, timestamps, status/counts, and redacted/non-identifying scope metadata only |
| Rootless operation / no elevation (D-03, safety policy) | Normal-user permissions only; errors are reported honestly | Unreadable directories produce classified partial results, not privilege escalation or silent omission |
| D-04 platform/validation posture | Platform claims require verified evidence; unverified platforms remain unclaimed | Linux is the only measured platform so far; Windows/macOS and Ubuntu 24.04 remain validation gaps |
| D-26 / D-28 / D-30 product directions | Preserve approved scope, safety, and single-instance direction as recorded | No decision-status change; open implementation details are called out rather than declared approved |
| D-31 | Remains open/partial until owner review; spike evidence does not equal production approval | This document proposes resolution options; it does not mark D-31 approved |
| Cleanup/provider scope (ADR-0002/0003, readiness) | Cleanup and provider work remain blocked/deferred; P0 release remains NO-GO | No cleanup types, provider registry implementation, or destructive capability is introduced |
| Documentation-only phase | No source, spike, dependency, version, owner-decision, ADR-status, scaffolding, commit, merge, or PR changes in this task | Only this report is created; implementation begins only after authorization |

---

## 4. Proposed Production Package Architecture

**Classification:** **Engineering Recommendation** for the layout, dependency direction, and no-public-SDK rule; the read-only/no-cleanup/no-Wails-outside-app boundaries restate **Existing Approved Decision** constraints. This is a proposed package plan, not implemented code.

### 4.1 Layout

```text
internal/
  app/                      # desktop composition root, Wails v3 services, DTO/event adaptation
  contracts/                # Wails-facing DTOs and event payloads; no domain/I/O logic
  storage/
    fsmeta/                 # metadata value types/identities; no I/O, no Wails
    scanmodel/              # in-memory result/aggregate models and invariants; no I/O
    analyzer/               # pure aggregation, bounded top-K, threshold/paginated queries
    scan/                   # scan lifecycle, phases/status, cancellation, bounded traversal
    exclusions/             # transient exclusion policy/matching; never persisted paths
    volume/                 # volume/mount enumeration contracts and filesystem usage policy
  platform/
    linuxfs/                # Linux metadata adapter; build-tagged; read-only syscalls only
  history/                  # persistence port (Writer/Reader) and redacted history records
  persistence/
    sqlite/                 # SQLite adapter implementing history port
  logging/                  # local structured diagnostics and redaction rules
  testutil/                 # test-only fakes, fixtures, recording sinks
```

**No public Go SDK in P0.** All production packages stay under `internal/`. The desktop app is the only supported consumer, and freezing exported APIs for third parties before the analyzer contracts are verified would create compatibility debt. A public SDK can be reconsidered later only by an owner decision and a separate compatibility contract. (**Engineering Recommendation**; future public SDK **Deferred**.)

### 4.2 Dependency rules

| Rule | Classification | Rationale |
|---|---|---|
| Only `internal/app` imports Wails v3 runtime/types | **Engineering Recommendation** | Keeps domain, storage, history, and platform packages testable without a GUI and prevents Wails DTO quirks from leaking inward |
| `internal/contracts` contains serializable Wails DTOs/event payloads only; it does not import storage, platform, history, or Wails runtime packages | **Engineering Recommendation** | Keeps binding shapes stable and avoids cyclic transport/domain coupling |
| `internal/storage/scan` depends on `fsmeta`, `scanmodel`, and narrow consumer-owned interfaces; it never imports `platform/*`, `app`, `history`, or `persistence/*` | **Engineering Recommendation** | The composition root chooses the platform adapter and persistence implementation; scanner logic remains testable with fakes |
| `internal/storage/analyzer` depends only on `scanmodel`/`fsmeta` and pure helpers; it does not perform I/O or manage scan lifecycle | **Engineering Recommendation** | Separates deterministic aggregation from traversal/cancellation |
| `internal/platform/linuxfs` imports only `internal/storage/fsmeta` plus the Go standard library and `golang.org/x/sys/unix` (transitive v0.48.0 in the spike graph; promoting it to a direct production dependency requires exact version/dependency review) | **Engineering Recommendation** | Enforces a one-way adapter boundary and makes capability use auditable; no Wails/domain/history imports |
| `internal/history` owns the persistence port and redacted records; `internal/persistence/sqlite` implements it and imports `history` but not `storage/*`, `platform/*`, `contracts`, or Wails | **Engineering Recommendation** | Persistence cannot accidentally store path-bearing runtime models or couple UI transport to database schema |
| No package named or containing `cleanup`, `delete`, `trash`, `quarantine`, or mutation capability is created in the read-only phase | **Existing Approved Decision** | Preserves the read-only analyzer and cleanup NO-GO boundary |
| `testutil` is imported only by `_test.go` files; production code uses consumer-owned fakes at its own test seams | **Engineering Recommendation** | Prevents test helpers from becoming hidden production dependencies |

### 4.3 Proposed dependency direction (non-implemented)

```text
app ──> contracts
 │
 ├──> storage/scan ──> storage/scanmodel, storage/fsmeta, storage/exclusions
 ├──> storage/analyzer ──> storage/scanmodel, storage/fsmeta
 ├──> storage/volume ──> storage/fsmeta
 ├──> history
 ├──> persistence/sqlite ──> history
 ├──> platform/linuxfs ──> storage/fsmeta (+ stdlib, x/sys/unix)
 └──> logging

platform/linuxfs  ✗──> app, contracts, scan, analyzer, history, Wails
storage/*         ✗──> platform/*, persistence/*, Wails
history/sqlite    ✗──> Wails, platform/*, storage/*
```

This graph is a proposal to be enforced with `go list`/dependency checks in CI or tests; no current tooling is claimed to enforce it. (**Verification Required**)

---

## 5. Interface Ownership Matrix

**Classification:** **Engineering Recommendation** for consumer ownership and narrow interfaces; all interfaces are non-implemented proposals. Go's structural typing lets adapters satisfy consumer interfaces without importing the consumer package (except for shared value types). Shared data crosses boundaries through `internal/storage/fsmeta` and `internal/storage/scanmodel` value types.

### 5.1 Ownership matrix

| Interface / contract | Declared in (consumer) | Implemented by | Inputs/outputs | Rules and classification |
|---|---|---|---|---|
| `MetadataSource` / `EntryReader` | `internal/storage/scan` | `internal/platform/linuxfs` (future other platform adapters) | `fsmeta` root/dir handles, entry batches, stat metadata, errors | Must be read-only, no-follow, mount-bounded; platform adapter reports capability/error classification; **Engineering Recommendation** |
| `VolumeSource` | `internal/storage/volume` | `internal/platform/linuxfs` | `fsmeta.VolumeInfo`, mount identity, filesystem usage | Filesystem-level usage is reported separately from traversal totals; mount identity capability exposed; **Engineering Recommendation** |
| `EntrySink` / `AggregateSink` | `internal/storage/scan` (consumer) | `internal/storage/analyzer` accumulator | Batches of `scanmodel.Entry`, finalize/query result | Lets scan own traversal/lifecycle while analyzer remains pure; no I/O in sink; **Engineering Recommendation** |
| `HistoryWriter` | `internal/history` | `internal/persistence/sqlite` | Redacted `history.Record` values | Records aggregate/count/status/timestamps/non-identifying scope metadata only; **Engineering Recommendation** subject to D-11 redaction verification |
| `HistoryReader` | `internal/history` | `internal/persistence/sqlite` | Query IDs/filters → redacted `history.Record` | Read-only query API for history UI; no raw paths/filenames; **Engineering Recommendation** |
| `EventSink` / `ProgressSink` | `internal/storage/scan` (or app adapter implementing it) | `internal/app` Wails event adapter | Coalesced progress/terminal events derived from authoritative session snapshot | Semantic sequencing/terminal guarantee belongs to scan/app contract; Wails emission mechanics stay in app; **Engineering Recommendation** |
| `DiagnosticSink` | `internal/logging` | `internal/app`/configured local sink | Structured, redacted log events | No telemetry; local-only diagnostics; no raw path in persisted history; **Engineering Recommendation** |
| Wails service methods | `internal/app` | Wails v3 binding generator consumes exported methods | JSON-serializable `contracts` DTOs | Only app exposes Wails-bound methods; generated TS is never edited; **Engineering Recommendation** |
| Persistence records | `internal/history` | `internal/persistence/sqlite` internally | Versioned schema rows | No dependency on DTOs; schema migration path required; **Engineering Recommendation** |

### 5.2 Boundary rules

- **Consumer owns the interface; adapter supplies the implementation.** For example, `scan` declares the narrow metadata-reading interface it needs using `fsmeta` types; `linuxfs` exposes matching methods without importing `scan`. The composition root in `app` wires the concrete adapter. (**Engineering Recommendation**)
- **Shared value types live once.** `fsmeta` owns identifiers and metadata value types; `scanmodel` owns result/aggregate types; neither owns I/O, Wails, SQL, or cleanup semantics. (**Engineering Recommendation**)
- **No interface exposes an arbitrary path mutation or delete operation.** Interfaces are metadata-read/query/history-write only; a future cleanup design would require separate ADRs, safety contracts, and owner approval. (**Existing Approved Decision**)
- **Narrow interfaces over one broad filesystem interface.** Separate metadata traversal, volume enumeration, and filesystem-usage reads so platform capability gaps (mount IDs, openat2, inode identity) can be represented explicitly rather than hidden behind best-effort calls. (**Engineering Recommendation**)
- **No interface boundary is assumed stable until contract tests and platform validation pass.** These signatures are design proposals for the next engineering phase. (**Verification Required**)

### 5.3 Illustrative non-implemented contract sketch

The following Go snippet is a **non-implemented proposal** illustrating ownership; it is not compiled production code.

```go
// PROPOSED ONLY — not implemented, not production-rated.
package fsmeta

type FileIdentity struct {
    VolumeID uint64 // opaque platform filesystem/volume identifier
    FileID   uint64 // inode/file identifier within VolumeID
    Links    uint64 // link count when available; 0 when unknown
}

type Entry struct {
    Identity FileIdentity
    Size     int64
    Kind     EntryKind
    ModTime  int64 // Unix nanoseconds; UI formatting is a transport concern
    MountID  uint64 // opaque mount identity; 0 means unavailable
}

// Declared by the consumer (storage/scan), satisfied structurally by platform/linuxfs.
type metadataSource interface {
    OpenRoot(ctx context.Context, root fsmeta.RootRequest) (fsmeta.RootHandle, error)
    ReadEntries(ctx context.Context, dir fsmeta.DirHandle, emit func([]fsmeta.Entry) error) error
    Close() error
}
```

The exact handle representation and batching signature must be validated for allocation bounds and `openat2`/directory-fd safety before implementation. (**Verification Required**)

---

## 6. Persistence Port and SQLite Adapter

**Classification:** **Engineering Recommendation** for port ownership, record shape, and transaction boundaries; D-11's prohibition on persistent paths/filenames is an **Existing Approved Decision**. SQLite driver/version selection is **Deferred** to a separate dependency review; no dependency is added by this proposal.

### 6.1 Port ownership and boundary

`internal/history` owns the persistence port and the redacted record model. `internal/persistence/sqlite` is one adapter. The port is intentionally narrower than a general database abstraction and contains no scan, Wails, platform, or filesystem I/O types.

**Refinement to the Section 4 graph:** `history` may import the pure `scanmodel` value package for canonical status/dedup/error-class enums if the owner accepts `scanmodel` as the shared domain vocabulary. It must not import `scan` (orchestration), `platform/*`, `contracts`, or Wails. Mapping between runtime snapshots and persisted records occurs in `app` or a small history mapper, not inside the scanner.

```go
// PROPOSED ONLY — not implemented.
package history

type Writer interface {
    SaveCompleted(ctx context.Context, rec Record) error
}

type Reader interface {
    Get(ctx context.Context, scanID string) (Record, bool, error)
    List(ctx context.Context, query ListQuery) ([]Record, error)
}
```

`SaveCompleted` is deliberately named for terminal writes: progress is not persisted per entry, and a scan that never reaches a terminal state must not leave a misleading completed record. If crash/interruption markers are later desired, they need a separate explicit state and migration review. (**Engineering Recommendation**)

### 6.2 Allowed and prohibited persisted fields

| Field group | Allowed in history? | Proposed contents and classification |
|---|---|---|
| Scan identity and schema | Yes | Opaque scan ID, schema version, timestamps (UTC), app/contract version; **Engineering Recommendation** |
| Terminal result semantics | Yes | Standalone status, elapsed duration, phase-at-end or failure code, cancellation flag, partial-result indicator; **Engineering Recommendation** |
| Aggregate totals | Yes | Entry counts, logical bytes, directory count, file count, symlink-skip count, mount-skip count, dedup state and approximate-total flag; **Engineering Recommendation** |
| Error diagnostics | Yes, counts only | Counts per error class and operation; aggregate counts are non-identifying; **Engineering Recommendation** subject to D-11 verification |
| Scope metadata | Restricted | Coarse allowlisted `scope_class` (for example `volume-root`, `user-selected-directory`) and non-identifying volume/filesystem class if needed; no path, basename, filename, mount point, or user-supplied label; **Engineering Recommendation** / **Owner Decision Required** on exact allowed enum |
| File-type distribution | Restricted | Coarse, product-approved non-identifying bucket totals only; default proposal is to omit detailed extensions from persisted history; **Owner Decision Required** if extensions are desired |
| Paths, filenames, root path, top-file/top-directory lists, error samples, free-text OS messages | **No** | Prohibited by D-11 and irrelevant for history summaries; **Existing Approved Decision** |
| Full scan results / treemap payloads | **No** | Ephemeral runtime data; only aggregates may persist; **Engineering Recommendation** |

D-11 conformance must be tested at the adapter boundary with sentinel paths/filenames that fail the test if they appear in any persisted row, WAL content, or exported query result. (**Verification Required**)

### 6.3 SQLite adapter proposal

- **Schema ownership and migrations:** `persistence/sqlite` owns an explicit versioned schema and forward-only migrations tracked with `PRAGMA user_version` (or an equivalent version table). No automatic destructive migration is proposed. Migration tests and backup compatibility checks are required before release. (**Engineering Recommendation**; **Verification Required**)
- **Connection and durability:** use a single writer connection with bounded busy timeout and WAL mode, or an equivalent serialized-writer policy validated on the target platforms; scan results are written once at terminal state in a transaction. Concurrent readers must not block scan completion indefinitely, and SQLite busy/error results must be returned as a distinct persistence error rather than changing scan status. (**Engineering Recommendation**; **Verification Required**)
- **Atomic terminal write:** the completion record, aggregate counters, and error class counts are inserted/updated in one transaction. A conflict or failed write is reported to the app; it does not turn a completed scan into a scan failure. The user may rescan or retry history persistence under a separate error surface. (**Engineering Recommendation**)
- **Location:** the database lives in an app-owned per-user application-data location chosen by the desktop composition/platform layer, not in a scanned scope. This is the app's persistence location, not scan-history content, so D-11's record prohibition remains intact. (**Engineering Recommendation**)
- **No arbitrary SQL or filesystem access through the port:** `history.Writer`/`Reader` expose typed operations only; no generic query string, file path, or table-name argument crosses the interface. (**Engineering Recommendation**)
- **Driver choice:** select a SQLite driver only after license, CGO/cross-compilation, packaging, and security review. This report does not approve a specific Go SQLite module, version, or build mode. (**Deferred**; dependency review required)

### 6.4 Persistence failure semantics

Persistence failures are reported on a separate error path (`history_write_failed` / storage layer error) and do not alter an already finalized in-memory scan snapshot. History availability must never be required to view the current live scan. The UI can display a non-blocking "history could not be saved" message. (**Engineering Recommendation**)

---

## 7. Error Taxonomy

**Classification:** **Engineering Recommendation** for the taxonomy and redaction rules; the no-elevation, no-symlink-follow, no-mount-crossing, and D-11 persistence constraints are **Existing Approved Decision** boundaries. No error types are implemented here.

### 7.1 Three layers of errors

| Layer | Examples | Presentation and effect | Classification |
|---|---|---|---|
| Validation / request errors | Invalid root, relative/unclean path, root is symlink, root is not a directory, invalid options, unsupported local operation | Reject before starting; no scan history record; typed request error to caller | **Engineering Recommendation** |
| Recoverable traversal errors | Permission denied, entry vanished during scan, I/O error reading one directory, unsupported metadata capability on a subtree | Count by class; retain bounded local samples; may produce `partial`; continue when safe | **Engineering Recommendation** |
| Fatal scan errors | Source/root cannot be opened, unrecoverable invariant failure, panic containment/internal defect, cancellation requested by service shutdown | Terminal `failed` (unless cancellation semantics apply); retain only trustworthy partial metrics if explicitly marked non-authoritative | **Engineering Recommendation** |
| Cancellation / intentional skips | User cancellation; symlink encountered; mount boundary reached; exclusion matched | Not errors: cancellation is `cancelled`; skips have their own counters/reasons and do not inflate error counts | **Engineering Recommendation** |
| Persistence/transport errors | SQLite write failure, bindings/event delivery failure | Reported separately; must not rewrite a terminal scan status | **Engineering Recommendation** |

### 7.2 Canonical error classes and operations

```go
// PROPOSED ONLY — not implemented.
type ErrorClass string

const (
    ErrClassInvalidRequest     ErrorClass = "invalid_request"
    ErrClassPermissionDenied   ErrorClass = "permission_denied"
    ErrClassNotFound           ErrorClass = "not_found"
    ErrClassIO                 ErrorClass = "io"
    ErrClassUnsupported        ErrorClass = "unsupported"
    ErrClassResourceLimit      ErrorClass = "resource_limit"
    ErrClassInternal           ErrorClass = "internal"
)

type ErrorOp string

const (
    OpValidateRoot ErrorOp = "validate_root"
    OpOpenDir      ErrorOp = "open_dir"
    OpReadDir      ErrorOp = "read_dir"
    OpStatEntry    ErrorOp = "stat_entry"
    OpVolumeInfo   ErrorOp = "volume_info"
    OpFinalize     ErrorOp = "finalize"
)
```

Additional classes must be added only with a contract/version update and tests; unknown platform errors map to `io` or `internal` with an explicit fallback, never an untyped free-form category. `ErrClassResourceLimit` is reserved for a real imposed bound (for example an explicit entry/byte limit if added later) and is not used for normal queue backpressure, which should pause producers rather than emit errors. (**Engineering Recommendation**)

### 7.3 Structured error sample and redaction

`ScanErrorSample` is **ephemeral runtime data**, allowed only for the local user's current scan view, and never persisted or logged to history.

```go
// PROPOSED ONLY — not implemented.
type ErrorSample struct {
    Class   ErrorClass
    Op      ErrorOp
    Path    string // local-only display context; never persisted
    Message string // stable, sanitized user-facing message
}
```

Rules:

- `Path` is explicit local display context and is never copied into history, telemetry, or remote output. (**Existing Approved Decision** for no telemetry/history paths; **Engineering Recommendation** for DTO shape)
- `Message` is a stable sanitized message derived from an allowlisted mapping, not the raw text of an OS/path-bearing error. Raw `err.Error()` must not be forwarded directly because it can include paths, usernames, or platform-specific detail. Local diagnostics may log a redacted detail under the logging policy, never history. (**Engineering Recommendation**)
- Error class counts are complete and unbounded in count (aggregate integers), while samples are bounded. Retain the spike's `MaxErrorSamples = 100` as the initial proposal; final value is subject to verification and UI needs. (**Engineering Recommendation**; **Verification Required**)
- Sample ordering is deterministic by first occurrence (or a documented stable rule) so repeated scans and tests are comparable. (**Engineering Recommendation**)
- Error aggregation saturates safely: use checked addition/overflow guards for byte and count totals; overflow marks the result approximate/failed rather than wrapping. (**Engineering Recommendation**)

### 7.4 Fatal versus partial decisions

- A permission/I/O error on a child directory or entry is recoverable: record class/operation, continue scanning other readable branches, and produce `partial` with the affected metrics marked incomplete. (**Engineering Recommendation**)
- Failure to validate or open the selected root, or inability to establish a safe root/mount boundary, is fatal before traversal (`failed` for a started scan; validation error before a scan exists). (**Engineering Recommendation**)
- Symlinks and mount-boundary skips are intentional scope behavior: track separate skip counters/reasons. They do not produce `permission_denied`/`io` errors and do not by themselves make a scan `partial`; inability to determine mount identity when required is different and must be classified/flagged. (**Engineering Recommendation**; mount policy tied to Section 12)
- Panics in traversal workers must be contained at the service boundary, cancel the scan, and surface `failed` with an internal-error code; partial results must not be presented as complete. (**Engineering Recommendation**)

---

## 8. Scan Status and Phase Contract

**Classification:** **Engineering Recommendation** for the reconciled vocabulary and state machine; the specification's user-visible status requirements and the spike's one-active-scan model are **Existing Approved Decision** evidence, while this proposal resolves spelling and transition details. No runtime implementation is approved.

### 8.1 Reconciled status vocabulary

Use the specification's terminal success term **`complete`**, not the spike's `completed`. Keep the other terminal terms `partial`, `cancelled`, and `failed`, and add explicit non-terminal statuses `idle`, `running`, and `cancelling`.

| Status | Terminal? | Meaning | Classification |
|---|---|---|---|
| `idle` | No | No active scan and no applicable in-progress session snapshot | **Engineering Recommendation** |
| `running` | No | Scan is active and has not been asked to cancel | **Engineering Recommendation** |
| `cancelling` | No | Cancellation requested; workers are unwinding and before final snapshot commit | **Engineering Recommendation** |
| `complete` | Yes | Traversal finished within the defined scope, required accounting succeeded, and no recoverable errors/unsupported required identity made totals incomplete | **Engineering Recommendation** |
| `partial` | Yes | Traversal ended but results are incomplete or accounting is degraded (recoverable read errors, required aggregation skipped, or dedup accounting capped/unavailable when it can affect totals) | **Engineering Recommendation**; dedup impact **Owner Decision Required** |
| `cancelled` | Yes | Cancellation was honored; retained results are explicitly partial/incomplete | **Engineering Recommendation** |
| `failed` | Yes | Scan could not produce trustworthy results because of a fatal validation/source/internal error | **Engineering Recommendation** |

The spike's `completed` string must not be carried into production DTOs or persistence. Any compatibility shim for spike artifacts is out of scope because the spike is not production data. (**Engineering Recommendation**)

### 8.2 Phase vocabulary

Use the spike's four phases, which are compatible with the read-only metadata analyzer:

1. `discovery` — validate/open the root, establish mount identity and volume metadata, and begin bounded directory discovery.
2. `analysis` — read directory entries and metadata, apply exclusions/mount/symlink rules, and feed aggregates.
3. `aggregation` — finalize counts, totals, file-type distribution, hard-link accounting, and bounded query structures.
4. `finalized` — immutable terminal snapshot published; no further phase changes.

**Hashing/duplicate detection is not included in this phase contract.** The specification addendum mentions hashing/duplicate detection while SA-21 forbids opening file contents and Section 2 places duplicate detection out of scope. This proposal defers hashing and emits no hashing phase; the contradiction requires owner resolution before any change. (**Engineering Recommendation**; **Owner Decision Required**)

### 8.3 Transition rules

| From | Event | To | Rules | Classification |
|---|---|---|---|---|
| `idle` / no session | Start accepted | `running` in `discovery` | Validate options/root first; create scan ID; reject concurrent start under one-active-scan policy | **Engineering Recommendation** |
| `running` (any phase) | Phase milestone | Same status, next phase | Phases strictly progress `discovery` → `analysis` → `aggregation`; no skipped/backward phases; progress events coalesced while authoritative snapshot is queried separately | **Engineering Recommendation** |
| `running` (any phase) | Recoverable errors only | Stay `running` | Increment class counts/samples; terminal status becomes `partial` at finalization | **Engineering Recommendation** |
| `running` (any phase) | Cancel requested | `cancelling` (same phase) | Idempotent; cooperative cancellation; terminal snapshot produced once | **Engineering Recommendation** |
| `cancelling` | Workers stopped | `cancelled` in `finalized` | Retain only results collected before stop; mark incomplete; terminal event emitted once | **Engineering Recommendation** |
| `running` | Fatal error | `failed` in `finalized` | Do not publish untrustworthy totals as complete; emit terminal event once | **Engineering Recommendation** |
| `running` / `cancelling` | Finalization succeeds | `complete` or `partial` in `finalized` | Terminal status chosen by precedence below; snapshot becomes immutable | **Engineering Recommendation** |
| Any terminal | Further cancel/status calls | No change | Cancel is safe/idempotent; `GetScanStatus` returns authoritative immutable snapshot; no second terminal event | **Engineering Recommendation** |

**Terminal status precedence:** fatal failure → `failed`; otherwise honored cancellation → `cancelled`; otherwise degraded/incomplete accounting or recoverable errors → `partial`; otherwise `complete`. Arm's-length skips (symlinks, mount boundaries, exclusions) are expected policy and do not alone force `partial`; inability to apply a required safety check or loss of required accounting does. (**Engineering Recommendation**; hard-link degradation remains **Owner Decision Required**)

**Single-active-scan:** service-level one-active-scan enforcement remains the baseline; a second start is rejected while another scan is active. This is distinct from D-30's OS-level application single-instance lock, whose scope and implementation still need owner confirmation; this proposal does not mark D-30 implemented. (**Engineering Recommendation**; D-30 scope **Owner Decision Required**)

### 8.4 Event and snapshot authority

- `GetScanStatus` (or the final production equivalent) returns the authoritative snapshot for a scan ID; events are hints/updates and may be coalesced. A missed event must be recoverable by re-querying the snapshot. (**Engineering Recommendation**)
- Progress events are coalesced (the spike's 50 ms interval is evidence, not a production guarantee) and include scan ID, monotonic event sequence, status, phase, and bounded progress counters. Terminal events are emitted exactly once per scan and include the terminal snapshot or a reference to it. (**Engineering Recommendation**; cadence **Verification Required**)
- Event sequence must never move backward or reuse IDs across scans; the app adapter owns Wails emission while the scan service owns semantic ordering/terminal-once guarantees. (**Engineering Recommendation**)
- Terminal snapshot is immutable after publication; any later history persistence failure has its own error channel. (**Engineering Recommendation**)

---

## 9. DTO and Wails Binding Contract

**Classification:** **Engineering Recommendation** for transport DTOs, generation, nullability, and query semantics; the requirement that Wails-generated files are treated as generated artifacts and that no paths/filenames enter persistent history is **Existing Approved Decision** / **Verification Required** as stated. The schema-source-of-truth interpretation is **Owner Decision Required** because the owner direction says JSON Schema “where practical” while Wails v3 generates TypeScript from Go DTOs.

### 9.1 Source of truth and generated artifacts

1. **Go DTOs in `internal/contracts` are the source of truth for the Wails desktop RPC/event boundary.** Wails v3.1.0 generates TypeScript from exported Go types/methods. The generated `models.ts`, service binding file, and `events/index.ts` must be regenerated, never hand-edited. (**Engineering Recommendation**; consistent with spike evidence)
2. **JSON Schema is not used as a competing source of truth for Wails-generated desktop bindings.** Use versioned JSON Schema only for standalone persisted/exported JSON contracts if such contracts are later approved and where a language-neutral schema is practical. If both exist, schema/Go contract tests are required; drift is a release blocker. (**Engineering Recommendation**; interpretation of the owner’s “where practical” direction requires confirmation — **Owner Decision Required**)
3. **DTOs contain no runtime handles, interfaces, `context.Context`, `time.Time` implementation details beyond serializable values, or domain objects.** Every wire type is declarative, JSON-serializable, and constructed by mapping from `scanmodel`/`history` domain values; no Wails annotations or binding concerns leak into domain packages. (**Engineering Recommendation**)
4. **Contract versioning:** include an explicit contract/schema version in persisted history records and in any exported contract. The desktop app bundles frontend and backend together, but generation tests must fail if method signatures, DTO fields, event names, or required enum values drift unexpectedly. (**Engineering Recommendation**; exact version placement **Verification Required**)

### 9.2 Live DTOs versus history DTOs

- **Never reuse one DTO for both live scan results and persisted history.** Live `ScanSnapshot` / error samples may contain local-only paths for the user's current session; `HistoryRecord` contains only the Section 6 allowlisted redacted fields. Separate Go types prevent accidental path persistence. (**Engineering Recommendation**; D-11 restriction **Existing Approved Decision**)
- Live DTO may include `RootPath` or error sample `Path` for current-session display, clearly documented as local-only/ephemeral. Mapping to history must drop all path-bearing fields and error samples. (**Engineering Recommendation**)
- **No telemetry fields** such as machine identifiers, usernames, hostnames, or remote correlation IDs are added. Opaque scan IDs are random/local and not tied to filesystem paths. (**Existing Approved Decision** for no telemetry; **Engineering Recommendation** for ID generation)

### 9.3 Nullability, collections, and JS numeric safety

Spike bindings emitted Go struct fields with PascalCase names, `T[] | null` for nullable/nil slices, and `string` timestamps. Production contract rules:

| Concern | Proposed contract | Classification |
|---|---|---|
| Slices | Go constructors always initialize non-nil slices (`make([]T, 0)`); generated TypeScript may still be typed `T[] \| null`. Frontend transport adapter normalizes `null` to `[]`; no hand edits to generated files. Tests cover empty and populated results. | **Engineering Recommendation**; **Verification Required** |
| Maps | Avoid arbitrary string-keyed maps on the Wails wire boundary; use arrays of `{Class, Count}` or ordered key/count records as the spike did, because generated JS maps/objects and serialization behavior are less stable. | **Engineering Recommendation** |
| Timestamps | Use explicit UTC RFC 3339 strings for wire/persisted timestamps (or one documented integer epoch representation); do not expose Go `time.Time` internal shape implicitly. | **Engineering Recommendation** |
| Sizes/counts | JSON numbers are IEEE-754 doubles in JavaScript; integers above `2^53 - 1` lose precision. Set a documented safe-integer gate (`MaxSafeInteger = 9007199254740991`), use checked arithmetic, and mark totals approximate or reject impossible values rather than silently wrapping. If larger values become realistic, migrate the wire type to decimal strings under a contract version. | **Engineering Recommendation**; limit validation **Verification Required** |
| Enums | Prefer explicit string enums/constants on the wire (`complete`, `partial`, etc.) and validate unexpected values at the frontend boundary; do not depend on Go numeric iota ordering. | **Engineering Recommendation** |
| Booleans/counts | Booleans are explicit; counters are non-negative; zero is distinguishable from “unavailable” via a separate nullable/capability field, not magic negative values. | **Engineering Recommendation** |

### 9.4 Method and event surface

The production Wails-bound surface should expose the minimum authoritative operations and query results rather than leaking scanner internals:

| Surface | Proposed shape | Notes | Classification |
|---|---|---|---|
| `StartScan(options)` | Returns accepted scan snapshot with scan ID and initial status/phase, or a typed validation error | Rejects a concurrent active scan under the one-active-scan rule; options exclude persistence paths and mutation flags | **Engineering Recommendation** |
| `GetScanStatus(scanID)` | Returns authoritative immutable/current snapshot | Safe to poll/recover after missed events; explicit scan ID avoids ambiguous “latest” behavior | **Engineering Recommendation** |
| `CancelScan(scanID)` | Idempotent cooperative cancellation; returns authoritative snapshot | Safe after terminal state; does not delete results | **Engineering Recommendation** |
| `ListLargestFiles(scanID, query)` | Query with `minSizeBytes`, cursor/pagination, bounded `limit`; response includes items and `moreAvailable`/truncated indicator | Replaces the spike's scan-time `TopN` option; sizes are over the bounded retained candidate set and truncation must be explicit | **Engineering Recommendation**; retained capacity **Verification Required** |
| `GetFileTypeDistribution(scanID, ...)` | Aggregated count/bytes buckets with non-identifying categories; optional filter/paging if needed | No raw filenames/paths; live only unless history aggregation is owner-approved | **Engineering Recommendation** |
| History list/get | Redacted history records and counts; query by opaque scan ID/time range/status only | No scope path filter, no filename search, no sample paths | **Engineering Recommendation**; persisted scope fields subject to Section 6 approval |
| Events `scan:progress`, `scan:terminal` | Progress is coalesced; terminal exactly once; payload includes `ScanID`, monotonic `Sequence`, `Status`, `Phase` | Event names remain constants generated by Wails; don't construct literal event names ad hoc in UI code | **Engineering Recommendation** |

**Scan options versus query parameters.** Production `StartScan` options should contain only traversal behavior that affects the scan itself (for example bounded concurrency and exclusion selections); presentation thresholds and pagination belong to query calls. The spike's `ScanOptions.TopN` is not endorsed as a production field. The spike's `MaxScanTopN = 100`/`DefaultScanTopN = 10` are evidence of a bounded candidate-set pattern, not final product limits. (**Engineering Recommendation**; final limits **Verification Required**)

### 9.5 Binding regeneration and generated-code guardrails

- Generated TypeScript files carry “do not edit” headers and must remain untouched in review; regenerate from a clean build and fail CI if checked-in generated output differs from freshly generated output. (**Engineering Recommendation**; **Verification Required**)
- Binding generation warnings (the spike observed 9 warnings from the Go 1.26 parser encountering Go 1.27 standard-library source during generation) must be captured, triaged, and either eliminated or explicitly allowlisted with a tracked owner/version before release. Suppressing warnings silently is not acceptable. (**Verification Required**)
- Method IDs such as `$Call.ByID(1055235403, scanID)` are generator artifacts; frontend code calls generated wrappers rather than hard-coding numeric IDs. Regeneration must be reviewed for unexpected ID/module changes even if source contracts are unchanged. (**Engineering Recommendation**)
- Source-map/runtime module paths (`geargeeks.local/spike`) are spike-specific; production module/binding namespaces are set once in the actual module layout and then treated as generated contract paths. No spike path is promised for production. (**Engineering Recommendation**)

---

## 10. Go/Wails Compatibility Matrix

**Classification:** Measured rows are evidence from the spike (**Verification Required** for production claims); version pins and upgrade policy are **Engineering Recommendation**; the Go 1.26 minimum/1.27 development direction is an **Existing Approved Decision** in principle with validation still pending. No newer version is claimed compatible without evidence.

| Component | Spike evidence | Proposed production rule | Status / classification |
|---|---|---|---|
| Go toolchain | `go.mod` declares `go 1.26.0`; spike ran with Go 1.27.5 via `GOTOOLCHAIN` | Keep Go 1.26 as module minimum; build/test with pinned Go 1.27.x patch in CI. Explicitly verify actual Go 1.26 build/test compatibility before claiming it; pin the exact patch in CI/toolchain files. | **Existing Approved Decision** (in principle); Go 1.26/1.27 matrix **Verification Required** |
| Wails v3 | v3.1.0 desktop build/runtime, bindings, events, and tests/runtime exercised on Ubuntu 26.04.1 | Pin Wails v3.1.0 or a later owner-approved patch only after regeneration, runtime, packaging, and race test evidence; do not float versions. | **Engineering Recommendation**; evidence limited to v3.1.0 on one OS — **Verification Required** |
| Binding generator | Wails v3.1.0 generated `models.ts`, `scanservice.ts`, `events/index.ts`; 9 warnings from Go 1.26 parser vs Go 1.27 stdlib | Regenerate deterministically; triage warnings to zero or tracked allowlist; test nullability, method IDs, enum names, event constants, and module paths. | **Verification Required** |
| Frontend runtime | React 19.3.1, TypeScript 7.1.2, Tailwind 4.3.5 measured in spike | Keep exact versions under lockfile for the first production contract phase; upgrades require regeneration/build/runtime tests. | **Engineering Recommendation**; production compatibility **Verification Required** |
| Linux OS | Ubuntu 26.04.1 only | Declare only verified Linux distribution(s)/kernel(s) as claimed; Ubuntu 24.04 remains unverified until tested. | **Verification Required**; claimed platform scope **Owner Decision Required** |
| Linux CPU architecture | Spike ran on the single test environment; no multi-architecture evidence is recorded | Verify x86_64/arm64 (and any other claimed architecture) builds, syscalls, and packaging before claiming support. | **Verification Required** |
| Linux filesystem/features | Spike used device-ID-only mount checks and `os.ReadDir`; no cross-filesystem capability matrix | Verify statx mount ID, openat2, bind mounts, overlay/container filesystems, symlinks, hard links, unreadable directories, and appended/deleted entries on each claimed filesystem. | **Verification Required** |
| Windows | Not tested | No compatibility or capability claim; platform adapter, path semantics, reparse points, file IDs, and Wails runtime behavior are deferred. | **Deferred**; no support claim |
| macOS | Not tested | No compatibility or capability claim; APFS/mount/file-ID and Wails runtime behavior are deferred. | **Deferred**; no support claim |
| Network/virtual filesystems | Not tested | Do not claim support; define behavior (skip/unsupported/fail-closed) after platform capability tests. | **Deferred** / **Verification Required** |
| SQLite driver | Not selected or tested in spike | Choose only through dependency/license/packaging review; test concurrent access, crash recovery, and migration on every claimed OS. | **Deferred**; dependency review required |
| Wails runtime packaging | Spike desktop build/runtime verified; no production installer/updater/signing evidence is claimed | Packaging, signing, auto-update, and distribution compatibility are outside this contract phase. | **Deferred** |

**Compatibility gate:** A platform/version combination is “supported” only when the exact pinned Go/Wails/frontend versions have passed the contract, lifecycle, safety, and performance test gates on that OS/filesystem. The spike establishes feasibility on Ubuntu 26.04.1 only; it does not establish a universal Go/Wails compatibility guarantee. (**Verification Required**)

---

## 11. Hard-Link Strategy

**Classification:** **Engineering Recommendation** for in-memory identity accounting and explicit dedup state; accepting a capped/approximate result is **Owner Decision Required** because it changes the product's accuracy guarantee. D-11's no-persistent-path/filename boundary and read-only metadata-only constraint remain **Existing Approved Decisions**.

### 11.1 Problem observed in the spike

The spike used `MaxHardlinkIdentities = 100_000` and a `DedupIncomplete` flag. It did not expose a first-class dedup state, and when the cap was exceeded it continued counting without deduplicating, so totals could be over-counted while the reason was only implicit. The spike also verified `TestScanHardLinksCountedOnce`, but not a hardlink-heavy or cap-exceeded workload. (**Verification Required** for production behavior; spike implementation is not production code.)

### 11.2 Proposed accounting contract

- **Identity:** identify files by a filesystem-scoped pair `(VolumeID, FileID)` equivalent to `(st_dev, st_ino)` on Linux/Unix, using the platform adapter's opaque `fsmeta.FileIdentity`. Do not use path, filename, mount ID alone, or a content hash. (**Engineering Recommendation**)
- **Metadata-only:** hard-link deduplication uses link count and file identity from stat metadata; it never opens file contents and is distinct from content-duplicate detection (which remains out of scope per SA-21/Section 2 unless the owner resolves the conflicting addendum). (**Existing Approved Decision** for metadata-only/duplicate scope; **Engineering Recommendation** for identity)
- **When to track:** record an identity only when the entry is a regular file and `nlink > 1`; regular files with `nlink == 1` need no identity-table entry. If `nlink` is zero/unavailable, the adapter reports `IdentityUnavailable` rather than assuming one. Track directory/other entries without hard-link dedup. (**Engineering Recommendation**)
- **Deterministic aggregate model:** maintain both:
  - **apparent** logical bytes — sum of each directory entry's reported `Size` (hard-linked entries appear under each path, matching what a per-directory listing shows); and
  - **deduplicated** logical bytes — each `(VolumeID, FileID)` counted once for the whole scan, plus `HardlinkSavingsBytes = apparent - deduplicated` (when exact).
  
  Per-directory totals use apparent size with a shared-file indicator; the scan summary reports both apparent and deduplicated values. This avoids nondeterministic “which worker saw the inode first” directory attribution while making global accounting honest. (**Engineering Recommendation**; UI labeling **Verification Required**)
- **Top files and duplicate paths:** largest-file results identify shared entries as linked entries; they do not silently suppress alternate paths. Query totals must state whether they use apparent or deduplicated accounting. (**Engineering Recommendation**)

### 11.3 Dedup state and cap behavior

```go
// PROPOSED ONLY — not implemented.
type DedupState string

const (
    DedupExact       DedupState = "exact"       // all multi-link identities encountered were tracked
    DedupCapped      DedupState = "capped"      // in-memory identity cap reached; later links may be over-counted
    DedupUnsupported DedupState = "unsupported" // platform lacks stable file identity/link-count support
    DedupUnavailable DedupState = "unavailable" // identity/link metadata could not be read for some entries
)
```

| State | Accounting semantics | Terminal status proposal |
|---|---|---|
| `exact` | All encountered multi-link files accounted once; apparent and deduplicated totals are exact for observed metadata | `complete` if no other degradation |
| `capped` | Identity table hit its cap; later linked entries are still counted for apparent bytes but may be counted more than once in deduplicated totals; totals are a conservative upper bound for shared files | `partial` with explicit `dedup_state = capped` and approximate indicator; **Owner Decision Required** on accepting this outcome |
| `unsupported` | Platform capability cannot provide stable identity/link metadata | `partial` or explicit unsupported capability refusal; **Owner Decision Required** for fallback policy |
| `unavailable` | Partial metadata failures prevented dedup for affected entries | `partial` with error counts; **Engineering Recommendation** |

The initial in-memory identity cap may retain the spike's **100,000** as a benchmarked starting point, but the final cap must be derived from memory gates and measured against hardlink-heavy workloads. When the cap is reached, continue traversal conservatively, record the cap event once, set `DedupState = capped`, and never pretend the totals are exact. Do not spill paths or identities into persistent history; any future spill/bounded external structure is a separate design requiring verification and must still preserve D-11 for history. (**Engineering Recommendation**; cap value **Verification Required**; accepting over-count/partial result **Owner Decision Required**)

### 11.4 Edge conditions and test obligations

- Same inode accessible through two bind mounts: mount-boundary policy prevents crossing into the second mount; if bind mounts are compared, mount identity (Section 12), not inode identity alone, controls traversal. (**Engineering Recommendation**)
- Files replaced/deleted/linked concurrently during a read-only scan: metadata may be inconsistent; record vanished/permission errors and classify the scan accordingly. Do not attempt to lock or mutate the scanned filesystem. (**Engineering Recommendation**; verification **Verification Required**)
- Overlay/container/network filesystems may report unstable or duplicated device/inode values; capability must be tested before claiming exact dedup. (**Verification Required**)
- Required tests: single/multiple hard links in same and different directories, cap boundary (exactly at, one over), `nlink` unknown/identity unavailable, concurrent removal, cross-filesystem identity collision, and memory boundedness at cap. (**Verification Required**)

---

## 12. Mount Identity Strategy

**Classification:** **Engineering Recommendation** for Linux implementation direction and fail-closed safety semantics; no-mount-crossing is an **Existing Approved Decision**. Kernel/filesystem behavior and fallback behavior remain **Verification Required**; unsupported-platform policy remains **Owner Decision Required**.

### 12.1 Why device-ID-only is insufficient

The spike checked mount crossing using device ID (`st_dev`) only. That misses same-device bind mounts and similar mounts where path traversal crosses a mount point without changing the device number. A mount-aware identity is therefore required for the “no mount crossing” safety boundary. (**Engineering Recommendation**; safety boundary **Existing Approved Decision**)

### 12.2 Linux mechanism

For Linux, the proposed production adapter uses descriptor-relative traversal and mount-aware validation:

1. **Root validation without symlink following:** open the selected root with `openat2` using `RESOLVE_NO_SYMLINKS` (and reject empty/invalid/relative input after explicit normalization rules), requiring a directory file descriptor. Use `O_NOFOLLOW`/component checks as defense in depth; do not validate by `EvalSymlinks` and then scan by path. (**Engineering Recommendation**; **Verification Required** for kernel support/fallback)
2. **Capture root mount identity:** issue `statx` with `STATX_BASIC_STATS` and mount-ID attributes. Prefer the kernel's unique mount-ID attribute when available, otherwise the standard mount-ID attribute; record an opaque `fsmeta.MountIdentity` plus support/capability metadata. (**Engineering Recommendation**; kernel/filesystem support **Verification Required**)
3. **Open children relative to the directory descriptor:** use `openat2` with `RESOLVE_NO_SYMLINKS | RESOLVE_NO_XDEV` (and descriptor-relative `statx`/`fstat`) to prevent symlink traversal and crossing mount points during resolution. Verify the opened entry's mount identity against the scan root's mount identity as a second check. (**Engineering Recommendation**; **Verification Required**)
4. **Skip intentional mount boundaries:** an entry on a different mount is skipped with a dedicated mount-skip counter/reason, not an I/O error; it is not traversed. Never follow a symlink even if its target would stay on the same mount. (**Existing Approved Decision** rule; **Engineering Recommendation** implementation)
5. **No path-based race window:** operate from directory file descriptors where possible and re-stat/open relative to the held descriptor. This reduces path-swap races, though a concurrently changing filesystem can still invalidate a scan; never retry by following a symlink. (**Engineering Recommendation**)

Illustrative non-implemented capability/identity sketch:

```go
// PROPOSED ONLY — not implemented.
package fsmeta

type MountIDKind string

const (
    MountIDUnique MountIDKind = "linux_mnt_id_unique"
    MountIDBasic  MountIDKind = "linux_mnt_id"
    MountIDDevice MountIDKind = "device_fallback"
    MountIDNone   MountIDKind = "unavailable"
)

type MountIdentity struct {
    Kind  MountIDKind
    Value uint64
}

type MountCapability struct {
    Identity      MountIdentity
    NoFollowOpen  bool // openat2 RESOLVE_NO_SYMLINKS supported
    NoCrossOpen   bool // openat2 RESOLVE_NO_XDEV supported
    ExactIdentity bool // false when only device fallback is available
}
```

### 12.3 Fallback and fail-closed policy

- **Preferred behavior:** if the platform cannot establish the required mount identity and no-follow/no-xdev traversal guarantees, fail closed for the affected scan (validation error or fatal `failed`/unsupported capability) rather than claiming the no-mount-crossing guarantee. (**Engineering Recommendation**)
- **Device-ID fallback:** a device-ID-only fallback is explicitly marked `ExactIdentity = false` because it cannot detect same-device bind mounts. It must not be treated as equivalent to mount-ID support. If the owner wants a limited fallback mode, it requires an explicit warning/consent and a documented scope limitation; this proposal does not approve silent fallback. (**Owner Decision Required**; **Verification Required**)
- **Other platforms:** Windows reparse points/volume GUID/file IDs and macOS mount/volume identity mechanisms are unverified. No mechanism or support claim is made in this proposal; platform adapters and their capability fail-closed rules are **Deferred** until the platform matrix is approved and tested.
- **Filesystem scope:** mount-ID support must be tested on each claimed Linux filesystem/container setup. The exact mount-ID value and namespace behavior (bind mounts, Docker/overlay, network mounts, user namespaces) must not be assumed; capability probing and integration tests are required. (**Verification Required**)
- **Volume usage versus traversal:** filesystem-level capacity/free-space reporting comes from the volume layer and is kept separate from traversal-derived directory totals; mount identity is used both to define the scope boundary and correlate the scan with its volume metadata. (**Engineering Recommendation**)

### 12.4 Required mount tests

- Nested mount point with a different device is skipped.
- Same-device bind mount of a directory/file is skipped (the spike's device-only check fails this and must be replaced).
- Symlink to a directory on the same mount is skipped without following.
- Root path containing a symlink component is rejected; symlink root is rejected.
- Root on a supported mount succeeds; unreadable nested directory produces `partial` with permission error, not mount skip.
- Mount removed/replaced during scan is surfaced safely (partial/failed with classified error), never followed into a new mount.
- Capability-unavailable simulation fails closed according to policy; device-ID fallback is not silently marked exact. (**All Verification Required**)

---

## 13. Memory, Concurrency, and Performance Gates

**Classification:** **Engineering Recommendation** for bounded structures, worker/backpressure rules, and benchmark matrix; the acceptance-criteria targets remain draft/provisional and require owner confirmation (**Owner Decision Required** for final numeric acceptance), while all production claims require measured evidence (**Verification Required**). The spike numbers are evidence only; no production performance guarantee is claimed.

### 13.1 Measured spike baseline and its limits

| Measurement | Spike result | What it does and does not prove |
|---|---|---|
| 1,001,106 entries (1,000,000 files, 1,006 directories, 100 symlinks, ~488.85 GiB logical) | Warm 4 workers ~628 ms; heap ~2.72–2.73 MiB; RSS ~7.02–7.06 MiB. 16 workers ~433 ms; heap ~11.78 MiB; RSS ~17.30 MiB | Shows the spike approach was fast/memory-light for this shallow 1M-file shape only; does not cover directory-heavy, huge-fan-out, hardlink-heavy, deep trees, stalled consumers, repeated/soak, or 5M/10× entries |
| Cancellation | 0.1–0.4 ms in tested scenarios | Suggests cooperative cancellation works in the simple benchmark; does not prove the `≤ 2 s` acceptance target under blocked/IRQ-heavy/huge-directory or stalled-consumer conditions |
| Scale coverage | No 1M-directory, huge-fan-out, hardlink-heavy cap, stalled-consumer, 10×/5M-entry, or soak tests reported | These are mandatory verification gaps, not implied support limits |
| Platform coverage | Ubuntu 26.04.1 only | Memory/performance behavior on other kernels/filesystems/OSes is unverified |

The draft acceptance criteria reference memory ≤256 MiB, cancellation ≤2 s, and 1M-entry scale targets. Those are documented targets but marked provisional in the source set; this proposal treats them as release gates to verify and confirm rather than as already met. (**Existing Approved Decision** as documented acceptance targets; final confirmation **Owner Decision Required**; verification **Verification Required**)

### 13.2 Bounded-memory and concurrency rules

| Rule | Proposed production requirement | Classification |
|---|---|---|
| Bounded work queue | Replace the spike's unbounded pending-directory slice with a bounded queue/backpressure mechanism. Queue capacity must be bounded by entries/bytes and validated against the memory gate; workers block/apply backpressure rather than growing memory without limit. | **Engineering Recommendation**; capacity **Verification Required** |
| Bounded directory reads | Do not use a whole-directory-loading `os.ReadDir` path for traversal. Read directory entries in bounded batches from directory descriptors so a directory with a huge number of entries does not spike memory or delay cancellation. | **Engineering Recommendation**; huge-fan-out verification **Verification Required** |
| Fixed worker pool | Preserve the proposal's bounded concurrency (spike default 4, max 16 as evidence). Do not create one goroutine per directory. Concurrency is validated for result equivalence and race freedom. | **Engineering Recommendation**; bounds **Verification Required** |
| Streaming analysis | Process `fsmeta.Entry` batches into deterministic aggregates; retain no full path list/tree solely for scanning. Retained query structures (largest-files candidates, directory aggregates if required) must be explicitly bounded and their truncation represented in the DTO. | **Engineering Recommendation** |
| Hard-link identity cap | Bound the hard-link identity map (Section 11), expose explicit `DedupState`, and test memory at/over cap. | **Engineering Recommendation**; cap acceptance **Owner Decision Required** |
| Event/consumer isolation | Progress emission must be coalesced and non-blocking; a stalled renderer/consumer must not block traversal or accumulate unbounded events. If emission is slow, drop/coalesce progress hints and rely on the authoritative snapshot; terminal notification still has a bounded delivery guarantee/retry path through snapshot query. | **Engineering Recommendation**; stalled-consumer verification **Verification Required** |
| Cancellation responsiveness | Check context/cancellation at every batch and blocking queue/read boundary; cancellation must release handles/goroutines and finalize within the agreed latency target even under large directories/load. | **Engineering Recommendation**; ≤2 s target **Verification Required** |
| Memory measurement | Measure both Go heap and process RSS, including runtime/GC effects, under all claimed workloads; 256 MiB is the draft ceiling to validate, not a claim from the spike's low RSS. Avoid a misleading heap-only pass. | **Engineering Recommendation**; numeric acceptance **Owner Decision Required** |

### 13.3 Required benchmark and stress matrix

All items are **Verification Required** before production performance claims:

1. **Baseline:** repeat the 1M-file/1,006-directory benchmark across worker counts (for example 1, 4, 16) with result-equivalence assertions and peak heap/RSS.
2. **Directory-heavy:** 1,000,000 directories/empty directories to expose queue/fd/GC costs not covered by the spike's 1,006-directory run.
3. **Huge fan-out:** one directory with a very large number of entries (for example 100k+), measuring entry batch bounds, cancellation latency, and memory spike.
4. **Hardlink-heavy:** inode table at cap, just over cap, and many linked paths; verify explicit degraded state and bounded memory.
5. **Stalled consumer:** slow/paused event consumer or blocked UI; confirm scan progress, memory, and cancellation are unaffected.
6. **Scale stress:** 5M-entry and 10× baseline-shaped workloads (in addition to 1M) to find superlinear memory/time behavior; report results without converting them into unsupported product limits.
7. **Soak/repeat:** repeated sequential scans, app-close-during-scan, GC pressure, and leak checks for goroutines, file descriptors, and RSS growth.
8. **Race/vet/tests** under `-race` and normal test runs for scanner/service/analyzer; benchmark artifacts stay test-only and do not create production files.
9. **Platform-specific** reruns on each claimed OS/filesystem; Linux-only results must not be generalized.

---

## 14. Lifecycle and Reliability Tests

**Classification:** **Engineering Recommendation** for the verification suite; tests are not implemented and all items are **Verification Required**. Safety invariants in the test list restate **Existing Approved Decision** requirements.

### 14.1 Contract and safety tests

- **Root/path validation:** reject invalid, relative/unclean, missing, non-directory, symlink-root, and symlink-component roots; do not follow symlinks. (**Verification Required**)
- **No-follow traversal:** directory symlinks and file symlinks are skipped/recorded with dedicated counters; they never contribute target contents or produce `io` errors. (**Verification Required**)
- **Mount boundary:** nested mount and same-device bind mount are skipped; mount-ID capability absence fails closed or follows the owner-approved fallback; root mount validation works. Use fakes for deterministic unit tests plus privileged integration tests where the test environment permits; explicitly record any environment that cannot run bind-mount tests. (**Verification Required**)
- **Read-only guarantee:** static checks that production storage/platform packages expose no write/delete/rename/chmod/truncate/shell operations; runtime tests run against read-only fixtures or a filesystem snapshot and assert no metadata/content mutations. Test fixtures must not require elevation for normal runs. (**Existing Approved Decision**; **Verification Required**)
- **No elevation/helper/telemetry:** verify no calls to privilege escalation, external shell deletion, privileged helper, network/telemetry clients, or remote logging in production dependency paths. (**Existing Approved Decision**; **Verification Required**)
- **Permission and I/O failures:** unreadable child directory produces classified permission error, bounded sample, and `partial`; unreadable/vanished root fails safely; concurrently removed entry is classified and does not panic. (**Verification Required**)
- **Dedup invariants:** hard links counted once in deduplicated totals, apparent totals consistent, cap boundary produces `capped`/approximate/`partial` per approved policy, `nlink`/identity unavailable handled explicitly. (**Verification Required**)

### 14.2 Service lifecycle and cancellation tests

- **Single active scan:** second `StartScan` rejected while one is active; after terminal state a new scan is accepted; old scan ID cannot overwrite a new session. (**Verification Required**)
- **Status/phase monotonicity:** statuses/phases transition only as specified; terminal snapshot immutable; cancel after terminal is idempotent; unknown/stale scan ID returns a defined not-found/current-snapshot result without panic. (**Verification Required**)
- **Terminal notification exactly once:** one terminal event per scan; sequence monotonic; progress coalescing does not reorder phases or move sequence backward; missed events are recoverable by `GetScanStatus`. (**Verification Required**)
- **Cancellation:** cancel during discovery, analysis, aggregation, blocked/queued work, large directory read, slow consumer, and just before finalize; returns `cancelled` within the latency gate and retains honest partial metrics. Cancel on idle/terminal is safe. (**Verification Required**)
- **Shutdown/app close:** closing the app or cancelling service context during an active scan stops workers, closes descriptors, does not persist a fake completed record, and does not leak goroutines. Restart reads only durable terminal records. (**Verification Required**)
- **Failure containment:** worker panic/corrupted adapter error yields `failed`/internal classification, no hang, and cleanup of resources; fatal failure does not emit `complete`/`partial` as trustworthy totals. (**Verification Required**)
- **Event/consumer stall:** stalled progress listener does not block scanning; snapshot polling remains responsive; UI loss of events reconciles via snapshot. (**Verification Required**)
- **Goroutine/fd leak:** repeated scans/start-stop/cancel/shutdown with baseline leak checks and race detector. (**Verification Required**)

### 14.3 Persistence and DTO/binding tests

- **D-11 redaction sentinel:** scanning paths/filenames containing unique sentinel strings and triggering errors/samples must leave no sentinel in SQLite rows, WAL/exported query output, logs configured as history, or history DTOs; only live ephemeral DTO may show local path. (**Existing Approved Decision**; **Verification Required**)
- **Transaction/migration:** terminal save is atomic; duplicate scan ID upsert/conflict defined; busy/locked/IO failures surface persistence errors without changing scan status; migration tests from an empty/older schema; no destructive migration. (**Verification Required**)
- **History query limits:** list/get returns only allowlisted fields; no free-form path/filename query exists; schema/contract version recorded and unknown versions handled safely. (**Verification Required**)
- **DTO contract tests:** Go constructors emit non-nil slices; generated TS matches checked-in generated files; generated files are never manually edited; event-name constants and method wrappers work against Wails v3.1.0; enums/string values match Go/TS mapping; safe-integer boundaries checked. (**Verification Required**)
- **Binding warning gate:** generation produces zero unexplained warnings; any allowlisted warning is tracked. (**Verification Required**)
- **Largest-file query semantics:** threshold, cursor/pagination, limit cap, truncation/moreAvailable, apparent vs deduplicated accounting, and deterministic ordering verified against a brute-force reference. (**Verification Required**)
- **Acceptance benchmark tests:** each Section 13 workload recorded with peak heap/RSS, cancellation latency, and pass/fail against owner-confirmed gates; tests do not write into scanned fixtures. (**Verification Required**)

### 14.4 Dependency-boundary checks

- A test/CI check asserts forbidden import edges from Section 4 (no Wails outside `app`, no platform imports from storage, no storage/platform/Wails imports from history/sqlite, no cleanup package). (**Engineering Recommendation**; **Verification Required**)
- A dependency/license review check covers SQLite driver, `x/sys`, Wails, and frontend packages before release. (**Verification Required**)

---

## 15. D-31 Resolution Proposal

**Classification:** This section is a **proposal**; individual rows carry their own labels. It does not change D-31's recorded status. D-31 is the remaining partially unresolved Blocking decision in the decision register; the spike answered the feasibility question but not all production contract questions.

### 15.1 Proposed resolution table

| D-31 sub-question | Proposed resolution | Required disposition | Classification |
|---|---|---|---|
| Production package architecture | Adopt the Section 4 `internal/` layout, consumer-owned interfaces, one-way dependencies, no public SDK in P0 | Engineering baseline; verify import boundaries | **Engineering Recommendation** |
| Interface ownership | Consumers (`scan`, `volume`, `history`, `logging`) own narrow interfaces; `fsmeta`/`scanmodel` carry pure value types; `linuxfs`/`sqlite`/`app` implement/adapt | Adopt in next phase | **Engineering Recommendation** |
| Persistence port and SQLite adapter | `history.Writer`/`Reader` port; SQLite adapter with versioned schema, atomic terminal transaction, D-11 redaction; driver deferred to dependency review | Port/adapter design accepted; driver selection separate | **Engineering Recommendation**; driver **Deferred** |
| Error taxonomy | Three-layer error model, stable class/op enums, bounded local-only samples, sanitized messages, separate persistence/transport error path | Adopt in next phase; test redaction/bounds | **Engineering Recommendation** |
| Scan status vocabulary | Use `idle`, `running`, `cancelling`, `complete`, `partial`, `cancelled`, `failed`; drop spike's `completed`; define precedence | Engineering resolution; confirm product-visible wording if needed | **Engineering Recommendation**; wording **Owner Decision Required** if product requires different labels |
| Phase contract | `discovery` → `analysis` → `aggregation` → `finalized`; hashing phase excluded pending owner resolution | Adopt read-only phases; hashing conflict remains open | **Engineering Recommendation**; hashing **Owner Decision Required** |
| DTO/Wails binding contract | Go DTOs in `contracts` source for Wails-generated TS; generated files untouched; normalize nil slices; separate live vs history DTOs; threshold/paginated query replaces `TopN`; JSON Schema only for standalone JSON if practical | Adopt transport contract; confirm JSON Schema interpretation | **Engineering Recommendation**; schema interpretation **Owner Decision Required** |
| Go/Wails compatibility | Go 1.26 module minimum / pinned 1.27.x dev; Wails v3.1.0 measured only on Ubuntu 26.04.1; no universal claim | Pin/test matrix; claim only verified OS/version | **Existing Approved Decision** in principle; **Verification Required** |
| Hard-link strategy | `(VolumeID, FileID)` metadata-only dedup; apparent + deduplicated totals; explicit `DedupState`; capped continue-conservative behavior with `partial`/approximate flag | Mechanism recommended; accepting capped/approximate policy requires owner approval | **Engineering Recommendation**; cap policy **Owner Decision Required** |
| Mount identity strategy | Linux descriptor-relative traversal with `statx` mount ID and `openat2` no-symlink/no-xdev; fail closed if capability unavailable; device fallback not silently exact | Mechanism recommended; fallback policy owner-confirmed | **Engineering Recommendation**; fallback policy **Owner Decision Required**; **Verification Required** |
| Verification gates | Adopt Section 13/14 test and benchmark gates; no production/P0 claim until measured on claimed matrix | Gate the next phase | **Engineering Recommendation**; execution **Verification Required** |
| Platform claim | Only measured Ubuntu 26.04.1 supported by spike evidence; Ubuntu 24.04 and other OSes unverified | Owner selects P0 platform matrix/first delivery scope | **Owner Decision Required**; **Verification Required** |

### 15.2 Proposed D-31 disposition

**If the owner accepts the recommendations and records the open items in Section 16**, D-31 can be treated as resolved for the read-only production contract phase, with the implementation/verification conditions below recorded as release gates. Until then, D-31 remains **open/partially unresolved**; the spike's CONDITIONAL GO does not convert it to approved. (**Owner Decision Required**; no status change made here)

**Minimum conditions before calling D-31 resolved:**

1. Owner decisions on Section 16 items (at minimum platform scope, hard-link cap/partial semantics, hashing/duplicate-detection contradiction, D-11 persisted scope/file-type fields, JSON Schema interpretation, and D-30 single-instance scope). (**Owner Decision Required**)
2. Engineering acceptance of the package/interface, persistence, error/status/DTO, and mount-identity proposals as the contract baseline. (**Engineering Recommendation**)
3. Verification of the specified lifecycle, safety, binding, and performance gates on each claimed platform/framework version. (**Verification Required**)
4. Formal documentation/ADR updates recorded through the project's normal review process; this report does not edit ADRs or the owner decision log. (**Deferred** to authorized documentation change)

---

## 16. Owner Decisions Recorded (OQ-01–OQ-12)

The following decisions were explicitly approved by the product owner on 2026-12-21. They close the corresponding owner questions, but do not prove implementation or verification.

| ID | Owner decision | Remaining verification / follow-up |
|---|---|---|
| OQ-01 | Ubuntu 24.04 and 26.04 LTS Desktop, x86_64; Windows/macOS are not claimed until separately verified and approved. | Verify both Ubuntu releases and claimed filesystem/kernel combinations. |
| OQ-02 | Metadata-only scanning; defer content hashing and duplicate-content detection; do not open/read file contents for those purposes in the first release. | Correct conflicting specification/addendum wording in a separately authorized documentation task. |
| OQ-03 | Continue on hard-link cap with `DedupState=capped`, explicitly approximate accounting, terminal `partial`. | Benchmark and set numeric cap/resource limits. |
| OQ-04 | Exact D-11 allowlist only: Scan ID, timestamps, duration, status, file/directory totals, logical size, size after hard-link accounting, dedup state, and error counts. Prohibit paths, filenames, directory names, large-file names, detailed extensions, and raw OS errors. | Schema, export, retention, and sentinel-redaction tests. |
| OQ-05 | Go backend contracts are authoritative; Wails-generated TypeScript bindings are canonical Go↔React transport; no parallel JSON Schema source of truth. | Reproducible binding generation and drift checks. |
| OQ-06 | Non-terminal: `idle`, `running`, `cancelling`; terminal: `complete`, `partial`, `cancelled`, `failed`; phases: `discovery`, `analysis`, `aggregation`, `finalized`; finalized is internal; no hashing phase. | State-machine, transition, event, and DTO tests. |
| OQ-07 | `statx` mount identity is the basis; no weaker fallback; fail closed when trustworthy identity is unavailable; sanitized technical reason only. | Verify on both claimed Ubuntu releases and relevant filesystems/kernels. |
| OQ-08 | OS-level single-instance lock before P0; one application instance; one-active-scan invariant independent. | Lock release/recovery tests after normal shutdown and crash. |
| OQ-09 | Mandatory gates: correctness, safety, performance, reliability, compatibility, privacy. | Measure and confirm numeric thresholds; collect evidence. |
| OQ-10 | Review direct/transitive dependencies, Apache-2.0 compatibility, maintenance/security advisories, minimize dependencies, document versions/licenses. | Complete review; no specific dependency is pre-approved. |
| OQ-11 | No public Go SDK in first release; production packages under `internal/`; no public compatibility promise. | Import-boundary/package visibility verification. |
| OQ-12 | Local-only history; 30-day configurable default; automatic expiry and manual full clear for application-owned history only. | Retention, manual clear, and privacy verification. |

**Remaining verification gates:** The owner questions are decided. Engineering evidence remains outstanding for package/interface boundaries, state-machine behavior, Linux mount enforcement, hard-link cap/resource behavior, SQLite/history privacy, Wails binding reproducibility, dependency review, and all P0 acceptance gates. D-31 therefore remains partially resolved, not fully approved.

---

## 17. Recommended Next Engineering Phase

**Classification:** **Engineering Recommendation** for sequencing and gates; implementation is **Deferred** until explicitly authorized. Nothing in this phase is approved or started by this report.

### Phase name: Contract Hardening and Linux Read-Only Verification

OQ-01–OQ-12 are decided. Proceed only after separate explicit implementation authorization; owner approval of contracts does not authorize code, dependency, ADR, or Git changes. The phase should produce production-quality contracts and evidence for the **read-only Storage Analyzer only**, with cleanup still NO-GO and P0 release still gated.

1. **Close documentation reconciliation:** correct the specification conflict (hashing/duplicate detection) and reconcile ADR references only through a separately authorized documentation task. Owner decisions are already recorded; this report does not authorize ADR edits. (**Deferred** pending separate authorization)
2. **Dependency and version gate:** complete the dependency/license/security review for the SQLite driver, `x/sys`/syscall usage, pinned Go patch, Wails v3.1.0 pin, and frontend versions; record the exact compatibility matrix. (**Verification Required**)
3. **Implement pure contract packages and safety boundaries:** create the internal package skeleton, domain types/enums, error taxonomy, status/phase state machine, redacted history port, and import-boundary checks. Add unit/contract tests for invariants and DTO mapping before wiring platform I/O. (**Engineering Recommendation**; **Verification Required**)
4. **Implement and validate the Linux adapter:** descriptor-relative traversal with bounded directory batches, `statx` mount identity, `openat2` no-symlink/no-xdev rules, fail-closed capability handling, fake failure injection, and privileged integration tests where supported; verify hard-link accounting and explicit dedup states. (**Engineering Recommendation**; **Verification Required**)
5. **Implement bounded scanner and analyzer:** fixed worker pool, bounded queues, backpressure, cancellation at all boundaries, coalesced events, authoritative snapshot, threshold/paginated largest-file queries, apparent/deduplicated totals, checked numeric arithmetic, and memory limits. (**Engineering Recommendation**; **Verification Required**)
6. **Implement history and SQLite adapter:** versioned schema/migrations, atomic terminal writes, redacted records only, failed-write isolation, D-11 sentinel tests, busy/corruption/reload tests, and retention policy only if owner approved. (**Engineering Recommendation**; **Verification Required**)
7. **Wire the desktop boundary:** Wails v3 service methods using `contracts` DTOs, app-only Wails imports, generated bindings check, Wails compatibility warnings triaged, frontend null-array normalization, event constants, and no generated-file edits. (**Engineering Recommendation**; **Verification Required**)
8. **Run the verification gate:** Section 14 lifecycle/safety/persistence/binding tests, Section 13 benchmark/stress matrix, race/vet, dependency-boundary checks, and platform reruns for every claimed combination. Publish evidence and any residual risks in a readiness update. (**Verification Required**)
9. **Readiness decision:** only after evidence is accepted, consider advancing from contract verification to production/P0 planning. Do not claim P0 release readiness or begin cleanup/provider work from this phase. (**Owner Decision Required** / **Deferred**)

### Exit criteria for the next phase

- Owner decisions for all D-31-closing items are recorded, including platform scope, hard-link cap policy, hashing conflict, D-11 persisted fields, JSON Schema interpretation, mount fallback, and D-30 scope. (**Owner Decision Required**)
- All Section 14 tests pass on each claimed platform; redaction/read-only/no-follow/mount-boundary checks have evidence. (**Verification Required**)
- Measured heap/RSS, cancellation, stress, and stalled-consumer results meet owner-confirmed gates; no unknown/unbounded memory growth. (**Verification Required**)
- Generated Wails bindings are reproducible with zero unexplained warnings; no Wails imports leak into domain/storage/history/platform packages. (**Verification Required**)
- No cleanup, mutation, elevation, telemetry, or persistent-path/filename behavior exists in the resulting implementation. (**Existing Approved Decision**)

---

## 18. Explicit Out-of-Scope Items

The following are intentionally excluded from this reconciliation and from the proposed read-only contract phase unless separately authorized. (**Existing Approved Decision** marks a boundary already required; **Deferred** marks deliberately postponed work.)

| Item | Status / rationale | Classification |
|---|---|---|
| Implementing any scanner, service, adapter, DTO package, SQLite schema, UI, Wails scaffold, or tests from this proposal | This task is analysis/proposal only | **Existing Approved Decision** (task scope); implementation **Deferred** |
| Cleanup, deletion, moving, truncating, quarantine, or any filesystem mutation | Read-only analyzer first; cleanup remains NO-GO and blocked by safety gates | **Existing Approved Decision** |
| Privileged helper, privilege elevation, sudo/root execution, or bypassing normal-user permissions | Safety policy prohibits elevation for normal scanning | **Existing Approved Decision** |
| Arbitrary deletion or generic recursive deletion APIs/commands (for history or cleanup) | Explicit safety prohibition; no deletion capability in this scope | **Existing Approved Decision** |
| Following symlinks during scan/validation, or crossing mount boundaries | Explicit no-follow/no-mount-crossing safety rules | **Existing Approved Decision** |
| Telemetry, remote analytics, network uploads, or remote logging of scan data | Explicit no-telemetry boundary | **Existing Approved Decision** |
| Persisting paths, filenames, root paths, error sample paths, top-file/directory lists, or raw OS messages in history | D-11 invariant; live local-only data is distinct | **Existing Approved Decision** |
| Content hashing, duplicate-content detection, or opening file contents | Metadata-only first release; hashing and duplicate-content detection deferred by owner decision | **Deferred**; correct conflicting specification wording separately |
| Windows/macOS filesystem adapters, support claims, packaging, or platform validation | Not claimed for P0; separately verify and approve before support claims | **Deferred** pending verification and separate approval |
| SQLite driver selection, license decisions, new dependency versions, or schema migration execution | Requires separate dependency/schema review; no dependency changes are approved here | **Deferred** |
| Public Go SDK / extension API | No public Go SDK in the first release; production packages remain under `internal/` by owner decision | **Not in first release**; reconsider only by separate decision |
| Wails packaging, installer, code signing, auto-update, release distribution, and updater design | Separate production engineering/security work | **Deferred** |
| Smart Cleanup, cache provider registry, protected-path enforcement implementation, and M04 cleanup specifications | Provider/safety evidence pending; NO-GO for cleanup implementation | **Deferred** |
| Editing ADRs, owner decision log, decision register, readiness review, specifications, safety policy, or any existing document | This task permits creating only this report; no decision/status changes | **Existing Approved Decision** (task constraint) |
| Modifying spike source, spike tests, generated spike bindings, `go.mod`, lockfiles, or production tooling | Evidence remains read-only; no code or dependency changes | **Existing Approved Decision** (task constraint) |
| Commits, merges, branch changes, PRs, or repository cleanup | Not authorized; report remains an uncommitted documentation file | **Existing Approved Decision** (task constraint) |
| Claiming production performance, compatibility, or release readiness from spike data alone | Spike covers Ubuntu 26.04.1 and limited workloads only; all production claims need new verification | **Verification Required** |

---

**End of report.** No implementation, dependency, owner decision, ADR status, specification, or source change is made by this document.
