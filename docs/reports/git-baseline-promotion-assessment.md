# GearGeeks — Git Baseline Promotion Assessment

**Date:** 2026-12-22  
**Status:** Read-only Git baseline promotion assessment. **No Git commands that mutate repository state were executed, and no existing files were modified.**  
**Repository:** `/home/shabayek/dev/go/geargeeks`  
**Phase Authorization:** Phase 1 ACCEPTED · Phase 2 ACCEPTED · Phase 2 Closure & Handoff Report ACCEPTED · **Phase 3 NOT authorized.**

---

## 1. Executive Summary

The repository working tree is **not clean**: it currently contains **147 untracked non-ignored files** (`7.00 MiB`) plus **1,487 ignored build/dependency artifacts** (`142.83 MiB`), with **0 tracked modifications** and **0 staged changes**, on branch `spike/wails-v3-readonly-scanner` at HEAD `15b38b736b88b8e1f484a53665669c1b4a8c5ef5`.

Inspection uncovered **three critical promotion hazards** that must be handled explicitly before any Git promotion occurs:

1. **`origin/main` (`0759e04`) is 6 commits ahead of current HEAD (`15b38b7`)** via PR #2 (`Merge pull request #2 from shabayekdes/docs/owner-decision-reconciliation`), which updated `docs/reviews/owner-decision-log.md`, `docs/reviews/decision-register.md`, and **already committed a newer, owner-approved version of `docs/reviews/engineering-contracts-reconciliation.md`** (recording owner decisions OQ-01–OQ-12).
2. **The untracked working-tree copy of `docs/reviews/engineering-contracts-reconciliation.md` is an older pre-PR-#2 draft** (151-line diff against `origin/main`). Committing it from `15b38b7` would conflict with or regress PR #2, and switching directly to `origin/main` in the current working tree would fail due to an untracked-file overwrite collision.
3. **Current branch `spike/wails-v3-readonly-scanner` has upstream tracking configured to `origin/main`** (`branch.spike/wails-v3-readonly-scanner.merge=refs/heads/main`), and root `.gitignore` does **not** ignore `spike/`. Running a broad `git add .` would sweep **113 disposable spike files (`6.39 MiB`, including 22 binary files)** plus the stale reconciliation draft into the production baseline, and an accidental bare `git push` could target `origin/main`.

**Recommended Strategy:** Preserve `spike/wails-v3-readonly-scanner` and the existing working tree untouched. Promote **only** the 31 accepted Phase 1 + Phase 2 source/test files (`go.mod` + `internal/**`) and accepted reports under `docs/reports/` onto a **new integration branch created from `origin/main` (`0759e04`, after confirming remote freshness)** inside an **isolated temporary `git worktree`**, using **2 clean, every-commit-green logical commits**, then re-verify the full Go test/race/mount/import-boundary suite before opening a PR. Keep `spike/` excluded from the production baseline pending explicit owner disposition.

---

## 2. Current Repository Snapshot

### 2.1 Collected Read-Only Git Identity & State

| Check | Observed Value |
|---|---|
| `pwd` | `/home/shabayek/dev/go/geargeeks` |
| `git rev-parse --show-toplevel` | `/home/shabayek/dev/go/geargeeks` |
| Current branch | `spike/wails-v3-readonly-scanner` |
| Current `HEAD` | `15b38b736b88b8e1f484a53665669c1b4a8c5ef5` |
| `HEAD` commit subject | `Merge pull request #1 from shabayekdes/docs/reconciliation-decisions-2026-12-21` |
| `git status --short --branch` | `## spike/wails-v3-readonly-scanner...origin/main [behind 6]`<br>`?? docs/reports/`<br>`?? docs/reviews/engineering-contracts-reconciliation.md`<br>`?? go.mod`<br>`?? internal/`<br>`?? spike/` |
| `git diff --stat` | *(empty — 0 unstaged modifications to tracked files)* |
| `git diff --cached --stat` | *(empty — 0 staged changes)* |
| `git stash list` | *(empty — 0 stashes)* |
| Tracked files (`git ls-files`) | 23 files (pre-implementation docs, ADRs, specs, `.gitignore`, `README.md`, `CONTRIBUTING.md`, `SECURITY.md`) |
| Remotes (`git remote -v`) | `origin` → `https://github.com/shabayekdes/geargeeks.git` (fetch & push) |
| Local branches (`git branch -vv`) | `main` at `10675fd` (`[origin/main: behind 33] Add Ubuntu Cleanup Reference Scenarios documentation`)<br>`* spike/wails-v3-readonly-scanner` at `15b38b7` (`[origin/main: behind 6] Merge pull request #1 ...`) |
| Remote-tracking refs (`git show-ref`) | `origin/main` / `origin/HEAD` → `0759e04c44957564629d0ce96a4b054d15fb8716`<br>`origin/docs/owner-decision-reconciliation` → `e5639bc1e0f77fe8405ebff12c3c3407713ed68c`<br>`origin/docs/reconciliation-decisions-2026-12-21` → `36af09dbe8d3eb06b60e44ae3b7aaf1c7ee4ffa0` |
| Local tool refs (`git show-ref`) | 25 local checkpoint refs under `refs/t3/orchestration-v2/checkpoints/...` (not branch/remote refs; must never be pushed via `--all`) |

