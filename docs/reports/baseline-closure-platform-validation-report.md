# GearGeeks — Baseline Closure & Platform Validation Report

- **Date:** 2026-12-22
- **Branch:** `feat/baseline-closure-platform-validation` (local, uncommitted, unpushed)
- **Worktree:** `/home/shabayek/dev/go/geargeeks-baseline-closure`
- **Verified base (`origin/main`):** `be60abb09e127a98b70899c9b8bf4b7c4a4b09bd` (`origin/main`)
- **Status:** Baseline findings closed and validated locally on Ubuntu 26.04.1 LTS x86_64; **Ubuntu 24.04 LTS live validation, hosted CI execution, and canonical license authorization remain pending**. Cleanup/mutation and P0 release remain **NO-GO**.

---

## 1. Scope

This report records the implementation and validation evidence for the authorized baseline-closure workstreams W1–W6:

- **W1:** Close `AUD-LOW-1` (`ENOTDIR`/`ELOOP` wording with unchanged fail-closed behavior), `AUD-LOW-2` (direct automount-trigger rejection test), and `AUD-LOW-3` (out-of-order overlapping `useVolumes` response test).
- **W2:** Run full Go, frontend, dependency/import-boundary, and Wails validation.
- **W3/W4:** Validate the real Ubuntu 26.04 GNOME/ext4 host and attempt the approved Ubuntu 24.04 matrix; separate automated from live desktop evidence.
- **W5:** Add the minimal Linux CI workflow.
- **W6:** Reconcile stale status documentation without changing licensing metadata, adding `LICENSE`, or changing the release verdict.

No destructive cleanup, filesystem mutation, persistence, packaging, or release work was performed.

---

## 2. Tested Environment

| Component | Observed value |
|---|---|
| Host OS | Ubuntu 26.04.1 LTS (`VERSION_ID="26.04"`, `ID=ubuntu`) |
| Kernel / architecture | `Linux 7.0.0-48-generic x86_64 GNU/Linux` |
| Session | `XDG_SESSION_TYPE=wayland`, `XDG_CURRENT_DESKTOP=ubuntu:GNOME`, `WAYLAND_DISPLAY=wayland-0` |
| Root filesystem | `/dev/nvme0n1p6` mounted at `/`, `ext4` (`findmnt -T /`) |
| Go | `go1.26.8 linux/amd64` |
| Node.js / npm | `v22.24.0` / `10.9.9` |
| Wails v3 CLI | `v3.1.0` |
| GTK4 | `4.22.4` (`pkg-config --modversion gtk4`) |
| WebKitGTK 6.0 | `2.52.6` (`pkg-config --modversion webkitgtk-6.0`) |

The desktop smoke executable linked the expected system libraries: `libgtk-4.so.1`, `libwebkitgtk-6.0.so.4`, and `libjavascriptcoregtk-6.0.so.1`.

---

## 3. W1 Finding Closure

### 3.1 `AUD-LOW-1` — fail-closed probe wording

- **Changed:** `internal/storage/volume/volume.go` (`sanitizeProbeIssue`) now reports:
  - `IssueNotFound`: `"Volume mount point is missing, has vanished, or is no longer a directory."`
  - `IssueUnsupported`: `"Volume mount point could not be verified safely because its path or mount is unsupported."`
- The errno classification and fail-closed behavior are unchanged; only the sanitized user-facing reason text was corrected.
- **Coverage:** `TestSanitizeProbeIssueWording` in `internal/storage/volume/volume_test.go` verifies all sanitized issue messages, including permission denied, I/O, resource limit, and unknown fallback. `TestClassifyProbeErrnoPreservesFailClosedClasses` in `internal/platform/linuxfs/volumes_test.go` verifies the underlying fail-closed errno classes remain unchanged.
- **Result:** PASS.

### 3.2 `AUD-LOW-2` — direct automount-trigger rejection

- **Added:** `internal/platform/linuxfs/volumes_test.go` `TestVolumeSourceRejectsAutomountTriggerDescriptor`: supplies a mount entry whose statx result reports the Linux automount attribute (with a valid legacy mount identity fallback so the test fails if the automount check is removed), then verifies the volume fails closed as `IssueUnsupported`, `Accessible == false`, no verified mount identity, no leaked descriptors, and at most two open descriptors during probing.
- **Result:** PASS.

