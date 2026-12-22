# GearGeeks — Implementation Readiness Assessment

**Review date:** 2026-12-20  
**Status:** Original independent pre-implementation baseline dated 2026-12-20, updated with product-owner decisions and documentation reconciliation dated 2026-12-21. That analysis is preserved as historical readiness context; as of 2026-12-22 a narrow read-only Linux `amd64` baseline exists and was validated on Ubuntu 26.04 LTS, while cleanup and P0 release remain **NO-GO** (see §11).
**Companion documents:** [Architecture Review](architecture-review.md) · [Decision Register](decision-register.md)

---

## 1. Readiness Status

### Verdict: **CONDITIONAL GO for feasibility/read-only prototype; NO-GO for destructive cleanup implementation and P0 release**

The product owner has recorded decisions for 12 of the 13 originally Blocking decisions; see [Owner Decision Log](owner-decision-log.md). This resolves product-choice questions for those items, but does not mean the mechanisms are implemented, tested, or formally ratified. Critical safe-mutation/recursive-manifest/protected-root requirements and provider evidence remain release gates.

- **Cleanup implementation:** **NO-GO.** The owner decisions and documentation addenda now state the required C-01–C-04 controls, but no safe-mutation implementation, recursive-manifest executor, protected-root resolver, or adversarial test evidence exists. Do not write/enable the destructive executor until those contracts are technically reviewed, implemented, and proven on the claimed platform/filesystem.
- **Scanner implementation:** **CONDITIONAL GO for a read-only, time-boxed feasibility prototype** using the selected D-03 matrix and D-11/D-28 retention/accounting decisions. Full scanner acceptance still depends on D-31 engineering contracts, resource benchmarks, and adversarial fixtures.
- **UI/Wails scaffolding:** A disposable feasibility spike is allowed. Production scaffolding remains gated on Wails v3/binding validation (D-05), API/event contract completion, and D-31 package/interface decisions.
- **Release readiness:** **NO-GO.** No platform/provider capability is verified by implementation evidence, benchmarks are not measured, the Apache-2.0 LICENSE file is still required, governance/CoC remain open, and ADRs are not formally ratified.

The next phase is a narrow single-platform feasibility spike and read-only Storage Analyzer prototype, while engineering completes the mandatory safety contracts. This does not authorize destructive cleanup implementation or P0 release.

---

## 2. Blocking Decisions

The 13 decisions below were originally Blocking. Owner decisions are now recorded for 12; D-31 remains partially unresolved. Technical validation and implementation gates remain in force even where the product choice is decided.

