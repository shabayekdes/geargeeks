# GearGeeks — Phase 2 Closure & Handoff Report

**Date:** 2026-12-22  
**Status:** Phase 2 implementation **ACCEPTED** (read-only Linux filesystem scanning baseline only). **NOT** production readiness, **NOT** P0 release approval, and **NOT** authorization to begin Phase 3.  
**Repository Baseline (snapshot at audit close):** Branch `spike/wails-v3-readonly-scanner`, HEAD `15b38b736b88b8e1f484a53665669c1b4a8c5ef5` (untracked Phase 1/Phase 2 work preserved; no commits, staging, or merges).

> **Traceability Key:** This report separates **Verified Evidence** (independently inspected source code and re-executed tests from the final audit), **Existing Approved Decisions** (recorded in the [Owner Decision Log](../reviews/owner-decision-log.md)), and **Deferred / Unapproved Work** (not authorized for implementation).

---

## 1. Executive Summary

- **Phase 2 Verdict:** **ACCEPTED** (`ACCEPT PHASE 2`) following independent read-only final acceptance auditing of all Phase 2 implementation and verification corrections (`FA-01`–`FA-04`, `FA-03-T1`, `FA-04-T1`, `FA-04-T2`) and regression checks (`R-01`–`R-03`, `F-02`–`F-08`).
- **Accepted Scope:** Pure-Go read-only storage scanning core and Linux `amd64` descriptor-relative filesystem metadata adapter (`internal/platform/linuxfs`, `internal/storage/fsmeta`, `internal/storage/scanmodel`, `internal/storage/scan`, `internal/storage/analyzer`, `internal/history`, `internal/contracts`, `internal/app`), with zero external Go module dependencies (`go list -m all` reports `github.com/shabayekdes/geargeeks` only).
- **Implementation Acceptance vs. Production / P0 Readiness:**
  - **What Phase 2 Acceptance means:** The read-only Linux metadata traversal engine, worker/coordinator lifecycle, bounded metadata and transient-memory budgets, fail-closed identity/mount/symlink protections, analyzer integration, pure DTO/history contracts, and adversarial/race/mount test suites meet Phase 2 engineering acceptance criteria on the verified `linux/amd64` environment.
  - **What Phase 2 Acceptance does NOT mean:** It is **not** a production release, **not** P0 acceptance, **not** full Storage Analyzer feature completion, **not** Wails/UI integration, **not** SQLite persistence implementation, **not** ADR formal ratification, and **not** authorization for cleanup/mutation or Phase 3 work.

---

## 2. Accepted Scope

The accepted Phase 2 baseline comprises eight internal packages under `internal/` (building upon the Phase 1 pure domain/contract/mapping foundation):

### 2.1 LinuxFS Metadata Adapter (`internal/platform/linuxfs`)
- Direct, read-only, metadata-only Linux x86_64 syscalls (`openat2`, `statx`, `getdents64`, `close`) via stdlib `syscall` (`//go:build linux && amd64`); never imports `os`, `os/exec`, `golang.org/x/sys`, Wails, SQL, or domain orchestration packages.
- Verified UAPI ABI layouts (`sizeof(statxRaw) == 256`, `sizeof(statxTimestamp) == 16`, `sizeof(openHow) == 24`, and field-by-field offset verification in `TestStatxAndOpenat2ABI`).
- Exposes only `OpenRoot`, `OpenWorkerRoot`, and `ReadDir` implementing `scan.MetadataSource[*RootAnchor, *WorkerRoot]`. No recursive multi-FD `Traverse` API exists.

