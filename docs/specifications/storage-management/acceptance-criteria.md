# Storage Management — Acceptance Criteria

**Status:** Draft acceptance criteria. Automated tests exist for the implemented read-only Linux `amd64` baseline; full P0 acceptance evidence is not complete.
**Related:** [Overview](overview.md) · [Storage Analyzer](storage-analyzer.md) · [Smart Cleanup](smart-cleanup.md) · [Cache Providers](cache-providers.md) · [Protected Paths](protected-paths.md) · [Cleanup Safety Policy](../../security/cleanup-safety-policy.md)

## 1. How to Read These Criteria

Each criterion is written so it can be verified and, where practical, automated. Criteria reference the requirement identifiers (`SA-`, `SC-`) they cover.

- **MUST-level criteria** are required for the first delivery to be considered complete.
- A criterion applies on every platform claimed as supported for the first delivery. If the product owner chooses a Linux-first release, the platform matrix must say so explicitly and other platforms remain unclaimed until verified.
- Numeric limits marked **provisional** are proposed targets that need product-owner/engineering approval after benchmarking. They are included so the criteria are measurable rather than vague.
- Verification may use unit tests, synthetic-fixture integration tests, platform-specific tests, static checks, or documented manual checks. Every criterion needs at least one automated test unless marked manual.
- Tests operate on **synthetic fixtures** or temporary directories created for the test, never on a contributor's real user data. Real-system validation scenarios are opt-in and described in [Ubuntu Cleanup Reference Scenarios](../../testing/ubuntu-cleanup-reference-scenarios.md).

## 2. Storage Analyzer Acceptance Criteria

### AC-SA-01 — Correct Volume Discovery

**Covers:** SA-01, SA-02.

**Criterion:** On each claimed platform, the volumes listed by GearGeeks match the operating system's native mounted-volume list for real (non-pseudo) filesystems: same mount/access points, filesystem types where exposed, and read-only/removable/network flags where determinable. Total, used, and available bytes (and inode/file counts where exposed) match filesystem statistics read independently at the same moment within the display precision. Pseudo filesystems are excluded from scan targets by default and marked if displayed. Aliases/multiple mounts of the same underlying filesystem are not summed into an invalid aggregate.

**Verification:** Platform integration test comparing GearGeeks output with an independent native query (for example command-line tooling or OS API) on a test VM with at least one normal and one removable/tmpfs volume; fixture test for unavailable metrics and deduplication of a bind/alias mount. Manual UI check for labels/timestamps.

### AC-SA-02 — Accurate Usage Overview

**Covers:** SA-02, SA-11.

**Criterion:** For each volume, capacity, used, available, percentage, and reserved space (when reported) match filesystem statistics and are labeled with their measure and timestamp. Inode/file usage is shown when the filesystem exposes it and marked unavailable when not. Overview numbers never change as a result of starting or completing a directory scan. No test or UI state adds filesystem usage to analyzed totals or derives free space by summing scan results.

**Verification:** Integration test on a controlled filesystem fixture/VM; unit tests for derived values (used percentage, reserved handling, unavailable inode display); an invariant test that scan results never overwrite filesystem statistics.

### AC-SA-03 — Accurate Directory and File Analysis

**Covers:** SA-03, SA-09, SA-10, SA-11, SA-20.

**Criterion:** On a synthetic fixture with known files and directories:

- Logical sizes of accessible regular files and directory totals match expected byte sums exactly.
- Allocated sizes match the sum of filesystem-reported allocation for the same files; where allocation metadata is unavailable, the field is "unavailable", not logical size.
- Scan-wide totals match the accessible fixture content, counting hard-linked files once.
- Directory totals reconcile with scan-wide totals under the documented hard-link attribution rule and never exceed them by double counting.
- Summary, directory details, large-file, file-type, and treemap data from the same scan are mutually consistent.
- Reading directory details does not trigger a new filesystem walk.

**Verification:** Fixture integration tests on a filesystem supporting allocation reporting; golden expected values; reconciliation assertions across views.

### AC-SA-04 — Accurate Large-Files Detection

**Covers:** SA-04, SA-14, SA-19.

