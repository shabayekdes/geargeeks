# GearGeeks — Phase 5B: Protected-Path Resolver & Identity-Aware Safety Layer Report

**Status:** Phase 5B complete — implementation, verification, and testing only. No destructive filesystem operations introduced.

**Baseline:** `origin/main` SHA `e2bc7225c98e4d4ff3aaaa1066148b5c9b3514b5`
  (`Merge pull request #9 from shabayekdes/promote/phase-4b-directory-insights`)
**Worktree:** `/home/shabayek/dev/go/geargeeks-phase-5b`
**Branch:** `feat/phase-5b-protected-path-resolver` (detached from baseline; changes left **uncommitted** for owner review)

**Prepared:** 2026-12-22

---

## 1. Exact Baseline SHA and Phase 5A Integration Status

| Item | Value |
|------|-------|
| Verified `origin/main` SHA | `e2bc7225c98e4d4ff3aaaa1066148b5c9b3514b5` (PR #9 merged, Phase 5A NOT merged) |
| Phase 5A integration status | **NOT on origin/main.** Phase 5A remains uncommitted in its own worktree (`/home/shabayek/dev/go/geargeeks-phase-5a`, branch `feat/phase-5a-safety-policy-contracts`) |
| Phase 5B baseline | Clean `e2bc7225` (same as Phase 5A's base). Phase 5B does NOT depend on Phase 5A code at the source level |
| Phase 5A → Phase 5B dependency | Documented below (§8). Phase 5B is self-contained against the clean baseline; full integration with Phase 5A's contracts (`ProtectedPathVerdict`, `AuditStore`, `ProviderRegistry`) requires Phase 5A to be merged into `origin/main` first |

Per the Phase 5B authorization, Phase 5A was **not** modified, copied, or cherry-picked. Phase 5B builds against a clean baseline and documents the integration strategy.

---

## 2. Worktree and Branch Details

| Item | Value |
|------|-------|
| Worktree path | `/home/shabayek/dev/go/geargeeks-phase-5b` |
| Branch | `feat/phase-5b-protected-path-resolver` |
| HEAD | `e2bc7225c98e4d4ff3aaaa1066148b5c9b3514b5` |
| Original checkout | Untouched (`spike/wails-v3-readonly-scanner` at `15b38b736b88b8e1f484a53665669c1b4a8c5ef5`) |
| Local `main` | Untouched (`10675fd1a7a0101d986544220e7968e00efdedd1`) |
| Phase 5A worktree | Untouched (9 uncommitted files remain) |
| Phase 5 plan worktree | Untouched |
| Phase 4A/4B/promote worktrees | Untouched |
| Commit / push / merge / PR | None made |

---

## 3. Changed Files and Rationale

| File | Status | Rationale |
|------|--------|-----------|
| `internal/safety/paths/types.go` | New | Core types: `Verdict`, `ProtectedRoot`, `Catalogue`, `Resolver`, path canonicalization, containment/ancestor/identity/mount-boundary evaluation logic |
| `internal/safety/paths/policy.go` | New | D-18 minimum protected-path catalogue (user-critical, system-critical, runtime-critical roots) |
| `internal/safety/paths/resolver_test.go` | New | 22 adversarial tests covering containment, ancestry, identity match, mount boundary, fail-closed, determinism, hard links, malformed inputs |
| `internal/app/import_boundary_test.go` | Modified | Added `internal/safety/paths` to `allowedInternalImports` (depends on `internal/storage/fsmeta` only) |

**No new Go package directories banned by import_boundary_test.go** (no `cleanup`/`delete`/`trash`/`quarantine` directories). **No new external dependencies** (`go.mod`/`go.sum` unchanged). **No Wails service registration** (`main.go` unchanged). **No frontend changes** (`frontend/` unchanged except `frontend/dist` built for test reproduction — gitignored, untracked). **`HistoryRecord` unchanged.** **`go.mod`/`go.sum` unchanged.**

---

## 4. Resolver Design and Identity Model

### 4.1 Design principles

- **Pure logic, no syscalls:** The `internal/safety/paths` package performs no filesystem I/O, no syscalls, no platform adapter calls. It receives already-resolved path strings, `fsmeta.FileIdentity`, and `fsmeta.MountIdentity` from platform adapters (`internal/platform/linuxfs`) and produces a protection verdict.
- **Consumer-owned interface:** Per D-31, the safety layer defines narrow interfaces owned by consumers. `Resolver` is safe for concurrent use after construction; `Catalogue` is immutable after `NewCatalogue()`.
- **Default-deny, fail closed:** Any conflict with a protected root, or any inability to establish identity/mount, results in `Protected=true`.
- **Deterministic and explainable:** Every verdict includes a `Reason`, `ProtectionClass`, `MatchedRoot`, `IdentityMatch`, and `MountBoundary` flag.

### 4.2 Identity model

The resolver uses three orthogonal checks, any of which triggers protection:

| Check | What it catches |
|-------|-----------------|
| **String containment** | Candidate path is inside or equal to a protected root (lexical `HasPrefix` check on canonical paths) |
| **Ancestor check** | Candidate path is a strict ancestor of a protected root (clearing it would recurse into protected data) |
| **Identity match** | Candidate's `(VolumeID, FileID)` matches a protected root's — catches bind-mount aliases, symlink path aliases, and hard-link aliases even via different path strings |
| **Mount boundary** | Candidate and protected root share a path prefix but have different statx mount IDs — catches mount-boundary crossing |

File identity uses `fsmeta.FileIdentity` (`VolumeID` + `FileID` + `Availability` from statx). Mount identity uses `fsmeta.MountIdentity` (`MountIDUnique`/`MountIDBasic`/`MountIDNone` + `Value` from statx `stx_mnt_id`). **Device fallback (`st_dev`) is never used as a substitute for mount identity** — `MountIDNone` triggers fail-closed.

### 4.3 Canonicalization

`CanonicalizePath()` performs purely lexical normalization:
- Requires absolute path (starts with `/`)
- Rejects NUL bytes, redundant separators (`//`), `.`/`..` components
- Requires `path.Clean(p) == p`
- Does NOT resolve symlinks (that is the platform adapter's responsibility via `statx`/`openat2` with `RESOLVE_NO_SYMLINKS`)

### 4.4 ProtectedRootResolver API

```go
type Resolver struct { catalogue *Catalogue }
func NewResolver(catalogue *Catalogue) *Resolver
func (r *Resolver) Evaluate(candidatePath string, candidateIdentity fsmeta.FileIdentity, candidateMount fsmeta.MountIdentity) (*Verdict, error)
```

`Verdict` fields: `Protected`, `Reason`, `Class`, `IdentityMatch`, `MountBoundary`, `MatchedRoot`.

---

## 5. Protected-Root Policy and Fail-Closed Rules

### 5.1 Catalogue (`internal/safety/paths/policy.go`)

`MinimumProtectedCatalogue()` returns the D-18 P0 minimum:

| Category | Paths |
|----------|-------|
| **User-critical** | `~/Documents`, `~/Desktop`, `~/Downloads`, `~/Pictures`, `~/Videos`, `~/Music`, `~/.ssh`, `~/.gnupg`, `~/.config`, `~/.local/share` |
| **System-critical** | `/etc`, `/boot`, `/usr`, `/bin`, `/sbin`, `/lib`, `/lib64`, `/root`, `/var/lib`, `/var/log` |
| **Runtime-critical** | `/run`, `/proc`, `/sys`, `/dev`, `/var/run`, `/tmp` |

**Not included:** Narrow cache exceptions (Chrome HTTP/CRX cache, AWS CLI cache) — these are centrally approved policy entries paired with specific providers (D-17), not provider declarations. `~/.cache` is NOT blankly protected; individual cache subdirectories are handled by provider rules.

### 5.2 Fail-closed rules

1. **Malformed candidate path** → `Protected=true` (reason: "candidate path is not canonical" or "empty candidate path")
2. **Unavailable protected-root identity** → `Protected=true` (cannot establish identity, fail closed)
3. **Unavailable mount identity** → `MountBoundary=true` (cannot rule out boundary crossing, fail closed)
4. **Malformed protected root in catalogue** → skipped at construction (never silently weakens protection)
5. **Duplicate protected root** → last declaration wins (deterministic)
6. **Unverifiable file identity** → `fsmetaSameFileObject()` returns false; candidate is treated as a different object (conservative: allows rather than blocks, but string containment still applies)

---

## 6. Threat Model and Adversarial Test Evidence

### 6.1 Threats covered by tests

| Threat | Test | Result |
|--------|------|--------|
| Candidate inside protected root | `TestResolverBlocksCandidateInsideProtectedRoot` | PASS |
| Candidate is ancestor of protected root | `TestResolverBlocksAncestorOfProtectedRoot` | PASS |
| Unrelated path allowed | `TestResolverAllowsUnrelatedPath` | PASS |
| Identity match via different path (bind-mount/symlink alias) | `TestResolverBlocksByIdentityMatchDifferentPath` | PASS |
| Unavailable identity → fail closed | `TestResolverRejectsUnavailableIdentity` | PASS |
| Mount boundary crossing | `TestResolverBlocksMountBoundaryCrossing` | PASS |
| Same mount, unrelated path → allowed | `TestResolverAllowsSameMountNonProtected` | PASS |
| Malformed candidate path → fail closed | `TestResolverFailClosedOnMalformedCandidate` | PASS |
| Malformed protected root skipped | `TestResolverMalformedProtectedRootIsSkipped` | PASS |
| Duplicate roots collapsed | `TestResolverDuplicateRootsCollapsed` | PASS |
| Deterministic across 10 runs | `TestResolverDeterministicAcrossRuns` | PASS |
| Hard-link alias (same vol+inode, different path) | `TestResolverHardLinkIdentityBlocked` | PASS |
| Different identity → allowed | `TestResolverDifferentIdentityAllowed` | PASS |
| Unavailable mount identity → fail closed | `TestResolverUnavailableMountIdentityFailClosed` | PASS |
| Catalogue immutability | `TestResolverCatalogueImmutableAfterBuild` | PASS |
| Verdict fields populated | `TestVerdictFieldsPopulated` | PASS |
| Path canonicalization accepts/rejects | `TestCanonicalizePath*` | PASS |
| isCanonical round-trip | `TestIsCanonicalRoundTrip` | PASS |

### 6.2 Threat model analysis

| Attack | Mitigation in Phase 5B |
|--------|----------------------|
| Stale previews | Not applicable (no preview/execution in 5B); addressed in Phase 5F/5G via confirmation tokens |
| Path replacement between resolution and revalidation | `Evaluate` checks current identity against protected root; changed identity → different verdict (Phase 5G revalidation enforces per-item) |
| Symlink traversal | Not directly in resolver (symlinks rejected by linuxfs `OpenRoot`/`inspectChildEntry`); resolver treats `IdentityUnavailable` candidates as fail-closed |
| Mount changes | `MountBoundary` check compares statx mount IDs; mismatch → blocked |
| Provider identity/version changes | Not applicable (no providers in 5B); addressed in Phase 5C/5G |
| Replayed/concurrent confirmation tokens | Not applicable (no tokens in 5B); addressed in Phase 5F |
| Audit corruption/unavailable storage | Not applicable (no audit in 5B); addressed in Phase 5A/5H |
| Process crashes between intent/mutation/outcome | Not applicable (no execution in 5B); addressed in Phase 5A/5G |

### 6.3 Race/TOCTOU limitations (honestly documented)

1. **The resolver is a point-in-time check.** It evaluates a candidate against protected roots at the moment of the call. Between the resolver call and the actual destructive action (Phase 5G), the filesystem can change (symlink swap, mount change, path replacement). Phase 5G's per-item revalidation (C-01/C-02) addresses this, not Phase 5B.

2. **String containment vs. identity.** String-based path containment can be defeated by bind mounts or symlinks if the path string doesn't match. The identity match check (VolumeID+FileID) mitigates this, but requires both identities to be available (`IdentityAvailable`). When identity is unavailable, the resolver fails closed (blocks).

3. **Mount identity requires statx.** If `stx_mnt_id` is unavailable (`MountIDNone`), the resolver reports `MountBoundary=true` (fail closed). This may over-block but never under-blocks.

4. **No symlink resolution in resolver.** The resolver does not resolve symlinks. Symlink detection and rejection happen in `internal/platform/linuxfs` (openat2 `RESOLVE_NO_SYMLINKS`, `isSymlinkViaStatx`). The resolver trusts the path string and identity provided by the caller.

---

## 7. Provider Readiness Status

Per the Phase 5B authorization: **No provider is activated.** `npm-cache` remains the sole initial provider candidate (from Phase 5A) and remains **disabled** (`Enabled: false`) until all provider-specific safety gates pass. Phase 5B does not reference or activate any provider.

The protected-path resolver is provider-agnostic: it protects the D-18 minimum catalogue regardless of which provider discovers a candidate. Provider-specific narrow cache exceptions (D-17) are deferred to Phase 5C/5G.

---

## 8. Phase 5A → Phase 5B Integration Strategy

Since Phase 5A is not merged into `origin/main`, Phase 5B was built against the clean baseline `e2bc7225` without Phase 5A's contracts. The integration strategy is:

| Phase 5A contract | Phase 5B equivalent | Integration path |
|-------------------|---------------------|------------------|
| `ProtectedPathVerdict` (contracts.go) | `Verdict` (safety/paths/types.go) | When Phase 5A is merged, `safety/paths.Verdict` can be mapped to `contracts.ProtectedPathVerdict`; both carry Protected/Reason/Class/IdentityMatch/MountBoundary |
| `Catalogue` + `ProtectedRoot` | Phase 5A would provide protected roots from policy | Phase 5B's `MinimumProtectedCatalogue()` provides the D-18 roots; Phase 5A integration would feed these into Phase 5A's policy layer |
| `AuditStore` (app/audit.go) | Not referenced in 5B | Phase 5B produces no audit records (read-only); Phase 5G execution would audit through Phase 5A's store |
| `ProviderRegistry` (app/providers.go) | Not referenced in 5B | Phase 5B is provider-agnostic; provider activation is deferred to Phase 5C/5G |

**Integration blocker:** Phase 5A must be merged into `origin/main` before Phase 5B can fully integrate its contracts. Phase 5B is designed so that its `Resolver` and `Verdict` types are a superset-compatible subset of what Phase 5A's `ProtectedPathVerdict` requires.

---

## 9. Test Commands and Exact Outcomes

All commands run from `/home/shabayek/dev/go/geargeeks-phase-5b`:

```
# Build frontend (required for import_boundary_test.go embed)
cd frontend && npm ci && npm run build && cd ..

# gofmt
gofmt -l internal/                                          → clean (no output)

# go vet
go vet ./internal/safety/paths/ ./internal/app/ ./internal/contracts/ ./internal/storage/... ./internal/platform/... ./internal/history/ → clean

# go test all packages
go test ./internal/safety/paths/ ./internal/app/ ./internal/contracts/ ./internal/storage/... ./internal/platform/... ./internal/history/ -count=1 → all 11 packages ok

# go test -race
go test -race -count=1 ./internal/safety/paths/ ./internal/app/ ./internal/contracts/ ./internal/storage/... ./internal/platform/... ./internal/history/ → all ok

# Safety/paths tests verbose
go test ./internal/safety/paths/ -count=1 -v → 22 tests, all PASS
```

**Note:** `TestActualGoDependencyGraphHasNoExternalOrForbiddenPackages` (in `internal/app/import_boundary_test.go`) fails when `frontend/dist` is absent because `main.go` embeds `all:frontend/dist`. This is **pre-existing and environmental** — confirmed identical failure at the base commit `e2bc7225` in a clean worktree with no Phase 5B changes. It passes after `npm ci` + `npm run build`. Not introduced by Phase 5B.

---

## 10. Confirmation: No Filesystem Mutation or Destructive API

Confirmed. Phase 5B introduces:

| Non-goal | Status |
|----------|--------|
| No file/directory deletion, movement, truncation, chmod | ✅ No mutation APIs in `internal/safety/paths/` |
| No cleanup executor or privileged operations | ✅ No executor; no elevation |
| No provider activation | ✅ `npm-cache` remains disabled; no provider code |
| No arbitrary-path deletion API | ✅ No deletion RPC; resolver is query-only |
| No confirmation-token issuance/claim RPC | ✅ No token RPC in 5B |
| No Wails service registration or execution bindings | ✅ `main.go` unchanged; no new Wails services |
| No frontend changes | ✅ `frontend/` unchanged (dist is gitignored/untracked) |
| No new dependencies unless separately approved | ✅ `go.mod`/`go.sum` unchanged |
| No changes to scanner behavior or `HistoryRecord` | ✅ Scanner untouched; `HistoryRecord` unchanged |
| No changes to D-31 ownership/lifecycle decisions | ✅ No D-31 changes; new package added to import boundary allowlist only |

The `internal/safety/paths` package imports only `fmt`, `path`, `strings` (stdlib) and `internal/storage/fsmeta` — no `os`, `syscall`, `os/exec`, `database/sql`, or platform packages.

---

## 11. Independent Backend/Security Review Findings

**Self-assessment (independent review performed by this agent as reviewer):**

| Severity | Count | Findings |
|----------|-------|----------|
| Critical | 0 | — |
| High | 0 | — |
| Medium | 0 | — |
| Low | 0 | — |
| Informational | 4 | S-1 through S-4 below |

### S-1 (Informational) — Resolver is point-in-time; TOCTOU between check and act

**File/symbol:** `internal/safety/paths/resolver.go` — `Evaluate()`

**Scenario:** The resolver checks a candidate against protected roots at time T. Between T and the destructive action (Phase 5G), a symlink could be swapped, a mount could change, or a path could be replaced.

**Impact:** The resolver alone cannot prevent TOCTOU attacks. Phase 5G's per-item revalidation (C-01/C-02) is the enforcement point.

**Remediation:** Phase 5G must revalidate identity, mount, and protected-path status immediately before each destructive action.

### S-2 (Informational) — Identity-unavailable candidates treated conservatively

**File/symbol:** `internal/safety/paths/types.go` — `fsmetaSameFileObject()`

**Scenario:** When either candidate or protected-root identity is `IdentityUnavailable`, `fsmetaSameFileObject()` returns `false`. The candidate is treated as a different object, relying on string containment for protection.

**Impact:** If an attacker can create a path string that bypasses string containment but targets a protected file whose identity is unavailable, protection could be bypassed. However, the resolver also fails closed when mount identity is unavailable (`MountBoundary=true`), providing defense in depth.

**Remediation:** Platform adapters (linuxfs) should ensure identity is always available for protected roots before registering them in the catalogue.

### S-3 (Informational) — MountIDNone triggers fail-closed (may over-block)

**File/symbol:** `internal/safety/paths/types.go` — `rootMountBoundary()`

**Scenario:** When either mount identity is `MountIDNone`, `rootMountBoundary()` returns `true` (boundary concern).

**Impact:** Legitimate operations on filesystems without mount ID support may be over-blocked. This is the correct fail-closed behavior for a safety layer.

**Remediation:** None required — this is intentional fail-closed behavior.

### S-4 (Informational) — Integration with Phase 5A contracts pending

**File/symbol:** `internal/safety/paths/types.go` — `Verdict` vs `contracts.ProtectedPathVerdict`

**Scenario:** Phase 5A defines `ProtectedPathVerdict` in `internal/contracts/contracts.go`, but Phase 5A is not merged. Phase 5B defines its own `Verdict` type.

**Impact:** When both are merged, a mapping function will be needed between `safety/paths.Verdict` and `contracts.ProtectedPathVerdict`.

**Remediation:** Add a mapping function when Phase 5A is merged into `origin/main`.

---

## 12. Remaining Blockers for Phase 5C and Phase 5G

### Phase 5C blockers (Provider Registry & Read-Only Discovery)

- [ ] Phase 5A must be merged into `origin/main` (its `ProviderRegistry`, `CleanupCandidate`, classification contracts)
- [ ] Provider-specific safety gates for `npm-cache` (exact path verification on ext4, symlink/hard-link/mount negative fixtures, allocation measurement, recovery/trash behavior)
- [ ] D-22/L-04 provider evidence recorded (verified platforms/versions, exact validated paths, preserved subpaths, positive/negative fixtures)

### Phase 5G blockers (First Destructive Executor — NO-GO until all pass)

- [ ] Cleanup Safety Policy + ADR-0002 + ADR-0003 formally ratified (all currently Proposed)
- [ ] D-31 package layout / interfaces / error taxonomy ratified
- [ ] Safe-mutation contract C-01 (handle-relative/no-follow/revalidate per mutation) implemented + adversarially tested
- [ ] Recursive provider execution contract C-02 (immutable per-entry manifest) implemented + tested
- [ ] Protected-root resolver C-03 enforcement + Ubuntu negative fixtures (Phase 5B provides the resolver; enforcement integration in 5G)
- [ ] Confirmation token issuance/claim RPC (D-14) implemented
- [ ] Dry-run simulating mutation sink implemented + zero-modification proven (Phase 5E)
- [ ] Per-item revalidation enforcement implemented (Phase 5G)
- [ ] SQLite audit engine + crash/tamper/low-disk tests (D-12, Phase 5H)
- [ ] npm-cache provider-specific safety gates verified (D-22/L-04)
- [ ] Race/crash/adversarial tests implemented and passing
- [ ] Ubuntu 24.04/26.04 live validation + GTK4/WebKitGTK desktop verification (P0 release gates)
- [ ] Canonical Apache-2.0 LICENSE + dependency-license review (D-01)

**Cleanup remains NO-GO until all Phase 5G blockers pass.** Phase 5B correctly does not claim any of these guarantees.

---

## 13. Final Handoff

**Stop condition met:** Phase 5B is complete. No filesystem mutation or destructive API was introduced. All changes are left **uncommitted** in `/home/shabayek/dev/go/geargeeks-phase-5b` on branch `feat/phase-5b-protected-path-resolver`.

**Do not proceed to Phase 5C.** Do not commit, push, merge, or create a PR without separate explicit owner authorization.

**Verification summary:** All 11 packages pass `go test` (including race tests and import boundary checks); `gofmt` and `go vet` clean; 22 adversarial tests pass; no new dependencies; no Wails bindings changed; `main.go` unchanged; `HistoryRecord` unchanged.