### 2.2 Descriptor-Relative Traversal & Filesystem Identity Enforcement
- `OpenRoot` validates clean, absolute, NUL-free root paths and opens the coordinator-owned `RootAnchor` via `openat2` with `O_RDONLY | O_DIRECTORY | O_CLOEXEC | O_NOFOLLOW | O_NOCTTY` and `RESOLVE_NO_SYMLINKS | RESOLVE_NO_MAGICLINKS`, then verifies directory type, non-zero file identity (`st_dev`, `st_ino`), and trustworthy `statx` mount identity (`STATX_MNT_ID_UNIQUE` preferred, `STATX_MNT_ID` fallback; never falls back to `st_dev`).
- `OpenWorkerRoot` reopens an independent open file description per worker via `openat2(anchor.fd, ".", RESOLVE_BENEATH | RESOLVE_NO_SYMLINKS | RESOLVE_NO_MAGICLINKS | RESOLVE_NO_XDEV)` and verifies file and mount identity match the root anchor.
- `openTaskDir` steps component-by-component relative to the worker root using immutable parent-linked `*fsmeta.DirNode` chains (supporting paths exceeding `PATH_MAX`), holding at most two descriptors during stepping and one during enumeration, verifying directory type, mount identity, non-automount status, and expected `(VolumeID, FileID)` at every single component, and failing closed (`fsmeta.ErrSafetyViolation` / `fsmeta.ErrUnsupportedCapability`) on any TOCTOU swap, symlink substitution, mount crossing, missing kernel support (`ENOSYS`/`EINVAL`), or missing identity.
- Linear-time display path construction (`buildDisplayPath` / `displayPathByteLen`) via pre-sized `strings.Builder` (`O(1)` allocations, `O(path len)` bytes), with checked `statx` timestamp conversion (`modTimeFromStatx`) and checked `int64` size/allocated-size conversion (`sizesFromStatx`).
- Same-device bind mounts and nested mounts are skipped via `statx` mount identity and automount attributes without traversal, proven by real mount-namespace tests (`TestNestedMountBoundaryRealMount`, `TestSameDeviceBindMountBoundaryRealMount`).

### 2.3 Worker / Coordinator Lifecycle and Cancellation (`internal/storage/scan`)
- `Manager` enforces one active scan at a time and rejects scan-ID reuse.
- `Coordinator` owns the scan state machine (`idle`, `running`, `cancelling`, `complete`, `partial`, `cancelled`, `failed`), monotonic phases (`discovery` → `analysis` → `aggregation` → `finalized`), monotonic snapshot sequences, bounded worker slots with incarnation generations, exact-once task admission and terminal result acceptance (no automatic retry of failed tasks), bounded local error samples with complete per-class counts, and immutable terminal-once event delivery with `FlushTerminal` retry.
- `scan.Run` wires `Coordinator`, `MetadataSource`, and `AggregateSink`:
  - `effectiveWorkers = min(WorkerSlots, TaskCapacity, 16)` eliminates `WorkerSlots > TaskCapacity` deadlocks (`R-02`).
  - Cooperative cancellation (`ctx` or `Coordinator.RequestCancel()`) wakes blocked `pop()` and `pushOrSteal()` waiters via `context.AfterFunc(runCtx, queue.close)`.
  - Synchronous shutdown order is strictly `wg.Wait()` → `closeAnchor()` → `stopAfter()` → `queue.close()` → `queue.stats()` (`FA-01`), eliminating async cleanup races.
  - Worker panics are contained (`ErrWorkerPanic`), and `fatalRank` enforces deterministic safety-first error precedence (`ErrSafetyViolation` > `ErrUnsupportedCapability` > resource/budget/state errors > `ErrWorkerPanic` > other).
  - Post-lock `runCtx.Err()` check in `deliverEntries` prevents pending serialized callbacks from invoking `Aggregator` or `OnEntries` after cancellation.

### 2.4 Bounded Queues, Task-Metadata Budget, and Transient-Memory Budget
- **Fixed unexported internal P0 ceilings** (`internal/storage/scan/runner.go`, not overridable via `RunConfig`):
  - `maxQueueCapacity = 4096`
  - `maxInlineDrainDepth = 16`
  - `maxDirectoryDepth = 512`
  - `maxEffectiveWorkerSlots = 16`
  - `maxBatchSize = 1024`
  - `maxTaskMetadataBytes = 8 MiB` (`8 * 1024 * 1024`)
  - `maxTransientMemoryBytes = 16 MiB` (`16 * 1024 * 1024`)