### 3.3 `AUD-LOW-3` — overlapping out-of-order `useVolumes` responses

- **Added:** `frontend/src/App.test.tsx` test `"ignores an earlier overlapping volume response that resolves after the latest request"`.
- The test renders `<App />` inside `StrictMode`, triggers two pending volume requests, resolves the second (latest) request first, then resolves the first (stale) request, and verifies the latest volume card remains rendered, the stale card never appears, loading state is cleared, and the grid is shown.
- **Result:** PASS (part of frontend `npm test`: 3 files, 32 tests passed).

---

## 4. Automated Validation (Ubuntu 26.04.1 LTS x86_64)

All commands were run from the isolated worktree against the current uncommitted baseline.

| Gate / command | Exit | Result |
|---|---:|---|
| `gofmt -l main.go internal` | `0` | Empty output |
| `go mod verify` | `0` | `all modules verified` |
| `go vet ./...` | `0` | Clean |
| `go test -count=1 ./...` | `0` | PASS: `internal/app`, `contracts`, `history`, `platform/linuxfs`, `storage/analyzer`, `storage/fsmeta`, `storage/scan`, `storage/scanmodel`, `storage/volume`; root has no test files |
| `go test -race -count=1 ./...` | `0` | PASS for the same packages |
| Explicit import/dependency policy tests (below) | `0` | All 3 PASS |
| `go test -count=1 -v ./internal/storage/volume -run 'TestSanitizeProbeIssueWording$'` | `0` | PASS (6 subtests) |
| `go test -count=1 -v ./internal/platform/linuxfs -run 'TestClassifyProbeErrnoPreservesFailClosedClasses\|TestVolumeSourceRejectsAutomountTriggerDescriptor$'` | `0` | PASS (8 errno subtests + automount test) |
| `go test -count=1 -v ./internal/platform/linuxfs -run 'Test(NestedMountBoundaryRealMount\|SameDeviceBindMountBoundaryRealMount)$'` | `0` | Both PASS |
| `(cd frontend && npm ci)` | `0` | 127 packages installed; 0 vulnerabilities |
| `(cd frontend && npm test)` | `0` | Vitest 5.1.2: 3 test files passed, 32 tests passed |
| `(cd frontend && npm run build)` | `0` | `tsc --noEmit` + Vite production build passed (73 modules; `index-BELnO7ZW.js` 288.75 kB) |
| `(cd frontend && npm audit --audit-level=high)` | `0` | `found 0 vulnerabilities` |
| `wails3 generate bindings -f '-tags production -trimpath -buildvcs=false -ldflags="-w -s"' -clean=true -ts -i` | `0` | 245 packages, 2 services, 4 methods, 0 enums, 11 models, 2 events processed; `frontend/bindings` unchanged |
| `wails3 build` | `0` | Build task succeeded; `bin/geargeeks` produced (10,307,496 bytes) |

Full local validation log: `/tmp/geargeeks-baseline-closure-final-validation.txt`. The real-mount boundary tests were rerun separately after initial log capture and appended to that log.

Explicit policy test command:

```text
go test -count=1 -v ./internal/app -run 'Test(ProductionImportBoundaries|NoSQLOrUnapprovedDependenciesInGoMod|ActualGoDependencyGraphHasNoExternalOrForbiddenPackages)$'
```

Result: `TestProductionImportBoundaries`, `TestNoSQLOrUnapprovedDependenciesInGoMod`, and `TestActualGoDependencyGraphHasNoExternalOrForbiddenPackages` all PASS.

### Linux/host-specific automated evidence

The full Go suite ran on the real Ubuntu 26.04.1 host with `/dev/nvme0n1p6` ext4 mounted at `/`. The real-mount boundary tests above passed, as did the Wails build and the live desktop smoke in §6.

---

## 5. Ubuntu Validation Matrix