**Criterion:** For a fixture containing files both above and below the configured threshold (including files exactly at the threshold), the large-files finder returns every accessible regular file at or above the threshold within scope, with both logical and allocated sizes, sorted correctly by the requested measure. No inaccessible file is fabricated. Result caps/pagination are explicit and do not silently drop matches. Partial/cancelled scans label results partial. A slow result consumer does not change results or cause unbounded memory growth.

**Verification:** Fixture tests with boundary sizes, ties, nested directories, and pagination; cancellation/partial-scan fixture; property test that returned top-K matches a brute-force reference on randomized fixtures.

### AC-SA-05 — Accurate File-Type Distribution

**Covers:** SA-05, SA-11.

**Criterion:** On a fixture with known extensions, extensionless files, and unknown types, every file is assigned to a declared category or an explicit unknown/other bucket; category counts, logical sizes, and allocated sizes match expected values. Category totals plus explicitly reported exceptions reconcile with scan totals. Inaccessible content is excluded from the denominator and reported separately; there is no silent 0% or zero-size category for it. Type classification works without reading file contents.

**Verification:** Fixture integration test with taxonomy table and reconciliation assertions; test that opening/reading file contents is not invoked (metadata-only seam/fake).

### AC-SA-06 — Permission Error Handling

**Covers:** SA-07, SA-16.

**Criterion:** On a fixture containing a directory and a file made inaccessible to the test user (and platform-equivalent ACL tests where applicable):

- The scan does not abort; it continues and analyzes accessible siblings.
- Each inaccessible entry appears in the error list with path, failed operation, and error class.
- The unreadable directory remains visible; its subtree is unknown/lower-bound, never reported as 0 bytes or omitted.
- The scan completeness state is `partial`, and all affected aggregates/views are labeled incomplete/lower bound.
- The test runs without elevation; no privilege prompt occurs.

**Verification:** Integration tests using test-owned fixtures and OS permission controls (for example chmod 000 / permission-denied ACLs) on each claimed platform; UI verification that partial/error labels appear.

### AC-SA-07 — Safe Symlink Handling

**Covers:** SA-08.

**Criterion:** On fixtures containing a symlink to a large directory outside the scan scope, a cyclic symlink pair, a broken symlink, and an in-scope symlink to an in-scope directory:

- The scanner never traverses any symlink; target content is not counted under the link or in totals.
- Links are recorded as symlink entries with link target text where readable; broken targets produce entry-level errors without aborting.
- Scanning terminates normally with no duplicate counting and no hang.
- On Windows, directory junctions/reparse points are likewise not traversed by default.
- Cleanup tests separately verify no symlink following (AC-SC-06/08).

**Verification:** Fixture tests on each platform; symlink-to-protected-directory fixture proving the target is untouched and not counted; Windows junction test where claimed.

### AC-SA-08 — Safe and Accurate Hard-Link Accounting

**Covers:** SA-09, SA-10.

**Criterion:** On a fixture where N directory entries are hard links to one file, the file's logical and allocated size contribute exactly once to scan-wide totals; every entry reports link count N and indicates shared status; sum of displayed directory totals does not exceed the scan-wide total. If file identity cannot be determined on a platform, the result explicitly reports that deduplication was unavailable.

**Verification:** Fixture integration test with hard links across directories; identity-unavailable unit test via adapter fake.

### AC-SA-09 — Sparse File and Allocated-Size Reporting

**Covers:** SA-10, SA-11.

**Criterion:** On a fixture containing a sparse file with known logical length and small allocated size (on a filesystem that supports sparse files), the analyzer reports logical size equal to the file length and allocated size equal to filesystem allocation, clearly labeled. The difference is not shown as reclaimable space. On filesystems without reliable allocation reporting, allocated size is shown as unavailable. A cloned/compressed-file fixture (where the platform supports it) is documented as shared/unreliable for reclaimable estimates rather than double-counted as guaranteed free space.

**Verification:** Fixture tests creating sparse files; platform filesystem-specific tests where available; unit tests for labels and no "reclaimable" derivation from logical-minus-allocated.

### AC-SA-10 — Mount Boundary Safety

**Covers:** SA-12, SA-13.