- **8 MiB Task-Metadata Budget (`dirQueue`):** Accounts occupied `DirTask` slots (`72` B), unique live shared `*fsmeta.DirNode` ancestry nodes (`72 + len(Name) + 48` map overhead via exact-once parent-chain reference counting), and `4096` B control-frame metadata per active worker and inline-drain frame.
- **16 MiB Scan-Wide Transient-Memory Budget (`scanTransientBudget`):** Single shared, mutex-protected, non-blocking, overflow-safe (`bytes > limit - used`), fail-closed (`fsmeta.ErrBudgetExceeded` → `ErrResourceLimit`) budget shared across all workers and nested inline frames. Reserves before allocation for:
  - `openTaskDir` component slices (`Depth * 8`);
  - `displayPath` strings;
  - `getdents64` `32 KiB` buffers;
  - parsed `names` slice headers + string bytes (`count*16 + nameBytes` via zero-alloc `measureDirentNames`);
  - `childDisplay` strings;
  - `batchEmitter` backing-array capacities (`cap * 120`, accounting old + new simultaneously during growth) plus buffered `Entry.Path` bytes held through `OnEntries` return.
- **256 KiB Soft Per-Batch Flush Cap (`maxBatchTransientBytes`):** Prevents a single worker from hoarding transient budget in an un-flushed batch, flushes before `OnSubdir` so paused inline frames hold `0` batch bytes, degrades cleanly to `cap = 1` under tight headroom, and **cannot** bypass the shared 16 MiB hard ceiling (including for single paths exceeding 256 KiB).

### 2.5 Resource Ownership and Cleanup
- Coordinator owns `RootAnchor`; each worker goroutine owns its `WorkerRoot` and closes it before `StopWorker`, `workerExit`, and `wg.Done()`; every directory FD opened by `ReadDir` closes on every exit path (normal, cancellation, recoverable issue, fatal error, panic).
- `childPathBytes` ownership transfers strictly once from `processChild` → `batchEmitter.push` → `batchEmitter.flush` → `defer releaseBudget` after `b.emit(out)` returns or panics.
- All tested terminal paths return `FinalRetainedMetadataBytes == 0`, `FinalLiveAncestryNodes == 0`, `FinalTransientMemoryBytes == 0`, and zero open FDs under the scan root.

### 2.6 Analyzer Integration and Error Handling
- `internal/storage/analyzer` (`*Analyzer`) satisfies `scan.AggregateSink` directly, tracking all four distinct live size measures (`LogicalBytes`, `AllocatedBytes`, `DeduplicatedLogicalBytes`, `DeduplicatedAllocatedBytes`), hard-link deduplication with explicit `DedupState` (`exact`, `capped`, `unsupported`, `unavailable`), and bounded deterministic largest-file queries (`LargestFiles` with cursor pagination and truncation flag).
- `scan.Run` advances to `PhaseAggregation`, commits the authoritative aggregate via `Coordinator.UpdateAggregate(cfg.Aggregator.Aggregate())` **before** `Coordinator.Finalize()`, and propagates all Coordinator bookkeeping errors (`RecordError`, `AdmitTask`, `AcceptResult`, `AdvancePhase`, `UpdateAggregate`, `Finalize`, `Fail`).
- Recoverable per-directory/per-entry issues (`EACCES`/`EPERM`, `ENOENT`, `EIO`/`ESTALE`, `EMFILE`/`ENFILE`) map to allowlisted `scanmodel.ErrorSample` values (sanitized messages, never raw OS error text) and produce `StatusPartial` without aborting accessible sibling branches.

---

## 3. Acceptance Evidence

### 3.1 Independent Final Audit Summary
The independent read-only final acceptance audit (`2026-12-22`) inspected the source code, synchronization primitives, ownership transfers, callback contracts, and tests directly and returned **`ACCEPT PHASE 2`**:
- **Inline nesting:** Verified real 4-worker queue saturation reaches exact observed `inlineDepth == 16` (`17` nested frames on the stealing worker, `>= 20` simultaneous active frames, `MaxQueueDepth == 4`, `73` unique directories visited once, zero leaks) and rejects depth 17 with `ErrResourceLimit` before resource acquisition.
- **Real LinuxFS transient budget (`TestFA03RealLinuxFSTransientBudgetPaths`):** Verified on real filesystem trees: 256 KiB soft-cap early flush (depth-40 real tree, 40 files, ~416 KiB paths), real >256 KiB single entry path (~269 KiB depth-1,050 tree, allowed within hard budget as `[1, 1]` single-entry flushes AND rejected before allocation when hard budget is tight), `cap=1` fallback success (`maxBatch == 1`) and failure (`ErrBudgetExceeded` releasing `pathBytes`), active-batch flush + exhaustion (`32` buffered entries delivered once before exhaustion), and 4 concurrent real `WorkerRoot`s contending on and exhausting one shared `TransientBudget` while batches are held in `OnEntries`.
- **Resource cleanup & saturation:** Verified zero final metadata bytes, zero live ancestry nodes, zero transient reservations, and zero leaked FDs across normal, cancellation, root/worker callback-error, panic, budget-exhaustion, blocked-producer cancellation, and nested-inline failure paths, plus deterministic `MaxQueueDepth == 4` saturation with 255-byte ancestry nodes.
- **Callback contract:** Verified documentation on `fsmeta.DirSink.OnEntries` and `scan.RunConfig.OnEntries` matches implementation, including post-lock `runCtx.Err()` check in `deliverEntries`.
- **Regressions:** Verified `FA-01`, `FA-02`, `R-01`–`R-03`, and `F-02`–`F-08` remain intact with zero regressions.

