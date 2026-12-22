# Storage Module Architecture

**Status:** Draft architecture proposal — not approved. A narrow read-only Linux `amd64` baseline exists; the full package/interface architecture proposed here remains unratified.

**Related:** [Storage Management Overview](../specifications/storage-management/overview.md) · [Storage Analyzer](../specifications/storage-management/storage-analyzer.md) · [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) · [Cache Providers](../specifications/storage-management/cache-providers.md) · [Protected Paths](../specifications/storage-management/protected-paths.md) · [Cleanup Safety Policy](../security/cleanup-safety-policy.md) · ADRs: [0001](../decisions/ADR-0001-storage-scanning-architecture.md), [0002](../decisions/ADR-0002-cleanup-safety-model.md), [0003](../decisions/ADR-0003-cache-provider-registry.md), [0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md)

## 1. Purpose

This document evaluates the initially proposed Go package architecture for the Storage Management module (M03/M04), proposes refinements where boundaries or dependencies are unclear, and documents the proposed Wails command and event surface.

It is an architectural proposal. Package names, boundaries, API signatures, and technology details are not final and must be approved before implementation.

## 2. Constraints

- **Stack:** Go core, Wails v3 desktop framework, React + TypeScript + Tailwind CSS frontend.
- **Rootless by default:** no elevated application process, no mandatory privileged daemon.
- **Safety-first:** cleanup mutations occur only through a single guarded path; scanning is read-only.
- **Cross-platform:** Linux, Windows, and macOS adapters with explicit capabilities; no platform support claim without tests.
- **Testability:** path safety, classification, scanning, and cleanup must be testable with fakes and synthetic fixtures.
- **Bounded resources:** streaming scans, bounded worker pools, controlled memory, cancellation via context.
- **Trust boundary:** the frontend is untrusted with respect to filesystem safety. All validation and authority live in the Go backend.

## 3. Initially Proposed Structure

```
internal/
  storage/
    scanner/
    filesystem/
    analyzer/
    models/
    exclusions/

  classifier/
    filetypes/
    categories/
    protected/

  cleanup/
    rules/
    providers/
    planner/
    executor/
    recovery/

  safety/
    policy/
    paths/
    permissions/
    validation/

  audit/

  platform/
    linux/
    windows/
    darwin/
```

This layout has the right overall shape: storage analysis is separate from cleanup, safety is its own area, audit is cross-cutting, and platform code is isolated. However, several package boundaries and dependency directions are ambiguous and should be resolved before implementation.

## 4. Evaluation of the Initial Proposal

