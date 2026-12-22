# GearGeeks Wails v3 Read-Only Scanner Feasibility Spike Report

**Date:** 2026-12-21  
**Status:** Time-boxed feasibility spike evidence — **not** production readiness, **not** an approved architecture, and **not** a claim of full Storage Analyzer acceptance.  
**Branch:** `spike/wails-v3-readonly-scanner` based on `origin/main` `15b38b7`; `main` untouched; no commits, merge, or pull request created.  
**Disposable spike location:** `spike/wails-v3-readonly-scanner/GearGeeksSpike/`  
**Owner decisions context:** [Owner Decision Log](../reviews/owner-decision-log.md), [Implementation Readiness](../reviews/implementation-readiness.md), [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md), [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md).

---

## 1. Executive Summary

The spike demonstrates, on the tested Ubuntu 26.04.1 LTS x86_64 desktop machine, that:

1. **Wails v3.1.0 + Go 1.27.5 + React 19 + TypeScript + Tailwind CSS 4** can be built and run as an Ubuntu desktop application using the installed GTK4 4.22.4 and WebKitGTK 6.0 2.52.6 libraries.
2. React can invoke Go-bound service methods (`StartScan`, `GetScanStatus`, `CancelScan`) and receive Go-emitted events (`scan:progress`, `scan:terminal`) through generated Wails bindings, and the UI renders live progress, terminal snapshots, partial/cancelled notices, and bounded top-N file results.
3. A read-only, metadata-only scanner prototype using `Lstat`/`ReadDir` with bounded worker concurrency, cooperative cancellation, bounded top-N, bounded error samples, and capped hard-link identity tracking satisfies the spike's required behavioral tests and passes `go test` and `go test -race`.
4. On a generated fixture of **1,001,106 entries (1,000,000 regular files, 1,006 directories, 100 symlinks)** on the root ext4 filesystem, repeated headless scans completed in **~628 ms warm** (~1.22 s first run) at the default 4 workers with **~2.72–2.73 MiB heap growth** and **~7.0–7.1 MiB RSS growth** (peak RSS ~52–53 MiB including the Go test-process baseline). These measurements are far below the provisional `≤ 256 MiB above baseline` target, but are **prototype measurements on one fixture/machine**, not product guarantees.
5. Service-level cancellation on the 1M-entry fixture reached a single `cancelled` terminal state in **0.1–0.4 ms** after the cancel call across 50/100/250 ms cancel points, with monotonic event sequences, no progress after terminal, idempotent repeated cancel, and retained partial counts. This is far below the provisional `≤ 2 seconds` target on local storage, with the same caveat that it does not cover blocking network filesystems or unresponsive kernel I/O.
6. The real desktop window displayed live progress on the 1M-entry fixture (106 directories / 105,000 files at 101 ms, sequence 16) and a cancelled terminal snapshot (451 directories / 447,042 files at 368 ms, sequence 22) with an explicit incomplete/lower-bound banner.

**Recommendation:** **CONDITIONAL GO** to proceed to the next narrow read-only engineering phase and to resolve the remaining contracts/verification gaps listed in §9. **NO-GO** for declaring production/P0 release readiness, enabling cleanup, or treating this disposable scaffold as the production architecture.

---

## 2. Tested Environment and Versions

| Item | Verified value |
|---|---|
| Host OS | Ubuntu 26.04.1 LTS (`PRETTY_NAME="Ubuntu 26.04.1 LTS"`) |
| Kernel / architecture | Linux 7.0.0-48-generic, x86_64 |
| CPU / memory | Intel Core i7-10750H, 12 logical CPUs, 15 GiB RAM reported |
| Desktop session | GNOME desktop session (`DISPLAY=:0`); spike app launched with `GDK_BACKEND=x11` |
| Go toolchain used for spike | `go1.27.5 linux/amd64` via `GOTOOLCHAIN=go1.27.5` |
| Host default Go | `go1.26.8 linux/amd64` |
| `go.mod` directive | `go 1.26.0` |
| Wails Go module / CLI | `github.com/wailsapp/wails/v3 v3.1.0` / `wails3 v3.1.0` |
| React / React DOM | `19.3.1` |
| TypeScript | `7.1.2` |
| Vite / React plugin | `8.4.4` / `6.3.1` |
| Tailwind CSS / Vite plugin | `4.3.5` / `4.3.5` |
| `@wailsio/runtime` | `3.1.0` |
| Node / npm | Node `v22.24.0`, npm `10.9.9` |
| GTK4 / WebKitGTK 6.0 | `4.22.4` / `2.52.6` |
| Built desktop binary | `bin/geargeeksspike`, ~11 MB, ELF x86-64, stripped, `go1.27.5`, dynamically linked to `libwebkitgtk-6.0.so.4`, `libgtk-4.so.1`, `libjavascriptcoregtk-6.0.so.1` |
| Package audit reported by Wails build | `npm install`: 51 packages audited, 0 vulnerabilities |