### 3.2 Verified Test Commands and Actual Results

**Audit Execution Environment:**
- **OS / Kernel:** `Linux esmail 7.0.0-48-generic #48-Ubuntu SMP PREEMPT_DYNAMIC Wed Dec 2 13:12:37 UTC 2026 x86_64 GNU/Linux`
- **Go Toolchain:** `go version go1.26.8 linux/amd64` (`go.mod` directive `go 1.26.0`)

| Command | Exit Code | Skipped | Actual Outcome |
|---|---:|---:|---|
| `gofmt -l internal` | 0 | — | Clean (empty output) |
| `go vet ./...` | 0 | — | Clean (no diagnostics) |
| `go list -m all` | 0 | — | `github.com/shabayekdes/geargeeks` only (zero external modules) |
| `go test -count=1 ./...` | 0 | 0 | All 8 packages PASS (`app`, `contracts`, `history`, `platform/linuxfs`, `storage/analyzer`, `storage/fsmeta`, `storage/scan`, `storage/scanmodel`) |
| `go test -race -count=1 ./...` | 0 | 0 | All 8 packages PASS under `-race` (`linuxfs` 5.474s, `scan` 1.065s, all others ~1.0s) |
| `go test -v -race -count=1 -run 'TestRunnerFA04AdversarialInlineNestingAndMaxNodeSaturation\|TestRunnerCancellationWhileProducersBlockedOnSaturatedQueue' ./internal/storage/scan` | 0 | 0 | All 7 tests/subtests PASS (1.029s) |
| `go test -race -count=25 -run 'TestRunnerFA04\|TestRunnerFA01\|TestRunnerCancellationWhileProducersBlockedOnSaturatedQueue\|TestRunnerR02' ./internal/storage/scan` | 0 | 0 | 25/25 runs PASS under `-race` (1.468s) |
| `go test -v -race -count=1 -run 'TestFA03(TransientBudgetEnforcementInLinuxFS\|RealLinuxFSTransientBudgetPaths)\|TestHandleClosureOnNormalCancelErrorAndPanic\|TestScanRunnerWithRealLinuxFSContainedPanicClosesAllFDs' ./internal/platform/linuxfs` | 0 | 0 | All 18 tests/subtests PASS (1.171s) |
| `go test -race -count=30 -run 'TestFA03RealLinuxFSTransientBudgetPaths/multiple_real_linuxfs_workers' ./internal/platform/linuxfs` | 0 | 0 | 30/30 runs PASS under `-race` (1.211s) |
| `go test -v -count=1 -run 'Test(NestedMountBoundaryRealMount\|SameDeviceBindMountBoundaryRealMount\|MountNamespaceChildResultEvaluation\|MountBoundariesSimulated)' ./internal/platform/linuxfs` | 0 | 0 | All 4 PASS (both real mount-namespace tests executed and PASSED) |
| `go test -v -count=1 -run 'Test(ProductionImportBoundaries\|NoWailsOrSQLImportsInModule\|ActualGoDependencyGraphHasNoExternalOrForbiddenPackages)' ./internal/app` | 0 | 0 | All 3 PASS (0.049s) |
| `go test -v -count=1 ./... \| grep -E "SKIP\|FAIL"` | 0 | 0 | Zero skipped or failed tests across entire module |