| # | Finding | Risk if Unresolved | Proposed Resolution (pending approval) |
|---|---------|--------------------|----------------------------------------|
| A1 | `storage/filesystem` and `platform/*` overlap: mount enumeration, file identity, allocated size, symlinks/reparse points, and permissions are platform-specific, yet the initial layout does not say which package owns the abstraction. | Platform code leaks into scanner/cleanup, duplicated OS logic, cycles between `platform` and `storage`. | Treat `platform/{linux,windows,darwin}` as leaf adapter implementations of small, capability-oriented interfaces (volume enumeration, entry metadata, identity, allocation, reparse handling, trash, elevation broker). Define each interface in the package that consumes it (or in `storage/filesystem` for scan-facing capabilities). Wire implementations in the composition root. Platform code never imports domain packages. See [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md). |
| A2 | `classifier/protected` overlaps `safety/policy`, `safety/paths`, and `safety/validation`. Protection rules could exist in two places and diverge. | A provider or preview check bypasses a rule that the classifier knows about. | `safety` is the single authority for protected paths, canonicalization, path validation, and revalidation. `classifier/protected` should either be removed (classification asks `safety/policy` for a protected verdict) or be a thin adapter over safety with no rules of its own. |
| A3 | `cleanup/rules` is not clearly distinct from providers, exclusion rules, classification, and safety policy. A generic "rules" package risks becoming a second policy engine. | Conflicting rules and unclear ownership of safety decisions. | Do not create a generic cleanup rules engine in the first implementation. Provider definitions own discovery/cleaning contracts; safety owns protected paths and validation; classification owns tier evaluation. Either remove `cleanup/rules` or constrain it to pure evaluation helpers with no I/O. Final decision required. |
| A4 | `storage/models` is a shared types package with no stated boundary; cleanup, audit, and classifier may come to depend on a growing "god models" package. | Coupling, wide recompiles, accidental cycles, unclear ownership. | Keep `storage/models` limited to scan-scoped data types (entries, aggregates, errors, progress, scan metadata). Cleanup uses its own preview/plan/result/audit-facing types; mapping happens explicitly. A separate shared domain package is not justified yet. |
| A5 | There is no application/API boundary in the proposal. Wails services, session registry, and event emission have no home. | Wails/React concerns leak into domain packages; global state; hard-to-test services. | Add `internal/app` (naming open) as the composition root and Wails-facing service layer: command handlers, scan/cleanup session management, event bridge, persistence wiring. Only `app` imports the Wails framework. Domain packages define narrow interfaces/emitter ports; `app` implements them. |
| A6 | `storage/analyzer` and `storage/scanner` responsibilities need a clear seam. | Analyzer becomes a second traversal engine or retains per-file data in memory. | `scanner` performs bounded traversal and streams normalized entries/errors. `analyzer` consumes the stream to maintain directory aggregates, top-K large files, type totals, and treemap nodes. Analyzer never walks the filesystem itself. |
| A7 | Persistence is missing. Scan history, audit records, previews, and confirmation tokens have no owner. | Safety-critical confirmation/audit state might be held inconsistently in UI or transient globals. | Keep persistence behind interfaces owned by `app` (or a small `store` package to be evaluated). Previews, tokens, and session state are backend-owned; audit is append-only through an `audit` writer interface. Storage engine/location is an open question. |
| A8 | `cleanup/executor` and `cleanup/recovery` interactions need explicit direction, and `executor` must be the only mutating component. | Recovery or providers could perform mutations outside the guarded executor path. | Executor is the sole orchestrator of mutating provider operations and recovery moves. `recovery` exposes trash capability interfaces implemented via `platform`; providers describe allowed operations but do not execute them. Planner and dry-run use an identical validation path with a no-op/simulated mutation sink. |
| A9 | `audit` is cross-cutting (future modules will delete/modify with consent), but the layout nests no consumers. | Audit tied to cleanup types only; other modules bypass it. | Keep `audit` as an independent package defining record/writer abstractions; cleanup and future modules write to it. The app wires the concrete append-only store. |
| A10 | `cleanup/providers` contains both registry mechanics and individual provider definitions. | Provider code gains filesystem mutation ability or registry logic becomes hard to test. | Split conceptually within the package (or subpackages if warranted): registry/metadata/validation vs declarative provider definitions. Definitions contain rules and allowed operation descriptions; executor implements the reviewed operation primitives. All providers are compiled in, versioned, and tested. See [ADR-0003](../decisions/ADR-0003-cache-provider-registry.md). |

### 4.1 Summary of the Evaluation

The proposed layout is workable with explicit dependency rules and a few changes:

- Keep the top-level areas (`storage`, `safety`, `classifier`, `cleanup`, `audit`, `platform`).
- Make `safety` the single policy/validation authority and a near-leaf dependency.
- Resolve the `storage/filesystem` vs `platform` overlap with capability interfaces owned by consuming packages.
- Remove or constrain the ambiguous `cleanup/rules` and `classifier/protected` packages so they do not duplicate policy.
- Add an application/composition layer (`internal/app`) for Wails services, sessions, events, and persistence wiring.
- Make the executor the only mutating component, with planner/dry-run sharing validation through a simulated mutation path.

## 5. Proposed Refined Structure

This is a proposed refinement, not an approved final layout.