### 2.2 Recent Commit History (`git log --oneline --decorate -10`)

```text
15b38b7 (HEAD -> spike/wails-v3-readonly-scanner) Merge pull request #1 from shabayekdes/docs/reconciliation-decisions-2026-12-21
36af09d (origin/docs/reconciliation-decisions-2026-12-21) docs: restore canonical source question mappings
713c1d3 docs: clarify readiness assessment update history
2dcf672 docs: align P0 safety and decision status wording
1508f29 docs: align P0 safety and decision status wording
6e8469f docs: align P0 safety and decision status wording
b06bc83 docs: clarify owner decisions and current readiness
92186c0 docs: clarify owner decisions and current readiness
c73b95e docs: clarify owner decisions and current readiness
d51c05e docs: update README with approved P0 scope and license selection
```

### 2.3 Commits on `origin/main` Ahead of Current `HEAD` (`15b38b7..origin/main`)

```text
0759e04 (origin/main, origin/HEAD) Merge pull request #2 from shabayekdes/docs/owner-decision-reconciliation
e5639bc (origin/docs/owner-decision-reconciliation) docs: align reconciliation disposition with owner decisions
1db674b docs: correct decision register status columns
5e9e30c docs: record approved reconciliation decisions
62a0631 docs: reconcile decision register with owner approvals
64f6eb2 docs: record owner contract clarifications
```

Files touched by `15b38b7..origin/main`:
- `docs/reviews/owner-decision-log.md` (+63 / -16)
- `docs/reviews/decision-register.md` (+11 / -11 across 2 commits)
- `docs/reviews/engineering-contracts-reconciliation.md` (added +791 lines in `5e9e30c`, refined +10 / -9 in `e5639bc`)

### 2.4 Comparison Against Previous Recorded Audit Snapshot