**Platform note:** The official P0 matrix lists Ubuntu 24.04 and 26.04 Desktop x86_64 (D-03). This spike was executed only on Ubuntu 26.04.1 LTS. Ubuntu 24.04 remains unverified here.

---

## 3. Scope of the Disposable Spike

### 3.1 Implemented in the spike

- **Wails desktop bootstrap** (`main.go`): binds `ScanService`, embeds the production frontend build, registers `scan:progress` and `scan:terminal` events, creates a 1180×780 window, and calls service shutdown on application shutdown.
- **Read-only scanner** (`scanner.go`, `stat_linux.go`):
  - Synchronous root validation: rejects empty/NUL/invalid roots, non-directories, symlink roots, and paths resolving through symlinks.
  - Metadata-only traversal with `os.ReadDir` and `os.Lstat`; no file contents are opened or read.
  - Skips symlinks, different-device mount entries, and special files (sockets/FIFOs/devices); never traverses symlinks or special files.
  - Bounded worker pool: default concurrency `4`, allowed `1..16`, bounded job/result channels; all shared aggregate updates happen in the coordinator.
  - Cooperative cancellation through `context.Context`, with partial results retained and status `cancelled`.
  - Aggregates: directory count, regular-file count, logical size, bounded top-N largest regular files (default 10, max 100, deterministic size-desc/path-asc ordering), skipped counts by reason, error count with up to 100 path-bearing samples, error class counts, elapsed duration, status.
  - Hard-link accounting: files with `nlink > 1` are counted once by `(device, inode)` identity within a scan root; identity map capped at `100,000` entries with `DedupIncomplete` flag when exceeded.
  - Permission/I/O errors do not abort the scan; the accessible siblings still contribute and the final status becomes `partial`.
- **Session service** (`scan_service.go`):
  - Exposes only `StartScan`, `GetScanStatus`, and `CancelScan` to bindings; `setEmitter`/`shutdown` are unexported.
  - One active scan at a time; concurrent start returns `ErrScanActive`; a new scan starts only after the prior scan reaches terminal state and releases resources.
  - Backend snapshot is authoritative; scans have IDs and monotonically increasing event sequence numbers.
  - Progress events coalesced at a 50 ms interval (plus phase transitions); exactly one `scan:terminal` event; cancel is idempotent.
- **React frontend** (`frontend/src/App.tsx`):
  - Path/workers/top-N form using generated `ScanService` bindings.
  - Subscribes to `scan:progress` and `scan:terminal`, ignores stale sequences and foreign scan IDs, recovers authoritative state with `GetScanStatus("")` on load and a 500 ms poll while running.
  - Renders status, phase, sequence, elapsed time, root/scan IDs, counts, logical size in binary units, skipped/errors, partial/cancelled lower-bound banner, error samples, and bounded top-N table.
  - No shell commands, filesystem mutations, telemetry, or network reporting.
- **Deterministic fixture generator** (`cmd/fixturegen/main.go`): creates sparse files with deterministic LCG sizes for reproducible synthetic fixtures.
- **Reproducible benchmark/cancellation harness** (`bench_test.go`): gated behind `GEARGEEKS_BENCH_ROOT` / `GEARGEEKS_BENCH_CANCEL_ROOT`, samples Go heap and process RSS every 10 ms, reads `Rusage` CPU counters, and prints JSON result lines.
- **Tests** (`scanner_test.go`): required counting, logical size, empty entries, symlink skipping, permission errors, invalid roots/options, cancellation, bounded top-N vs brute force, concurrency bounds/equivalence, hard-link dedup, read-only invariant, service events/snapshot, concurrent-scan restriction, cancellation/shutdown.

### 3.2 Explicitly not implemented in this spike

This disposable spike does **not** implement or validate the full Storage Analyzer specification. In particular, it does not include:

- Volume discovery, filesystem statistics, disk-usage overview, or AC-SA-01/02 behavior.
- Allocated-size reporting, sparse/compressed/clone accounting, or the full logical-vs-allocated surface (AC-SA-09/10/11). All sizes in the spike are **logical size** from metadata `size`.
- Exclusion rules, default pseudo-filesystem exclusions, or exclusion persistence (SA-13).
- Mount-table identity checks or nested/bind mount integration fixtures (SA-12). The spike only compares `(device)` against the scan root device via `linuxStat`; a bind mount on the same device would not be detected as a boundary.
- Symlink target text recording (SA-08 rule 2); the spike only counts symlinks as skipped.
- File-type distribution, taxonomy, treemap, directory detail queries, large-file pagination/threshold filtering, duplicate detection, or hashing phases.
- Scan history persistence (SQLite per D-11), session close cleanup/crash residue handling, exports, or UI settings.
- Stalled-consumer/event-queue backpressure integration testing in Wails, or goroutine/file-descriptor leak checks over repeated cancels.
- Allocated/memory budget tests for a single directory containing millions of children, or for 1M directories rather than 1M files spread across 1,000 directories.
- Cleanup, provider discovery, protected paths, elevation, or any filesystem mutation path (all intentionally out of scope of this spike).

---

## 4. Verified Build, Binding, Test, and Runtime Facts

### 4.1 Tests and builds (final tree state)

| Command | Result |
|---|---|
| `gofmt -l *.go cmd/fixturegen/main.go` | clean (no files listed) |
| `GOTOOLCHAIN=go1.27.5 go test -count=1 ./...` | `ok geargeeks.local/spike 0.074s`; wall ~0.887 s; scaffold packages `build/android/scripts/deps`, `build/ios`, `build/ios/scripts/deps`, `cmd/fixturegen` have no test files |
| `GOTOOLCHAIN=go1.27.5 go test -race -count=1 ./...` | `ok geargeeks.local/spike 1.146s`; wall ~1.907 s |
| `GOTOOLCHAIN=go1.27.5 go vet ./...` | clean (no output) |
| `cd frontend && npm run build` | `tsc && vite build --mode production`; 48 modules transformed; `dist/index.html` 0.43 kB, CSS 33.53 kB (gzip 6.55 kB), JS 263.10 kB (gzip 81.70 kB); built in ~315 ms |
| `PATH="$HOME/go/bin:$PATH" GOTOOLCHAIN=go1.27.5 wails3 build` | succeeded; binding generation processed 248 packages, 1 service, 3 methods, 0 enums, 6 models, 2 events; output binary `bin/geargeeksspike` ~11 MB |

**Binding verification:** regenerated `frontend/bindings/geargeeks.local/spike/scanservice.ts` exposes only `CancelScan`, `GetScanStatus`, and `StartScan`. Registered events are `scan:progress` and `scan:terminal`.

**Build warnings:** `wails3 build` emitted 9 binding-generator parser warnings because the generator was built with Go 1.26 while analyzing the fetched Go 1.27.5 standard library/source (for example `unknown field rfd/wfd`, `file requires newer Go version go1.27 (application built with go1.26)`). Generation completed and the production build succeeded. Earlier cgo builds also showed GTK deprecation warnings from dependencies; they were non-fatal. This Go-version skew should be resolved or confirmed harmless in CI before production adoption.

### 4.2 Desktop runtime validation

The built binary was launched with `GDK_BACKEND=x11 ./bin/geargeeksspike` on the running GNOME/Xwayland desktop and driven through an X11 ctypes/XTest harness (clicking the real window, typing paths, clicking Start/Cancel). Verified observations:

1. **Window render:** GTK4/WebKitGTK 6.0 window opened at 1180×780 and rendered the React/Tailwind UI.
2. **Small fixture end-to-end:** typing `/tmp/opencode/geargeeks-spike/ui-fixture` and clicking Start produced a completed terminal snapshot in the UI: 5 directories, 4 files, 55.0 MiB logical size, 1 skipped symlink. This confirms React→Go `StartScan`, Go scanner execution, Go→React `scan:progress`/`scan:terminal` event delivery, and terminal snapshot rendering.
3. **Medium fixture:** scanning `/tmp/opencode/geargeeks-spike/ui-medium` (121 directories, 7,200 sparse files) completed and rendered 121 directories, 7,200 files at sequence 8.
4. **Large fixture live progress:** scanning the 1M-entry fixture showed `Scanning`, phase `Analysis`, sequence `16`, elapsed `101 ms`, directories `106`, regular files `105,000`, logical size `51.4 GiB` (55,192,210,602 bytes), skipped/errors `100 / 0`, with an indeterminate progress animation (no fabricated percentage).
5. **Large fixture cancellation:** clicking Cancel produced a single `Cancelled` / `Finalized` terminal snapshot at sequence `22`, elapsed `368 ms`, directories `451`, regular files `447,042`, with the banner: “Incomplete results — lower bound. This scan was cancelled; observed aggregates are retained as partial results.” The Start button became available again and Cancel was disabled.