```
internal/
  platform/
    linux/          # build-tagged OS primitives
    windows/
    darwin/

  storage/
    models/         # scan-scoped data types
    filesystem/     # scan-facing adapter interfaces + generic no-follow helpers
    exclusions/     # exclusion matching (canonical path semantics)
    scanner/        # coordinator + bounded worker pool
    analyzer/       # streaming aggregation: directories, top-K, types, treemap

  safety/
    policy/         # protected categories + protection rules (authoritative)
    paths/          # canonicalization, containment, alias/case/identity-aware matching
    permissions/    # ownership, permission decisions, elevation policy
    validation/     # target validation and pre-mutation revalidation

  classifier/
    filetypes/      # extension/type -> category mapping
    categories/     # category taxonomy + aggregation helpers
    protected/      # thin adapter over safety/policy (or remove — open)

  cleanup/
    providers/      # compiled-in registry + provider definitions/contracts
    planner/        # candidate -> preview + dry-run planning
    executor/       # sole mutation path + measurement
    recovery/       # trash/recovery capabilities
    rules/          # under review; likely removed

  audit/            # append-only record interfaces/writer

  app/              # Wails-facing services, session registry, events, wiring
```

Frontend code (React/TypeScript/Tailwind) is not part of the Go `internal` tree; its directory layout and generated Wails bindings will be decided when scaffolding is approved. The frontend never accesses the filesystem directly.

## 6. Dependency Rules

These rules define the intended acyclic dependency direction. They are proposals to be enforced by an architecture test (for example `go list`-based checks) once code exists.

```
                      +-----------------------------+
                      |          internal/app       |  Wails commands/events,
                      |  composition + sessions     |  persistence wiring
                      +--------------+--------------+
                                     | imports everything below
          +--------------------------+---------------------------+
          v                          v                           v
  +---------------+         +-----------------+          +---------------+
  |   cleanup/*   |         |  classifier/*   |          |   storage/*   |
  | planner/exec/ |         |  filetypes,     |          | scanner,      |
  | providers/rec |         |  categories     |          | analyzer      |
  +-------+-------+         +--------+--------+          +-------+-------+
          |                          |                           |
          +-------------+------------+---------------------------+
                        v
              +--------------------------+
              |      safety/* (policy)   |  protected paths, paths,
              |   authoritative rules    |  permissions, validation
              +------------+-------------+
                           | consumer-owned interfaces
                           v
              +--------------------------+
              |   platform/{os} (leaf)   |  OS primitives only
              +--------------------------+

  audit/  : near-leaf; imported by app/cleanup for append-only records
  storage/models, classifier/filetypes, classifier/categories, exclusions:
            leaf/small utilities with no dependency on cleanup or app
```