### 3.3 Referenced Reports & Decision Documents
- **Phase 2 Implementation, Re-Audit, Final Verification Corrections, and Independent Final Acceptance Audit Reports:** Conducted and recorded in the Phase 2 review/audit conversation history (`2026-12-22`); not previously written as standalone files under `docs/reports/`. This closure report is the first on-disk Phase 2 handoff record.
- **Prior On-Disk Reports & Reviews:**
  - [Feasibility Spike Report](feasibility-spike-report.md) (`docs/reports/feasibility-spike-report.md`)
  - [Engineering Contracts Reconciliation](../reviews/engineering-contracts-reconciliation.md) (`docs/reviews/engineering-contracts-reconciliation.md`)
  - [Owner Decision Log](../reviews/owner-decision-log.md) (`docs/reviews/owner-decision-log.md`)
  - [Implementation Readiness](../reviews/implementation-readiness.md) (`docs/reviews/implementation-readiness.md`)
  - [Decision Register](../reviews/decision-register.md) (`docs/reviews/decision-register.md`)
  - [Architecture Review](../reviews/architecture-review.md) (`docs/reviews/architecture-review.md`)

### 3.4 Preserved Non-Blocking LOW Observations (Exact Record)
The final independent acceptance audit recorded exactly two non-blocking `[LOW / Info]` observations, preserved unchanged:
1. **`[LOW / Info]` `internal/platform/linuxfs/source_test.go:1671`:** `tight_shared_budget_completes_across_4_real_workers_without_loss_or_duplicates` asserts `peak > 2*getdentsBufSize` to confirm concurrent worker overlap; while it passed 30/30 `-race` runs on the audited multi-core host, a `GOMAXPROCS=1` environment could theoretically serialize workers below `64 KiB` unless synchronized with a start barrier.
2. **`[LOW / Info]` `internal/platform/linuxfs/source.go:870-906`:** `displayPathByteLen` and `childDisplayPathByteLen` omit explicit `int64` overflow checks (practically unreachable under production `maxDirectoryDepth=512` and `NAME_MAX=255`, max ~135 KiB).

---

## 4. Architecture and Safety Invariants

The following invariants are enforced by code and automated tests (`TestProductionImportBoundaries`, `TestActualGoDependencyGraphHasNoExternalOrForbiddenPackages`, `linuxfs`, and `scan` tests) and **must remain unchanged** in future work unless explicitly reconsidered via an approved architectural/owner decision:

1. **Strict Read-Only & Metadata-Only Boundary:** Scanning opens directories only with read-only, no-follow flags (`O_RDONLY | O_DIRECTORY | O_CLOEXEC | O_NOFOLLOW | O_NOCTTY`); regular files, symlinks, and specials are never opened or read. No `cleanup`, `delete`, `trash`, or `quarantine` packages or mutation APIs exist.
2. **Import & Dependency Isolation:**
   - Domain packages (`fsmeta`, `scanmodel`, `analyzer`, `scan`), `history`, `contracts`, and `app` cannot import `os`, `os/exec`, `syscall`, `database/sql`, `net`, `net/http`, `github.com/wailsapp/`, `golang.org/x/sys/`, `internal/platform/`, or `internal/persistence/`.
   - `internal/platform/linuxfs` imports only `internal/storage/fsmeta` and safe stdlib packages (including `syscall`).
   - All packages remain under `internal/` (no public Go SDK in P0).
3. **Descriptor-Relative & Fail-Closed Filesystem Safety:**
   - Single production `MetadataSource` interface (`OpenRoot`, `OpenWorkerRoot`, `ReadDir`); no recursive multi-FD `Traverse` API.
   - No `dup()` for worker handles; independent open file descriptions via `openat2(anchor.fd, ".")` with file and mount identity re-verification.
   - Component-by-component `openat2` stepping with `RESOLVE_BENEATH | RESOLVE_NO_SYMLINKS | RESOLVE_NO_MAGICLINKS | RESOLVE_NO_XDEV` and per-component `statx` identity + mount verification.
   - Missing `openat2`, `statx`, `STATX_MNT_ID`/`STATX_MNT_ID_UNIQUE`, or directory inode identity fails closed (never degrades silently to `st_dev` or path-string checks).
4. **Fixed Internal Resource Ceilings & Accounting:**
   - `maxQueueCapacity=4096`, `maxInlineDrainDepth=16`, `maxDirectoryDepth=512`, `maxEffectiveWorkerSlots=16`, `maxBatchSize=1024`, `maxTaskMetadataBytes=8 MiB`, and `maxTransientMemoryBytes=16 MiB` remain internal unexported constants not loosened by callers.
   - Shared immutable `*fsmeta.DirNode` ancestry with exact-once reference counting; reservation-before-allocation on the single shared `scanTransientBudget`.