Screenshots were captured during the session under `/tmp/opencode/geargeeks-spike/` (for example `window-initial.png`, `window-scan-result.png`, `window-large-progress.png`, `window-large-cancelled.png`); these are disposable session artifacts outside the repository, not committed deliverables.

**Runtime caveat:** This was manual/X11-automation confirmation of the single tested environment, not a repeatable CI UI test suite. Accessibility, keyboard-only navigation, light/dark themes, i18n, and error-state visual checks beyond cancellation were not systematically verified.

---

## 5. Reproducible Benchmark Method

### 5.1 Fixture construction

Fixtures were generated with `go run ./cmd/fixturegen` (or built `fixturegen` binary) on `/home/shabayek/dev/.geargeeks-spike-bench` (root ext4 filesystem, outside the repository), then deleted after measurement.

`fixturegen` creates:
- `dirs` leaf directories named `d00000…`, each containing `files-per-dir` sparse files (`O_CREATE|O_EXCL`, `Truncate(size)`, never writing data blocks).
- deterministic file sizes from a 64-bit LCG seeded per fixture in `[min-size, max-size]`.
- optional empty directories and symlinks (all symlinks target a fixture file).
- sparseness means filesystem data usage is negligible; **logical bytes are synthetic sizes**, not real disk consumption.

Fixture summaries recorded by `fixturegen`:

| Fixture | Leaf dirs | Empty dirs | Files | Symlinks | Total entries incl. root | Logical bytes |
|---|---:|---:|---:|---:|---:|---:|
| Small | 10 | 5 | 1,000 | 10 | 1,026 | 2,057,271 |
| Medium | 100 | 5 | 50,000 | 100 | 50,206 | 26,212,343,070 |
| Large | 1,000 | 5 | 1,000,000 | 100 | 1,001,106 | 524,894,302,348 (~488.85 GiB) |

Scanner output matched fixture expectations exactly:
- Small: 16 directories (root + 10 + 5), 1,000 files, 10 skipped symlinks, 0 errors, logical size 2,057,271.
- Medium: 106 directories, 50,000 files, 100 skipped symlinks, 0 errors, logical size 26,212,343,070.
- Large: 1,006 directories, 1,000,000 files, 100 skipped symlinks, 0 errors, logical size 524,894,302,348, top-10 list present.

Large fixture generation time was ~30 seconds.

### 5.2 Measurement method

`bench_test.go` (`TestBenchmarkScanFixture`) was built once with `go test -c -o .../spike.test .` and executed as:

```sh
GEARGEEKS_BENCH_ROOT=<fixture> \
GEARGEEKS_BENCH_CONCURRENCY=<1|4|16> \
GEARGEEKS_BENCH_TOPN=<10|100> \
/tmp/opencode/geargeeks-spike/bench/spike.test \
  -test.run '^TestBenchmarkScanFixture$' -test.v -test.count=1
```

For the primary runs, the same command was wrapped with `/usr/bin/time -v` to capture an external elapsed time and maximum RSS.

Measurement notes:
- Baseline was taken after `runtime.GC()`.
- Heap figures are Go `runtime.MemStats.HeapAlloc` sampled every 10 ms; `heapGrowthBytes = peakHeapAlloc - baselineHeapAlloc`.
- RSS figures are from `/proc/self/statm` resident pages at the same 10 ms interval; baseline includes the Go test binary/runtime (~46 MiB), so **RSS growth** is the incremental scan overhead, while absolute peak RSS includes the test harness.
- CPU figures come from `getrusage(RUSAGE_SELF)` user+system time around the scan.
- Short small-fixture runs (<10 ms) recorded 0 internal samples and used a final post-scan sample; elapsed was measured directly with `time.Since`.
- Runs were executed sequentially on the same machine. The first large run (`large-1`) is notably slower than runs 2–3, consistent with cold filesystem/dentry cache warming; treat the warm runs as the repeatable steady-state observation and disclose both.

---

## 6. Measured Results

### 6.1 Headline fixture benchmarks (default concurrency 4, top-N 10)