| Decision ID | Decision | Blocks | Why it blocks | Recommended option (summary) |
|-------------|----------|--------|---------------|------------------------------|
| D-01 | License selection | Public contributions/release | Unlicensed repository cannot be legally reused or contributed to. | OSI permissive license (Apache-2.0 or MIT) chosen by owner; add LICENSE. |
| D-03 | Supported OS versions/architectures/filesystems + platform matrix | Adapter design, tests, acceptance scope | Every acceptance criterion is per claimed platform; tri-platform P0 is not realistic for a small team. | Linux-first P0 on specified versions/archs/local native filesystems; Windows/macOS unclaimed until verified. |
| D-04 | Minimum Go version, dependency policy, modern FS APIs | Platform primitive implementation | Safe mutation/handle-relative APIs depend on Go/OS APIs and dependency choices. | Current Go with verified rooted/handle APIs; minimal reviewed deps; no unnecessary CGO. |
| D-11 | Scan result/history persistence, location, retention | Scanner result model and AC-SA-16/AC-Q3 | Full queryability vs bounded memory conflict (C-04); privacy/disk impact. | Summary scan history persisted; detailed results session-scoped/in-memory or explicit capped snapshot; full tree not persisted by default. |
| D-12 | Audit durability, retention, tamper-evidence, fail-closed behavior | Cleanup executor and audit store | Must durably record intent before mutation and survive crash; defines low-disk behavior. | User-private append-only JSONL with checksums/lock, fsync start record before mutation, startup reconciliation, configurable retention, fail closed on start-write failure. |
| D-14 | Confirmation-token issuance/binding/expiry/single-use | ExecuteCleanup API and workflow | Missing issuance command and atomic consume design allows bypass/replay (H-02). | Explicit `IssueCleanupConfirmation` command returning opaque short-lived binding; atomic single-use consume under lock; invalidate on restart/version change. |
| D-17 | Protected-path override policy and minimum protection approval | Safety layer, settings, UX | Determines what can never be cleaned. | No override; only user additions; minimum compiled-in and per-platform verified. |
| D-18 | Normative per-platform protected-path catalogue/discovery | Safety layer, platform adapters | Example paths and unresolved discovery can omit protected data (C-03). | Per-platform normative catalogue via OS APIs/config where safe; whole-root protection for Docker/Podman/Lerd; manual declaration + defaults for custom DB/project roots; fail closed. |
| D-22 | First-release provider subset and verification rules | Provider implementation and tests | Nine providers with unverified paths/app-closed/exception complexity expand risk (H-05/H-06). | P0 simple verified subset: npm, uv, Composer, mise on chosen OS with default paths; defer AWS CLI/Tracker/Chrome/VS Code/JetBrains. |
| D-26 | Elevation scope (and helper/IPC design if any) | Safety tests, packaging, attack surface | Elevated helper is high risk and unnecessary for user-owned seed caches (M-01). | No elevated operations/helper in P0; verify no elevation requested; future helper requires separate ADR. |
| D-28 | Hard-link identity tracking under memory ceiling | Scanner core | Exact dedupe state conflicts with bounded memory (H-01). | Partitioned on-disk identity tracking with bounded cache; explicit incomplete-dedupe reporting if capped. |
| D-30 | Cleanup/session concurrency, locking, terminal event | Session registry, API, cleanup executor | Overlap/double execution and ambiguous terminal events risk double deletion/UI inconsistency (H-03). | One active cleanup globally; target reservations confirmation→execution; single-instance lock; exactly one terminal event (`cleanup:completed` with `cancelled` outcome); graceful shutdown. |
| D-31 | Final package layout, interfaces, error taxonomy, shared platform contracts, SDK exposure | All implementation structure | Current tree has ambiguous packages and no concrete contracts (L-02). | Approve `internal/app`; remove `cleanup/rules`; merge `classifier/protected` into `safety/policy`; add explicit persistence port; consumer-owned interfaces + small shared platform contract; no public SDK in P0. |