5. **Lifecycle, Concurrency & Precedence Guarantees:**
   - `wg.Wait()` → `closeAnchor()` → `stopAfter()` → `queue.close()` → `queue.stats()`.
   - Final `Aggregator.Aggregate()` reaches `Coordinator.UpdateAggregate` before `Finalize()`.
   - Safety-first fatal error precedence (`ErrSafetyViolation` > `ErrUnsupportedCapability` > resource/budget/state > `ErrWorkerPanic`).
   - One active scan per `Manager`; monotonic sequences; immutable terminal-once events; sanitized allowlisted error messages.
6. **Callback Ownership & Lifetime Contract:**
   - `DirSink.OnEntries` and `RunConfig.OnEntries` keep slice/path reservations charged only until callback return; callers relying on the 16 MiB transient bound must not retain slices/strings past return and must not block indefinitely.
   - `deliverEntries` serializes batches across workers and checks `runCtx.Err()` after acquiring `emitMu`.
7. **Privacy & History Redaction Invariants:**
   - `history.Record` and `contracts.HistoryRecord` enforce the exact allowlist (opaque `scan-*` ID, UTC timestamps, duration, terminal status, file/directory counts, two opaque size dimensions, dedup state, error class counts); no paths, filenames, error samples, or telemetry.
   - Wire integer mapping in `internal/app` rejects values exceeding JavaScript `MAX_SAFE_INTEGER` (`9007199254740991`).

---

## 5. Known Limitations

Do not extrapolate beyond these documented, verified boundaries:

1. **Platform & Architecture Scope (`linux && amd64` only):** `internal/platform/linuxfs` uses build tag `//go:build linux && amd64`, hardcoded x86_64 syscall numbers (`__NR_statx = 332`, `__NR_openat2 = 437`), and x86_64 struct-size accounting constants (`72`, `120`, `16`, `8`). ARM64, Windows, and macOS are unimplemented and unclaimed.
2. **Kernel & Environment Requirements:** Requires Linux kernel support for `openat2`, `statx`, and `STATX_MNT_ID` / `STATX_MNT_ID_UNIQUE` (fails closed on older kernels or restrictive seccomp profiles). Real mount-namespace tests pass unprivileged where `unshare -U -r -m` is enabled and require `sudo unshare -m` on locked-down hosts. Ubuntu 24.04 LTS has not yet been tested directly (audited on Ubuntu 26.04.1 LTS / Linux 7.0.0-48-generic).
3. **Budgets Are Application-Level Accounting, Not Total Process RSS:**
   - The 8 MiB task-metadata ceiling and 16 MiB transient-memory ceiling bound application-level reservations inside `dirQueue` and `linuxfs`/`scanTransientBudget`.
   - Explicitly outside both budgets: Go allocator size-class rounding, GC heap headroom, goroutine stacks beyond `4096` B, kernel/FD structures, unused pre-allocated `dirQueue.pending` capacity (`<= 288 KiB` for `cap=4096`), up to 1 unqueued `childTask` per blocked producer (`<= 15 × ~400 B`), ephemeral `BytePtrFromString` syscall copies (`<= 256` B), single pre-worker root entry emission, `Coordinator.tasks` ledger map (`~64–80 B` per scanned directory for scan lifetime), `Coordinator.snapshot.Errors.Samples` (`ErrorSampleCapacity` paths), `Analyzer` retained state (`HardlinkCapacity` keys and `TopFileCapacity` candidate paths), and any slice/strings retained by caller `OnEntries` callbacks after returning.
4. **Cooperative Cancellation Cannot Preempt In-Flight Callbacks or Blocking Kernel I/O:**
   - `OnEntries` takes no `context.Context`; an actively blocked callback holds `emitMu` and its batch reservation until it returns. Pending callbacks waiting on `emitMu` observe cancellation before executing.
   - A worker blocked inside an uninterruptible kernel syscall (e.g., unresponsive storage) cannot be forcibly preempted until the syscall returns.