**Criterion:** A scan of a directory that contains a nested mount (for example a tmpfs or second test filesystem mounted inside a fixture directory) does not descend into the nested mount by default; the nested mount is reported as a boundary and its contents are absent from parent totals. With explicit opt-in, the nested mount is scanned and attributed to its mount. A bind/alias mount of the same filesystem does not double-count entries in totals. Mount points and filesystem roots are not treated as ordinary cache roots.

**Verification:** Integration tests on Linux with test-owned tmpfs/bind mounts (VM/container with permission), platform-equivalent tests where claimed; unit tests with a fake mount table.

### AC-SA-11 — Exclusion Rules Work and Are Reported

**Covers:** SA-13.

**Criterion:** Excluded paths are not descended; their contents are absent from totals; they appear distinctly as excluded (not as errors and not as empty directories) in scan metadata/results. Default pseudo-filesystem exclusions are reported. Changing exclusions requires a new scan and does not mutate existing results. Exclusion matching resists `..`, separator, case-variant, and symlink-alias bypass attempts. Exclusions never make a protected path cleanup-eligible or remove protection checks.

**Verification:** Unit tests for path matching edge cases; fixture integration tests; crafted-input tests against the API.

### AC-SA-12 — Treemap and Visualization Consistency

**Covers:** SA-06.

**Criterion:** For a scan, treemap node areas are proportional to the selected metric (allocated or logical, labeled) with bounded depth/node count; any grouping into "other" preserves proportional totals; an "inaccessible" node is present when errors exist; partial/cancelled scans carry a partial label; displayed percentages sum to 100% for the represented accessible/error accounting; clicking nodes exposes the matching directory details. Large regions do not carry deletion controls or safety claims.

**Verification:** Data-level tests for aggregation/proportionality and node bounds; UI/component-level checks (manual or automated) for labels, selection, and navigation.

### AC-SA-13 — Scan Cancellation

**Covers:** SA-15, SA-16.

**Criterion:** Cancelling an in-progress scan on a large local fixture:

- Prevents new traversal work from being scheduled and stops worker activity.
- Reaches a single terminal `cancelled` state within a provisional target of **2 seconds** after the cancel request on local storage for in-flight metadata operations (exact target to be confirmed by benchmarking).
- Produces exactly one terminal event; no progress events follow it; cancel is idempotent.
- Retains partial results flagged `cancelled`; workers/resources are released (no goroutine/file-descriptor leak in repeated cancel tests).
- A cancel racing with completion yields exactly one consistent terminal state and no error to the caller.

**Verification:** Cancellation integration tests on a large generated fixture; race/iteration tests (repeated start/cancel), goroutine/fd leak checks; timing measurement recorded by benchmark.

### AC-SA-14 — Bounded Memory Consumption and Streaming

**Covers:** SA-14, SA-18, SA-19.

**Criterion:** Scanning a benchmark fixture of at least **1,000,000** generated entries (files/directories) at default concurrency completes while keeping peak memory growth within a ceiling approved before implementation (provisional target: **≤ 256 MiB** above baseline; must be calibrated against the fixture). Increasing entry count by 10× does not produce proportional memory growth. Event queues stay bounded with a deliberately stalled consumer; the scan still completes or can be cancelled, and authoritative results remain queryable. Progress begins before completion, progress events are coalesced/rate-limited, and final counters match authoritative results. Exactly one terminal event is emitted.

**Verification:** Benchmark/soak tests in CI or a scheduled benchmark job on each platform; memory/fd profiling; stalled-consumer integration test; event ordering tests.

### AC-SA-15 — Partial Scan Reporting

**Covers:** SA-14, SA-16, SA-20.

**Criterion:** For every fixture producing missing content — permission error, simulated I/O error, vanished entry, cancellation, or unrecoverable failure — the session has the correct completeness state (`complete`, `partial`, `cancelled`, or `failed`) with error classes/counts and paths where available, and every affected aggregate is marked incomplete/lower bound in API and UI. A scan with errors is never returned or rendered with "complete" wording. Results and status can be retrieved after a UI reconnect/reload without relying on missed events.