| Fixture | Run | Duration (ms) | Directories | Files | Skipped symlinks | Errors | Status | Heap growth | RSS growth | CPU total |
|---|---:|---:|---:|---:|---:|---:|---|---:|---:|---:|
| Small | 1 | 1 (0.96 ms) | 16 | 1,000 | 10 | 0 | completed | 0.59 MiB | 1.20 MiB | 0.0035 s |
| Small | 2 | 0 (0.86 ms) | 16 | 1,000 | 10 | 0 | completed | 0.58 MiB | 1.16 MiB | 0.0034 s |
| Small | 3 | 0 (0.91 ms) | 16 | 1,000 | 10 | 0 | completed | 0.59 MiB | 1.07 MiB | 0.0032 s |
| Medium | 1 | 30 (30.90 ms) | 106 | 50,000 | 100 | 0 | completed | 2.54 MiB | 5.65 MiB | 0.129 s |
| Medium | 2 | 31 (31.24 ms) | 106 | 50,000 | 100 | 0 | completed | 2.21 MiB | 5.94 MiB | 0.127 s |
| Medium | 3 | 31 (31.07 ms) | 106 | 50,000 | 100 | 0 | completed | 2.63 MiB | 5.79 MiB | 0.128 s |
| Large | 1 (first) | 1,224 | 1,006 | 1,000,000 | 100 | 0 | completed | 3.09 MiB (3.24 MB) | 6.39 MiB (6.71 MB) | 5.011 s |
| Large | 2 (warm) | 627 (627.88 ms) | 1,006 | 1,000,000 | 100 | 0 | completed | 2.72 MiB (2.85 MB) | 7.02 MiB (7.36 MB) | 2.644 s |
| Large | 3 (warm) | 629 (629.23 ms) | 1,006 | 1,000,000 | 100 | 0 | completed | 2.73 MiB (2.86 MB) | 7.06 MiB (7.41 MB) | 2.628 s |

Additional absolute peak values for the large warm runs:
- Peak heap allocation: ~3.11–3.12 MiB (3,258,296–3,269,360 bytes) versus ~0.40 MiB baseline.
- Peak process RSS: ~53.1–53.3 MiB including test runtime baseline of ~46.3 MiB.
- External `/usr/bin/time -v` on large warm run 2: wall `0:00.66`, user `1.23 s`, system `1.43 s`, CPU `405%`, maximum RSS `54,228 kB` (~52.96 MiB). This independently corroborates the internal RSS sampling.

### 6.2 Concurrency and top-N sensitivity on the 1M-entry fixture

| Scenario | Concurrency | Top-N | Duration (ms) | Heap growth | RSS growth | CPU total | Top list length |
|---|---:|---:|---:|---:|---:|---:|---:|
| Large default | 4 | 10 | 627.88 (warm) | 2.72 MiB | 7.02 MiB | 2.644 s | 10 |
| Large min | 1 | 10 | 2,052.03 | 3.23 MiB | 5.72 MiB | 2.216 s | 10 |
| Large max | 16 | 10 | 432.96 | 11.78 MiB | 17.30 MiB | 3.852 s | 10 |
| Large top-100 | 4 | 100 | 674.18 | 2.74 MiB | 6.18 MiB | 2.847 s | 100 |

Medium-fixture snapshots for comparison:
- Concurrency 1: 98.47 ms; heap growth 3.01 MiB; RSS growth 5.36 MiB; CPU 0.107 s.
- Concurrency 16: 23.34 ms; heap growth 5.21 MiB; RSS growth 9.78 MiB; CPU 0.201 s.
- Top-N 100 at concurrency 4: 32.30 ms; heap growth 2.74 MiB; top list length 100.

Observations:
- Increasing workers improved wall time on this local warm-cache workload (1 → 4 → 16 workers: ~2,052 → ~628 → ~433 ms on large), while heap/RSS overhead increased at 16 workers (bounded channel buffers/workers), still far below the provisional memory ceiling.
- Top-N 100 changed memory negligibly relative to top-N 10 on the large fixture, consistent with the heap-based bounded top-K structure.
- All configurations returned identical counts, logical size, skipped counts, error status, and top-file identity/ranking for the same fixture.

### 6.3 Permission-error fixture

A small fixture (`errors`) contained one accessible directory with 5 sparse files plus a `locked-subdir` containing a 2,048-byte file and permissions set to `000` during the measurement (restored before cleanup). Result:

- Status: `partial`
- Directories: 3 (root, `d00000`, `locked-subdir`)
- Regular files: 5 (accessible files only)
- Logical size: 9,365 bytes (lower bound; locked subtree unknown)
- ErrorCount: 1; ErrorClasses: `[{Class:"permission", Count:1}]`; ErrorsTruncated: false
- Error sample: path `.../errors/locked-subdir`, op `readdir`, class `permission`, message `open .../errors/locked-subdir: permission denied`
- Duration: ~0.16 ms; heap growth ~36 KiB
- The scan continued and counted accessible siblings rather than aborting or reporting the locked directory as zero.

### 6.4 Cancellation benchmark on the 1M-entry fixture

`TestBenchmarkCancelScanFixture` used the real `ScanService` with a recording emitter, waited a configured delay after `StartScan`, called `CancelScan`, and measured time until the terminal event was received. Results:

| Cancel delay | Cancel→terminal latency | Status | Directories | Files | Logical bytes | Progress events | Terminal events | Progress after terminal | Sequences monotonic | Idempotent cancel | Snapshot matches terminal |
|---:|---:|---|---:|---:|---:|---:|---:|---:|---|---|---|
| 50 ms | 423 µs (0.42 ms) | cancelled | 78 | 73,415 | 38,548,471,886 | 2 | 1 | 0 | yes | yes | yes |
| 100 ms | 378 µs (0.38 ms) | cancelled | 160 | 156,445 | 82,198,044,562 | 3 | 1 | 0 | yes | yes | yes |
| 250 ms | 106 µs (0.11 ms) | cancelled | 402 | 399,853 | 209,908,735,150 | 6 | 1 | 0 | yes | yes | yes |

The retained partial counts increase with the cancel delay, confirming results observed before cancellation are preserved and labeled `cancelled`. The measured latency reflects workers reaching short metadata syscalls and exiting; it does not characterize uninterruptible kernel I/O, network/FUSE filesystems, or very slow storage.

### 6.5 Memory interpretation against the provisional target

Provisional AC-SA-14 target: peak memory growth `≤ 256 MiB` above baseline for at least 1,000,000 generated entries. On the 1,001,106-entry large fixture at default concurrency:

- Heap growth: **~2.7 MiB** (~1.1% of the 256 MiB provisional ceiling)
- RSS growth: **~7.0 MiB** (~2.7% of the 256 MiB provisional ceiling)
- At maximum tested concurrency 16: heap growth ~11.8 MiB, RSS growth ~17.3 MiB (still ~6.8% of ceiling)

These measurements are positive prototype evidence, not acceptance sign-off: the fixture spreads 1M files across only 1,000 directories, uses sparse files/no file-content reads, and does not exercise 1M directories, a single directory with 1M children, 100k+ distinct hard-linked identities, or a stalled frontend consumer.

---

## 7. Assumptions and Limitations

1. **Single machine/filesystem:** All measurements are on one Ubuntu 26.04.1 LTS x86_64 machine with ext4 root filesystem and local NVMe storage, warm cache for repeated runs. Results are not claims for Ubuntu 24.04, XFS/Btrfs/NTFS/exFAT, network filesystems, external drives, or slower hardware.
2. **Synthetic fixture shape:** The large fixture is 1M sparse files distributed as 1,000 files per directory across 1,000 directories, plus 5 empty dirs and 100 symlinks (1,001,106 total entries). Logical size is synthetic. There are no hard links, special files, or permission errors in the large fixture.
3. **Per-directory memory bound:** `os.ReadDir(dir)` loads one directory's entries at a time, while the coordinator retains a queue of pending directory paths and the top-N/hard-link/error aggregates. Memory therefore scales with the largest single directory and the number of pending directories, not strictly with total visited files. This was not challenged beyond the fixture shape above.
4. **Hard-link cap path unverified by large fixture:** The scanner caps tracked identities at 100,000 and flips `DedupIncomplete`, but the large fixture had no hard links and no automated test/benchmark exceeded the cap (only single hard-link dedup was tested). Exactness and behavior at the cap remain unvalidated under load.
5. **Mount boundaries:** Boundary detection is device-ID comparison against the scan root device (`stat_linux.go`). It is Linux-specific and does not detect same-device bind mounts or consult mount tables; no real nested/bind mount integration test was run.
6. **Wails/Go version skew:** Build uses Go 1.27.5 via `GOTOOLCHAIN`, while `go.mod` declares `go 1.26.0`. The Wails v3.1.0 binding generator emitted Go 1.26-analyzing-1.27 warnings; tests/build still succeeded, but CI compatibility for both Go 1.26 and 1.27 lines (D-04) is not fully validated.
7. **No process/FD leak soak:** Cancellation path is covered by tests and a 3-point benchmark, but repeated start/cancel iterations with goroutine and file-descriptor accounting were not run.
8. **UI verification depth:** Desktop interaction was manually automated with X11 events; the production UI test stack (Vitest/RTL/Playwright/accessibility) and visual checks for all error/partial states were not implemented in the spike.
9. **No persistence/session history:** D-11 SQLite summary history, session-only detail cleanup on close, startup recovery, and exports were not part of this spike.
10. **Disposable scaffold:** The Wails-generated project structure, package layout (`package main` plus flat files), and any generated assets are spike input only. D-31 package layout/interfaces/error taxonomy remains unratified; this code is not a production scaffold.
11. **No commits:** All spike files are untracked on the spike branch; no commit, merge, or PR was created, and no existing docs/directories were restructured.

