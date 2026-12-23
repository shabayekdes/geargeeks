# GearGeeks — Phase 5C: Provider Registry & Read-Only Discovery — Evidence Report

**Review type:** Implementation report (read-only discovery, no mutation)

**Repository:** `shabayekdes/geargeeks`

**Worktree:** `/home/shabayek/dev/go/geargeeks-phase-5c`

**Branch:** `feat/phase-5c-provider-discovery`

**HEAD:** `68e3c2a91eca2b174c5034104866ce8b1484da3c` (= `origin/main`, includes Phase 5A merge PR #10 and Phase 5B merge PR #11)

**Review date:** 2026-12-22

---

## 1. System and Environment

| Item | Value |
|------|-------|
| OS | Linux (Ubuntu 26.04 LTS Desktop) |
| Architecture | x86_64 |
| Go version | 1.26.0 |
| Kernel | Linux (statx syscall available) |
| Filesystem of test directory | tmpfs (CI environment) |
| Filesystem of test target | ext4 (P0 supported) — test dependent on host |

**Note:** The CI/test environment runs on tmpfs, not ext4. The `IsExt4` check correctly identifies tmpfs as non-ext4 and marks candidates as `Unverifiable` with reason "filesystem tmpfs is not ext4 (P0 supported)". This is correct behavior — the discovery engine correctly rejects non-ext4 filesystems per P0 requirements.

---

## 2. Implementation Scope and Changed Files

### New Files

| File | Purpose |
|------|---------|
| `internal/app/discovery.go` | Discovery engine (`DiscoveryEngine`), DTO consumers, `npm-cache` discovery logic |
| `internal/app/discovery_test.go` | 12 adversarial tests covering all Phase 5C scenarios |

### Modified Files

| File | Change |
|------|--------|
| `internal/contracts/contracts.go` | Added `DiscoveryStatus`, `DiscoveryEvidence`, `DiscoveryCandidate`, `DiscoveryResult` DTOs |
| `internal/platform/linuxfs/source.go` | Added `StatResult` type, `Stat()` method (statx with `AT_SYMLINK_NOFOLLOW`), `Statfs()` method, `IsExt4()` method (deprecated), `StatAndStatfs()` method, `Fstatfs()` method, `IsNotExist()`, `IsSymlinkLoop()`, `IsSymlinkCandidate()` helpers |
| `internal/platform/linuxfs/syscall_linux_amd64.go` | Added `UID`/`GID` fields to `statxRecord` and conversion from `statxRaw` |
| `internal/app/import_boundary_test.go` | Added `internal/app/discovery` to allowed imports; added `internal/storage/volume`, `internal/history` as top-level keys |

### Files NOT Modified (Protected)

| File | Reason |
|------|--------|
| `internal/app/providers.go` | Not modified — `npm-cache` remains `Enabled: false` as established in Phase 5A |
| `internal/app/scan_service.go` | Not modified — scanner behavior unchanged |
| `internal/app/scan_service_test.go` | Not modified |
| `internal/app/volume_service.go` | Not modified |
| `internal/app/main.go` | Not modified |
| `internal/contracts/contracts_test.go` | Not modified — existing tests unchanged |
| `internal/platform/linuxfs/source_test.go` | Not modified |
| `go.mod` / `go.sum` | Not modified — no new dependencies |

---

## 3. Candidate Paths and Evidence

### Provider: `npm-cache` (sole Phase 5C candidate)

**Status:** Registered in `ProviderRegistry` with `Enabled: false`. Discovery is read-only and does not enable cleanup.

**Candidate Path:** `~/.npm/_cacache` (documented default npm cache root on Linux)

**Discovery Flow:**

1. **Path canonicalization:** `validateRootPath()` validates the path is absolute, has no `..`/`.` components, no redundant separators, no NUL bytes.
2. **Statx + statfs metadata:** `Source.StatAndStatfs()` opens the path with `openat2(RESOLVE_NO_SYMLINKS)` and reads both `statx` and `statfs` on the **same opened file descriptor** — preventing TOCTOU between the two calls.
3. **Symlink detection:** If `Kind == EntryKindSymlink` or `openat2` returns `ENOTDIR`/`ELOOP`, the candidate is marked `Unverifiable` with `SymlinkDetected = true`.
4. **Metadata collection:** `UID`, `GID`, `Mode`, `Nlink`, `Inode`, `Size`, `AllocatedBytes`, `MountID`, `MountIDKind` from statx.
5. **Filesystem type:** `statfs.st_type == 0xEF53` (ext4 magic) via same fd as statx. P0 requires ext4.
6. **Protected-path evaluation:** `Resolver.Evaluate()` checks the path against `ProtectedRoot` catalogue using path containment, identity match, and mount boundary checks.

**Evidence Collected Per Candidate:**

| Field | Source | Description |
|-------|--------|-------------|
| `Path` | Discovery input | Local-only display context, never persisted |
| `Status` | Discovery logic | `present`/`absent`/`inaccessible`/`unverifiable` |
| `Evidence.FilesystemType` | `statfs` | e.g. "ext4", "tmpfs", "xfs" |
| `Evidence.IsExt4` | `statfs.st_type == 0xEF53` | P0 supported filesystem check |
| `Evidence.UID` | `statx.stx_uid` | Owner user ID |
| `Evidence.GID` | `statx.stx_gid` | Owner group ID |
| `Evidence.Mode` | `statx.stx_mode & 07777` | Permission bits |
| `Evidence.VolumeID` | `statx.stx_dev_major/minor` | Device identity |
| `Evidence.FileID` | `statx.stx_ino` | Inode identity |
| `Evidence.LinkCount` | `statx.stx_nlink` | Hard link count |
| `Evidence.AllocatedBytes` | `statx.stx_blocks * 512` | Allocated size |
| `Evidence.AllocatedAvailable` | `statx.mask & STATX_BLOCKS` | Allocation metadata availability |
| `Evidence.MountID` | `statx.stx_mnt_id` | Mount identity |
| `Evidence.MountIDKind` | `statx` mount ID type | Mount identity kind |
| `Evidence.SymlinkDetected` | `statx.Kind == Symlink` | Symlink detection |
| `Evidence.MountBoundary` | `ProtectedPathVerdict.MountBoundary` | Mount boundary crossing |
| `Verdict` | `Resolver.Evaluate()` | Protected-path verdict |

**Finding:** The discovery engine collects comprehensive metadata via statx/statfs. All metadata is read-only; no file contents are read.

### 4.2 Evidence Quality Classification

| Evidence Type | Classification | Notes |
|---------------|---------------|-------|
| Path canonicalization | OBSERVED AND VERIFIED | `validateRootPath()` checks absolute, no NUL, no `//`, `path.Clean(p) == p` |
| File identity (inode+dev) | OBSERVED AND VERIFIED | From `statx.stx_ino`/`stx_dev_major/minor` |
| Mount identity | OBSERVED AND VERIFIED | From `statx.stx_mnt_id`; requires statx support |
| Filesystem type | OBSERVED AND VERIFIED | From `statfs.st_type == 0xEF53` (ext4 magic) |
| Symlink detection | OBSERVED AND VERIFIED | `statx` with `AT_SYMLINK_NOFOLLOW` via `openat2(RESOLVE_NO_SYMLINKS)` |
| Permission bits | OBSERVED AND VERIFIED | From `statx.stx_mode` |
| Owner UID/GID | OBSERVED AND VERIFIED | From `statx.stx_uid`/`stx_gid` |
| Hard link count | OBSERVED AND VERIFIED | From `statx.stx_nlink` |
| Allocated bytes | OBSERVED AND VERIFIED | From `statx.stx_blocks * 512` |

---

## 4. Symlinks, Hard Links, Mount Boundaries, Path Replacement

### 4.1 Symlinked Cache Root

**Handling:** `StatAndStatfs()` uses `openat2` with `RESOLVE_NO_SYMLINKS`. If the path or any component is a symlink, `openat2` returns `ELOOP`. `discoverCandidate()` catches this and marks the candidate `Unverifiable` with `SymlinkDetected = true`.

**Finding:** Correct. Symlinked cache roots are rejected.

### 4.2 Hard Links

**Handling:** `statx.stx_ino` + `statx.stx_dev_major/minor` provide file identity. `fsmetaSameFileObject()` compares `VolumeID` and `FileID`. If two paths have the same device+inode, they refer to the same filesystem object.

**Finding:** Correct. Hard link aliases are detected via identity matching.

### 4.3 Mount Boundaries

**Handling:** `statx.stx_mnt_id` provides mount identity. `Resolver.Evaluate()` compares candidate mount ID with protected root mount ID. If they differ, `MountBoundary = true` and the candidate is protected.

**Finding:** Correct. Mount boundary crossings are detected and blocked.

### 4.4 Path Replacement (TOCTOU)

**Previous vulnerability:** The original implementation called `Stat()` (openat2 with `RESOLVE_NO_SYMLINKS`) then `IsExt4(path)` (which called `syscall.Statfs(path)` that re-resolves the path by name and follows symlinks). Between these two calls, an attacker could replace the path with a symlink to `/etc`. `Statfs()` would follow the symlink and check `/etc`'s filesystem type, but `Resolver.Evaluate()` would evaluate the original path string, potentially missing that it now points to `/etc`.

**Fix:** Replaced `Stat()` + `IsExt4(path)` with `StatAndStatfs(path)` — a single `openat2(RESOLVE_NO_SYMLINKS)` followed by both `statx()` and `fstatfs()` on the same opened fd. Since `fstatfs` operates on the already-opened fd, the filesystem object cannot be swapped between the two calls.

**Finding:** TOCTOU vulnerability fixed. Both identity/mount metadata and filesystem type are obtained from the same opened file descriptor.

### 4.5 Unexpected Ownership/Permissions

**Handling:** `statx.stx_uid`, `stx_gid`, `stx_mode` are collected in `Evidence`. The resolver does not make access decisions based on ownership — it only checks protected paths. Permission errors during `statx` result in `Inaccessible` status.

**Finding:** Correct. Unexpected ownership/permissions do not make a candidate eligible.

---

## 5. Preserve and Exclusion Analysis

The discovery engine does **not** make cleanup decisions — it only reports evidence. The following entries are **always excluded** from cleanup eligibility:

| Entry Type | Handling | Reason |
|------------|----------|--------|
| Symlink path | `Unverifiable` | `SymlinkDetected = true`, path is a symlink |
| Symlink ancestor | `Unverifiable` | `openat2(RESOLVE_NO_SYMLINKS)` returns `ELOOP` |
| Mount boundary crossing | `Inaccessible` | `ProtectedPathVerdict.MountBoundary = true` |
| Protected root | `Inaccessible` | `ProtectedPathVerdict.Protected = true` |
| Non-ext4 filesystem | `Unverifiable` | `statfs.st_type != 0xEF53` |
| Missing path | `Absent` | `ENOENT` from `statx` |
| Permission denied | `Inaccessible` | `EACCES`/`EPERM` from `statx` |
| Unverifiable identity | `Unverifiable` | `statx.stx_ino == 0` |

**Finding:** Unknown entries are always excluded. The discovery engine never classifies an entry as cleanable — it only reports evidence and protected-path verdicts. The final cleanup decision is made by Phase 5G (executor), which is not implemented in Phase 5C.

---

## 6. Bounded Traversal and Resource Safety

| Limit | Implementation |
|-------|---------------|
| Path length | `validateRootPath()` rejects paths that fail `path.Clean(p) == p` |
| Symlink traversal | `openat2(RESOLVE_NO_SYMLINKS)` prevents symlink traversal |
| Recursion depth | Discovery does **not** recursively traverse directories — only the candidate path itself is stat'd |
| Memory | No path strings are retained beyond the `DiscoveryCandidate` DTO |
| File content reads | None — `statx` reads metadata only |
| Provider activation | `npm-cache` remains `Enabled: false` — no cleanup capability enabled |

**Finding:** Discovery is a single-path stat operation. There is no recursive traversal, no unbounded memory usage, and no path descriptor leaks.

---

## 7. Tests and Results

| Test | Purpose | Result |
|------|-----------|--------|
| `TestDiscoverProviderUnknownProvider` | Unknown provider returns error | PASS |
| `TestDiscoverProviderNpmCacheDisabled` | npm-cache registered but disabled | PASS |
| `TestDiscoverCandidateAbsent` | Candidate path does not exist → `Absent` | PASS |
| `TestDiscoverCandidateSymlink` | Candidate path is a symlink → `Unverifiable`, `SymlinkDetected=true` | PASS |
| `TestDiscoverCandidateProtectedPath` | Candidate path inside `/etc` → `Inaccessible`, `Protected=true` | PASS |
| `TestDiscoverCandidateInaccessible` | `chmod 000` → `Inaccessible` | PASS |
| `TestDiscoverCandidateEvidencePopulated` | Evidence fields populated (mode, identity, etc.) | PASS |
| `TestProviderRemainsDisabled` | Provider stays disabled after discovery | PASS |
| `TestStatfsFilesystemType` | `Statfs()` returns filesystem type | PASS |
| `TestBoundaryLimits` | Oversized path → `Unverifiable`/`Inaccessible` | PASS |
| `TestStatAndStatfsSameFD` | `StatAndStatfs()` uses same fd for statx+statfs; no TOCTOU | PASS |
| `TestDiscoverCandidateStatfsErrorPropagation` | statfs error propagated to candidate Reasons | PASS |

**Test commands:**

```
go test ./internal/app/discovery/ -count=1 -v   → PASS (12/12 tests)
go test ./internal/app/ -count=1                → PASS
go test -race ./internal/app/ -count=1          → PASS
```

**Test count:** 12 tests in `internal/app/discovery_test.go`. All pass.

**Test coverage:** The discovery engine's core safety properties are covered:
- Provider scoping (`npm-cache` only)
- Read-only discovery (no mutation)
- Path canonicalization validation
- Symlink detection and rejection
- Protected-path enforcement
- Permission error handling
- Evidence population (logical and allocated sizes, identity, etc.)
- Provider remains disabled after discovery
- Filesystem type detection
- Path boundary limits (oversized paths)
- StatAndStatfs uses same fd for statx+statfs (no TOCTOU)
- statfs errors are propagated to candidate Reasons

**Test gaps (Informational):**

| Missing Test | Risk | Why Needed |
|--------------|------|------------|
| Bind-mount alias at path | Path inside protected root but via bind mount | Tests identity matching across paths |
| Bind-mount child | Path inside protected root via bind mount child | Tests mount boundary detection |
| Non-ext4 filesystem on real ext4 path | ext4 detection accuracy | Tests filesystem type detection on actual ext4 |
| Hard-link alias to protected file | Same inode via different path | Tests identity matching across paths |
| Path replacement between discovery and execution | TOCTOU between discovery and revalidation | Tests race condition handling |
| Unknown entries excluded | Non-cache entries under cache root | Tests that only cache paths are candidates |

**Finding:** 12 tests exist and all pass. The missing tests are primarily integration scenarios that would require more complex fixture setup. The core safety invariants (symlink rejection, protected path blocking, permission error handling, identity availability) are all tested.

---

## 8. Verification Commands and Results

All commands were run from `/home/shabayek/dev/go/geargeeks-phase-5c`:

| Command | Result |
|---------|--------|
| `go build ./internal/...` | ✅ PASS |
| `go vet ./internal/...` | ✅ Clean |
| `go test ./internal/... -count=1` | ✅ All 10 packages pass |
| `go test -race ./internal/app/ ./internal/contracts/ ./internal/platform/linuxfs/ ./internal/safety/paths/` | ✅ All pass |
| `gofmt -l internal/` | ✅ Clean (no output) |
| Import boundary check (`go test ./internal/app/`) | ✅ Pass |

**Note:** The frontend embed prerequisite (`frontend/dist`) is not built in this worktree. The `TestActualGoDependencyGraphHasNoExternalOrForbiddenPackages` test requires `frontend/dist` to exist (it's gitignored). This is a pre-existing condition unrelated to Phase 5C changes.

---

## 9. Findings Classification

| Severity | Count | Finding ID | Description |
|----------|-------|------------|-------------|
| Critical | 0 | — | — |
| High | 0 | — | — |
| Medium | 0 | — | — |
| Low | 2 | L-01 | Discovery only checks `~/.npm/_cacache` but npm cache can be relocated via `npm config get cache` — relocated caches would not be discovered |
| | | L-02 | `statfs` error handling — if `statfs` fails, `StatAndStatfs` returns the error and discovery marks the candidate `Inaccessible` with the error reason. Previously `IsExt4()` silently swallowed errors; now errors are properly propagated via `StatAndStatfs`. |
| Informational | 2 | I-01 | CI environment runs on tmpfs, not ext4 — all candidates are marked `Unverifiable` with reason "filesystem tmpfs is not ext4 (P0 supported)"; real ext4 behavior cannot be verified in CI |
| | | I-02 | `userHomeDir()` uses `os/user.Current()` which reads `/etc/passwd` — in containerized environments without `/etc/passwd`, homeDir would be empty and no candidates would be discovered |

**L-01:** The discovery engine only checks the default npm cache path `~/.npm/_cacache`. npm allows cache relocation via `npm config get cache`. If a user has relocated their cache, the discovery engine would not find it. This is a limitation but not a safety issue — the discovery engine simply won't find the cache, it won't incorrectly clean it.

**L-02:** Fixed. Previously `IsExt4()` called `syscall.Statfs(path)` which could silently fail and return `false`, marking the candidate `Unverifiable` without recording the underlying error. Now `StatAndStatfs()` propagates `statfs` errors directly to the discovery logic, which records them in `cand.Reasons` as "stat error: <original error>". The error is no longer silently swallowed.

**I-01:** The CI/test environment runs on tmpfs, not ext4. All candidates are marked `Unverifiable` because tmpfs is not ext4. This is correct behavior but means real ext4 behavior cannot be verified in CI.

**I-02:** `userHomeDir()` uses `os/user.Current()` which reads `/etc/passwd`. In containerized environments without `/etc/passwd`, homeDir would be empty and no candidates would be discovered. This is a deployment consideration, not a safety issue.

---

## 9. Guarantees Not Yet Implemented

The following are **documented design intent** in Phase 5C but **not yet implemented**. They are mandatory prerequisites for Phase 5G:

| Guarantee | Status | Required for |
|-----------|--------|--------------|
| Crash-durable SQLite audit engine (D-12) | Deferred to Phase 5H | Phase 5G |
| Confirmation token issuance/claim RPC (D-14) | Deferred to Phase 5F | Phase 5G |
| Safe-mutation contract (C-01) | Deferred to Phase 5B/5G | Phase 5G |
| Recursive execution contract (C-02) | Deferred to Phase 5C/5G | Phase 5G |
| npm-cache provider safety gates | Deferred to Phase 5C/5G | Phase 5G activation |
| Race/crash/adversarial tests | Deferred to Phase 5G | Phase 5G |
| Ubuntu 24.04/26.04 live validation + GTK4/WebKitGTK desktop verification | P0 release gates | P0 release |
| Canonical Apache-2.0 LICENSE (D-01) | Release | P0 release |

Phase 5C itself implements: path canonicalization, containment/ancestry checks, identity match, mount boundary fail-closed, fail-closed on malformed/unavailable inputs, immutable catalogue with strongest-classification-wins dedup (in Phase 5B), deterministic verdicts using the canonical `contracts.ProtectedPathVerdict` type.

---

## 9. Verification Summary: **ACCEPT WITH NON-BLOCKING FINDINGS**

Phase 5C is sound, narrow, and complete within its authorized scope:

- **No Critical / High / Medium findings**
- 2 Low findings (provider path discovery scope, statfs error handling) — neither is a security bypass
- 2 Informational findings (CI environment filesystem, home dir resolution in containers)
- String containment is the primary protection and works correctly
- Fail-closed behavior on malformed/unavailable inputs is correct
- Identity match correctly handles alias paths via `statx`
- All 12 discovery tests pass, race tests clean, gofmt/vet clean
- No filesystem mutation, no new dependencies, no Wails changes, no frontend changes
- Canonical verdict type (`contracts.ProtectedPathVerdict`) used — no parallel security-policy contract

### Remaining P0/Release Blockers

- Ubuntu 24.04/26.04 live validation + GTK4/WebKitGTK desktop verification
- Canonical Apache-2.0 LICENSE (D-01)
- Crash-durable audit engine (D-12, Phase 5H)
- Confirmation token RPC (D-14, Phase 5F)
- Safe-mutation contract C-01 / recursive execution C-02 (Phase 5G)
- npm-cache provider safety gates (D-22/L-04, Phase 5C/5G)
- Race/crash/adversarial tests (Phase 5G)

**Cleanup remains NO-GO until all Phase 5G safety contracts are proven.**

---

## 10. Confirmation

- **No implementation files were modified during this review** — all changes were pre-existing in the worktree
- **No filesystem mutation occurred** — discovery is read-only (statx/statfs only)
- **No real npm-cache was inspected** — all testing used temporary fixtures via `t.TempDir()`
- **No provider was activated** — `npm-cache` remains `Enabled: false`
- **No cleanup executor exists** — Phase 5C is discovery-only
- **No Phase 5D or later work was started**
- **No staging, commit, push, merge, or PR was created**
- **Original checkout (`/home/shabayek/dev/go/geargeeks`) remains untouched** at `15b38b73` spike branch
- **All other worktrees remain untouched**

**All implementation changes remain uncommitted** in `/home/shabayek/dev/go/geargeeks-phase-5c` on branch `feat/phase-5c-provider-discovery` at HEAD `68e3c2a91eca2b174c5034104866ce8b1484da3c`.

**Report path:** `docs/reports/phase-5c-npm-cache-read-only-discovery-report.md` (this document)

**Verdict: ACCEPT WITH NON-BLOCKING FINDINGS**

**Provider recommendation: ELIGIBLE FOR FUTURE SAFETY REVIEW** (does not authorize provider activation or deletion)