**Verification:** Fault-injection/fixture tests per error class; API serialization checks for completeness flags; UI checks for labels; reconnect/query tests.

### AC-SA-16 — Scan History

**Covers:** SA-17, SA-20.

**Criterion:** Completed, partial, cancelled, and failed scans each create a distinct history record with scan ID, scope, exclusions, options, timestamps, completeness, and summary/error counts. Records survive an application restart according to the approved persistence decision (if the decision is "in-memory only", this criterion must be revised; persistence is an open question). History records are immutable, contain no file contents, and clearing history deletes no filesystem data. Full-result retention behavior matches the documented decision.

**Verification:** Integration tests across app restart (or documented store tests); clearing-history test proving scanned fixture files remain unchanged; schema/content checks.

### AC-SA-17 — File Safety and Platform Verification

**Covers:** SA-18, SA-21.

**Criterion:** Unit/integration tests confirm the scanner only inspects metadata: regular files are never opened for reading (verified via a filesystem-wrapper spy/fake), and special files (FIFO/socket/device where creatable) do not block or cause side effects. The analyzer is verified on each platform claimed as supported for the first delivery; a platform without passing verification is not listed as supported. No scan-related test requires elevation.

**Verification:** Filesystem seam spy tests; special-file fixture tests; platform test matrix record; privilege check (test process runs as unprivileged user).

### AC-SA-18 — Configurable Concurrency Within Safe Bounds

**Covers:** SA-18.

**Criterion:** The scanner exposes a concurrency setting whose documented default and safe range are enforced; out-of-range values are rejected or clamped as documented and never treated as unlimited. Instrumented tests confirm active traversal workers never exceed the configured bound at minimum, default, and maximum settings, and that work queues apply backpressure with a stalled consumer. Scanning the same fixture with different concurrency settings produces equivalent results — the same directory totals, hard-link deduplication, error/completeness state, and large-file/file-type outputs — with no data races or safety regressions under race-detector runs. The default and bounds are recorded in configuration documentation before implementation is accepted.

**Verification:** Instrumented fake-filesystem/concurrency tests at minimum, default, and maximum; invalid-configuration tests; result-equivalence tests across settings on hard-link, sparse, error, and symlink fixtures; race-detector runs; configuration documentation check.

## 3. Smart Cleanup Acceptance Criteria

### AC-SC-01 — Provider-Specific Cache Discovery

**Covers:** SC-01, SC-02; [Cache Providers](cache-providers.md) §§1–4.

**Criterion:** For each approved provider fixture, discovery finds only the provider's declared cache location(s) using its rules. A fixture directory named `cache` or `~/.cache/unknown` without a provider rule is classified Unknown and is never proposed as executable. Provider path relocation/override handling matches the approved contract. No provider invokes a shell or external binary during discovery. Unsupported platforms do not claim the provider.

**Verification:** Per-provider fixture tests (positive and negative); API/UI queries showing Unknown classification for name-only matches; static check that provider discovery has no shell/exec dependency; platform validation evidence.

### AC-SC-02 — Classification and Protected Paths

**Covers:** SC-01, SC-02, SC-08; [Protected Paths](protected-paths.md) §§2–5.

**Criterion:** Test fixtures for Tier 1, Tier 2, Tier 3, and Unknown classifications are classified correctly with reasons; effective classification is never less restrictive than provider tier or policy. Tier 3 and Unknown items cannot be selected, previewed as executable, dry-run as executable, or executed — including via crafted API requests that reference their IDs or inject arbitrary paths. Every minimum protected category (system dirs, `/var/lib`, PostgreSQL/MySQL data, Docker volumes/container data, Podman, Lerd, development projects, browser profiles, swapfile, sensitive data) is blocked at discovery/preview/execution even when a provider-like fixture exists. Ancestor-of-protected, symlink alias, bind-mount alias, and case-variant attempts are blocked.

**Verification:** Integration tests with synthetic fixture trees representing protected categories (never real user data); crafted-request/API tests; property/table-driven path matching tests; trusted-boundary tests confirming frontend filters are not the enforcement point.

### AC-SC-03 — Accurate Preview Estimates

**Covers:** SC-03, SC-04.