5. **Maximum Path Depth under `scan.Run`:** `scan.Run` enforces `maxDirectoryDepth = 512`, bounding real Linux paths under `scan.Run` to `<= ~135 KiB` (`4095 + 512*256`); deeper trees fail cleanly with `ErrResourceLimit`. (Paths >256 KiB were verified directly through `linuxfs.Source.ReadDir`.)
6. **Unresolved History Size Semantics:** `history.PersistedSizeBytes` intentionally keeps the exact accounting meaning of persisted `LogicalSizeBytes` vs `HardlinkAccountedSizeBytes` unresolved until product/persistence contracts finalize it.
7. **Unverified Large-Scale Production Benchmarks & Go 1.27 Matrix:** The 1M-entry benchmark was run only on the disposable spike (not yet on the production `linuxfs` + `scan.Run` pipeline), and Phase 2 tests were executed on Go `1.26.8` rather than both Go `1.26` and Go `1.27` CI lines (D-04).

---

## 6. Integration Boundary

### 6.1 Implemented and Accepted in Phase 2 (Pure Go + LinuxFS)
| Package | Responsibility | Phase 2 Status |
|---|---|---|
| `internal/storage/fsmeta` | Pure metadata value types, `DirNode`, `DirTask`, `DirIssue`, `TransientBudget`, `DirSink` | Implemented & accepted |
| `internal/storage/scanmodel` | Pure lifecycle statuses, phases, dedup states, error classes/ops, size measures, snapshots | Implemented & accepted |
| `internal/storage/analyzer` | Pure streaming aggregation, hard-link dedup, bounded largest-file heap & cursor queries | Implemented & accepted |
| `internal/storage/scan` | `Manager`, `Coordinator`, `Run` bounded worker/queue orchestration, `MetadataSource` & `AggregateSink` ports | Implemented & accepted |
| `internal/platform/linuxfs` | Read-only Linux `amd64` `openat2`/`statx`/`getdents64` metadata adapter | Implemented & accepted |
| `internal/history` | Consumer-owned `Writer`/`Reader` ports and validated redacted `Record` model | Port & model accepted; no storage adapter |
| `internal/contracts` | Pure JSON-serializable Wails-facing DTOs and event constants | DTO definitions accepted; not bound to Wails |
| `internal/app` | Pure DTO mapping (`MapScanSnapshot`, `MapProgressEvent`, `MapTerminalEvent`, `MapLargestFiles`, `MapHistoryRecord`) + JS safe-integer checks + import-boundary tests | Pure mapping accepted; not wired to `linuxfs` or Wails |

### 6.2 Outside Phase 2 (Not Implemented; Future Integration Boundary)
- **Composition Root Wiring:** `internal/app` currently does **not** import `internal/platform/linuxfs` (explicitly blocked by `TestProductionImportBoundaries` during Phase 1/2), does **not** wire Wails v3 services or event emitters, and does **not** own application lifecycle/shutdown hooks.
- **Wails v3 & Frontend UI:** No production Wails v3 runtime dependency, generated TypeScript bindings, or React/Tailwind UI exists outside the disposable `spike/wails-v3-readonly-scanner/GearGeeksSpike/` directory.
- **Storage Analyzer Product Features Not Yet Built:** Volume discovery/filesystem usage (`storage/volume`), exclusion rules (`storage/exclusions`), file-type taxonomy/distribution, bounded treemap, directory-detail queries, symlink target text recording, and SQLite history persistence (`internal/persistence/sqlite`) + JSON/CSV/HTML summary export.
- **OS-Level Single-Instance Locking (D-30):** Service-level one-active-scan (`scan.Manager`) is implemented; OS-level process single-instance locking is not yet implemented.

---

## 7. Deferred Work

All items below remain **deferred and unapproved for implementation** in this baseline. Nothing in this report authorizes or starts Phase 3:

- **Phase 3 (and beyond):** Any next engineering phase (whether Wails/UI integration, SQLite persistence, remaining Storage Analyzer features, or provider discovery) is **deferred** pending explicit scoping and owner approval.
- **Cleanup / Mutation Functionality (NO-GO):** No safe-mutation executor, recursive manifest executor, protected-path resolver/catalogue, confirmation-token issuance/consume flow, cleanup audit log, or reclaimed-space measurement.
- **Cache Providers:** No provider registry, provider definitions, or provider activation (`npm`, `uv`, `composer`, `mise`, browsers, IDEs, AWS CLI, Tracker).
- **Elevation / Privileged Helper:** Permanently excluded from P0 (D-26); no sudo, Polkit, privileged daemon, or helper IPC.
- **Hashing / Duplicate Detection:** Deferred; specification addendum contradiction with SA-21 remains unresolved (`Owner Decision Required`).
- **Additional Platforms / Filesystems:** Ubuntu 24.04 verification, ARM64, Windows, macOS, XFS/Btrfs/NTFS/exFAT cleanup, and network filesystems.
- **Release / Governance / P0 Approval:** Apache-2.0 `LICENSE` file, governance/CoC (D-02), formal ratification of ADR-0001 through ADR-0004, production benchmarks on the accepted Phase 2 engine, packaging/signing, and P0 release sign-off.

---

## 8. Git and Repository State

Recorded snapshot from the independent final acceptance audit (`2026-12-22` — **verify via `git status` / `git rev-parse` before acting on it; do not assume unchanged later**):

- **Branch:** `spike/wails-v3-readonly-scanner`
- **HEAD:** `15b38b736b88b8e1f484a53665669c1b4a8c5ef5`
- **Tracked diff (`git diff --stat`):** empty
- **Staged diff (`git diff --cached --stat`):** empty
- **Untracked paths (`git status --short`):**
  - `docs/reports/` (contains `feasibility-spike-report.md` and, upon creation, this `phase-2-closure-handoff-report.md`)
  - `docs/reviews/engineering-contracts-reconciliation.md`
  - `go.mod`
  - `internal/`
  - `spike/`

All original untracked files and the disposable feasibility spike remain preserved; no Git history, staging, commit, push, merge, checkout, reset, rebase, or clean operations were executed.

---

## 9. Handoff Recommendation

### 9.1 Accepted Baseline for Future Work
Future engineering work should build directly on the accepted eight-package Phase 2 core under `internal/` (`fsmeta`, `scanmodel`, `analyzer`, `scan`, `platform/linuxfs`, `history`, `contracts`, `app`) while keeping all Phase 2 safety invariants, fixed internal resource ceilings, import-boundary tests, and race/mount/adversarial tests continuously passing as non-negotiable regression gates.

### 9.2 Prerequisites Before Any Future Phase 3 Proposal
Before proposing or starting Phase 3 implementation, establish and review:
1. **Explicit Phase 3 Scope Definition:** Clearly choose the next narrow vertical (e.g., completing read-only Storage Analyzer features + SQLite history adapter + Wails v3 desktop wiring vs. remaining engineering contracts) without silently expanding into cleanup/mutation.
2. **Git / Branch Hygiene Decision:** Owner decision on committing/promoting the currently untracked Phase 1/Phase 2 implementation, `go.mod`, and reconciliation/closure documentation from the `spike/wails-v3-readonly-scanner` working tree onto an approved integration branch (while deciding disposition of the disposable `spike/` directory).
3. **Open Owner / Contract Decisions (from D-31 & Reconciliation):**
   - Resolve persisted history size semantics (`history.PersistedSizeBytes`), scope-class allowlist, and whether file-type buckets belong in history (D-11 / OQ-04).
   - Resolve the SA-21 vs. hashing/duplicate-detection contradiction in the Storage Analyzer spec.
   - Confirm Go DTOs vs. JSON Schema source-of-truth split for desktop bindings vs. persisted/exported artifacts.
   - Confirm SQLite driver/dependency review (license, CGO/cross-compile, `govulncheck`, WAL/corruption handling) before adding `internal/persistence/sqlite`.
   - Confirm D-04 Go 1.26 + Go 1.27 CI matrix and Ubuntu 24.04 LTS verification plan.
   - Run production-pipeline benchmarks (1M+ entries, deep/wide fan-out, hardlink-heavy trees) against `linuxfs` + `scan.Run` to replace spike-only prototype measurements before ratifying numeric P0 targets.
4. **Formal ADR Ratification & Legal Files:** Keep ADR-0001–ADR-0004 explicitly marked proposed until amended and ratified, and add the Apache-2.0 `LICENSE` file before any external distribution claim.

### 9.3 Authorization Gate
**Explicit product-owner approval is required before starting Phase 3 implementation, adding external dependencies (Wails v3, SQLite driver), modifying import-boundary rules, or performing any Git branch/commit/merge operation.**