---

## 8. Requirements Traceability (Spike Level)

| Spike requirement | Evidence | Caveat |
|---|---|---|
| Wails v3 build/runtime on Ubuntu | `wails3 build`, 11 MB binary, GTK4 window rendered | Only Ubuntu 26.04.1 tested; binding generator warnings |
| React↔Go bindings | Generated `scanservice.ts` with 3 methods; desktop typed path invoked `StartScan` and rendered result | Manual X11 harness, not CI UI suite |
| Go→React events | `scan:progress` / `scan:terminal` observed in desktop live progress and terminal/cancelled UI | Event ordering/service tests plus desktop smoke |
| Read-only metadata scanner | `Lstat`/`ReadDir` only; `TestScanIsReadOnly` checks contents/metadata/tree unchanged; no shell/content-read/network code in scanner | Full platform adapter/allocated-size work deferred |
| Reject empty/invalid/symlink roots | `TestValidateRootRejectsInvalidInputs` | — |
| Counting, logical size, empty dirs/files | `TestScanCountsLogicalSizeAndEmptyEntries`; fixtures match expected sums/counts | Logical size only |
| Symlink skipping without traversal | `TestScanSkipsSymlinksWithoutFollowing`; large fixture 100 symlinks skipped | Target text not recorded (spec gap) |
| Permission errors/partial status | `TestScanPermissionErrorIsReportedAndPartial`; benchmark error fixture returned `partial` with error sample/class | UI partial state not driven in desktop test |
| Cancellation/partial retention | Unit/service tests; 3-point large-fixture benchmark (0.1–0.4 ms); desktop cancelled UI and terminal state | Not tested on blocking/network I/O |
| Bounded top-N | Randomized brute-force property test; top-10/100 fixture runs | Heap-based top-K validated |
| Large tree (≥1M entries) | 1,001,106-entry fixture; ~628 ms warm, ~2.7 MiB heap growth, ~7.0 MiB RSS growth | One fixture shape/machine; targets provisional |
| Concurrent-scan restriction / one active | `ErrScanActive` service test; new scan starts after cancellation terminal | Single app instance only; OS-level lock per D-30 not implemented |
| Race detector | `go test -race -count=1 ./...` passes (`ok ... 1.146s`) | — |
| Frontend build | `npm run build` succeeds | No frontend unit/E2E test suite added |
| Reproducible benchmarks | `fixturegen` + env-gated `bench_test.go` JSON outputs and commands | Fixture/output temp files removed after measurement |

---

## 9. Unresolved Questions and Follow-Up Gates