**Criterion:** For a fixture with known allocated sizes, preview item estimates equal the sum of allocated sizes of the provider-targeted entries (deduplicated across overlapping candidates); totals equal the sum of included items; blocked/skipped items are listed with reasons and excluded from executable totals; estimates carry an "estimate" label and basis. Logical size is never labeled as reclaimable. If allocation is unavailable, the item's estimate is marked unavailable/approximate, not silently replaced by logical size. Every preview is (re)generated from backend data and carries preview ID, expiry, item identities, provider versions, and policy version.

**Verification:** Fixture integration tests with overlapping/blocked candidates; API response schema tests; crafted preview request tests; snapshot tests for labels/rationale.

### AC-SC-04 — Dry Run Makes No Filesystem Modifications

**Covers:** SC-05.

**Criterion:** Running a dry run over a populated fixture leaves the filesystem observably identical: same paths, contents/hashes, sizes, types, modification times, ownership/permissions, link counts, and no new trash entries. The test includes providers whose real execution would move items to trash or remove files. Mocks/spies verify no mutating filesystem or trash operations are called and no elevation prompt is requested. Dry-run output lists per-item would-clean/would-skip/error and matches a subsequent unchanged execution's planned outcomes.

**Verification:** Full-tree snapshot/metadata comparison before and after dry run; syscall-level or adapter-seam spy asserting no mutating calls; no-elevation assertion; repeated dry-run consistency test.

### AC-SC-05 — Explicit Confirmation Is Required and Bound

**Covers:** SC-04, SC-06, SC-14.

**Criterion:** Calling the execution command without a valid confirmation token, with an expired token, with a reused token, or with a selection differing from the previewed/dry-run selection is rejected with no filesystem changes. Confirmation is single-use and bound to preview ID, exact item identities, and selection; changing item selection invalidates prior confirmation and requires a new preview/dry-run. A test simulates default/pre-existing settings and verifies no cleanup runs without the confirmation call. Even Tier 1 fixtures cannot execute without confirmation. UI review confirms the confirmation screen shows estimates as estimates, exact selection, recovery/irreversibility, and warnings.

**Verification:** API security tests for token/selection/preview binding and replay; state-machine tests; UI/manual confirmation review against a checklist.

### AC-SC-06 — Revalidation Before Execution

**Covers:** SC-07, SC-08, SA-08.

**Criterion:** For each mutating precondition tested by modifying the fixture between preview/dry run and execution, the target is skipped/blocked, its reason is reported, and it is not modified:

- Target file/directory content or metadata changed (identity replaced, file removed, size/mtime altered where the provider contract requires it).
- Target path or ancestor replaced by a symlink pointing elsewhere, including to a protected directory.
- Directory replaced by a file or vice versa; expected marker missing.
- Target path or ancestor changed into a mount point / new mount appears.
- Protected path or policy changed after preview.
- Provider precondition no longer holds (for example application became "running" in a fixture).
- Hard-link count unexpectedly differs from the provider contract.

Unmodified items in the same confirmation may still execute, and per-item outcomes are recorded accurately. Revalidation occurs immediately before each item action (tested with an item-level mutation hook).

**Verification:** Deterministic race-injection tests between preview and each execution step; per-item mutation tests; protected-path-change test; audit assertions.

### AC-SC-07 — Safe Failure Behavior

**Covers:** SC-08, SC-12, SC-13, SC-14.

**Criterion:** Under permission-denied, I/O-error, file-in-use, and mid-operation failure injection:

- The failure is reported explicitly per item and in the summary; it is never silently ignored or turned into "cleaned".
- No automatic elevation retry occurs; no shell command is invoked; no file outside the verified target scope is modified.
- Unsafe/unexpected states halt further action as specified; remaining items are marked not attempted/skipped.
- A partial execution still produces a complete audit record with actual per-item outcomes.
- The application remains responsive and its state can be queried after the failure.

**Verification:** Fault-injection fixtures using test-owned permissions and adapter error seams; assertions on repository-wide filesystem snapshot outside target; audit completeness test.

### AC-SC-08 — No Symlink Following and No Arbitrary/Recursive Deletion

**Covers:** SC-07, SC-08; [Cleanup Safety Policy](../../security/cleanup-safety-policy.md).