| Package | Responsibility | May depend on | Must not depend on |
|---------|----------------|---------------|--------------------|
| `platform/{linux,windows,darwin}` | Implement OS primitives (volume/mount info, entry metadata, file identity, allocated size, reparse detection, trash, elevation transport). Build-tagged per OS. | Go standard library and narrowly chosen OS bindings (dependency choices require review) | `storage`, `safety`, `classifier`, `cleanup`, `audit`, `app`, Wails |
| `app` | Wails-bound services, command validation/IDs, session lifecycle, event emission/throttling, persistence wiring, composition root | All domain packages, Wails | Nothing imports `app` (except generated bindings outside `internal`) |
| `storage/scanner` | Coordinated traversal with bounded worker pool; emits normalized entries/errors/progress; honors exclusions, mount boundaries, no-follow, cancellation | `storage/filesystem`, `storage/models`, `storage/exclusions` | `cleanup`, `app`, Wails, platform packages directly (uses interfaces) |
| `storage/analyzer` | Streaming aggregation into directory totals, large files (top-K/paged), file types, treemap; reconciles measures | `storage/models` | Filesystem traversal calls, `cleanup`, `app`, Wails |
| `storage/filesystem` | Scan-facing adapter interfaces, generic no-follow helpers, contract types | `storage/models` | `cleanup`, `app`, concrete `platform` packages |
| `storage/exclusions` | Exclusion capture/matching, reporting excluded vs inaccessible | `safety/paths` (or shared pure path helpers) | `cleanup`, `app` |
| `safety/policy` | Protected categories, minimum protected set, delegate/external policy data, provider cache exceptions | `safety/paths` | `storage`, `cleanup`, `classifier`, `audit`, `app` |
| `safety/paths` | Pure canonicalization/containment/matching helpers, platform case rules passed in; identity checks via narrow interface | Standard library | `cleanup`, `app`, concrete platform packages |
| `safety/permissions` | Ownership checks, permission-error semantics, elevation requirement policy | `safety/paths` | `cleanup`, `app` |
| `safety/validation` | Target validation/revalidation orchestration using policy/paths/identity/metadata ports | `safety/policy`, `safety/paths`, `storage/filesystem` interfaces | `cleanup/executor`, `app`, Wails |
| `classifier/filetypes`, `classifier/categories` | Type/category taxonomy used by analyzer and cleanup classification | Standard library / pure data | `cleanup`, `storage/scanner`, `app`, filesystem I/O |
| `classifier/protected` | Optional thin adapter returning protection verdicts from `safety/policy`; otherwise remove | `safety/policy` | Duplicated path rules, `cleanup`, filesystem I/O |
| `cleanup/providers` | Registry + declarative, compiled-in provider definitions; discovery/validation rules and allowed operation descriptions | `safety/*`, `storage/filesystem` interfaces, `cleanup` types | `cleanup/executor` implementation, `app`, shell execution, platform packages directly |
| `cleanup/planner` | Turn classified candidates into preview and dry-run plans; estimation; bind identities; no mutations | `cleanup/providers`, `classifier/*`, `safety/*`, `storage/models`, `cleanup` types | `cleanup/executor`, mutating platform calls, `app` |
| `cleanup/executor` | Revalidate then execute approved provider operations via a simulated-or-real mutation sink; recovery moves; measure outcomes | `cleanup/planner`/plan types, `cleanup/providers` contracts, `safety/validation`, `cleanup/recovery`, `audit` port | `app`, Wails, shell commands, generic recursive-delete helpers |
| `cleanup/recovery` | Trash/recovery operations through recovery capability interface; capability reporting | Recovery capability interface (implemented by platform) | `cleanup/executor`, `app` |
| `audit` | Append-only audit record types and writer interface; no knowledge of UI | Standard library | Mutating filesystem operations, `app`, Wails |
| `storage/models` | Scan-scoped immutable/stream data types, completeness, error classes, progress | Standard library | Everything else in the domain |

Notes:

- Go interfaces should be small and owned by the consumer where practical; `platform` packages provide implementations that `app` injects. Whether the shared capability contracts live in a tiny `platform` contract package or in `storage/filesystem`/`safety` consumers is an open design choice.
- The table uses "may depend on" as an upper bound; fewer imports are preferred.
- Input/output DTOs for Wails bindings live at the `app` boundary and should not be assumed to be the same as internal domain types.
- Architecture tests should fail CI on forbidden imports or cycles.

## 7. Runtime Flows

### 7.1 Scan Flow

```
UI -> app.StartStorageScan(scope, options)
        -> creates scan session (ID, options, exclusions)
        -> scanner (coordinator + bounded workers)
              -> filesystem adapter (no-follow traversal, mount checks)
              -> streaming entries/errors/progress
                    -> analyzer (aggregates, top-K, type totals, treemap nodes)
                    -> app session store (bounded, queryable state)
                    -> throttled Events: storage:scan:progress
        -> finalize completeness; persist history per approved decision
        -> one terminal event + queryable terminal state
UI queries GetScanResults / GetDirectoryDetails / FindLargeFiles / AnalyzeFileTypes
```

Key properties: streaming, bounded queues/workers, context cancellation, explicit errors, one terminal state, UI queries are authoritative over events.

### 7.2 Cleanup Flow

```
UI -> app.DiscoverCaches(scope/selection)
        -> providers registry discovery (read-only)
        -> classification (tier + protected + runtime validation)
        -> estimates
UI -> app.GenerateCleanupPreview(candidates/selection)
        -> planner builds backend-owned preview (ID, expiry, item identities, versions)
UI -> app.RunCleanupDryRun(previewId)
        -> planner validates and evaluates plan with simulated mutation sink
        -> dry-run result (zero filesystem modifications)
UI presents preview + dry run; user explicitly confirms selection
UI -> app.ExecuteCleanup(previewId, verified selection, confirmation token)
        -> app validates token/selection/expiry -> cleanup session (ID)
        -> executor: for each item: fail-closed revalidation -> mutation sink (real)
             -> recovery (trash) where applicable -> measure outcomes
             -> per-item events (throttled) -> audit append
        -> terminal state + audit record
UI -> GetCleanupHistory
```