1. **Budget/fixture approval (AC-Q2, AC-SA-14):** The measured values strongly beat the provisional ≤256 MiB / ≤2 s targets on this fixture, but the fixture shape and numeric ceilings still need product-owner/engineering approval, including definitions for worst-case directory fan-out and hard-link-heavy trees.
2. **Go version matrix (D-04):** Decide supported build/CI versions (minimum Go 1.26, development Go 1.27) and eliminate or formally accept the Wails v3.1.0 binding-generator warnings when run under Go 1.27.5. Also verify the full `wails3 build` path on Ubuntu 24.04.
3. **Result/contract model (D-31):** Package layout, typed errors, DTO/schema source of truth, status naming (spec says `complete`/`partial`/`cancelled`/`failed`; spike uses `completed`/`partial`/`cancelled`/`failed`), phase taxonomy (spike uses discovery/analysis/aggregation/finalized; addendum mentions hashing), and authoritative query surface remain to be finalized before production code.
4. **Hard-link strategy (D-28):** Validate bounded identity tracking above 100,000 identities, `DedupIncomplete` semantics, and memory behavior with deterministic hard-link fixtures/benchmarks; decide whether partitioned on-disk tracking is required.
5. **Memory bounds under adversarial shapes:** Add benchmark fixtures with 1M directories, a single directory with very large fan-out, and a deliberately stalled event consumer; verify bounded queues, backpressure, and no unbounded pending-directory queue growth.
6. **Mount/bind-mount handling (SA-12/D-03):** Replace/device-check with a normative mount identity resolver and run real nested-mount/bind-mount fixtures on the claimed filesystem. Verify no mount-boundary crossing and no duplicate counting.
7. **Scanner feature completeness before acceptance:** Implement and test volume discovery/usage (AC-SA-01/02), allocated size (AC-SA-09/10/11), exclusions (AC-SA-11), symlink target reporting (AC-SA-07), file-type distribution (AC-SA-05), treemap (AC-SA-12), directory details, bounded large-file query semantics, and summary history/session cleanup per D-11.
8. **Resource-leak/soak tests:** Add repeated start/cancel iterations with goroutine and file-descriptor counts, plus shutdown/crash-residue verification.
9. **UI/test harness:** Add automated frontend tests (unit/component/Playwright/accessibility) and verify partial/error states visually in addition to cancelled/completed.
10. **Cleanup remains prohibited:** No cleanup code, provider enablement, elevation, or safe-mutation contract was implemented or validated here; all cleanup release gates in [Implementation Readiness](../reviews/implementation-readiness.md) remain in force.

---

## 10. Recommendation

### **CONDITIONAL GO**

- **GO for the Wails v3 + Go + React/TypeScript/Tailwind approach on the tested Ubuntu 26.04 x86_64 environment:** build, bindings, events, desktop runtime, read-only scanner behavior, race tests, and reproducible benchmarks all succeeded with substantial margin against the provisional resource/cancellation targets on the tested fixture.
- **CONDITIONAL on** resolving the follow-up gates in §9 before production adoption or P0 acceptance: approve the benchmark fixture/budgets, resolve Go-version/binding-generator warnings and verify Ubuntu 24.04, ratify D-31 contracts, complete the full read-only Storage Analyzer requirements, and validate hard-link/mount/large-fan-out/stalled-consumer/leak scenarios.
- **NO-GO for production/P0 release or cleanup:** this spike is disposable, does not implement the full specification, does not verify all claimed platform/filesystem combinations, and does not demonstrate or approve any cleanup, audit, confirmation-token, protected-path, or safe-mutation capability.

---

## 11. Reproduction Commands

From `spike/wails-v3-readonly-scanner/GearGeeksSpike/`:

```sh
# Tests and race checks
GOTOOLCHAIN=go1.27.5 go test -count=1 ./...
GOTOOLCHAIN=go1.27.5 go test -race -count=1 ./...

# Frontend production build
(cd frontend && npm run build)

# Wails production build
PATH="$HOME/go/bin:$PATH" GOTOOLCHAIN=go1.27.5 wails3 build

# Fixture generation (example: large 1,000,000-file sparse fixture; choose a path outside the repo)
GOTOOLCHAIN=go1.27.5 go run ./cmd/fixturegen \
  -root /path/to/bench/large \
  -dirs 1000 -files-per-dir 1000 -min-size 0 -max-size 1048576 \
  -empty-dirs 5 -symlinks 100 -seed 303

# Headless benchmark (JSON BENCH_RESULT line on stdout)
GOTOOLCHAIN=go1.27.5 go test -c -o /tmp/opencode/geargeeks-spike/bench/spike.test .
GEARGEEKS_BENCH_ROOT=/path/to/bench/large \
GEARGEEKS_BENCH_CONCURRENCY=4 GEARGEEKS_BENCH_TOPN=10 \
/tmp/opencode/geargeeks-spike/bench/spike.test \
  -test.run '^TestBenchmarkScanFixture$' -test.v -test.count=1

# Cancellation benchmark (JSON CANCEL_RESULT line on stdout)
GEARGEEKS_BENCH_CANCEL_ROOT=/path/to/bench/large \
GEARGEEKS_BENCH_CANCEL_AFTER_MS=100 \
/tmp/opencode/geargeeks-spike/bench/spike.test \
  -test.run '^TestBenchmarkCancelScanFixture$' -test.v -test.count=1
```

After benchmarking, remove generated fixtures outside the repository. No benchmark fixtures were retained in the workspace.