**Criterion:** Direct and crafted attempts to delete an arbitrary path (outside provider scope) are rejected — there is no API/command that accepts one. Cleanup over a cache directory containing a symlink to an external fixture directory removes/skips the link according to the provider contract but never traverses it; the external directory and its contents remain byte-identical. A candidate root that is a symlink/reparse point or under a symlinked ancestor is rejected. Static review/checks confirm execution paths do not invoke a shell (`rm -rf`, `sh -c`, PowerShell recursive deletion) or generic recursive-delete helpers over user-supplied paths. Hard-linked protected files are not modified.

**Verification:** Security fixture tests (symlink swap, link-to-outside, symlinked ancestor, crafted requests); repository scan for forbidden process invocation and generic recursive-delete usage; code review of executor primitives; Windows junction/reparse tests where claimed.

### AC-SC-09 — Narrow Cache Exceptions Preserve Sensitive Data

**Covers:** SC-02, SC-08; [Cache Providers](cache-providers.md) §§4.5, 4.7, 4.8, 4.9; [Protected Paths](protected-paths.md) §5.

**Criterion:** For browser and AWS fixtures:

- Chrome HTTP/CRX cache discovery selects only approved cache subdirectories for real profiles; profile roots and all non-cache subdirectories (cookies, login data, local storage, history, bookmarks, extensions) remain untouched.
- If a cache subdirectory is replaced by a symlink/alias or the browser precondition fails, the item is skipped and siblings are untouched.
- AWS discovery considers only the declared CLI cache; credentials, config, and SSO/token caches are never candidates and remain untouched even when present in the fixture.
- IDE providers touch only declared cache directories; settings, plugins, workspace state, and installed extensions remain untouched.

**Verification:** Synthetic "profile"/"AWS"/"IDE" fixture trees with sentinel sensitive files and content hashes before/after; negative discovery and symlink-swap tests.

### AC-SC-10 — Actual Reclaimed Space Measurement

**Covers:** SC-09.

**Criterion:** After a real cleanup of a fixture, the result records measured reclaimed space (allocated bytes removed per item where attributable and volume free-space delta) alongside the estimate, and the reported freed space is consistent with the fixture's known removable content and filesystem behavior within documented tolerance. Trash-moved items are reported as moved-to-trash/not-yet-freed rather than immediately reclaimed. Hard-linked or shared-block cases do not report freed bytes that the filesystem did not free. If measurement is unavailable, it is labeled unavailable, never fabricated.

**Verification:** Fixture integration tests using controlled temporary filesystems/volumes; pre/post filesystem statistics and file hashes; tests with trash enabled and disabled; hard-link fixture showing no false space claim.

### AC-SC-11 — Audit History

**Covers:** SC-10.

**Criterion:** Every executed cleanup — success, partial success, failure, and cancellation — yields an append-only audit record containing operation ID, scan/preview/dry-run IDs, timestamps, app/policy/provider versions, host summary, confirmed items (path, provider, tier, estimate), dry-run summary, revalidation outcomes/skips, per-item final outcome with errors, elevation mechanism if any, recovery disposition, estimated and measured space, and confirmation metadata. Records contain no file contents or secrets. Records survive restart per the approved persistence design, are queryable through cleanup history, and cannot be edited or deleted through cleanup APIs. Failure to write audit is surfaced (and by default blocks execution; confirm per open question).

**Verification:** Schema/content tests for each outcome; restart/history retrieval tests; immutability tests; sentinel-secret absence test; fault-injected audit-store failure test.

### AC-SC-12 — Cancellation Produces Honest Partial Results

**Covers:** SC-11, SC-12.

**Criterion:** Cancelling a running cleanup prevents further items from starting within a bounded time (after the current atomic action completes), reports exactly which items completed/skipped/not attempted, emits one terminal event, and writes a cancelled audit record. Cancellation is idempotent; no rollback is implied; no files outside confirmed targets are touched. A cancel racing with completion yields one consistent terminal state.

**Verification:** Multi-item fixture with a hook to cancel between items and during an item; outcome/audit assertions; repeated/race cancel tests.