| Dimension | Previous Final Audit Snapshot (2026-12-22) | Current Snapshot (2026-12-22) | Delta / Explanation |
|---|---|---|---|
| Branch & `HEAD` | `spike/wails-v3-readonly-scanner` @ `15b38b736b88b8e1f484a53665669c1b4a8c5ef5` | Identical | No Git history changes |
| Tracked / staged diffs | Empty / empty | Identical | No tracked file edits or staging |
| Untracked top-level paths | `docs/reports/`, `docs/reviews/engineering-contracts-reconciliation.md`, `go.mod`, `internal/`, `spike/` | Same 5 top-level entries | `docs/reports/` gained `phase-2-closure-handoff-report.md` (and now this assessment report) |
| Ahead/behind vs `origin/main` | Not previously surfaced | `behind 6` (`origin/main` at `0759e04`, PR #2 merged) | **Newly surfaced critical promotion constraint:** `engineering-contracts-reconciliation.md` is already tracked at a newer revision on `origin/main` |

---

## 3. Complete File Inventory and Classification

### 3.1 Summary by Tracked / Staged / Untracked / Ignored State

| State | File Count | Total Size | Notes |
|---|---:|---:|---|
| Tracked (`git ls-files`) | 23 | — | All unmodified (`git diff --stat` empty) |
| Staged (`git diff --cached`) | 0 | 0 B | Index matches `HEAD` (`15b38b7`) |
| Untracked non-ignored (`git ls-files --others --exclude-standard`) | 147 *(pre-assessment)* | 7,337,482 B (`7.00 MiB`) | 31 accepted code/test files + 2 accepted reports + 1 stale reconciliation draft + 113 disposable spike files |
| Untracked ignored (`git ls-files --others --ignored --exclude-standard`) | 1,487 | 149,767,405 B (`142.83 MiB`) | 100% inside `spike/wails-v3-readonly-scanner/GearGeeksSpike/` |

### 3.2 Classification of Every Untracked Non-Ignored Path

| Classification | Path / Group | Files | Size (Bytes) | Size (Human) | Promotion Disposition |
|---|---|---:|---:|---:|---|
| **Accepted Phase 1 Implementation** *(shared foundation, extended in Phase 2)* | `go.mod` | 1 | 51 | 0.05 KiB | **Promote (Commit 1)** |
| **Accepted Phase 1 Implementation** *(pure value types, extended in Phase 2)* | `internal/storage/fsmeta/` (`fsmeta.go`, `fsmeta_test.go`) | 2 | 12,670 | 12.4 KiB | **Promote (Commit 1)** |
| **Accepted Phase 1 Implementation** | `internal/storage/scanmodel/` (`scanmodel.go`, `scanmodel_test.go`) | 2 | 7,973 | 7.8 KiB | **Promote (Commit 1)** |
| **Accepted Phase 1 Implementation** *(satisfies Phase 2 `AggregateSink`)* | `internal/storage/analyzer/` (`analyzer.go`, `analyzer_test.go`) | 2 | 44,425 | 43.4 KiB | **Promote (Commit 1)** |
| **Accepted Phase 1 Implementation** | `internal/history/` (`history.go`, `history_test.go`) | 2 | 15,474 | 15.1 KiB | **Promote (Commit 1)** |
| **Accepted Phase 1 Implementation** | `internal/contracts/` (`contracts.go`, `contracts_test.go`, `testdata/binding_proof.golden.txt`) | 3 | 12,264 | 12.0 KiB | **Promote (Commit 1)** |
| **Accepted Phase 1 + Phase 2 Implementation** *(DTO mapping + updated boundary test)* | `internal/app/` (`mapping.go`, `mapping_test.go`, `import_boundary_test.go`) | 3 | 28,614 | 27.9 KiB | **Promote (Commit 1)** |
| **Accepted Phase 1 + Phase 2 Implementation** *(Phase 1 lifecycle/manager + Phase 2 bounded `runner.go` & adversarial tests)* | `internal/storage/scan/` (`contracts.go`, `coordinator.go`, `coordinator_test.go`, `manager.go`, `runner.go`, `runner_test.go`, `tasks_test.go`) | 7 | 169,799 | 165.8 KiB | **Promote (Commit 1)** |
| **Accepted Phase 2 Implementation** *(Linux `amd64` metadata adapter)* | `internal/platform/linuxfs/` (`errors.go`, `syscall_linux_amd64.go`, `source.go`, `hooks_test.go`, `testutil_test.go`, `source_test.go`, `traversal_test.go`, `mount_test.go`, `runner_integration_test.go`) | 9 | 180,417 | 176.2 KiB | **Promote (Commit 1)** |
| **Accepted Documentation / Reports** | `docs/reports/feasibility-spike-report.md` (`33,272` B)<br>`docs/reports/phase-2-closure-handoff-report.md` (`30,945` B) | 2 | 64,217 | 62.7 KiB | **Promote (Commit 2)** |
| **Superseded / Stale Draft (Duplicate of `origin/main`)** | `docs/reviews/engineering-contracts-reconciliation.md` | 1 | 102,397 | 100.0 KiB | **DO NOT PROMOTE** — `origin/main` (`0759e04`) holds the newer owner-approved revision |
| **Disposable Feasibility Spike** *(Go source, tests, module, Taskfile, README)* | `spike/wails-v3-readonly-scanner/GearGeeksSpike/{main.go,scanner.go,scanner_test.go,scan_service.go,stat_linux.go,bench_test.go,cmd/fixturegen/main.go,go.mod,go.sum,Taskfile.yml,README.md,.gitignore}` | 12 | 71,720 | 70.0 KiB | **Exclude from baseline** *(preserve locally pending owner disposition)* |
| **Disposable Feasibility Spike** *(frontend source, config, lockfile)* | `spike/wails-v3-readonly-scanner/GearGeeksSpike/frontend/{index.html,Inter Font License.txt,.npmrc,package.json,package-lock.json,tsconfig.json,vite.config.ts,src/*}` | 11 | 94,732 | 92.5 KiB | **Exclude from baseline** |
| **Generated / Build Artifacts (Non-Ignored, Inside Spike)** | `spike/wails-v3-readonly-scanner/GearGeeksSpike/frontend/bindings/**` (6 generated Wails TS files, `5,460` B)<br>`spike/wails-v3-readonly-scanner/GearGeeksSpike/frontend/public/**` (6 font/image/CSS assets, `714,398` B)<br>`spike/wails-v3-readonly-scanner/GearGeeksSpike/build/**` (78 Wails Android/iOS/Darwin/Linux/Windows templates & icons, `5,812,871` B) | 90 | 6,532,729 | 6.23 MiB | **Exclude from baseline** |
| **Unknown or Unrelated** | *(none)* | 0 | 0 | 0 B | — |

**Subtotals (Untracked Non-Ignored, pre-assessment):**
- Accepted Phase 1 + Phase 2 implementation (`go.mod` + `internal/**`): **31 files, `471,687` B (`460.6 KiB`)**
- Accepted reports (`docs/reports/*`): **2 files, `64,217` B (`62.7 KiB`)** *(3 files once this assessment report is counted)*
- Stale duplicate (`docs/reviews/engineering-contracts-reconciliation.md`): **1 file, `102,397` B (`100.0 KiB`)**
- Disposable spike (non-ignored): **113 files, `6,699,181` B (`6.39 MiB`)**

### 3.3 Classification of Ignored Artifacts (`1,487` files, `142.83 MiB`)

All 1,487 ignored files reside exclusively under `spike/wails-v3-readonly-scanner/GearGeeksSpike/` (matched by `spike/wails-v3-readonly-scanner/GearGeeksSpike/.gitignore` and root `.gitignore`):

| Path | Files | Size (Bytes) | Size (Human) | Classification |
|---|---:|---:|---:|---|
| `spike/.../bin/geargeeksspike` | 1 | 11,240,160 | 10.72 MiB | Generated ELF x86_64 desktop binary |
| `spike/.../frontend/dist/` | 9 | 1,011,467 | 0.96 MiB | Generated Vite production frontend bundle |
| `spike/.../frontend/node_modules/` | 1,473 | 137,515,648 | 131.15 MiB | Installed npm dependency tree (includes 5 symlinks & native binaries) |
| `spike/.../.task/` | 4 | 130 | 0.13 KiB | Local Taskfile checksum cache |
| Other ignored paths in repo | 0 | 0 | 0 B | None |

---

## 4. Preservation and Integrity Findings

1. **Secrets / Credentials / `.env` / Local DB Check:**
   - Filename scan (`*.env*`, `*secret*`, `*cred*`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.db`, `*.sqlite*`, `*.log`, `*token*`, excluding `node_modules`) returned **0 matches**.
   - Content regex scan across all 147 non-ignored untracked text files for private-key headers, AWS keys, GitHub PATs, and hardcoded secret/password assignments returned **0 hits**.
2. **Symlinks:**
   - Found **5 symlinks** in the entire repository, all inside ignored `spike/wails-v3-readonly-scanner/GearGeeksSpike/frontend/node_modules/.bin/` (`jiti`, `nanoid`, `rolldown`, `tsc`, `vite`). Zero symlinks exist in `internal/`, `docs/`, or `go.mod`.
3. **Large & Binary Files:**
   - **Zero** binary or large files exist in `go.mod`, `internal/`, or `docs/`.
   - **22 non-ignored binary files** exist inside `spike/` (totalling ~6.15 MiB), led by macOS packaging binaries (`build/darwin/dmg-file-icon.icns` 1.86 MB, `dmg-file-icon.png` 1.79 MB, `Assets.car` 1.63 MB), Android `gradle-wrapper.jar` (45.6 KB), and frontend font/images (`Inter-Medium.ttf` 315 KB, `bg-desktop.jpg` 192 KB, `bg-mobile.jpg` 182 KB).
   - **Ignored binaries** inside `spike/` include `bin/geargeeksspike` (11.24 MB) and native npm bindings inside `node_modules/` (up to 26.76 MB each).
4. **`.gitignore` Coverage & Accidental Omission / Inclusion Analysis:**
   - `git check-ignore -v` confirmed **none** of the 31 accepted implementation files or accepted `docs/reports/*` files (including `internal/contracts/testdata/binding_proof.golden.txt` and `go.mod`) are ignored by root `.gitignore`.
   - `go.sum` is legitimately absent at repo root because `go.mod` has zero external module dependencies.
   - Root `.gitignore` does **not** ignore `spike/` or `docs/reviews/engineering-contracts-reconciliation.md`. Therefore, any broad `git add .` or `git add -A` would erroneously stage all 113 spike files (including 22 binaries) and the stale reconciliation draft.
   - `spike/wails-v3-readonly-scanner/GearGeeksSpike/.gitignore` ignores `.task`, `.wails`, `bin`, `frontend/dist`, `frontend/node_modules` locally.
5. **Untracked Reconciliation Draft vs. `origin/main` (`0759e04`):**
   - Verified via read-only `diff -u` against `origin/main:docs/reviews/engineering-contracts-reconciliation.md`: the working-tree copy is strictly older (151-line diff; pre-dates PR #2 commits `5e9e30c` and `e5639bc` which recorded OQ-01–OQ-12 owner approvals). It must **not** overwrite `origin/main`'s tracked version.
6. **Bisectability Constraint Found in `internal/app/import_boundary_test.go`:**
   - `TestProductionImportBoundaries` asserts that **every** package in `allowedInternalImports` (including both Phase 1 packages and Phase 2 `internal/storage/scan` + `internal/platform/linuxfs`) is present in `internal/`. Splitting Phase 1 and Phase 2 into separate commits without temporarily altering `import_boundary_test.go` would make Commit 1 fail `go test ./...`. Keeping all 31 accepted code/test files together in Commit 1 preserves an unaltered, green, bisectable baseline.

---

## 5. Branch and Commit Strategy

### 5.1 Branch Strategy
1. **Preserve `spike/wails-v3-readonly-scanner` untouched:** Do not commit production baseline work onto `spike/wails-v3-readonly-scanner`, do not delete the branch, and do not push from it (note its upstream currently points to `origin/main`).
2. **Create a dedicated integration branch from `origin/main` (`0759e04`, or latest fetched `origin/main`):**
   - Proposed branch name: `baseline/phase-1-2-readonly-scanner`
   - **Use a separate temporary `git worktree`** (e.g., `/home/shabayek/dev/go/geargeeks-promote`) branched from `origin/main` rather than switching branches inside `/home/shabayek/dev/go/geargeeks`.
   - **Why `git worktree` is strongly preferred:**
     - Avoids the untracked-file overwrite error caused by stale `docs/reviews/engineering-contracts-reconciliation.md` when checking out `origin/main`.
     - Leaves the original working tree (including all 1,600 `spike/` files and the stale draft) 100% untouched until promotion is verified and merged.
     - Physically guarantees zero spike files can leak into `git add` in the promotion worktree.
3. **Disposable Spike Disposition (Excluded from Production Baseline):**
   - **Do NOT commit `spike/` into `baseline/phase-1-2-readonly-scanner` or `main`:** It contains 113 non-ignored prototype files (`6.39 MiB`, 22 binaries, Android/iOS/macOS Wails templates, and a separate `go.mod` with Wails v3 dependencies) that would bloat repository history and violate the clean Phase 2 boundary (`docs/reports/feasibility-spike-report.md` already records the permanent spike evidence).
   - Keep `spike/` preserved locally in `/home/shabayek/dev/go/geargeeks` until the owner chooses its final disposition (see Section 8, Decision OD-2).

### 5.2 Logical Commit Structure (2 Commits, Every Commit Green)

| Order | Scope | Exact Paths Included | Rationale |
|---|---|---|---|
| **Commit 1** | Accepted Phase 1 + Phase 2 read-only scanner & LinuxFS baseline (`31` files) | `go.mod`<br>`internal/storage/fsmeta/`<br>`internal/storage/scanmodel/`<br>`internal/storage/analyzer/`<br>`internal/storage/scan/`<br>`internal/platform/linuxfs/`<br>`internal/history/`<br>`internal/contracts/`<br>`internal/app/` | Keeps accepted implementation byte-for-byte identical to the audited tree and guarantees `go test -race -count=1 ./...` (including `TestProductionImportBoundaries`) passes at Commit 1 without modifying any accepted file. |
| **Commit 2** | Accepted Phase 2 closure & spike evidence reports (`2` files; optionally `3` if owner elects to commit this assessment report) | `docs/reports/feasibility-spike-report.md`<br>`docs/reports/phase-2-closure-handoff-report.md`<br>*(optional per OD-3)* `docs/reports/git-baseline-promotion-assessment.md` | Separates documentation/reports cleanly from Go source commits while preserving full traceability on `main`. |

### 5.3 Proposed Commit Messages

**Commit 1:**
```text
feat(storage): promote accepted Phase 1 and Phase 2 read-only Linux scanner baseline

Promote the independently audited and accepted Phase 1 + Phase 2 pure-Go
read-only storage scanner core and Linux amd64 descriptor-relative
metadata adapter (zero external Go module dependencies):

- Pure value types, lifecycle coordinator/manager, analyzer, history port,
  Wails-facing DTO contracts, and safe-integer DTO mapping
- Descriptor-relative LinuxFS adapter (openat2, statx, getdents64) with
  fail-closed identity, mount-boundary, and symlink enforcement
- Bounded queue, 8 MiB task-metadata budget, 16 MiB scan-wide transient
  memory budget, linear path construction, and adversarial/race/mount tests

Scope note: read-only Linux amd64 implementation baseline only; does not
authorize Phase 3, Wails/SQLite integration, cleanup, or P0 release.
```

**Commit 2:**
```text
docs(reports): add feasibility spike and Phase 2 closure handoff reports

Record the feasibility spike evidence report and the Phase 2 Closure &
Handoff Report alongside the promoted Phase 1 + Phase 2 baseline.
```

---

## 6. Proposed Exact Git Commands (For Review Only — Do Not Execute Yet)

> **WARNING:** The commands below are **for owner review only** and were **not** executed. Run them only after explicit owner approval of Decisions OD-1 through OD-4 in Section 8.

```bash
# Step 0 (Optional, confirm remote freshness first — read-only check before fetch):
cd /home/shabayek/dev/go/geargeeks
git ls-remote origin refs/heads/main
# If origin/main has moved past 0759e04, fetch explicitly:
# git fetch origin main

# Step 1: Create an isolated temporary worktree with a new integration branch from origin/main.
# This leaves /home/shabayek/dev/go/geargeeks (and spike/) completely untouched.
git worktree add -b baseline/phase-1-2-readonly-scanner \
  /home/shabayek/dev/go/geargeeks-promote origin/main

# Step 2: Copy ONLY the 31 accepted Phase 1 + Phase 2 implementation files into the clean worktree.
cp /home/shabayek/dev/go/geargeeks/go.mod /home/shabayek/dev/go/geargeeks-promote/go.mod
cp -a /home/shabayek/dev/go/geargeeks/internal /home/shabayek/dev/go/geargeeks-promote/internal

# Step 3: Verify exact file integrity (zero byte drift vs audited tree) and re-run full verification on origin/main base.
cd /home/shabayek/dev/go/geargeeks-promote
diff -rq /home/shabayek/dev/go/geargeeks/internal /home/shabayek/dev/go/geargeeks-promote/internal
diff -q  /home/shabayek/dev/go/geargeeks/go.mod   /home/shabayek/dev/go/geargeeks-promote/go.mod
gofmt -l internal
go vet ./...
go list -m all
go test -count=1 ./...
go test -race -count=1 ./...
go test -v -count=1 -run 'Test(NestedMountBoundaryRealMount|SameDeviceBindMountBoundaryRealMount)' ./internal/platform/linuxfs
go test -v -count=1 -run 'Test(ProductionImportBoundaries|NoWailsOrSQLImportsInModule|ActualGoDependencyGraphHasNoExternalOrForbiddenPackages)' ./internal/app

# Step 4: Stage and commit Commit 1 (accepted implementation only).
git add go.mod internal/
git status --short
git commit -m "feat(storage): promote accepted Phase 1 and Phase 2 read-only Linux scanner baseline"

# Step 5: Copy and commit accepted reports (Commit 2).
# Omit git-baseline-promotion-assessment.md if OD-3 keeps it local-only.
mkdir -p /home/shabayek/dev/go/geargeeks-promote/docs/reports
cp /home/shabayek/dev/go/geargeeks/docs/reports/feasibility-spike-report.md \
   /home/shabayek/dev/go/geargeeks/docs/reports/phase-2-closure-handoff-report.md \
   /home/shabayek/dev/go/geargeeks-promote/docs/reports/
# Optional (only if approved under OD-3):
# cp /home/shabayek/dev/go/geargeeks/docs/reports/git-baseline-promotion-assessment.md \
#    /home/shabayek/dev/go/geargeeks-promote/docs/reports/
git add docs/reports/
git status --short
git commit -m "docs(reports): add feasibility spike and Phase 2 closure handoff reports"

# Step 6: Inspect final commits before any remote push.
git log --stat origin/main..HEAD
git status --short --branch

# Step 7 (Only after owner approves pushing and opening a PR):
# git push -u origin baseline/phase-1-2-readonly-scanner
# Never run `git push --all` (would expose local refs/t3/* and spike/* refs).

# Step 8 (After PR is merged and verified, optional cleanup of temporary worktree):
# cd /home/shabayek/dev/go/geargeeks
# git worktree remove /home/shabayek/dev/go/geargeeks-promote
```

---

## 7. Risks and Mitigations

| Risk | Severity | Evidence | Mitigation |
|---|---|---|---|
| **Regressing PR #2 owner decisions** | **High** | Untracked `docs/reviews/engineering-contracts-reconciliation.md` is 151 lines behind `origin/main` (`0759e04`), missing OQ-01–OQ-12 approvals. | Branch from `origin/main` (`0759e04`) in a clean worktree and **exclude** the untracked reconciliation draft; keep `origin/main`'s tracked version intact. |
| **Mixing disposable spike / binaries into baseline** | **High** | `spike/` has 113 non-ignored files (`6.39 MiB`, 22 binaries including 1.86 MB `.icns` and `gradle-wrapper.jar`) and is not ignored by root `.gitignore`. | Never run `git add .` in `/home/shabayek/dev/go/geargeeks`; copy only explicit allowlisted paths (`go.mod`, `internal/`, accepted `docs/reports/`) into the clean promotion worktree. |
| **Accidental push to `origin/main` or pushing local `refs/t3/*`** | **High** | `spike/wails-v3-readonly-scanner` tracks `origin/main`, and 25 `refs/t3/orchestration-v2/checkpoints/*` refs exist locally. | Promote from a new branch `baseline/phase-1-2-readonly-scanner` with explicit `git push -u origin baseline/phase-1-2-readonly-scanner`; never use `git push --all` or bare `git push` from the spike branch. |
| **Losing accepted untracked work or disposable spike** | **Medium** | All 31 accepted source/test files and 1,600 spike files are currently untracked on disk only. | Worktree-based promotion never runs `git checkout`, `git reset`, or `git clean` in the original directory, keeping the entire existing working tree intact as a backup until PR merge is confirmed. |
| **Altering the accepted baseline during promotion** | **Medium** | Splitting Phase 1 and Phase 2 across commits would require editing `internal/app/import_boundary_test.go` or breaking Commit 1 tests. | Commit all 31 accepted code/test files together in Commit 1, verify `diff -rq` byte-for-byte identity, and re-run the full `-race`, mount, and import-boundary suites before pushing. |
| **Accidental secret/artifact commit** | **Low** | Zero secret/credential hits found across all 147 non-ignored files; all 1,487 build/npm artifacts are ignored under `spike/`. | Explicit path allowlist (`go.mod`, `internal/`, `docs/reports/*.md`) plus `git status --short` and `git log --stat` inspection before any push. |

---

## 8. Owner Decisions Required (Blockers Before Execution)

| ID | Decision Required | Recommended Option | Blocks |
|---|---|---|---|
| **OD-1** | **Promotion target & base:** Confirm creating `baseline/phase-1-2-readonly-scanner` from latest `origin/main` (`0759e04` or newer after `git fetch origin main`) and opening a PR to `main` (instead of branching from stale `15b38b7` or pushing directly to `main`). | Create `baseline/phase-1-2-readonly-scanner` from `origin/main` in a separate worktree and merge via PR. | All promotion Git commands |
| **OD-2** | **Disposable spike disposition:** Confirm keeping `spike/` excluded from `main` and decide post-promotion fate: (a) preserve locally only, (b) archive on a dedicated `archive/feasibility-spike` branch/tag (without ignored artifacts), or (c) delete locally only after PR merge is verified. | Exclude from `main`; preserve locally until PR merge, then delete or archive only per explicit owner sign-off. | Cleanup of original working tree |
| **OD-3** | **Promotion assessment report inclusion:** Decide whether to include `docs/reports/git-baseline-promotion-assessment.md` in Commit 2 alongside `feasibility-spike-report.md` and `phase-2-closure-handoff-report.md`, or keep it local-only. | Include in Commit 2 for complete audit trail (or omit if preferring closure-only reports on `main`). | Exact Commit 2 file list |
| **OD-4** | **Stale local `docs/reviews/engineering-contracts-reconciliation.md` & local `main` (`10675fd`):** Confirm discarding the stale untracked reconciliation copy (after PR merge) and fast-forwarding local `main` to `origin/main`. | Do not touch until PR is merged; then retire stale copy and fast-forward local `main`. | Post-promotion workspace hygiene |

---

## 9. Final Recommendation and Pre-Promotion Checklist

**Recommendation:** Approve the worktree-based promotion of `go.mod`, `internal/**` (31 files), and `docs/reports/{feasibility-spike-report.md,phase-2-closure-handoff-report.md}` onto a new branch `baseline/phase-1-2-readonly-scanner` rooted at `origin/main`, while keeping `spike/` and the stale untracked `docs/reviews/engineering-contracts-reconciliation.md` completely out of the baseline.

### Pre-Promotion Checklist
- [ ] Owner approves OD-1, OD-2, OD-3, and OD-4.
- [ ] Confirm `git ls-remote origin refs/heads/main` (and `git fetch origin main` if remote advanced beyond `0759e04`).
- [ ] Create isolated worktree `/home/shabayek/dev/go/geargeeks-promote` on `baseline/phase-1-2-readonly-scanner` from `origin/main`.
- [ ] Copy only `go.mod` and `internal/` into the clean worktree; confirm byte-for-byte identity with `diff -rq`.
- [ ] Re-run `gofmt -l internal`, `go vet ./...`, `go list -m all`, `go test -count=1 ./...`, `go test -race -count=1 ./...`, real mount tests, and import-boundary tests in the new worktree — verify 0 failures and 0 skipped tests.
- [ ] Verify `git status --short` shows zero `spike/` paths, zero binaries, and zero changes to `docs/reviews/engineering-contracts-reconciliation.md`.
- [ ] Create Commit 1 (31 implementation files) and Commit 2 (accepted `docs/reports/` files).
- [ ] Review `git log --stat origin/main..HEAD` to confirm exact file list and zero unintended diffs.
- [ ] Push only `baseline/phase-1-2-readonly-scanner` (`git push -u origin baseline/phase-1-2-readonly-scanner`) and open PR to `main` (never `git push --all`).
- [ ] Keep `/home/shabayek/dev/go/geargeeks` and `spike/` intact until PR merge is verified and OD-2/OD-4 cleanup is explicitly authorized.