Safety properties:

- Preview/dry-run/confirmation/execution are separate service operations with backend state.
- The mutation sink is an internal interface used by the executor: the dry-run path injects a simulating sink that asserts no mutations; the real path is the only implementation that mutates.
- Providers describe operations under executor control; they do not get raw filesystem mutation access.
- No command accepts arbitrary paths for cleaning; selection references backend-generated preview item IDs, and the backend verifies tier, protection, and identities again.
- Revalidation happens per item immediately before mutation and inside the mutation path where platform support allows.

### 7.3 Error Model

Domain operations return typed errors/categories, for example: invalid argument, not found, permission denied, I/O error, vanished entry, target changed since preview, blocked by protected path, item skipped, cancelled, store failure, unsupported platform capability, elevation required/denied. Permission and partial failures must be representable in results, not collapsed into a generic error or success. The exact error schema is an implementation-plan decision.

## 8. Proposed Wails API

The following command and event names are the initial proposal from the project brief, documented here for evaluation. **They are proposals only.** Concrete signatures, payload schemas, validation rules, and Wails v3 binding details require approval and validation against the chosen Wails v3 release.

### 8.1 Commands

| Command | Purpose | Conceptual inputs | Conceptual result | Notes / Evaluation |
|---------|---------|-------------------|-------------------|--------------------|
| `GetVolumes` | Discover mounted volumes/filesystems with usage metrics | none (optional refresh flag) | list of volume DTOs with metrics, capabilities, timestamp | Read-only; filesystem statistics, no traversal. |
| `StartStorageScan` | Start a bounded, cancellable scan | scope (volume/mount/directory), options (concurrency within bounds, include nested mounts opt-in, exclusions, taxonomy version) | scan ID + initial status | Must validate scope and never silently accept root or pseudo-FS scans; does not elevate. |
| `CancelStorageScan` | Request cancellation | scan ID | authoritative status | Idempotent; terminal state may already be complete/cancelled/failed. |
| `GetScanResults` | Query authoritative scan state and summary | scan ID | status, completeness, error summary, aggregates, timestamps, schema versions | Works after reconnect; results can be partial/cancelled; no dependence on having received events. |
| `GetDirectoryDetails` | Get child entries/details for a path within a scan | scan ID, directory path, pagination/sort options | directory summary + page of children + error status | Uses scan snapshot; path must be within scan scope; no new traversal. |
| `FindLargeFiles` | Query large-file results | scan ID, minimum size threshold, metric/sort, pagination | items with logical/allocated sizes + total/completeness | Threshold is a query parameter over captured/streamed results (or triggers analyzer query per approved design); bounded/paginated. |
| `AnalyzeFileTypes` | Query file-type distribution | scan ID | categories with count/logical/allocated + reconciliation info + completeness | Derived from same scan; unknown/error accounting explicit. |
| `DiscoverCaches` | Discover provider-defined cache candidates and classifications | scope/volume or scan ID, provider set? | candidates with provider, tier, reason, location, preconditions, estimates (or candidate IDs) | Read-only; Tier 3/Unknown visible but not executable; no arbitrary paths accepted for deletion. |
| `GenerateCleanupPreview` | Build a backend-owned preview | candidate/item selection from discovery | preview DTO (preview ID, expiry, items, estimates, warnings, blocked items, versions) | Selection references backend item IDs, never raw paths; preview bound to identities. |
| `RunCleanupDryRun` | Simulate cleanup for a preview selection | preview ID (and selection if not fixed) | per-item would-clean/skip/error results + warnings | Zero filesystem modification, no elevation prompts; no execution authority. |
| `ExecuteCleanup` | Begin confirmed cleanup | preview ID, exact selection, confirmation token | cleanup ID + initial status (or immediate validation error) | Requires valid backend-issued confirmation; single-use; rejected if preview/dry-run/selection mismatch. Must not accept paths. |
| `CancelCleanup` | Request cancellation of a running cleanup | cleanup ID | authoritative status | Stops before next action; partial outcome audited. |
| `GetCleanupHistory` | Query cleanup audit history | pagination/filter (date, outcome, provider) | immutable audit/history records + page info | Append-only; survives restart per approved persistence decision. |