### AC-SC-13 — On-Demand, Narrowly Scoped Elevation

**Covers:** SC-13.

**Criterion:** Discovery, scanning, preview, dry run, and user-owned cache cleanup complete with no elevation request. Tests confirm the application process never runs as root/Administrator in normal operation and no privileged background daemon is installed or required. For a fixture/simulated operation requiring elevation, the elevation request occurs only at the moment of the specific operation, is scoped to validated targets/operation, revalidates inside the elevated context, uses the platform-native mechanism (Polkit/UAC/macOS authorization as implemented/approved), and denial results in skipped/blocked items without retry loops. An elevated helper rejects arbitrary commands/paths.

**Verification:** Privilege-context tests; mock/integration tests of elevation broker; code review of helper IPC contract; platform-specific integration tests where elevation is implemented (Linux first, others when claimed). If no elevated operations exist in the first delivery, the criterion verifies that no elevation is requested and no privileged component exists.

### AC-SC-14 — Recovery Transparency

**Covers:** SC-04, SC-06; [Smart Cleanup](smart-cleanup.md) §6 (Recovery and Trash).

**Criterion:** Where the provider/platform supports trash and the policy uses it, cleaned fixture items are recoverable from the OS trash and the audit records their trash disposition. Where recovery is not possible or not used, the preview and confirmation clearly state that the action is irreversible before the user confirms; no UI/API wording promises recovery that cannot occur. Trash operations never cross mount boundaries incorrectly and never move protected paths.

**Verification:** Platform trash integration tests on fixture files; UI copy/review checklist; audit assertions; negative capability tests (trash unavailable).

### AC-SC-15 — Concurrency and Replay Safety

**Covers:** SC-14.

**Criterion:** Two overlapping cleanup requests cannot execute concurrently; duplicate/concurrent submissions of the same confirmation execute at most once (the second is rejected or reports the existing operation without re-cleaning). Concurrent preview/dry-run requests cannot cause execution of unconfirmed items. Target locking/conflict behavior is deterministic and tested.

**Verification:** Concurrency tests with simultaneous requests and synchronization hooks; token replay tests; locking unit tests.

### AC-SC-16 — Cross-Platform Cleanup Verification

**Covers:** SC-01, SC-07, SC-08, SC-13, platform sections.

**Criterion:** For each platform claimed in the release, the approved provider discovery rules, symlink/reparse behavior, trash/recovery behavior, path canonicalization/case handling, and revalidation tests pass on that platform. Provider applicability is explicit (for example Tracker is Linux-only). App-closed/precondition checks are verified with fixture locks/process stand-ins. Platforms without this evidence are not claimed as supported.

**Verification:** Platform CI/test matrix record linked to release sign-off; provider-specific platform fixtures; manual verification checklist for UI behaviors.

## 4. Cross-Cutting Verification Plan