| Target | Automated validation | Live desktop validation | Status |
|---|---|---|---|
| Ubuntu 26.04.1 LTS Desktop x86_64, GNOME Wayland, ext4 root | Full Go suite (test/race/vet/format/mod verify), boundary/dependency tests, frontend tests/build/audit, Wails binding build | Real GTK4/WebKitGTK AT-SPI-driven smoke; see §6 | **Validated on this host (with documented live-smoke limitations)** |
| Ubuntu 24.04 LTS Desktop x86_64, GNOME, ext4 | Not run locally; minimal headless CI job targets `ubuntu-24.04` but has not executed in GitHub Actions | **Not run** — no Ubuntu 24.04 host available | **Pending live validation** |
| Ubuntu 26.04 with `GDK_BACKEND=x11` (XWayland/X11 backend) | Same executable and host | Repeat launch and full `/` read-only scan completed with documented **Partial** result; see §6 | **Validated as a backend check on the same 26.04 host, not a separate OS** |
| Ubuntu 24.04/26.04 non-ext4 (e.g., vfat `/boot/efi`) or non-GNOME variants | Inventory/display behavior only; no support claim | vfat EFI volume correctly shown as unsupported on 26.04 | **Not claimed as fully supported; best-effort outside P0** |
| Windows / macOS / Ubuntu Server / ARM64 / other filesystems | Not implemented / not validated | Not run | **Out of scope / deferred** |

Ubuntu 24.04 LTS is an approved P0 target, so its unvalidated state remains a release and support-claim gate; it is not reported as passed.

---

## 6. Live GTK4/WebKitGTK Desktop Smoke

### 6.1 Method and evidence

- The real built executable (`bin/geargeeks`) was launched in the real Ubuntu 26.04 GNOME Wayland desktop session.
- Interactions were performed and observed through **AT-SPI accessibility-tree automation**, plus application stdout/stderr logs. This is real runtime evidence for GTK4/WebKitGTK composition and backend behavior, but **not** a human visual review.
- Persisted evidence:
  - `/tmp/geargeeks-live-atspi-after-scan.txt` — final AT-SPI tree after the X11-backend full `/` scan and diagnostics interaction.
  - `/tmp/geargeeks-smoke.log` and `/tmp/geargeeks-smoke-x11.log` — application logs (each contains only the WebKitGC signal-handler notice `Overriding existing handler for signal 10...`).
- Wayland-session refresh/cancel observations below were recorded during the live AT-SPI-driven session; the persisted final AT-SPI tree is from the X11-backend session.
- Live screenshot capture failed with the available tooling; no screenshot evidence was captured.

### 6.2 Wayland session observations

- Window/document appeared with title **GearGeeks** / **GearGeeks — Storage Analyzer**, heading `GearGeeks`, section `READ-ONLY`, and bounded read-only scan subtitle.
- **Storage Overview** showed 2 volumes:
  - **Root Filesystem** `/` — `nvme0n1p6`, `ext4`, `Supported`, `Read-Write`, approximately `140 GiB total`, with separate statfs/free/reserved figures.
  - **EFI System** `/boot/efi` — `nvme0n1p1`, `vfat`, `Unsupported`, with the explanation that vfat is not yet verified for official support and only ext4 is currently supported.
- **Refresh Volumes** was triggered and volume cards remained available.
- **Start Scan / progress / Cancel Scan** was exercised; scan reached a terminal cancelled state in the UI.
- The app was closed cleanly through the window close action; the process exited and the log contained no application errors beyond the WebKitGC signal-handler notice.

### 6.3 X11-backend repeat session observations

- Launched the same binary with `GDK_BACKEND=x11` on the same Ubuntu 26.04.1 host.
- Repeat launch rendered the same window and volume overview; `/` was selected via its toggle and scanned read-only.
- A full read-only `/` scan reached terminal state **Partial** in approximately 19.7 seconds after enumerating **534,524** entries. The app explained that one or more entries could not be read or deduplication accounting was degraded, so totals are lower-bound/approximate rather than complete coverage.
- Diagnostics showed a sanitized local-session error summary with permission-denied errors and bounded samples: **100** samples shown and **86** additional samples omitted to keep memory bounded. **Hide Samples / Show Samples** toggled the sample view, and **Refresh Volumes** was exercised.
- The app closed cleanly; the process exited and the log contained no application errors beyond the WebKitGC signal-handler notice.

### 6.4 Live-smoke limitations and manual follow-ups

The following were **not** completed interactively on a real desktop and remain manual validation items:

- Human visual inspection and screenshot-based review of rendering, typography, spacing, focus indicators, hover/active styling, contrast, and high-DPI/scaling.
- Keyboard-only path entry, Escape behavior during overlapping/async states, and full keyboard navigation on a live desktop (Escape and overlapping-response logic are covered by jsdom tests only).
- Interactive window resizing/maximizing/minimizing, multi-monitor placement, and long-running resource/memory soak behavior.
- Screen-reader spoken output and broader assistive-technology workflows beyond the observed AT-SPI tree.
- Any real Ubuntu 24.04 LTS desktop smoke (separate host required).
- Any cleanup/provider/privileged workflow (not implemented and intentionally out of scope).

---

## 7. Minimal CI Workflow

Added `.github/workflows/ci.yml`:

- **Triggers:** `pull_request` and `push` to `main`.
- **Permissions:** `contents: read` only; no secrets or write token permissions.
- **Concurrency:** cancels superseded runs per workflow/ref.
- **Job:** single `linux-validation` job on `runs-on: ubuntu-24.04`, timeout 25 minutes.
- **Pinned actions (immutable SHAs, tags verified via `git ls-remote`):**
  - `actions/checkout@11d5960a326750d5838078e36cf38b85af677262` (`v4.4.0`)
  - `actions/setup-go@40f1582b2485089dde7abd97c1529aa768e1baff` (`v5.6.0`)
  - `actions/setup-node@49933ea5288caeca8642d1e84afbd3f7d6820020` (`v4.4.0`)
- **Steps:** installs `libgtk-4-dev` and `libwebkitgtk-6.0-dev`; sets up Go from `go.mod`; sets up Node.js 22 with npm cache; runs `npm ci`, `npm test`, `npm run build`; checks `gofmt -l main.go internal` is empty; runs `go mod verify`, `go vet ./...`, `go test -count=1 -timeout=10m ./...`, `go test -race -count=1 -timeout=10m ./...`, and the three explicit import/dependency policy tests; installs `wails3@v3.1.0`; regenerates canonical bindings and fails if `frontend/bindings` changes; runs `wails3 build`.
- **Validation status:** workflow YAML was syntax-parsed locally with Python/PyYAML. It has **not** run in hosted GitHub Actions because this branch is uncommitted/unpushed. Hosted CI execution on the phase PR remains pending.
- **Go toolchain policy note:** the workflow derives Go from `go.mod` (`go 1.26.0`) and runs current patched Go 1.26.x. The recorded D-04 direction includes Go 1.27 development/CI compatibility validation; whether to add a Go 1.27 matrix leg or pin another setup remains a pending owner/CI policy decision and is tracked in §10.
- **Scope:** CI is headless and does not replace the live GNOME/GTK4/WebKitGTK desktop smoke in §6 or Ubuntu 24.04 real-host validation in §5.

---

## 8. Documentation Reconciliation

Stale documentation-phase statements were reconciled only where necessary to reflect the implemented read-only baseline, the 26.04 validation evidence, and the preserved NO-GO release status. Historical dated reports, decision records, and the owner decision log were not rewritten.

| File | Change |
|---|---|
| `README.md` | Replaced documentation-phase status banner and "none implemented"/contribution wording with read-only Linux baseline status; linked this report; kept release/platform/license caveats. |
| `CONTRIBUTING.md` | Updated current-phase header, contribution scope/testing expectations, explicit out-of-scope list, and license text to cite D-01 Apache-2.0 selection while stating canonical `LICENSE`/CoC remain required. |
| `SECURITY.md` | Updated project status and supported-versions wording to pre-release read-only baseline; preserved report handling and security-relevance categories; linked this report. |
| `docs/product/project-identity.md` | Updated status/at-a-glance table/current phase/open-question framing (PI-1 license selection status, PI-3 platform validation pending); preserved historical framing. |
| `docs/product/feature-catalog.md` | Narrowed module status from "none implemented" to the limited read-only M03 slice; preserved M04 cleanup as unimplemented. |
| `docs/reviews/implementation-readiness.md` | Updated header status and added §11 dated baseline-closure/validation update; explicitly retained cleanup and P0 release **NO-GO** and pending gates. |
| `docs/specifications/storage-management/overview.md`, `storage-analyzer.md`, `acceptance-criteria.md`, `smart-cleanup.md`, `protected-paths.md`, `cache-providers.md` | Corrected stale "no scanner/cleanup code exists" status headers to the actual read-only baseline vs unimplemented cleanup/remaining analyzer surfaces. |
| `docs/architecture/storage-module-architecture.md` | Corrected status header from "no Go packages/Wails/React exist" to narrow baseline exists, architecture still unratified. |
| `.gitignore` | Updated stale "documentation-only" comment; ignore rules unchanged. |