Evaluation notes and possible additions (not approved): the command list may need explicit query methods for scan/cleanup status or a preview/dry-run status if the listed commands do not return enough state on reconnect. The confirmation handshake (how a backend-issued confirmation token is obtained after the user reviews the dry run) is not represented as a separate command in the proposal and must be designed. Whether `ExecuteCleanup` returns immediately with a cleanup ID (recommended, with completion via events/query) or blocks must be settled. Wails v3 service method naming will differ from these conceptual command labels; the labels can remain the product-level API vocabulary or be mapped to bound service methods.

### 8.2 Events

| Event | When | Suggested payload (beyond envelope) | Notes |
|-------|------|-------------------------------------|-------|
| `storage:scan:progress` | Periodically during scan phases | scan ID, phase, counters, elapsed, current path (privacy-aware), partial error count | Coalesce/throttle; advisory only; never the sole source of truth. |
| `storage:scan:completed` | Scan completes normally (including completed with errors/partial) | scan ID, completeness, summary/error counts | Single terminal event; emitted once. |
| `storage:scan:error` | Scan terminates due to unrecoverable error | scan ID, error category/message | Single terminal event; must not also emit `completed` for the same scan. |
| `cleanup:progress` | During cleanup | cleanup ID, preview ID, counters, current item ID, bytes estimated/so far | Throttled; advisory. |
| `cleanup:item:completed` | An item reaches a final outcome | cleanup ID, item ID, outcome (cleaned/skipped/failed/not attempted), reason/error, estimated/measured bytes, recovery disposition | Per-item; ordering must match executor order; never includes secrets. |
| `cleanup:completed` | Cleanup finishes (success, partial-with-skips, or cancelled? see note) | cleanup ID, overall outcome, item counts, estimated vs measured reclaimed space, audit record ID | Terminal event. Whether cancellation emits `cleanup:completed` with outcome `cancelled` or a distinct event is an open question; exactly one terminal event must be defined. |
| `cleanup:error` | Cleanup terminates with failure or is rejected before execution? | cleanup ID (if started), error category/message, audit ID (if recorded) | Terminal for started operations; pre-execution validation errors belong in command responses, not events. |

Every event **MUST** carry a common envelope with event type, timestamp, correlation ID(s) (scan ID, cleanup ID, preview ID as applicable), and a monotonically increasing sequence number within a session where feasible. Events are notifications; **queries are authoritative** so the UI can recover after reload or missed events. Terminal events are emitted exactly once per session (including error and cancellation paths). Event producers **MUST NOT** leak file contents, credentials, or tokens. Frontend code **MUST NOT** use events as authorization to mutate anything; all authority remains in command validation.

## 9. Testing Strategy and Seams

- **Interfaces at the platform boundary:** scanner, planner, validation, and recovery depend on small adapter interfaces. Fakes/spies can simulate permission errors, I/O errors, mid-scan changes, symlink swaps, mount changes, trash availability, and identity mismatches deterministically.
- **Mutation sink spy:** the executor receives a mutation sink; dry-run uses a simulating sink that fails the test if any mutating operation is called.
- **Synthetic fixture trees:** tests build temporary directories (and platform-specific fixtures such as symlinks/junctions/sparse files/hard links) owned by the test user; destructive tests only operate under a guarded test root.
- **Platform contract tests:** shared test suites run against each platform adapter implementation on its target OS; a platform is marked verified only after they pass.
- **Architecture checks:** tests verify dependency rules (no forbidden imports/cycles, no Wails imports outside `app`).
- **Race and leak tests:** scanner/cleanup concurrency tested under `-race` with cancellation and stalled-consumer scenarios.
- **Security tests:** crafted API requests, token replay, protected-path aliases, mutation between preview and execution.

## 10. Open Questions