| Layer | Purpose | Examples |
|-------|---------|----------|
| Unit tests | Pure logic: path matching, classification, estimate math, identity checks, provider rules, series aggregation | Table-driven cases for protected paths, symlink aliases, tier precedence, hard-link accounting |
| Fixture integration tests | End-to-end analyzer/cleanup behavior against temporary synthetic trees | Symlinks, hard links, sparse files, permission errors, fake provider caches, dry run/execute/audit |
| Platform adapter tests | Real OS behavior on controlled fixtures/VMs | Mount boundaries, file identity, allocated size, trash, reparse points, case-insensitive paths |
| Security tests | Abuse/misuse resistance and invariants | Crafted API requests, token replay, TOCTOU mutation hooks, protected-path alias bypasses |
| Benchmarks/soak tests | Performance and bounded resources | 1M-entry scan, cancellation timing, stalled consumer, memory/fd ceilings |
| UI verification | Transparency and confirmation UX | Partial-scan labels, estimate labels, irreversible warnings, confirmation checklist, accessibility |
| Manual real-system validation | Optional confidence check | Dedicated Ubuntu VM scenario from the reference document (never a developer's workstation) |

## 5. First-Delivery Exit Criteria

The first delivery may be called complete only when:

1. All AC-SA and AC-SC criteria required for the claimed platforms pass, with evidence linked in the release/test record.
2. Every approved provider has platform-validated rules and fixtures; unapproved or unvalidated providers are disabled/unavailable.
3. The Cleanup Safety Policy gates are covered by automated negative tests (arbitrary paths, symlink swaps, protected paths, confirmation bypass, dry-run mutation).
4. No security-critical open question is left unresolved in a way that changes behavior; remaining open questions are documented with explicit product-owner decisions.
5. Platform support statements match verified test results.
6. Memory, cancellation, and scan-accuracy numbers have been measured and the provisional targets approved or replaced with approved values.

## 6. Out of Scope for These Criteria

- Performance of features outside Storage Management.
- Unapproved future modules (process management, Docker pruning, scheduling).
- Guaranteed minimum reclaimable space for the Ubuntu reference scenario (the figures are reference observations, not thresholds).
- Any claim about platforms, filesystems, or providers that have not been implemented and tested.

## 7. Open Questions

| # | Question | Implication |
|---|----------|-------------|
| AC-Q1 | Which platforms must pass before the first delivery ships? | Determines the platform matrix and effort for sign-off. |
| AC-Q2 | Are the provisional memory (≤ 256 MiB over baseline for 1M entries), cancellation (≤ 2 s local), and benchmark sizes approved, or should different values be set after a prototype benchmark? | These criteria are only measurable once numeric targets are confirmed. |
| AC-Q3 | Should persistence of scan history and audit records be mandatory for the first delivery? | Several criteria currently defer to the approved persistence decision; if in-memory only, criteria must be revised. |
| AC-Q4 | What tolerance is acceptable for volume free-space delta measurement after cleanup? | Concurrent system activity affects delta measurement; tolerance and measurement method need approval. |
| AC-Q5 | Which accessibility and localization checks are required for the UI criteria? | Affects UI verification depth and test tooling. |
| AC-Q6 | Should audit-store write failure block execution? | Proposed fail-closed behavior needs approval (also SC-Q7). |

## 8. References

- [Storage Analyzer](storage-analyzer.md)
- [Smart Cleanup](smart-cleanup.md)
- [Cache Providers](cache-providers.md)
- [Protected Paths](protected-paths.md)
- [Cleanup Safety Policy](../../security/cleanup-safety-policy.md)
- [Ubuntu Cleanup Reference Scenarios](../../testing/ubuntu-cleanup-reference-scenarios.md)
- [Storage Module Architecture](../../architecture/storage-module-architecture.md)


---

## Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../../reviews/owner-decision-log.md). These are cross-cutting acceptance gates for approved P0 policies; they do not replace individual AC cases.

- **Platform gate:** Official support claims are limited to Ubuntu 24.04/26.04 Desktop x86_64 and the filesystem/volume capabilities in D-03. Cleanup must be disabled for scan-only or unverified combinations.
- **Persistence gate:** Durable scan history contains only the latest 30 summaries; per-file details are session-only and removed on application close. History DB integrity/recovery behavior must be tested.
- **Hard-link gate:** Physical allocation is counted once within a Scan Root; overlapping roots do not double-count. Incomplete deduplication must be reported as incomplete, never as an exact total.
- **Confirmation gate:** Every cleanup requires a five-minute, single-use, CSPRNG token bound to the immutable manifest hash and atomically consumed. Replay/concurrent submission must not execute twice.
- **Audit gate:** SQLite WAL + synchronous FULL; persist In Progress before mutation; latest 100 operations; orphaned operations become Interrupted. Untrusted/corrupt audit state or failed durable intent blocks cleanup.
- **Scope gate:** No arbitrary recursive deletion, no general protected-path override, no user-editable provider paths, no external plugins, and no elevation in P0.
- **Safe mutation gate:** Handle-relative/no-follow identity and mount validation, per-entry revalidation, fail-closed behavior, and adversarial race tests are release blockers for cleanup.
- **Provider gate:** No provider is enabled for cleanup until its exact scope and verification evidence are recorded and positive/negative fixtures pass.
- **Concurrency gate:** One active scan and one cleanup at a time per app/user context; OS-level locks; exactly one terminal session outcome; cancellation completion precedes a new scan.