All relative links added or referenced by these edits resolve to files in the repository (including this report).

---

## 9. License and Dependency-License Assessment

- `docs/reviews/owner-decision-log.md` records **D-01: Apache License 2.0 selected**.
- No canonical `LICENSE` file exists at the verified baseline, and **no `LICENSE`, `NOTICE`, package license metadata, or copyright/attribution text was added or changed in this work**.
- Documentation was corrected only to avoid claiming "no license selected": it now states that Apache-2.0 is selected by D-01 while the canonical `LICENSE` file, any `NOTICE`/attribution policy, and exact copyright holder metadata are still required before the repository has a complete license grant.
- Lockfile inventory from prior assessment (not a completed legal review) showed predominantly MIT, ISC, Apache-2.0, BSD-2-Clause, BSD-3-Clause, CC-BY-4.0, and BlueOak-1.0.0 dependencies. A full transitive dependency-license compatibility review against `go.sum` and `frontend/package-lock.json` remains pending and should be recorded with the `LICENSE` addition.
- **Owner action required:** explicitly authorize creating the canonical Apache-2.0 `LICENSE`, any `NOTICE` policy, and the exact copyright holder/attribution metadata; until then, do not represent the repository as fully licensed.

---

## 10. Remaining Limitations, Deferred Scope, and Release Gates

**Release status: P0 release and cleanup remain NO-GO.**

Pending gates and boundaries:

- **Platform validation:** Ubuntu 24.04 LTS Desktop x86_64 real-host automated and live desktop validation is pending. Ubuntu 26.04 automated/live smoke evidence has the live-smoke limitations listed in §6.4 and does not include human visual review or screenshots.
- **CI:** `.github/workflows/ci.yml` has not executed in hosted GitHub Actions; required-check behavior on a clean PR/main branch is unverified. Hosted runner availability for GTK4/WebKitGTK and Wails build tasks remains to be confirmed on first run. The recorded D-04 Go 1.27 development/CI compatibility policy and any matrix expansion remain pending owner/CI confirmation; the current workflow uses `go-version-file: go.mod`.
- **License/governance:** canonical Apache-2.0 `LICENSE`, `NOTICE`/attribution policy, dependency-license review, Code of Conduct, telemetry/localization, and signing/release policy decisions remain pending.
- **Architecture/contracts:** ADR-0001 through ADR-0004 remain proposed/not ratified; unresolved contract details (including D-31 scope items) remain.
- **Deferred/unimplemented functionality:** largest-files RPC and retained query surfaces, insights/drill-down, file types, SQLite/history persistence, cleanup/mutation, cache providers, protected-path enforcement for cleanup, privilege/elevation helper, content hashing/inspection, treemap, packaging/signing/updater, Windows/macOS support, new dependencies, and OS single-instance locking (D-30). Also deferred: frontend-stack migration beyond the current Wails/React baseline and retrospective Phase 3B/3C archival report reconstruction (not fabricated from unavailable on-disk reports).
- **Safety mechanisms required before cleanup:** destructive operation controls, recursive manifest/plan execution, protected-root resolver, confirmation/audit durability, provider validation, and resource benchmarks remain unimplemented and unapproved.

---

## 11. Audit and Git Promotion Status

- Independent read-only closure audit completed: **PASS WITH NON-BLOCKING NOTES**, no blocking findings. Non-blocking findings were addressed where appropriate (automount-test mutation sensitivity, X11 result wording, D-04 CI policy tracking, documentation dates, and deferred-scope completeness); remaining live-evidence and hosted-CI limits are explicitly recorded above.
- All changes remain **uncommitted** in the isolated worktree on branch `feat/baseline-closure-platform-validation`.
- No commit, push, merge, pull request, or change to local `main` was performed.
- Git promotion decision: pending owner review and explicit approval.