| # | Question | Implication |
|---|----------|-------------|
| AR-Q1 | Is the refined package layout (including `internal/app`) approved as the starting point for implementation planning? | Package structure shapes all future implementation and import rules. |
| AR-Q2 | Should `cleanup/rules` be removed, and should `classifier/protected` be merged into `safety/policy`? | Avoids duplicate policy engines; affects structure. |
| AR-Q3 | What persistence mechanism and location store scan history, previews/tokens, and audit records? | Not in the initial proposal; needed before implementing stateful safety gates. |
| AR-Q4 | What are the stable Go interface contracts and error types? | Must be settled in implementation planning with tests; this document describes responsibilities only. |
| AR-Q5 | How is the confirmation token issued in the Wails API (separate command, returned after dry run, or part of an explicit confirmation method)? | Must make explicit confirmation unambiguous without adding a bypass. |
| AR-Q6 | Should cancellation of cleanup emit `cleanup:completed` with outcome `cancelled` or a separate terminal event? | UI event handling must know exactly one terminal event per session. |
| AR-Q7 | What scan/cleanup concurrency policies apply (one active scan, multiple scans, one active cleanup)? | Affects session registry, locking, resource limits, and events. |
| AR-Q8 | Which Wails v3 version/API and binding generation approach will be used, and what is the frontend directory layout? | Needs validation before scaffolding; not decided here. |
| AR-Q9 | Should scan data persistence be full results or summaries only? | Affects storage size, privacy, and history behavior. |
| AR-Q10 | What logging/metrics exist for diagnosing performance without leaking paths or data? | Needed for privacy-aware operations and support. |
| AR-Q11 | Should shared filesystem capability interfaces live in a small `platform` contract package or in each consumer package? | Go interface ownership design; affects test fakes and wiring. |
| AR-Q12 | What minimum Go version and dependency policy apply? | Affects OS API availability (for example handle-relative filesystem APIs) and security review. |
| AR-Q13 | Should `internal/` packages remain internal (not importable by third parties), or should any public SDK package be exposed later? | Affects module design and future plugin/extensibility options. |

## 11. References

- [Storage Management Overview](../specifications/storage-management/overview.md)
- [Storage Analyzer Specification](../specifications/storage-management/storage-analyzer.md)
- [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md)
- [Cache Providers](../specifications/storage-management/cache-providers.md)
- [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md)
- [Cleanup Safety Policy](../security/cleanup-safety-policy.md)
- [ADR-0001](../decisions/ADR-0001-storage-scanning-architecture.md)
- [ADR-0002](../decisions/ADR-0002-cleanup-safety-model.md)
- [ADR-0003](../decisions/ADR-0003-cache-provider-registry.md)
- [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md)


---

## 12. Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../reviews/owner-decision-log.md).

### Approved application/frontend direction
- Wails v3 + Go backend; React 19 + TypeScript + Tailwind CSS 4 + shadcn/ui.
- Zustand owns live shared client state; TanStack Query owns server/persisted data; React local state is used for simple local UI state.
- Recharts for charts. Vitest, React Testing Library, Playwright, and accessibility tests.
- English P0 with i18n-ready strings; Arabic/RTL later. Target WCAG 2.2 AA, keyboard access, reduced motion, light/dark themes (dark default).
- The frontend uses Wails bindings/events only. It must not run shell commands or perform filesystem mutations.

### Contract and backend rules
- Go backend is authoritative for validation and filesystem operations.
- Use DTOs, typed error codes, UTC timestamps, and versioned JSON Schema contracts as the source of truth where practical; generate TypeScript types and Go structs/validators.
- No telemetry, usage tracking, or remote crash reporting in P0. Offline-first; no external scan-data transmission.

### Frontend structure
The approved frontend organization is:
- frontend/src/app (router, providers, layouts)
- frontend/src/features (dashboard, storage-analyzer, directory-explorer, duplicates, scan-history, settings)
- frontend/src/components (ui, shared)
- frontend/src/stores, services, contracts, hooks, lib, i18n, styles
- frontend/public, frontend/tests, package metadata

### Deliberately unresolved engineering details
The exact Go package tree, consumer-owned interface placement, shared platform contract boundaries, persistence port/adapter placement, and typed error taxonomy remain open under D-31/L-02. Do not treat a suggested Go package tree as ratified. Wails v3 version and binding behavior remain subject to the feasibility spike.