In addition, the **Critical architecture findings** (C-01 mandatory safe-mutation contract, C-02 recursive descendant contract, C-03 protected-root resolution contract, C-04 result retention contract) require specification/ADR amendments (see [Architecture Review §14](architecture-review.md#14-proposed-specification-and-adr-changes-not-applied)) even though they are not separate product-owner decisions in every case. They are prerequisites to implementation regardless of how the Blocking decisions above are answered.

---

## 3. Approved Prerequisites

**Owner product decisions are recorded in [Owner Decision Log](owner-decision-log.md), but no ADR is formally ratified and no implementation evidence exists.** The Apache-2.0 selection still needs a LICENSE file. Governance/CoC, provider verification, platform primitive tests, benchmarks, and D-31 engineering contracts remain open.

### Required approvals before implementation

| Prerequisite | Current state | Required action |
|--------------|---------------|-----------------|
| ADR-0001 (scanning architecture) | Proposed | Ratify with result-retention/index contract and hard-link strategy updates (C-04, H-01, D-11, D-28, D-31). |
| ADR-0002 (cleanup safety model) | Proposed | Ratify only after mandatory safe-mutation contract, recursive descendant contract, token/lock lifecycle, and audit durability are added (C-01/C-02, H-02/H-03/H-04). |
| ADR-0003 (provider registry) | Proposed with open questions | Ratify with P0 provider subset, provider definition format, evidence requirements, default-paths-only rule, and deferred extensibility/updates (D-21/D-22/D-23). |
| ADR-0004 (cross-platform filesystem abstraction) | Proposed with open questions | Ratify with supported platform/filesystem matrix, normative protected-root resolver contract, safe mutation primitives, and Windows/macOS edge rules deferred until claimed (C-01/C-03, D-03, D-18, D-34). |
| Cleanup Safety Policy P-01–P-17 | Proposed | Approve with amendments A-01, A-03, A-07 in architecture review; confirm no protected-path override and fail-closed audit. |
| Storage Analyzer spec / Acceptance criteria | Draft | Revise SA-03/04/09/19/20 and AC-SA-03/04/08/14/16/18 for chosen retention/hardlink/concurrency targets; approve numeric targets only after measurement. |
| Smart Cleanup spec / Acceptance criteria | Draft | Revise SC-04/06/07/08/09/10/11/14 and AC-SC-05/06/08/10/11/12/15 for confirmation handshake, recursive contract, measurement, audit durability, concurrency. |
| Cache Providers + Protected Paths | Draft | Approve P0 provider definitions with verified paths/evidence; approve normative protected catalogue for claimed platform. |
| Product/legal prerequisites | Absent | License, governance, Code of Conduct, telemetry (recommend none), localization (English-only P0 with externalized strings), versioning/signing plan. |

---

## 4. Requirements Ready for Implementation

“Ready” here means the requirement is semantically clear enough to implement **after** the listed blocking decisions/amendments and platform contracts are approved. No requirement is ready to implement against the documents exactly as they stand where they depend on an unresolved Critical/High finding.

| Requirement / area | Readiness | Prerequisites and notes |
|--------------------|-----------|-------------------------|
| SA-01 Volume discovery, SA-02 Disk usage overview | Largely clear | Depends on chosen platform (D-03) and native adapter contract; AC-SA-01/02 tests need real VM/fixtures (D-36). |
| SA-07 Permission-aware scanning, SA-16 Partial scan reporting, SA-21 Metadata-only inspection | Clear semantically | Implement with fake adapter tests first; real permission tests on chosen OS. Error-list bounding needs clarification (C-04). |
| SA-08 Symlink/reparse handling, SA-12 Mount boundaries, SA-13 Exclusions | Rules clear; implementation depends on platform contracts | Need normative resolver/mount identity contract (C-01/C-03/D-18) and default exclusion lists (D-32); no-follow traversal can be tested with fakes/fixtures. |
| SA-14 Scan progress/streaming, SA-15 Cancellation, SA-18 Bounded worker pool, SA-20 Session ownership/consistency, SA-17 Scan history | Clear event/session intent | Defaults/bounds/benchmark targets open (D-27); history persistence open (D-11); result query/retention depends on C-04; status query/API additions needed (H-03). |
| SC-01 Provider-scoped discovery, SC-02 Classification, SC-03 Estimate labels, SC-05 Dry-run simulation | Clear conceptually | Only after provider subset/definitions (D-22/D-21), protected catalogue (D-17/D-18), and mandatory mutation contract for shared validation path (C-01/C-02). |
| SC-06 Explicit confirmation, SC-07 Revalidation, SC-08 Execution constraints | Intent clear, mechanism incomplete | Requires confirmation handshake (D-14/H-02), recursive descendant contract (C-02), safe mutation primitives (C-01); no-shell/no-arbitrary-path rules are unambiguous. |
| SC-10 Audit fields and append-only intent, SC-12 Failure/partial reporting, SC-13 No-elevation P0 | Fields/rules clear | Audit storage/durability/fail-closed needs D-12/H-04; concurrency/cancellation terminal event needs D-30; elevation scope D-26. |
| SC-11 Cancellation | Intent clear | Terminal-event and shutdown semantics need D-30/H-03. |
| SC-14 Concurrent operations | Overlap serialization principle clear | Lock lifetime/reservation/single-instance policy open (D-30). |
| Cross-cutting: provider-only candidates, backend authority, no shell, no arbitrary paths, no file-content reads, no elevation for user caches | Ready as non-negotiable design constraints | Enforce with architecture/static/security tests from day one. |

---

## 5. Requirements Requiring Clarification

| Requirement / area | Why not ready | Related findings/decisions |
|--------------------|---------------|----------------------------|
| SA-03 Directory details “without re-walking” | Conflicts with bounded-memory streaming unless snapshot/index or explicit limits defined. | C-04, D-11, D-29 |
| SA-04 Large files all matches above arbitrary threshold | O(matches) retention vs bounded memory; pagination/truncation semantics undefined. | C-04, D-11, D-29 |
| SA-05 File-type taxonomy; SA-13 default exclusions; SA-Q5–Q9 | Taxonomy, defaults, exclusion persistence, units unspecified. | M-03, D-32 |
| SA-06 Treemap bounds/aggregation specifics | Depth/node caps and data source depend on snapshot model; “other” aggregation rules need exact definition. | C-04, D-11 |
| SA-09 Hard links exactness vs memory | No bounded identity strategy. | H-01, D-28 |
| SA-10/SA-11 Clone/sparse/compressed accounting and reclaimable caveats | Limitations acknowledged but algorithm/UX wording and clone/snapshot handling open. | M-02, H-08, D-33/D-35 |
| SA-17 History retention and full-result survival | Persistence decision open. | D-11, AC-Q3 |
| SA-19/AC-SA-14 Memory ceiling, fixture definition, error-list bounds | Numeric target provisional; fixture definition absent; error list can grow unbounded. | C-04, H-01, M-08, D-27/D-36 |
| SA-20 Concurrent scan policy and query surface | Concurrency policy open; missing active status query commands. | H-03, D-27/D-30 |
| SC-04/SC-06/SC-07/SC-08 Recursive cleanup, new/changed/preserved descendants, per-entry revalidation | Undefined descendant identity/binding; “per item (and per entry where permits)” optional; safe mutation primitive not mandatory. | C-01, C-02, D-14, D-31 |
| SC-09/AC-SC-10 Reclaimed-space measurement | Method/tolerance/precedence vs free-space delta and trash/hardlinks undefined. | H-08, D-35, AC-Q4 |
| SC-10/AC-SC-11 Audit durability, corruption, fail-closed, single-instance | No storage/durability/lock/retention/migration design. | H-04, D-12 |
| SC-11/SC-14 Cancellation/shutdown/concurrency | Terminal event undefined; lock reservations/single-instance/graceful shutdown unspecified. | H-03, D-30 |
| SC-13/AC-SC-13 Elevation | Helper/IPC undesigned; P0 scope should exclude it. | M-01, D-26 |
| All cache providers (paths, app-closed, profile exceptions, JetBrains tier) | Zero platform validation evidence; app activity detection and browser-in-profile rules unspecified. | H-05, D-22 |
| Protected paths platform catalogue/resolver/aliases | Example paths only; Windows/macOS semantics and custom DB/container detection open. | C-03, D-17/D-18 |
| Wails API signatures/events/binding generation | Wails v3 version unvalidated; confirmation issuance and status queries missing; event ordering/terminal rules incomplete. | H-02, H-03, L-03, D-05 |
| Acceptance numeric targets/benchmark sizes/UI accessibility checks | Provisional; no measured results, fixtures, or platform VM harness. | M-08, D-27/D-36, AC-Q1/2/5 |
| P0 module shell/settings | Which modules/settings are in P0 undefined. | M-07, D-09 |

---

## 6. Recommended Implementation Sequence

Each phase has an explicit exit gate; no phase should start by waiving a previous gate.

### Phase 0 — Decisions and specification amendments (no application code)

- Resolve Blocking decisions D-01, D-03, D-04, D-11, D-12, D-14, D-17, D-18, D-22, D-26, D-28, D-30, D-31 and record approvals/dates in the Decision Register.
- Apply the proposed amendments A-01–A-10 from [Architecture Review §14](architecture-review.md#14-proposed-specification-and-adr-changes-not-applied) to the policy, specs, acceptance criteria, and ADRs; ratify ADR-0001/0002/0003/0004 (as amended).
- Decide Important UX/policy items needed before design (D-15 confirmation UX, D-16 recovery default, D-09 minimal shell, D-07 English/accessibility, D-06 no telemetry, D-02 governance/CoC, license files).
- **Exit gate:** No Critical/Blocking ambiguity remains for the P0 OS/filesystem and provider subset; ADRs ratified; approval record exists.

### Phase 1 — Platform feasibility spike (single chosen OS; time-boxed, disposable or thin prototype)

- Validate Wails v3 scaffolding/build/events on the chosen OS (D-05).
- Prototype and contract-test the mandatory safe-mutation primitive (open root handle, identity/mount/protection checks, handle-relative enumeration/removal, no-follow/reparse behavior, race injection), plus read-only metadata/identity/allocated-size/volume discovery primitives.
- Prototype deterministic fixtures (symlinks, bind mounts, hard links, sparse files, permission errors) and run the benchmark harness design for 100k/1M/5M entries (candidate targets only; record as **measured prototypes**, not product claims).
- **Exit gate:** Written primitive contract and test evidence for chosen OS; benchmark feedback used to confirm/adjust D-27/D-28/D-11 targets; abandon/adapt if safe-mutation contract cannot be met (cleanup disabled on that platform/filesystem).

### Phase 2 — Read-only Storage Analyzer core

- Implement platform-neutral scanner coordinator, bounded workers/queues, cancellation, progress coalescing, partial/error model, session registry, and result retention model from D-11/C-04; hard-link strategy from D-28; platform adapter behind contract interfaces.
- Implement volume discovery/usage, directory analysis/details within chosen model, large files, file-type distribution, bounded treemap, summary history.
- Implement mandatory safe-mutation **interfaces and fakes** with no real deletion enabled yet (or keep executor compiled behind explicit capability flag until Phase 4).
- **Exit gate:** AC-SA criteria (as revised) pass on chosen OS with fixture/VM evidence; memory/cancellation targets measured and approved; no cleanup mutation path enabled except simulated sink tests.

### Phase 3 — Provider discovery/classification/preview/dry-run (read-only)

- Implement provider registry/schema (D-21), P0 providers only (D-22), protected-path resolver/catalogue (D-17/D-18), classification/tiering, estimates, preview generation, dry-run with simulating mutation sink, and provider evidence fixtures.
- Implement confirmation issuance/state machine (D-14) without enabling real execution yet if desired; verify dry-run zero-modification and crafted-request rejection.
- **Exit gate:** AC-SC-01/02/03/04/05 tests pass on chosen OS; negative provider/symlink/protected/alias fixtures pass; no shell/exec or mutation in providers/planner.

### Phase 4 — Safe cleanup executor, audit, and recovery policy

- Implement real mutation sink using the Phase 1 contract, per-item/per-entry revalidation, recursive cleanup contract (C-02), concurrency/locking/terminal-event state machine (D-30), audit JSONL durability/fail-closed/reconciliation (D-12), measurement (D-35), cancellation/shutdown handling.
- Run adversarial TOCTOU/race, crash/fail-closed audit, token replay/concurrency, hard-link, and provider fixture tests on chosen OS; security review against P-01–P-17 with automated negative tests.
- Implement chosen recovery/trash behavior (D-16); if P0 uses permanent cache removal, ensure explicit irreversible warning and accurate moved-vs-freed accounting.
- **Exit gate:** All AC-SC criteria for P0 subset pass with recorded evidence; security sign-off; single-instance lock proven; no unverified provider/platform enabled.

### Phase 5 — Minimal UI/Wails integration and P0 release

- Build minimal shell (D-09): Analyzer views, cleanup discovery/preview/dry-run/confirmation/history, settings for user protected paths/exclusions/concurrency; wire authoritative status queries and events; accessibility/keyboard checks; i18n-ready English strings; privacy-preserving errors/logs.
- Finalize legal/governance files (license, CoC), packaging/signing plan (D-08), release documentation, support matrix, known limitations, residual-risk statement.
- **Exit gate:** All P0 acceptance criteria pass; platform/provider support claims match evidence; no P0 scope omissions; blocking decisions recorded; release artifacts signed/checksummed per approved plan.

### Phase 6+ — Follow-up milestones (P1/P2)

- Additional providers (AWS CLI, Tracker, browser/IDE after app-activity capability and profile path validation), trash capability, full snapshot persistence/export, Windows/macOS adapter verification, localization, additional modules. Each requires its own ADR/proposal and tests; no automatic expansion.

---

## 7. Recommended P0 Scope

| Category | P0 recommendation |
|----------|-------------------|
| OS/platform | **One verified OS (recommended Linux)** on documented version/arch/local native filesystems; Windows/macOS listed as unsupported/unverified. |
| Analyzer | Volume discovery/usage; scoped scan with no-follow/mount boundaries/exclusions; directory summary & details within chosen model; large files within defined bounded semantics; file-type distribution; bounded treemap; permission/I/O error reporting and partial labels; progress/cancellation; summary scan history. |
| Cleanup | Provider discovery/classification; estimates; preview; dry-run; explicit confirmation; revalidation; safe mutation executor; measurement; durable audit; cancellation; single active cleanup/single-instance lock. |
| Providers | `npm-cache`, `uv-cache`, `composer-cache`, `mise-cache` — fixed default paths, verified paths/ownership/contract tests on chosen OS. All other seed providers deferred. |
| Recovery | Permanent removal of approved cache-only entries with explicit irreversible warning; no trash adapter in P0 (recommended; owner can choose trash-first instead, which expands P0). |
| Elevation | None; no helper/daemon; verify no elevation request. |
| Persistence | In-memory active previews/tokens; durable user-private JSONL audit with fsync/lock/reconciliation; scan history summaries; no full scan tree persistence by default. |
| UI/stack | Wails v3 + React/TS/Tailwind minimal shell (Analyzer, Cleanup, Settings); authoritative queries + events; backend validation; accessibility basics; English-only i18n-ready. |
| Privacy/telemetry | No telemetry/crash upload; path-redacted logs; explicit export warnings; user-private files. |
| Quality gates | Full acceptance criteria for chosen OS/provider subset, adversarial security tests, measured benchmarks, recorded platform/provider evidence, legal/governance files. |

**Explicit P0 exclusions:** browser/IDE cache providers, AWS CLI/Tracker caches, trash/recovery integration, elevation/privileged helper, Windows/macOS support, user-added providers, remote rule updates, tool-invoked cleanup, system package caches, full scan snapshot persistence/export, localization beyond English, telemetry, additional modules, automation.

---

## 8. Explicit Go/No-Go Recommendation

**Recommendation: NO-GO** to begin first-delivery implementation or scaffold the application against the current documents.

**Conditional GO** once:
1. The 13 Blocking decisions are decided and recorded;
2. The four Critical findings' proposed amendments (A-01–A-04) and related High-priority fixes (confirmation handshake, session/concurrency/terminal events, audit durability, measurement) are incorporated into the safety policy, specs, acceptance criteria, and ratified ADRs;
3. The chosen single platform and simple provider subset are explicitly approved with an evidence/test plan;
4. License, governance, and Code of Conduct are in place before external contribution/release work.

After those conditions, the recommended first coding work is a **time-boxed single-platform feasibility spike** for the safe-mutation primitive, Wails v3 validation, and scanner benchmark harness — not a full app scaffold.

---

## 9. Exact Recommended Next Task

**Next task:** Conduct a product-owner decision session (documentation only, no scaffolding) to resolve the Blocking decisions in the [Decision Register](decision-register.md) — prioritizing **D-03 (platform matrix)**, **D-01 (license)**, **D-17/D-18 (no protected-path override + normative platform catalogue)**, **D-22 (P0 provider subset)**, and **D-26 (no elevation in P0)** — and record the approved outcomes in the register; then commission the specification/ADR amendments **A-01–A-10** from the [Architecture Review](architecture-review.md#14-proposed-specification-and-adr-changes-not-applied) (especially mandatory safe-mutation and recursive-cleanup contracts) before any code or scaffolding is started.

The first implementation-related task after that approval is the Phase 1 feasibility spike: validate the mandatory safe-mutation primitive and scanner benchmark harness on the chosen single OS, with the explicit outcome that cleanup is disabled where the primitive cannot be proven.


## 10. Post-review owner-decision update — 2026-12-21

The earlier assessment is preserved as the 2026-12-20 independent baseline and is superseded only where this dated update explicitly says so.

### Decision status
- Owner decisions recorded for D-01, D-03, D-04, D-11, D-12, D-14, D-17, D-18, D-22, D-26, D-28, and D-30.
- D-31 remains partially unresolved; exact Go package tree, interface ownership, persistence port placement, and error taxonomy are not ratified.
- The 12 Medium/Low findings are triaged as Deferred, with pre-release gates for M-02, M-05, M-08, and L-04. See [Owner Decision Log](owner-decision-log.md).

### Current permitted next work
1. Documentation consistency review.
2. Time-boxed Wails v3 + Go feasibility spike on Ubuntu 24.04/26.04 Desktop x86_64.
3. Read-only Storage Analyzer prototype and benchmark/fixture harness, with session-only details and bounded hard-link accounting.
4. Engineering contracts for safe mutation, recursive manifest execution, protected-root resolution, token state, durable audit, and locking.

### Explicitly prohibited until release gates pass
- No real cleanup executor or provider cleanup enablement.
- No cleanup on XFS/Btrfs/NTFS/exFAT, external/network volumes, or any unverified platform/filesystem.
- No elevation/helper/daemon, external provider plugins, generic recursive deletion, or arbitrary path deletion.
- No claim of production readiness or absolute cleanup safety.

### Exit gates before cleanup implementation can be enabled
- Mandatory handle-relative/no-follow safe-mutation contract and per-entry manifest are implemented and adversarially tested.
- P0 protected-root resolver passes negative alias/symlink/mount fixtures.
- Five-minute manifest-bound token is atomically consumed and replay/concurrency tests pass.
- SQLite audit intent is durable before mutation; crash/tamper/corruption/low-disk tests pass; untrusted audit blocks cleanup.
- Every enabled provider has exact-scope evidence and positive/negative fixtures.
- Benchmarks establish accepted resource budgets; Wails and Go compatibility is demonstrated.
- ADR-0001 through ADR-0004 are formally ratified after amendments and evidence are reviewed.

---

## 11. Baseline Closure & Platform Validation Update — 2026-12-22

This dated update records implementation and validation evidence without changing the release verdict or formally ratifying any ADR.

### Verified implementation baseline

- The implemented baseline is read-only Linux `amd64` Storage Overview/volume discovery plus bounded metadata-only scan execution and a minimal Wails v3/React UI. Cleanup/mutation, cache providers, SQLite/history persistence, retained query surfaces (including largest-files RPC), OS single-instance locking, and packaging/signing remain unimplemented.
- Baseline findings `AUD-LOW-1`, `AUD-LOW-2`, and `AUD-LOW-3` are closed with focused tests: sanitized fail-closed probe wording, direct automount-trigger rejection, and out-of-order overlapping volume request coverage.
- Full local validation on Ubuntu 26.04.1 LTS x86_64 (Go `1.26.8`, Node `v22.24.0`, npm `10.9.9`, Wails `v3.1.0`, GTK4 `4.22.4`, WebKitGTK `2.52.6`) passed formatting, `go vet`, `go test`, `go test -race`, import/dependency policy checks, `go mod verify`, frontend tests/build, binding reproducibility, and a Wails desktop build.
- Live GNOME GTK4/WebKitGTK smoke on Ubuntu 26.04 was observed via AT-SPI accessibility-tree automation and logs: window/document presence, volume cards, refresh, scan start/progress/cancel, a completed read-only `/` scan with bounded partial diagnostics, and clean shutdown. It was not a human visual review or screenshot comparison. Details and command logs are recorded in the [Baseline Closure & Platform Validation Report](../reports/baseline-closure-platform-validation-report.md).

### Remaining gates (release status unchanged: NO-GO)

- Ubuntu 24.04 LTS Desktop x86_64 live validation and real desktop smoke are still pending; the minimal CI workflow on `ubuntu-24.04` is headless and has not yet executed on a hosted PR.
- Canonical Apache-2.0 `LICENSE`, attribution/NOTICE policy, and dependency-license compatibility review remain pending separate owner authorization; governance/Code of Conduct and telemetry/localization/signing policy remain open.
- ADR-0001 through ADR-0004 remain proposed, D-31 package/contract details remain partially unresolved, and cleanup safety contracts, protected-root resolver, confirmation/audit durability, provider evidence, and resource benchmarks are still release gates.
- Deferred scope remains deferred: largest-files/query RPC, insights/drill-down, SQLite/history, cleanup/mutation, privilege/elevation, content hashing/inspection, treemap/packaging/release, Windows/macOS support, and new dependencies.
