# GearGeeks — Independent Architecture Review

**Review date:** 2026-12-20  
**Review status:** Independent pre-implementation review. No application code was written, and no existing specification or ADR was modified.  
**Documents reviewed:** [README](../../README.md), [CONTRIBUTING](../../CONTRIBUTING.md), [SECURITY](../../SECURITY.md), [.gitignore](../../.gitignore), [Project Identity](../product/project-identity.md), [Feature Catalog](../product/feature-catalog.md), [Storage Management Overview](../specifications/storage-management/overview.md), [Storage Analyzer](../specifications/storage-management/storage-analyzer.md), [Smart Cleanup](../specifications/storage-management/smart-cleanup.md), [Cache Providers](../specifications/storage-management/cache-providers.md), [Protected Paths](../specifications/storage-management/protected-paths.md), [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md), [Storage Module Architecture](../architecture/storage-module-architecture.md), [Cleanup Safety Policy](../security/cleanup-safety-policy.md), [ADR-0001](../decisions/ADR-0001-storage-scanning-architecture.md), [ADR-0002](../decisions/ADR-0002-cleanup-safety-model.md), [ADR-0003](../decisions/ADR-0003-cache-provider-registry.md), [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md), and [Ubuntu Cleanup Reference Scenarios](../testing/ubuntu-cleanup-reference-scenarios.md).  
**Companion documents:** [Decision Register](decision-register.md) · [Implementation Readiness](implementation-readiness.md)

---

## 1. Executive Summary

GearGeeks has a strong safety philosophy and unusually clear written intent for a pre-implementation project. The core model — provider-scoped cleanup, no arbitrary deletion, no shell deletion, backend-enforced gates, explicit confirmation, revalidation, and truthful reporting — is the right direction for software that modifies users' filesystems. The documentation set is internally consistent at the structural level: all 282 relative Markdown links resolve, all 21 `SA-` and 14 `SC-` requirement identifiers are defined, every defined requirement is covered by at least one acceptance criterion, and no implementation is falsely presented as complete.

However, **the architecture is not yet safe or concrete enough to implement as proposed**. The documents define the right goals but leave several safety-critical mechanisms unspecified, and in several places requirements cannot be satisfied simultaneously without additional design. This review records **24 findings: 4 Critical, 8 High, 8 Medium, and 4 Low**. All 133 open questions across the documentation are normalized into **38 decisions** in the [Decision Register](decision-register.md), with 13 classified as Blocking.

### Overall verdict

**NO-GO for first-delivery implementation as currently documented.** The project is ready for a decision-and-prototype phase, not for building the cleanup executor or committing to a tri-platform first release. The blocking issues are design-level and can be resolved without writing application code by amending the safety/architecture documents and making explicit product-owner decisions.

### Most important conclusions

1. **The proposed cleanup architecture cannot yet guarantee that an approved cleanup cannot escape its approved target scope.** It defines the correct invariants, but the only mechanism that can approximate that guarantee — mandatory, per-platform, handle-relative/no-follow validation-and-mutation primitives with tested residual-risk documentation — is optional (`SHOULD`, “where the platform supports”), and no platform primitive contract exists. See [C-01](#c-01-cleanup-target-scope-guarantee-depends-on-optional-unverified-platform-primitives).
2. **Recursive cache cleanup is in tension with per-item identity binding and “no arbitrary recursive deletion.”** Provider cleanup over a cache directory implicitly removes its descendants, but preview/token binding, per-entry revalidation, and treatment of new or preserved descendants are unspecified. See [C-02](#c-02-recursive-provider-cleanup-lacks-an-entry-level-identity-and-preview-contract).
3. **Protected-path safety depends on platform path semantics that are currently open questions.** The minimum protected list uses example paths, and Windows/macOS alias, junction, case-folding, Unicode-normalization, and volume-mount behavior are not yet represented by a verified resolution contract. Fail-closed logic cannot compensate for protected categories omitted from the catalogue. See [C-03](#c-03-protected-path-catalogue-and-platform-identity-resolution-are-unverified).
4. **The scanner’s bounded-memory streaming model conflicts with its query promises.** “No re-walk” directory details for arbitrary paths, all large files above an arbitrary threshold, stable pagination, and 10× entry growth without proportional memory growth require a retention/index design that the documents do not define. See [C-04](#c-04-scan-result-model-conflicts-with-bounded-memory-streaming).

### Recommended immediate direction

Adopt a **Linux-first, single-verified-platform P0** with a narrow provider subset (recommended: `npm-cache`, `uv-cache`, `composer-cache`, `mise-cache`), no elevated operations, no trash integration in the mutation path unless explicitly chosen, and no persistence of full scan trees by default. Ratify or amend the ADRs with a mandatory safe-mutation contract and a defined result/index contract before any cleanup code is written. The exact blocking decisions and proposed next task are in [Implementation Readiness](implementation-readiness.md).

---

## 2. Overall Readiness Assessment

| Area | Readiness | Assessment |
|------|-----------|------------|
| Product vision and principles | Strong | Clear, coherent, safety-first, and reflected in the specs. |
| Requirements and traceability | Good | Unique IDs, consistent terminology, complete `SA`/`SC` to `AC` coverage. |
| Scanner architecture | Partially ready | Concurrency/cancellation/error model is sound; result retention, hard-link dedupe memory, and query/index design are unresolved. |
| Filesystem abstraction | Not ready | Direction is right; mandatory safety primitives and per-platform semantics are open. |
| Cleanup safety | Not ready | Invariants are strong; target-scope guarantee, recursive descendant contract, platform protected-path model, and token/persistence atomicity are incomplete. |
| Cache providers | Not ready | Registry model is sound; zero providers have platform verification evidence, app-closed checks and browser profile isolation are underspecified, and the P0 subset is undecided. |
| Go package architecture | Mostly sound | `internal/app` is the right composition boundary; a few packages are ambiguous and persistence/interface boundaries need settling. |
| Wails/frontend integration | Not ready | API omits confirmation-token issuance and explicit status queries; event/cancellation/shutdown semantics are incomplete; Wails v3 version is unvalidated. |
| Persistence and audit | Not ready | No mechanism, durability, retention, corruption, or single-instance decision exists. |
| Cross-platform claims | Not ready | Three platforms are aspirational; no platform is verified and minimum versions/filesystems are undecided. |
| Testing and benchmarks | Partially ready | Good behavioral criteria; no platform race-test harness, benchmark fixtures, or measured numbers exist. |
| Open-source/legal readiness | Not ready | No license, governance, or Code of Conduct is in place. |

**Readiness statement:** The documentation is a good design foundation, but it is a specification of goals rather than an implementation-ready architecture. The Critical findings must be resolved in documents and ADRs before implementation of cleanup; scanner implementation can begin only after the result-model and hard-link decisions are settled.

---

## 3. Strengths

- **Safety model is conceptually right.** Tiered classification, provider-only candidates, protected-path absolutism, preview/dry-run/confirmation/revalidation gates, no shell deletion, no symlink following, and honest estimate-vs-measured reporting directly address the failure modes of real cleanup tools.
- **Threat model is explicit and relevant.** The cleanup safety policy names TOCTOU, reparse points, bind mounts, hard links, audit tampering, elevation abuse, and compromised-renderer abuse rather than ignoring them.
- **Requirements are uniquely identified and traceable.** `SA-01`–`SA-21`, `SC-01`–`SC-14`, and 34 acceptance criteria are consistently numbered; all requirements have at least one covering criterion.
- **Platform differences are acknowledged rather than smoothed over.** ADR-0004 correctly rejects a lowest-common-denominator filesystem abstraction and separates platform capabilities from domain policy.
- **Streaming and partial-reporting intent is good.** Bounded worker pools, bounded queues, rate-limited events, single terminal state, queryable session state, and partial/cancelled labeling are the right primitives.
- **Dry-run simulation seam and mutation-sink concept are testable.** Injecting a simulating mutation sink to prove zero mutation calls is a strong testability decision.
- **Truthful reporting is treated as a first-class requirement.** Logical versus allocated size, inaccessible-as-unknown, trash-as-moved-not-freed, and estimated-versus-measured distinctions are unusually well specified.
- **Package architecture is mostly clean.** Dependency direction is sensible, platform packages are leaves, Wails stays at the `internal/app` boundary, and architecture tests are planned.
- **Documentation discipline is strong.** Status labels clearly mark everything as draft/proposed/pre-implementation; the Ubuntu reference is explicitly labeled design input, not measured product performance.

---

## 4. Findings

### Finding format

Each finding states its severity, affected documents/requirements, technical explanation, a concrete failure scenario, the recommended resolution, and whether product-owner approval is required. Severity definitions: **Critical** = potential data loss, security-boundary failure, or fundamental architectural flaw; **High** = significant reliability, security, or maintainability risk; **Medium** = important design weakness with manageable impact; **Low** = improvement or documentation clarification.

### Findings summary

| Severity | Count | IDs |
|----------|-------|-----|
| Critical | 4 | C-01, C-02, C-03, C-04 |
| High | 8 | H-01 through H-08 |
| Medium | 8 | M-01 through M-08 |
| Low | 4 | L-01 through L-04 |
| **Total** | **24** | |

---

### Critical findings

#### C-01 — Cleanup target-scope guarantee depends on optional unverified platform primitives

- **Severity:** Critical
- **Affected:** [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-06, P-07, P-08; [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-07 rule 4, SC-08; [ADR-0002](../decisions/ADR-0002-cleanup-safety-model.md); [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) Rules 5, follow-up work, Q9.
- **Technical explanation:** The safety model requires revalidation immediately before each destructive operation and says the executor **SHOULD** use handle-based/dirfd-relative operations “where the platform supports” them. There is no normative contract requiring that validation and mutation happen through the same held handle, that directory traversal during deletion is handle-relative, that mount identity is checked per opened directory, or that cleanup refuses to run on platforms/filesystems where such a contract cannot be met. Path-based validation followed by path-based deletion leaves a check-to-action window for ancestor swaps, symlink substitution, bind/junction remounts, and target replacement. “Fail closed on errors” does not close a gap where a replacement occurs between two successful path lookups.
- **Concrete scenario:** A user approves cleanup of `~/.cache/npm` on a system where another local process can modify the cache parent. After revalidation returns success and before `unlink`/`rmdir` calls run, the process renames `~/.cache/npm` aside and creates a symlink (or Windows junction) to a source repository or protected directory. A path-based recursive cleanup follows the new alias or, if it uses lexical parent paths, operates on the replacement object. Even without an attacker, a running tool can recreate cache directories with new contents that were never previewed.
- **Recommended resolution:** Define a mandatory **safe mutation primitive contract** in ADR-0002/ADR-0004: open the validated provider root with no-follow semantics; verify path/identity/mount/protected status on the opened handle; enumerate children relative to opened directory handles; re-check each child's type/identity/mount boundary; perform deletion relative to the parent handle without following links or crossing mounts; and reject any platform/filesystem where the primitive cannot guarantee these properties (making cleanup unavailable rather than falling back to path strings). Require adversarial race tests (ancestor swap, target swap, mount insertion, link substitution) on each claimed OS. Document explicit residual risks where the OS cannot make a step atomic.
- **Product-owner approval:** Yes — requires ADR amendment and explicit acceptance of residual risk per supported platform.

#### C-02 — Recursive provider cleanup lacks an entry-level identity and preview contract

- **Severity:** Critical
- **Affected:** [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-04 rules 1–2/6, SC-06 rules 3–4, SC-07, SC-08 rules 2/4/8/11; [Cache Providers](../specifications/storage-management/cache-providers.md) §§3.2, 4; [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-01, P-05, P-06, P-08, P-11.
- **Technical explanation:** Cache providers describe cleanup such as “remove entries inside this provider-owned cache directory while preserving declared subpaths.” This is recursive deletion of an unbounded set of descendants, while the policy says there is no generic recursive deletion and previews/tokens are bound to item identities and file identities. The specs never define: whether a cache root item's preview binding covers all current descendants; how every descendant's identity is recorded or revalidated at scale; whether files created after preview are deleted or preserved; whether a descendant can become a mount point/symlink between enumeration and removal; or how preserved subpaths inside the root are enforced during traversal. `SC-07` says revalidation happens “per entry where the execution model permits,” which makes entry-level revalidation optional.
- **Concrete scenario:** Preview of the `npm-cache` root contains 80,000 entries. After dry run, a developer copies an irreplaceable file into `~/.npm/_cacache` or a backup tool creates a hard link/snapshot inside the cache. Execution recursively removes all entries under the root because the root identity still matches and the new file was not in the preview. Alternatively, a process replaces a cache child directory with a mount or symlink after preview; if per-entry identity/mount checks are skipped as “not permitted by the execution model,” the cleanup crosses the boundary or deletes an object the user never approved.
- **Recommended resolution:** Specify the recursive cleanup contract explicitly: either (a) preview materializes an explicit, identity-bound entry manifest within a defined provider root (with bounded/resumable planning), or (b) cleanup operates only on provider-declared, freshly-created/generation-scoped cache namespaces and treats any unrecognized or newly added entry as protected/skipped. Require per-entry type/identity/no-follow/mount revalidation immediately before each removal inside the handle-relative walk. Require preview copy to state whether the operation is “remove current contents of this validated cache directory” vs “remove this fixed list of files”; make the semantics unambiguous and tested.
- **Product-owner approval:** Yes — product decision on preview granularity and new-entry policy; security review required for the chosen contract.

#### C-03 — Protected-path catalogue and platform identity resolution are unverified

- **Severity:** Critical
- **Affected:** [Protected Paths](../specifications/storage-management/protected-paths.md) §§2–5, §4.1, PP-Q2–Q9; [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-02; [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) platform table and Q1/Q2/Q7/Q8.
- **Technical explanation:** The policy promises absolute protection using canonical paths, file identities, mount checks, case/Unicode-aware comparison, and ancestor blocking. But the minimum protected catalogue is explicitly “examples, not verified support claims,” custom database/container/Lerd locations are open questions, and platform resolution behavior (Windows 8.3 names, junction/reparse aliases, volume GUID/UNC forms, per-drive equivalents; macOS firmlinks, `/private` canonicalization, Unicode normalization, Finder aliases; Linux bind mounts/overlayfs/FUSE) is not specified as a normative resolver contract. Fail-closed checks only help when the protected root set and alias semantics are known; an omitted category (for example a non-default Docker Desktop VM store, a custom PostgreSQL data directory, or a project root outside common names) is simply not protected.
- **Concrete scenario:** A user keeps source repositories under a nonstandard root not detected by the heuristic, or a service's database directory is configured in a non-default location. A cache provider whose allowed root encompasses that location (or a future provider added without catalog review) can classify it executable because the protected-path set never contained it. On Windows, a cache subdirectory inside a protected profile root is reached through a short-name or redirected profile path; a resolver that compares only default literal strings fails to see the alias and permits cleanup of siblings or selects an unintended target.
- **Recommended resolution:** Define a normative platform path-identity resolver contract: resolve protected roots from OS-known-folder/volume APIs (not hard-coded strings where OS APIs exist), compute and compare identities for each ancestor, handle case/Unicode/short-name/reparse/volume-mount aliases, and fail closed on resolution errors. Make the protected catalogue per-platform normative (not examples) and require explicit security review plus negative fixtures before any platform is claimed. For user-configurable data directories (databases, containers, projects), default to conservative protection of the tool/runtime root or require explicit user-declared roots; never infer cleanup eligibility from absence of detection.
- **Product-owner approval:** Yes — approves the protected catalogue and any user-declaration policy; security review required.

#### C-04 — Scan result model conflicts with bounded-memory streaming

- **Severity:** Critical
- **Affected:** [Storage Analyzer](../specifications/storage-management/storage-analyzer.md) SA-03 rule 6, SA-04, SA-06, SA-14 rule 4, SA-19, SA-20 rule 3; [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) AC-SA-03, AC-SA-04, AC-SA-12, AC-SA-14; [Storage Module Architecture](../architecture/storage-module-architecture.md) §8.1 (`GetDirectoryDetails`, `FindLargeFiles`, `GetScanResults`), AR-Q9; ADR-0001 Q3/Q6.
- **Technical explanation:** The spec requires bounded-memory streaming that does not retain an unbounded per-entry tree, yet also requires: directory details for any selected path including direct children “without re-walking the filesystem”; all accessible regular files at or above a configurable threshold without silently dropping matches; stable ordering and pagination over large result sets; mutually consistent summary/details/large-file/type/treemap views; and 10× entries without proportional memory growth. These cannot all hold in a purely in-memory streaming aggregator. Returning all files above an arbitrarily low threshold inherently requires O(matches) memory or an on-disk index; answering arbitrary directory-details queries requires storing child records or a persistent tree/index. The documents leave retention as an open question but still write criteria as if full queryability is required.
- **Concrete scenario:** A scan of a 1,000,000-entry tree completes with summary aggregates only. The user clicks a mid-tree directory; if child records were discarded to honor the memory ceiling, directory details require re-walking (violating SA-03/AC-SA-03) or fail. Another scan with a 1-byte large-file threshold matches most files; a true top-K is not enough because the spec requires all matches above threshold unless an explicit cap/pagination exists, and pagination over a discarded stream cannot be stable.
- **Recommended resolution:** Define the scan snapshot storage model explicitly: choose between (a) session-scoped on-disk snapshot/index (for example a compact embedded store or append-only files written under a temp/user-private directory with bounded cache) enabling full directory details and paginated queries, or (b) strictly bounded in-memory retention with an explicit, user-visible cap/query model. Specify which views are full vs bounded, how stable ordering/paging works, how snapshot data is deleted at session end, and what happens when limits are reached. Add criteria that test both the chosen retention contract and its memory/disk bounds.
- **Product-owner approval:** Yes — product decision on retaining scan detail (memory vs disk vs summaries only); architecture decision required.

---
### High-priority findings

#### H-01 — Hard-link deduplication has no bounded-memory strategy

- **Severity:** High
- **Affected:** [Storage Analyzer](../specifications/storage-management/storage-analyzer.md) SA-09 rules 1–5, SA-19 rules 4–5; [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) AC-SA-08, AC-SA-14; SA-Q4; ADR-0001 Q2.
- **Technical explanation:** Exact hard-link deduplication requires remembering every multiply-linked file identity (or enough information to determine whether an identity was already counted). That state grows with the number of linked files and conflicts with a fixed memory ceiling. The spec acknowledges the tension but defers the design; AC-SA-08 demands exact single-counting while AC-SA-14 demands bounded memory and non-proportional growth. No strategy (disk-backed sharded identity store, external sort/merge, probabilistic membership with explicit caveat) is specified.
- **Concrete scenario:** A fixture contains 2 million files with hard links across many directories. Tracking identities in a Go map consumes hundreds of megabytes and fails the memory criterion; dropping the map silently double-counts; using a Bloom filter loses exactness and violates AC-SA-08 unless the limitation is permitted. Concurrency makes sharded updates and attribution ordering harder.
- **Recommended resolution:** Choose and document a deterministic strategy before scanner implementation: for example, a bounded in-memory cache plus partitioned temporary on-disk identity files merged at finalize, with explicit size/I/O limits and cleanup; or a documented bounded exactness trade-off (if identity state exceeds a cap, report deduplication as partial/unavailable rather than wrong). Add tests for attribution determinism under concurrency and memory-checked large hard-link fixtures.
- **Product-owner approval:** No for the technical mechanism; Yes if exactness is ever traded for a cap (it changes truthful-reporting behavior).

#### H-02 — Confirmation-token handshake is missing from the Wails API

- **Severity:** High
- **Affected:** [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-04, SC-06, SC-07; [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-04, P-05, P-15; [Storage Module Architecture](../architecture/storage-module-architecture.md) §8.1 and evaluation note; AR-Q5; ADR-0002 Q4.
- **Technical explanation:** `ExecuteCleanup(previewId, selection, confirmationToken)` requires a backend-issued token, but the proposed command list has no command that issues one after the user reviews preview and dry-run. Returning the token from `RunCleanupDryRun` is unsafe if that conflates simulation with authorization or if the UI can call it without an affirmative confirmation action; embedding it in `GenerateCleanupPreview` is worse. The spec also leaves token lifetime, storage, atomic consumption, and restart behavior undefined. Without a defined state machine and atomic consume/store, replay or a frontend shortcut can bypass the “explicit confirmation” gate.
- **Concrete scenario:** A compromised or buggy renderer calls `GenerateCleanupPreview` and `RunCleanupDryRun`, then submits the preview ID with a token field it obtained from a response or guessed state. Or the backend validates the token and then crashes before marking it consumed; after restart the same token can execute again. Or two concurrent `ExecuteCleanup` calls both validate the token before either marks it used, double-executing a cleanup.
- **Recommended resolution:** Add an explicit backend state machine and command, for example `IssueCleanupConfirmation(previewId, dryRunId, selection, userConfirmationEvidence)` that is the only issuer, records a random high-entropy token bound to preview, selection, item identities, and expiry, and returns an opaque confirmation ID. Require atomic single-use consumption under a mutex/transaction before any mutation starts; invalidate all previews/tokens on restart or policy/provider version change; define issuance/consumption audit events without logging raw secrets. Update API tables and AC-SC-05 to test the full handshake and crash/concurrency windows.
- **Product-owner approval:** Yes — API design changes and confirmation UX; security review required.

#### H-03 — Session lifecycle, concurrency policy, and cancellation terminal-event contract are incomplete

- **Severity:** High
- **Affected:** [Storage Analyzer](../specifications/storage-management/storage-analyzer.md) SA-15, SA-20 rule 6; [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-11, SC-14; [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-15; [Storage Module Architecture](../architecture/storage-module-architecture.md) §8.1/§8.2; AR-Q6, AR-Q7; AC-SC-15.
- **Technical explanation:** The API has no explicit `GetScanStatus` or `GetCleanupStatus` command (only results/history), the terminal event for cleanup cancellation is explicitly undecided, the scan concurrency policy (one scan vs many, same-scope duplicates) is open, and target-lock ownership across discovery → preview → dry run → confirmation → execution is undefined. Application shutdown during an active cleanup, frontend disconnect/reload, and duplicate IPC requests are not fully specified. Events are advisory and queries are authoritative, but the query surface is incomplete.
- **Concrete scenario:** The UI reloads while a cleanup runs; it calls `GetCleanupHistory`, which contains only completed audit records, and cannot query active status or per-item progress authoritatively. During app quit, the executor is terminated mid-item with no defined shutdown policy or audit terminal record. Two previews overlap on the same cache root and both proceed because no per-target reservation exists between preview and execution. A cancel produces `cleanup:completed` plus `cleanup:error`, confusing UI state.
- **Recommended resolution:** Define lifecycle state machines for scan and cleanup, add explicit status-query commands (or make `GetScanResults` return full active state and add equivalent cleanup status/cancel-result query), and define exactly one terminal event per session including cancellation and shutdown. Specify concurrency: recommend one active cleanup globally with per-target reservations held from confirmation issuance through termination, and at most one active scan per app (or a documented bounded limit) in P0. Define graceful shutdown: stop scheduling, allow the current atomic action to finish or abort safely, mark remaining items not attempted, write a terminal audit record. Specify duplicate-request idempotency keys.
- **Product-owner approval:** Yes for concurrency/shutdown UX policy; No for the state-machine correctness mechanics.

#### H-04 — Persistence, audit durability, and single-instance locking are unresolved

- **Severity:** High
- **Affected:** [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-10; [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-12, P-17, §8; [Storage Analyzer](../specifications/storage-management/storage-analyzer.md) SA-17; open questions SA-Q3, SC-Q2/Q3/Q7/Q13, SP-Q2/Q6, AR-Q3/Q9, AC-Q3/Q6, ADR-0002 Q5/Q6.
- **Technical explanation:** “Append-only” is specified only through application interfaces. No storage mechanism, durability point (`fsync`/flush), record framing, corruption recovery, retention policy, schema migration approach, or privacy/export design exists. Pre-execution audit failure is proposed to block cleanup, but the spec does not require writing and durably flushing a start/intent record before the first mutation, nor how to reconcile interrupted operations after a crash. It also does not prevent two app instances from operating on the same history/preview/target state.
- **Concrete scenario:** Cleanup begins; the app appends an audit record in a buffered writer and crashes mid-operation. The record and per-item outcomes are lost; on restart there is no trace cleanup occurred, and a truncated JSON line makes the whole history unreadable. Or two GearGeeks instances start, each with independent in-memory token/session state, and concurrently clean overlapping targets. Or the disk is nearly full and creating the audit/trash entry fails after some files were already deleted.
- **Recommended resolution:** Choose a practical P0 design: in-memory active previews/tokens invalidated on restart, plus user-private append-only JSON Lines audit records with length/version/checksum framing, atomic append under an OS file lock, `fsync` of an operation-start record before first mutation, `fsync` per item or terminal batch, and startup reconciliation marking interrupted operations incomplete. Use a single-instance lock (lock file/socket) plus in-process per-target reservation. Define corruption handling (quarantine/flag corrupt lines, never silently drop), retention/rotation, export with explicit path-disclosure warning, schema version/migration, and low-disk behavior (fail closed before mutation if durable intent cannot be written). Do not add a database dependency in P0; revisit only if history volume or query needs justify it. Document that local administrators can alter local audit files; if tamper-evidence is required, add a hash chain and state its limits.
- **Product-owner approval:** Yes — retention, tamper-evidence expectation, and fail-closed audit behavior.

#### H-05 — Provider app-closed checks, profile discovery, and version validation are underspecified

- **Severity:** High
- **Affected:** [Cache Providers](../specifications/storage-management/cache-providers.md) §§3.1, 4.5, 4.7–4.9, CP-Q1, CP-Q6, CP-Q9; [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-07, SC-08 rule 7, SC-Q12; AC-SC-16.
- **Technical explanation:** Chrome, VS Code, and JetBrains providers depend on “application closed” preconditions and cache-only subdirectories inside protected data/profile roots. The specs do not define how “app closed” is determined per platform (process enumeration, lock files, open-file checks, IPC locks), how to revalidate it atomically before execution, or how to handle the race where the app launches mid-cleanup. Chrome profile discovery, multi-profile support, and alternate user-data directories are open, and Windows cache directories live inside protected profile roots, relying on narrow exceptions whose exact path validation is not yet normative. All candidate paths are unverified against current app versions.
- **Concrete scenario:** On Windows, Chrome's `Cache` directory is inside `%LOCALAPPDATA%\Google\Chrome\User Data\Default`; provider discovers the default profile, sees no running process, and begins cleanup. Chrome is then launched or a background updater reopens the profile, corrupting cache state or recreating entries mid-delete. Or an enterprise/redirected profile uses a different User Data root not discovered, or a stale path from an older app version targets a location that now holds profile data.
- **Recommended resolution:** Make app-activity detection a named provider capability with platform implementations and explicit limitations; require revalidation immediately before each provider operation and fail closed/skip when activity is detected or cannot be determined. Restrict P0 to providers without application-lock/exception complexity (npm, uv, Composer, mise); move Chrome, VS Code, and JetBrains to P1 only after platform path research, version-range declarations, profile-discovery rules, and app-closed contract tests. Define behavior when the app is running (recommended: report blocked/skipped with guidance; never kill or auto-close in P0).
- **Product-owner approval:** Yes — provider subset and app-running UX; engineering validation required.

#### H-06 — First-release scope and tri-platform matrix exceed a small team's capacity

- **Severity:** High
- **Affected:** [Storage Management Overview](../specifications/storage-management/overview.md) OV-1, OV-5, OV-7; [Project Identity](../product/project-identity.md) PI-3; [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) AC-Q1, AC-SC-16; [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) Q1/Q2/Q6; CP-Q3.
- **Technical explanation:** The first delivery combines a full streaming analyzer, nine cache providers, cleanup workflow, protected-path enforcement across three operating systems, filesystem metadata adapters, trash integration for three platforms, elevation architecture for three platforms, Wails/React UI, persistence/audit, and cross-platform verification. Each OS requires distinct native work (Linux mount namespaces/bind mounts, Windows reparse points/handles/ACLs, macOS APFS/firmlinks/Unicode). No platform adapter, CI VM matrix, or benchmark fixture exists. Claims of “cross-platform” remain aspirational; attempting all three now would dilute safety review and likely produce unverified claims.
- **Concrete scenario:** A small team implements scanner and cleanup on Linux, then adds best-effort Windows/macOS adapters late. Unverified Windows junction/reparse handling or macOS APFS clone accounting ships as “supported,” violating the project's own no-unverified-support principle and creating data-loss risk. Meanwhile provider and UI work is delayed by platform portability.
- **Recommended resolution:** Explicitly scope P0 to one OS (recommended Linux, matching the only concrete reference scenario and test knowledge available) with a documented support matrix; build clean platform interfaces and fakes so other OSes can follow. Keep only a small verified provider subset in P0 (see decision register D-22). Defer trash integration, elevated operations, and extra providers. Treat Windows/macOS support as P1/P2 milestones gated by their own adapter tests and VM-based verification.
- **Product-owner approval:** Yes — release platform matrix and P0 scope.

#### H-07 — Project and legal prerequisites remain unresolved

- **Severity:** High
- **Affected:** [Project Identity](../product/project-identity.md) PI-1–PI-7; [CONTRIBUTING](../../CONTRIBUTING.md) “Licensing and Code of Conduct”; [Storage Management Overview](../specifications/storage-management/overview.md) OV-7; [README](../../README.md) License; repository root (no LICENSE or CODE_OF_CONDUCT files).
- **Technical explanation:** No license is selected, so the repository is not legally licensed for reuse or outside contribution. Governance, Code of Conduct, telemetry policy, localization, release signing, and versioning are undecided. The README says “License: Not yet selected” (correctly), but the public repository status and plan to accept contributions are incompatible with an unlicensed codebase. These are not merely paperwork: telemetry affects networking and privacy architecture; localization affects UI and error architecture; signing/packaging affects Wails release engineering; supported OS versions affect adapters.
- **Concrete scenario:** External contributors submit design or code without a license or CoC; ownership and redistribution rights are ambiguous. A contributor adds a telemetry SDK or localized strings before policy is decided, forcing rework or legal risk. Release artifacts cannot be signed/notarized without planned identities and tooling.
- **Recommended resolution:** Decide license and governance now (recommended permissive OSI license such as Apache-2.0 or MIT based on owner preference; lightweight maintainer governance; adopt Contributor Covenant CoC). Record telemetry as “none in P0” unless the owner decides otherwise, requiring privacy review before any networking. Decide localization architecture (recommended externalize user-facing strings early; ship English-only in P0), and define versioning/signing expectations before release packaging work. Add LICENSE and CODE_OF_CONDUCT files once approved (outside this review's change control).
- **Product-owner approval:** Yes — owner/legal decisions.

#### H-08 — Reclaimed-space measurement and reporting method is not defined

- **Severity:** High
- **Affected:** [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-09; [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-16; [Storage Analyzer](../specifications/storage-management/storage-analyzer.md) SA-10; AC-SC-10; AC-Q4.
- **Technical explanation:** The spec requires per-item allocated bytes removed and volume free-space delta, with caveats for hard links, shared blocks, trash, and concurrent activity, but does not define measurement method, sampling points, tolerance, or precedence when the two measures disagree. Allocated sizes of removed entries need not equal freed blocks due to hard links, APFS clones/reflinks, compression, snapshots, filesystem metadata, or background activity. Trash moves may or may not free space depending on platform/filesystem. Measuring free space before and after is noisy on active desktops. Without a defined algorithm and tolerance, outcomes will be inconsistent or misleading.
- **Concrete scenario:** On Btrfs or APFS with reflinked cache files, the per-item allocated sum reports 4 GB removed while the free-space delta reports 0.8 GB; the UI reports whichever number was computed first or adds them, confusing the user. On Windows, deleting hard-linked cache entries frees almost nothing though per-item sizes sum large. On a nearly full disk, background writes during cleanup dominate the delta.
- **Recommended resolution:** Specify a measurement algorithm: capture volume free bytes and operation timing around execution; compute per-item removed allocated bytes from revalidated metadata of objects actually removed, accounting for link count greater than 1 (blocks freed only when last link is removed); report both per-item attributable bytes and volume free-space delta with explicit caveats; define tolerance and whether overlapping/concurrent activity makes the delta unreliable (label approximate); never add unrelated deltas. For trash, report moved bytes and filesystem delta separately. Add deterministic tests with hard links, sparse files, clones where supported, trash, and simulated concurrent activity.
- **Product-owner approval:** Yes — tolerance and user-facing reporting convention (AC-Q4).

---
### Medium-priority findings

#### M-01 — Elevation helper and IPC architecture are not designed

- **Severity:** Medium
- **Affected:** [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-13; [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-10; [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) Q10; SP-Q3, SP-Q4, OV-5, ADR-0002 Q7; AC-SC-13.
- **Technical explanation:** The policy requires an elevated helper to accept only narrowly structured requests, revalidate inside the elevated context, and resist spoofing/confused-deputy attacks. No helper architecture, IPC transport/authentication, request schema, platform mechanism integration, or test design exists. The seed providers are user-owned and need no elevation, so the design is currently pure scope risk.
- **Concrete scenario:** An unprivileged local process discovers the helper's IPC endpoint (D-Bus/systemd/polkit helper pipe) and submits a forged structured request; if peer authentication or target binding is weak, the helper deletes a protected or arbitrary path with elevated privileges. Or a team implements elevation partially to satisfy SC-13 tests, adding attack surface not needed for P0.
- **Recommended resolution:** Explicitly exclude elevated operations from P0 and mark SC-13/AC-SC-13 as verifying “no elevation is requested and no privileged component exists.” Keep the future helper requirement documented but defer detailed design to a separate threat-modeled ADR before any elevated feature is approved.
- **Product-owner approval:** Yes — confirms no elevation in first release.

#### M-02 — Filesystem type and capability matrix is undefined

- **Severity:** Medium
- **Affected:** [Storage Analyzer](../specifications/storage-management/storage-analyzer.md) SA-10, SA-12; [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) Q2/Q3/Q7/Q8; SA-Q10; CP-Q9.
- **Technical explanation:** The specs say unavailable capabilities are reported and cleanup fails closed, but do not define which filesystems are supported for scanning vs cleanup (ext4, xfs, btrfs, ZFS, APFS, NTFS, ReFS, exFAT, FAT32, FUSE, CIFS/SMB, NFS, WSL, overlayfs), which platform capabilities are mandatory vs optional, or how reflinks/snapshots/clones affect estimates and visuals. Linux filesystem behavior varies heavily (FUSE may not expose reliable identity/allocated size; network shares can hang or alias).
- **Concrete scenario:** User scans a SMB/FUSE mount; identity/allocated-size calls behave unexpectedly or block, or umount races mid-scan. Cleanup provider root lands on a filesystem where handle-relative no-follow deletion is unavailable; a fallback path-based deletion is used, reintroducing TOCTOU. APFS clone-heavy directories overstate reclaimable space.
- **Recommended resolution:** Publish a per-platform capability/support matrix with filesystem classes; mark unsupported/low-confidence filesystems as scan-best-effort or cleanup-blocked; define timeouts/cancellation for network/FUSE operations; require capability tests per filesystem class before claiming support. Default P0 to local native filesystems on the chosen OS.
- **Product-owner approval:** Yes — support matrix scope.

#### M-03 — Exclusion, taxonomy, units, and default threshold rules are under-specified

- **Severity:** Medium
- **Affected:** [Storage Analyzer](../specifications/storage-management/storage-analyzer.md) SA-05, SA-13; SA-Q5–Q9; AC-SA-05, AC-SA-11.
- **Technical explanation:** File-type taxonomy/version behavior, default per-platform exclusions, persistence of user exclusions, and binary vs decimal unit conventions are open. The spec requires metadata-only categorization and reproducible scan metadata, but doesn't define the taxonomy or matching rules (compound extensions, case, hidden files, extensionless binaries). Default exclusions determine what “complete within scope” means and affect reproducibility.
- **Concrete scenario:** A scan excludes a default pseudo-filesystem on one OS but not another; a user compares results or re-scans after changing exclusions and sees unexplained differences. File types are classified inconsistently between analyzer and cleanup explanations. UI shows “GB” but computes GiB, eroding trust in sizes.
- **Recommended resolution:** Approve a versioned metadata-only taxonomy with explicit fallback bucket; publish default exclusion list per claimed OS and record versions in scan metadata; decide user exclusions are both per-scan and optionally saved presets; standardize raw bytes as canonical with a documented display convention (recommended IEC binary units labeled clearly); add golden fixtures for tricky extensions/paths.
- **Product-owner approval:** Yes — taxonomy, exclusion defaults, unit convention.

#### M-04 — Provider relocation, extensibility, and update governance remain open

- **Severity:** Medium
- **Affected:** [Cache Providers](../specifications/storage-management/cache-providers.md) §3.1, §6, CP-Q2, CP-Q7, CP-Q10; [ADR-0003](../decisions/ADR-0003-cache-provider-registry.md) Q1–Q3, Q5, Q6.
- **Technical explanation:** Honoring environment/config relocation introduces untrusted input parsing and validation beyond fixed default paths. User-added providers, remote signed rule bundles, and update cadence would change the trust model and maintenance burden. The current architecture correctly proposes compiled-in rules with no runtime loading, but the open questions leave room for scope creep unless explicitly deferred.
- **Concrete scenario:** A user sets `NPM_CONFIG_CACHE` or `UV_CACHE_DIR` to a directory containing project data; a provider trusting an unvalidated environment variable classifies it as cache and deletes it. Or a future runtime-loaded provider file is edited by malware to point at a protected path, bypassing compiled-in review assumptions.
- **Recommended resolution:** P0 supports only fixed default locations per verified provider; defer relocation to a reviewed schema with strict validation (canonical absolute path, user-owned, outside protected paths, no symlink/mount, allowed-root checks). Keep providers compiled-in; explicitly defer user-authored and remote-loaded providers to future dedicated security design; document provider review/version/refresh ownership and deprecation behavior now.
- **Product-owner approval:** Yes for extensibility/update direction; No for P0 restriction (recommended safety default).

#### M-05 — Low-disk-space behavior is unspecified

- **Severity:** Medium
- **Affected:** [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-Q13; [Cleanup Safety Policy](../security/cleanup-safety-policy.md) SP-Q6; SA-17; SC-10.
- **Technical explanation:** Cleanup is most needed on nearly full disks, yet previews, audit logs, scan history, and trash operations may require free space. Moving a large cache to trash does not free space immediately and may fail if trash needs copy/space on another volume; writing detailed audit records may fail when the disk is full. Behavior at low free space is undecided.
- **Concrete scenario:** Disk has 50 MB free; user confirms cleanup of a 5 GB cache with trash default. Trash move fails or fills the volume; audit write fails mid-operation after deletions; app behavior is undefined and user gets partial unrecorded cleanup.
- **Recommended resolution:** Preflight in preview/confirmation showing available space, recovery mechanism, and expected free space effect; keep audit records small and streamed, reserve a small metadata budget, and fail closed before first mutation if durable intent cannot be written; define behavior when trash unavailable/insufficient (skip or require explicit permanent removal). Ensure cleanup works on a nearly full volume when permanent removal does not need temporary copies.
- **Product-owner approval:** Yes — trash vs permanent and low-space UX.

#### M-06 — Privacy, logging, diagnostics, and other-user scan boundaries are undefined

- **Severity:** Medium
- **Affected:** [Cleanup Safety Policy](../security/cleanup-safety-policy.md) §8; [Storage Analyzer](../specifications/storage-management/storage-analyzer.md) SA-07 rule 6; PP-Q11, AR-Q10, PI-4; AC? UI privacy.
- **Technical explanation:** Scan/audit records reveal sensitive paths; logs/metrics must diagnose performance without leaking paths or contents; whether scanning can include other users' readable data or system dirs is open. Telemetry policy is undecided. No redaction or log-retention design exists.
- **Concrete scenario:** Debug logging dumps every scanned path at info level by default, leaking filenames to support bundles or shared logs. History exports include full home paths and usernames. A user scans `/` and collects metadata about other accounts' readable files.
- **Recommended resolution:** Define path-redaction/log-level policy, opt-in debug logs with warning/expiry, no telemetry in P0, private file permissions (0600/ACL), export confirmation warning about path disclosure, and explicit scan scope policy for other users/system directories (recommended scan only current user's accessible scope by default; allow explicit broader scope with privacy warning). Add tests that logs/audit/events never contain file contents or secrets.
- **Product-owner approval:** Yes — privacy/telemetry/scan scope policy.

#### M-07 — Application shell and non-storage module scope are not defined

- **Severity:** Medium
- **Affected:** [Feature Catalog](../product/feature-catalog.md) FC-1–FC-3, FC-7; [Storage Management Overview](../specifications/storage-management/overview.md) OV-6/OV-7; [Project Identity](../product/project-identity.md) PI-7; PP-Q10.
- **Technical explanation:** A first usable release needs an application shell, navigation, settings storage (including user-added protected paths), and possibly basic system info. The catalog does not approve which modules beyond M03/M04 are required, and automation interaction with confirmation is open. Leaving shell scope undefined risks either an unusable demo or accidental expansion into unrelated modules.
- **Concrete scenario:** Team builds storage backend only and has no settings surface for protected paths or license/telemetry preferences, or expands to system-health/services modules to make the app feel complete, delaying the safety-critical MVP and increasing review surface.
- **Recommended resolution:** Define minimal P0 shell: Wails app with Storage Analyzer and Smart Cleanup screens plus a minimal settings page for user-added protected paths, exclusions, and concurrency within bounds. Defer all other modules; explicitly state automation can never satisfy confirmation and any future automation touching cleanup requires new safety review.
- **Product-owner approval:** Yes — P0 shell/module scope.

#### M-08 — Verification plan lacks concrete platform race harnesses and benchmark fixtures

- **Severity:** Medium
- **Affected:** [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) AC-Q1/Q2/Q5; [Storage Module Architecture](../architecture/storage-module-architecture.md) §9; [Ubuntu Cleanup Reference Scenarios](../testing/ubuntu-cleanup-reference-scenarios.md) RF-Q2–Q4; AC-SA-14, AC-SC-16.
- **Technical explanation:** Criteria are behaviorally strong but several depend on “where claimed/platform-equivalent” and manual UI checks. There is no defined VM/CI test environment for mount/reparse/trash/permission tests, no deterministic race-injection harness for handle-based deletion, and no fixture-generation/benchmark-size plan beyond 1M entries. Memory and cancellation targets are provisional.
- **Concrete scenario:** Implementation passes unit tests with fake adapters and simple Linux fixtures, then fails on real bind mounts, Windows junctions, or macOS Unicode paths; race bugs remain untested because no injection seam exists at the exact validate/mutate boundary. Performance is estimated from one machine rather than measured reproducibly.
- **Recommended resolution:** Define platform VM test environments first (Linux KVM/VM with mount permissions; Windows VM for reparse points/ACLs; macOS runner/VM), deterministic fixture generators, race-injection hooks inside the platform primitive layer, and benchmark protocol with 100k/1M/5M fixtures, fixed hardware profiles, warm/cold cache, and recorded raw results. Mark evidence per release in a traceability record; require measured numbers before finalizing targets.
- **Product-owner approval:** Partly — test infrastructure budget/platform matrix; engineering design needed.

### Low-priority findings

#### L-01 — Open questions are duplicated across documents without a canonical cross-reference

- **Severity:** Low
- **Affected:** All docs containing Open Questions (133 question IDs across 15 documents, many asking the same thing under different IDs, e.g., protected-path override PP-Q1/SC-Q10/SP-Q1/ADR-0002 Q2; persistence SA-Q3/OV-2/OV-3/SC-Q2/AR-Q3/AC-Q3/SP-Q2/ADR-0001 Q3/ADR-0002 Q5).
- **Technical explanation:** Duplicate questions drift independently when one copy is answered or reworded. Readers cannot tell whether answering `SA-Q3` resolves `OV-2` and `AR-Q3`, or whether they are intentionally distinct.
- **Concrete scenario:** Product owner approves “scan history retained 30 days” against `SA-Q3`, while `SC-Q2`/`SP-Q2` still read “open”; implementers disagree on audit retention.
- **Recommended resolution:** Use the [Decision Register](decision-register.md) as the canonical index mapping each source question ID to one canonical Decision ID; when decisions are made, update all source docs to mark them resolved/cross-referenced or point open-question tables to the register. No need to delete source questions immediately.
- **Product-owner approval:** No — documentation maintenance.

#### L-02 — Package layout retains ambiguous/optional nodes

- **Severity:** Low
- **Affected:** [Storage Module Architecture](../architecture/storage-module-architecture.md) §5/§6, AR-Q1/Q2/Q11; [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) Q5.
- **Technical explanation:** `cleanup/rules` is shown “under review; likely removed,” and `classifier/protected` is described as optional/possibly removed, while `safety/policy` and `safety/validation` already own those responsibilities. Leaving both in a proposed tree invites duplicate policy logic or dependency confusion.
- **Concrete scenario:** Two implementations of protection/classification appear because both package names exist; architecture tests cannot enforce a single owner; contributors disagree on where provider rules or protection verdicts live.
- **Recommended resolution:** Before implementation, approve a final tree that removes `cleanup/rules` and folds protected-path verdicts into `safety/policy` (as AR-Q2 suggests), and decide interface ownership in a short contract note (consumer-owned interfaces with narrow shared port package if duplication becomes painful). State that persistence adapters/ports are added under a clearly owned package (e.g., `internal/persistence` or `internal/history`) rather than leaving storage wiring implicit in `app`.
- **Product-owner approval:** No — engineering/architecture decision.

#### L-03 — Status and ratification metadata are incomplete

- **Severity:** Low
- **Affected:** [README](../../README.md), all specification headers, all four ADRs (“Deciders: Project owner (TBD)”), [CONTRIBUTING](../../CONTRIBUTING.md).
- **Technical explanation:** Documents consistently say Draft/Proposed, which is good, but there is no single record of who approved what, when, or which spec revision a decision applies to. “Deciders: TBD” and mixed Draft/Proposed terms make it hard to determine whether a document was formally reviewed.
- **Concrete scenario:** After implementation starts, an engineer cites ADR-0002 as approved, but nobody can show whether the protected-path additions or provider exceptions were included in the approval; re-review scope is unclear.
- **Recommended resolution:** Adopt a lightweight decision log (the Decision Register can serve until a formal log exists) recording decision ID, owner, date, status, and affected document versions; add “Approved by/date” metadata when decisions are ratified. Distinguish Draft (authoring) from Proposed (ready for approval) consistently.
- **Product-owner approval:** No — documentation process.

#### L-04 — Provider catalogue lacks per-provider verification evidence fields

- **Severity:** Low
- **Affected:** [Cache Providers](../specifications/storage-management/cache-providers.md) §3/§4, CP-Q1, CP-Q10; AC-SC-01/AC-SC-16.
- **Technical explanation:** The provider definition contract includes `tests` and `sources`, but the seed catalogue table does not record verified OS/version ranges, evidence dates, tested leader/path variants, or review owner. The document says paths are candidates, which is honest, but implementation planning needs an evidence checklist per provider.
- **Concrete scenario:** A provider is enabled because its row is in the approved table, although only one Linux path was ever checked and Windows/macOS rows are stale. A tool update changes its cache layout and no one notices because refresh ownership/cadence is unassigned.
- **Recommended resolution:** Require a per-provider evidence table or definition fields (verified platforms, app version ranges, exact validated paths, negative fixtures, last verification date, owner, source links) before approval; keep unverified providers disabled by default. Add a review cadence/owner decision (CP-Q10).
- **Product-owner approval:** No for documentation structure; Yes for provider approvals.

---

## 5. Architecture Recommendations

These recommendations are ordered by safety impact and effort. Detailed decisions are in the [Decision Register](decision-register.md); exact proposed document amendments are in Appendix A.

1. **Make the safe-mutation contract mandatory, not aspirational.** Approve a platform primitive interface that performs validation and mutation through the same opened handles/dirfds, never follows links or reparse points, checks mount identity per directory, and refuses cleanup where unsupported. Treat residual TOCTOU as documented per-OS risk, not a hidden assumption. *(Addresses C-01.)*
2. **Define recursive cleanup and preview granularity precisely.** Decide whether provider cleanup previews a validated root with a declared content contract or an identity-bound entry manifest; specify handling of newly added, changed, unexpected, and preserved descendants; require per-entry revalidation at removal time. *(Addresses C-02.)*
3. **Publish normative per-platform protected-root resolution and catalogue.** Resolve known roots using OS APIs, canonicalize with platform rules, compare identities for ancestors, and mark platform support unverified until negative fixtures pass. *(Addresses C-03.)*
4. **Choose a concrete scan snapshot/result retention model.** Either persist a session-scoped bounded/indexed snapshot for directory details and pagination or narrow requirements to in-memory bounded views with explicit limits. Do not promise both arbitrary queryability and non-proportional memory. *(Addresses C-04.)*
5. **Resolve hard-link deduplication strategy with memory bounds.** Use partitioned on-disk identity tracking or declare a bounded exactness limit; never silently double-count or exceed the memory ceiling. *(Addresses H-01.)*
6. **Complete the Wails lifecycle/API contract.** Add confirmation issuance and authoritative active-status query commands; define exactly one terminal event per session including cancellation and shutdown; define idempotency keys, single-instance behavior, and graceful shutdown. *(Addresses H-02, H-03.)*
7. **Choose a simple durable audit design.** In-memory active previews/tokens; user-private append-only JSONL audit with checksums, file lock, durable operation-start record before mutation, startup reconciliation, retention/export policy, and corruption quarantine. Avoid a database dependency unless later justified. *(Addresses H-04.)*
8. **Restrict P0 providers and platforms.** Linux-first single verified platform; simple user-owned providers (`npm-cache`, `uv-cache`, `composer-cache`, `mise-cache`); no elevation; defer browser/IDE providers, trash integration, custom providers, remote updates, and system caches. *(Addresses H-05, H-06, M-01, M-04.)*
9. **Decide identity/governance prerequisites.** License, governance/CoC, telemetry (recommend none in P0), localization (English-only P0 with externalized strings), signing/packaging before release. *(Addresses H-07.)*
10. **Specify measurement and reporting.** Define per-item attributable bytes vs volume delta, hard-link/clone/trash handling, tolerance, and label rules; add tests. *(Addresses H-08.)*
11. **Keep the package architecture, but clean boundaries.** `internal/app` is the right composition boundary and Wails independence is well conceived. Remove `cleanup/rules` and merge `classifier/protected` into `safety/policy`; add an explicit persistence port/adapter owned at the app composition boundary; keep platform packages leaf-level; enforce dependency rules with architecture tests. *(Addresses L-02 and AR-Q1/Q2/Q3/Q4/Q11.)*
12. **Build verification infrastructure alongside the first adapter.** Platform VM fixtures, race-injection seams in mutation primitives, deterministic cache provider fixtures, and benchmark generator for 100k/1M/5M entries. No support or performance claim without recorded evidence. *(Addresses M-08 and Phase 4 performance review.)*

---

## 6. Security Assessment

### 6.1 Can the proposed cleanup architecture guarantee that an approved cleanup cannot escape its approved target scope?

**No — not as currently documented.** The documents state the right invariants, but they do not yet provide the mechanism that would justify a guarantee. The safety model depends on four things that are absent or optional:

1. **Atomic validation-plus-mutation through stable handles** on every claimed platform/filesystem (C-01). The current `SHOULD`/“where the platform supports” language permits a path-based implementation that re-checks and then deletes by path, leaving TOCTOU windows.
2. **Entry-level scope and identity semantics inside recursive provider roots** (C-02). Without an explicit descendant contract, a cleanup approved for a previewed cache root can remove entries created or changed after approval and has an undefined boundary against mounts/links/unexpected files.
3. **A complete, verified, per-platform protected-root and alias-resolution model** (C-03). Example path lists and unresolved platform semantics can miss protected categories or fail to recognize aliases.
4. **Atomic confirmation/session state and durable audit intent** (H-02, H-04). Without a single-use, backend-issued token consumed atomically under a lock and a durable pre-execution audit record, replay, double execution, or untracked partial cleanup remains possible.

Even after all four are implemented and pass adversarial tests on each claimed platform, **absolute safety cannot honestly be claimed**. Residual risks remain where the OS/filesystem does not expose an atomic primitive (for example races against a process with write access to an ancestor directory between opening and using handles, kernel/FUSE filesystem bugs, concurrent application writes, or local administrator tampering with audit logs). The defensible goal is: no unvalidated path or target can be mutated through GearGeeks' interfaces; races that can be closed by handle-relative operations are closed; races that cannot be closed are bounded, fail closed where possible, and are documented and tested per OS/filesystem. This review recommends that product/security copy never claim “impossible” or “absolute” safety.

**Conditional path to a defensible guarantee:** approve ADR-0002/ADR-0004 amendments requiring the mandatory safe-mutation contract; restrict the platform/filesystem support matrix to those where the contract is implemented and proven; implement the recursive descendant contract and per-entry revalidation; make protected-root resolution normative and tested per OS; add token/lock/durable-audit state machine; and prove all of it with adversarial race tests and a documented residual-risk statement.

### 6.2 Threat coverage assessment

| Threat class | Current design status | Assessment |
|--------------|-----------------------|------------|
| Arbitrary path deletion | Strong at spec level: provider-only candidates, backend IDs, no arbitrary path APIs, no shell deletion. | Good, provided backend validation is implemented as written and no future path-accepting convenience creeps in. |
| Symlink/junction/reparse substitution | Good rules; enforcement depends on C-01 primitives and C-03 resolver. | Not yet assured; handle-relative no-follow operations and per-entry checks are mandatory. |
| Bind-mount/mount alias escape | Rules exist (no crossing, no removing mounts, mount identity checks); platform resolution is open. | Requires Linux mountinfo/namespace testing, Windows volume mount handling, macOS APFS/firmlink testing. |
| TOCTOU between preview/confirmation/execution | Revalidation and skip-on-change required; residual race acknowledged. | Must be upgraded from “SHOULD use handles” to a mandatory contract; test at each boundary. |
| Hard-link abuse | Skip/flag unexpected link counts, honest freed-space accounting; dedupe memory open. | Needs explicit handling in provider walks and measurement; deleting a link can still remove a user's only named reference if link count changes concurrently. |
| Confirmation replay / double execution | Single-use token + idempotent operation required; handshake/atomicity/storage missing. | High risk until H-02/H-03/H-04 are resolved; add security tests for concurrent submission and restart. |
| Concurrent cleanup/preview overlap | One cleanup per overlapping scope required; global policy and lock lifetime open. | Needs reservation model across preview/dry-run/execute and single-instance lock. |
| Protected-path bypass via aliases/case/Unicode/short names | Policy requires canonical/identity matching; platform contract unverified. | Critical gap; publish and test normative resolver per platform. |
| Provider definition error | Compiled-in reviewed registry, preserve lists, fixtures; no providers validated yet. | Reduce P0 providers; require evidence fields and negative fixtures; account for app-version drift. |
| Application activity precondition race | Spec says revalidate app-closed; mechanism not defined. | Defer browser/IDE providers or implement platform activity detection with fail-closed checks. |
| Audit tampering/loss | Append-only interfaces, no contents/secrets; local storage integrity/durability open. | Choose durable design, file permissions, hash chain if required; document local-admin limits. |
| Elevation/helper abuse | No app-wide root, native consent, structured narrow requests, revalidation; helper/IPC not designed. | Exclude elevation from P0; future ADR with threat model needed. |
| Compromised renderer | Backend authority and no arbitrary path API; harm model open (SP-Q7). | Backend must remain safe by construction; avoid exposing debug/admin bypass commands to Wails; validate every input at boundary. |
| Misleading cleanup result | Estimates vs measured, trash caveats, partial labels required. | Implementation must define measurement algorithm/tolerance; UI tests required. |

### 6.3 Security recommendations beyond findings

- Add a **security test matrix** mapped directly to P-01–P-17 invariants with at least one automated negative test per invariant per claimed platform; treat any untested invariant as unimplemented.
- Add **crafted-request tests** that attempt to pass raw paths, preview IDs from other sessions, tokens from other selections, expired tokens, Tier 3 IDs, and protected paths through every command; assert no filesystem change.
- Add **crash/fault injection** around audit writes and token consumption to prove fail-closed and recovery behavior.
- Ensure release builds compile out any test/fixture override seam (RF-Q3) and that Wails-bound methods expose no path-taking deletion API, shell execution, or debug bypass.

---

## 7. Performance Assessment

### 7.1 Current targets versus evidence

**There are no measured results in the repository.** The only numeric targets are provisional acceptance criteria: peak memory growth ≤ 256 MiB over baseline for ≥ 1,000,000 entries (with 10× entries not producing proportional memory growth), and cancellation within ≤ 2 seconds on local storage. Concurrency default/range, fixture definitions, hardware baselines, CPU/I/O limits, and 5-million-entry behavior are not defined. The Ubuntu reference figures are explicitly design input from a manual session, not benchmarks.

### 7.2 Feasibility concerns

- **Bounded memory is only realistic if result retention is explicitly bounded.** C-04 shows the spec currently promises full queryability without the index/storage budget.
- **Hard-link identity tracking** (H-01) is the main unbounded state inside the scanner even for a streaming pipeline; it needs its own memory/I/O budget.
- **Error collection** can grow unbounded on permission-heavy trees if every errored path is retained; the spec says error lists are subject to privacy/retention but not bounded. Recommend storing bounded error samples plus counts, or spooling error paths to the snapshot store with a cap and reporting truncation.
- **Stalled event consumer:** Spec requires bounded queues and non-blocking aggregation; implementation must ensure progress events are coalesced and query state independent of delivery.
- **Large directories:** A single directory with millions of entries can exceed per-directory child buffers and event payload sizes; paging/streaming per directory should be specified and benchmarked.
- **Network/FUSE/slow storage:** high concurrency can cause thrashing and hangs; concurrency defaults should be lower on such filesystems, and cancellation must interrupt blocking syscalls where possible (some syscalls cannot be cancelled without platform-specific approaches; document latency).
- **CPU/I/O impact:** on-demand scans should not starve the desktop; recommend concurrency cap configurable within approved bounds and optional low-priority I/O hint where platform supports it (not required for P0).

### 7.3 Proposed benchmark protocol and targets (NOT measured)

The following is a **proposal for approval**, not a claim of achieved performance. Values should be ratified or recalibrated after a prototype on reference hardware.

**Fixtures (generated deterministically, outside user data):**

| Fixture | Content | Purpose |
|---------|---------|---------|
| F-100K | ~100,000 entries: ~10,000 directories, ~90,000 files, mix of small/medium files, ~1% hard links, sparse files, symlinks, 1% inaccessible entries | Minimum usability/baseline |
| F-1M | ~1,000,000 entries: ~100,000 directories, ~900,000 files, same feature mix | Required existing AC-SA-14 workload |
| F-5M | ~5,000,000 entries: ~500,000 directories, ~4,500,000 files, same feature mix | Scaling ceiling |
| F-LARGEDIR | Single directory with 250,000 and 1,000,000 direct entries | Directory enumeration/paging/event flow |
| F-PERM | Tree with 10,000 permission-denied files/dirs (~5–10%) interspersed | Error path overhead/partial reporting |
| F-HARDLINK | 1,000,000 entries with 50% multiply-linked | Memory-bounded dedupe |
| F-CANCEL | Same as F-1M on local SSD and a slow/network mount | Cancellation latency |

**Metrics and measurement rules:**

- **Platform matrix:** run on chosen P0 OS first; record CPU, RAM, storage type (NVMe SSD vs HDD), filesystem, kernel/OS version, Go version, default and min/max concurrency; warm-cache and cold-cache runs; 3 repetitions, report median and p95 or min–max.
- **Peak memory:** process peak RSS delta from post-initialization baseline; also record heap profile and max concurrent queues/goroutines/fds. Use `/proc/self/status`/`/usr/bin/time -v` on Linux; equivalent per OS later.
- **Wall time and throughput:** total scan completion time; entries/sec; separate phases (volume discovery, traversal, finalize, query latency). Report query latency for `GetScanResults`, directory details pages, large-file pages, file-type summary, treemap.
- **CPU:** UTC/wall CPU seconds and percentage of one core at default concurrency; record `-race` separately (not for performance targets).
- **Disk I/O:** bytes read/written and syscall counts (metadata syscalls per entry, estimated amplification) using kernel counters (`/proc/self/io`, `iostat`, or platform equivalents); measure on a dedicated volume to avoid noise.
- **Cancellation latency:** time from cancel call to terminal state and full worker/fd release on local SSD and slow/network storage; repeat 100 cancellations.
- **Progress/event behavior:** event rate capped (e.g., target 4–10 coalesced progress events/sec), no unbounded queue growth with a deliberately stalled consumer, one terminal event within 100 ms of finalize (proposed).
- **Hard-link/error costs:** compare F-1M vs F-HARDLINK and F-1M vs F-PERM to isolate overhead.

**Candidate acceptance targets to ratify after prototype (unmeasured):**

| Metric | Candidate target (proposed, unmeasured) |
|--------|------------------------------------------|
| Peak RSS delta F-100K | ≤ 128 MiB above baseline |
| Peak RSS delta F-1M | ≤ 256 MiB above baseline (existing provisional) |
| Peak RSS delta F-5M | ≤ 384 MiB above baseline and ≤ 1.5× F-1M (or non-proportional growth per existing AC-SA-14) |
| Cancellation latency local storage | ≤ 2 s to terminal state and resource release (existing provisional) |
| Cancellation latency slow/network storage | Measured and documented; target approved after prototype (no invented guarantee) |
| Event queue under stalled consumer | Bounded by configured capacity; no growth proportional to entries |
| Query latency (summary/file types) | ≤ 250 ms after scan finalize for F-1M; directory/large-file pages ≤ 250 ms per page (proposed; index design dependent) |
| CPU at default concurrency | Reported and reviewed; target ≤ 1.0 core average on SSD fixture (proposed) |
| Syscalls per entry | Reported; target approved after adapter prototype (no arbitrary figure) |

**Reporting rule:** publish raw benchmark artifacts (environment, fixture hash, command, metrics) with each release; label every number as **measured** or **proposed**. Never convert the Ubuntu reference observations into product performance claims.

---

## 8. Cross-Platform Assessment

No platform is verified today; all three are targets. Cross-platform capability is cleanly separated in ADR-0004, which is a strength, but the following platform-specific work is still unproven and should be treated as distinct implementation milestones.

### 8.1 What can be shared

- Domain scanner coordinator, worker pool, queues, backpressure, cancellation context, progress coalescing, aggregation math, top-K/treemap logic (given a result model), taxonomy, scan session state machine.
- Cleanup workflow/state machine, classification/tier rules, provider registry schema (excluding platform paths), preview/dry-run planning over abstract entries, confirmation/token logic, audit schema, measurement reporting structure.
- Safety policy decision logic (given platform-supplied canonical paths, identities, mount facts, reparse flags) and the mandatory mutation primitive *interface*.

### 8.2 What must be platform-specific

| Concern | Linux | Windows | macOS |
|---------|-------|---------|-------|
| Volume/mount discovery | `/proc/self/mountinfo` or equivalent, statfs, bind mounts, pseudo-FS filtering | Drive letters, volumes/mount-point folders, UNC/network, volume types, BitLocker/ReFS | APFS volume groups/containers, mounted volumes, `/System/Volumes/Data`, firmlinks |
| File identity | `stat` dev+inode; bind/overlay aliases | Volume serial + 128-bit file ID; reparse/junction handling; 8.3 short names | dev+inode; APFS clones share blocks; case-insensitive/Unicode normalization |
| Allocated size | `st_blocks`; sparse files; btrfs/xfs specifics | Allocation/compressed size APIs; sparse/compressed/NTFS | Allocation metadata; APFS clones/snapshots overstate freeable space |
| No-follow traversal/mutation | `openat`/`*at` with `O_NOFOLLOW`, `O_DIRECTORY`, handle-relative unlinkat/rmdir; mount checks per fd | `CreateFile` with `FILE_FLAG_OPEN_REPARSE_POINT`, `FILE_FLAG_BACKUP_SEMANTICS`, `GetFinalPathNameByHandle`, handle-based delete/rename, reparse tag checks; sharing/lock semantics | `openat`/`O_NOFOLLOW` available via POSIX, but APFS/Unicode/firmlink and alias nuances; sandbox/ACL behavior |
| Permissions | POSIX mode/uid/gid, ACLs, rootless capabilities | ACLs/owner, elevation/UAC (deferred), process locks | POSIX permissions + ACLs, Full Disk Access/TCC implications (not yet addressed) |
| Trash | freedesktop trash spec varies by desktop; cross-FS restrictions | Recycle Bin APIs, per-volume limits | Trash/Finder integration, volume limitations |
| Path canonicalization | Mostly case-sensitive per FS; bind-mount aliases | Case-insensitive, separators, long paths `\\?\`, UNC, reserved names | Usually case-insensitive, NFD decomposition vs other OSes, `/private` canonical path |

### 8.3 Gaps not covered by the current specs

- **macOS TCC/Full Disk Access:** scanning user data like `~/Library` or caches may trigger privacy permissions; behavior/UX not discussed.
- **Windows long paths/UNC/network drives and reparse tags:** open question (ADR-0004 Q7); test fixtures must cover junctions, symlinks, mount points, OneDrive placeholders, compressed/sparse files.
- **Linux snap/flatpak/btrfs subvolumes/overlayfs/FUSE:** mount identity and alias resolution are nontrivial; containerized test environments cannot validate all mount operations, so VM tests are needed.
- **WSL/containers:** cross-boundary filesystem behavior is unscoped; recommend excluding WSL/network/FUSE from P0 cleanup and marking scan limitations.
- **Platform support claims:** all docs say unverified, which is correct; the first release should name one verified OS and list others as unavailable/experimental with clear warnings.

---

## 9. Cache Provider Architecture Review

### 9.1 Assessment of the registry model

The compiled-in, reviewed, versioned provider registry is the right trust model for a small team: no runtime code loading, no remote rule updates, providers declarative and executor-controlled, no shell invocation, provider-owned preserve lists, and deterministic fixtures. Weaknesses: provider schema/format is undecided (ADR-0003 Q1), no provider has validation evidence, the definition contract lacks explicit `app_activity` capability semantics and evidence fields, and recursive operation semantics are under-specified (C-02). The seed catalog mixes simple download caches with profile-embedded browser/IDE caches requiring app-closed checks and protected-root exceptions; that complexity should be deferred out of P0.

### 9.2 Seed provider evaluation and first-release recommendation

| Provider | Complexity/risks | Recommendation |
|----------|------------------|----------------|
| `npm-cache` | Simple user-owned `_cacache`; must preserve config/`_logs`/`_npx`; no app-closed requirement (npm not running is not strictly required for parts, but concurrent writes can recreate entries; cleanup contract should tolerate/skip changed entries) | **P0 candidate** after path/ownership validation and contract tests; default paths only. |
| `uv-cache` | Simple cache dir; preserve virtualenvs/projects/config; relocation env var deferred | **P0 candidate** on verified OS. |
| `composer-cache` | Simple cache dir; legacy `~/.composer` caveat is important; preserve auth/config | **P0 candidate** with strict path validation rejecting `~/.composer` wholesale. |
| `mise-cache` | Simple cache dir; preserve installed toolchains/config | **P0 candidate** on verified OS. |
| `aws-cli-cache` | Narrow exception inside protected `~/.aws`; must preserve credentials/config/SSO token caches | **P1** after protected-path exception validation and negative fixtures. |
| `tracker-cache` | Linux-only; re-indexing CPU/I/O cost; cache vs data directories need version verification | **P1** (Linux) after distro/version validation. |
| `chrome-http-crx-cache` | Profile-embedded on Windows; multi-profile discovery; app-closed precondition/locking; narrow cache exceptions | **P1/P2** after app-activity capability and platform profile rules exist. |
| `vscode-cache` | Profile/application-data embedded; app-closed precondition; preserve settings/extensions/workspace storage | **P1/P2** after app-activity capability and exact cache layout validation. |
| `jetbrains-cache` | Tier 2 Review Required; per-product/version layouts vary; IDE closed; re-index cost; preserve settings/plugins/plugins data | **P2 / defer** until Tier 1 vs Tier 2 decision (CP-Q4) and per-product validation; not P0. |

### 9.3 Provider architecture recommendations

- Require each provider definition to declare **platforms, executable only when verified**, app-activity requirements, recovery method, exact allowed roots, preserve list, cleanup operation semantics (root-contents vs explicit entries), hard-link/symlink/unexpected-entry rules, version range, and verification evidence.
- Add a **capability interface for application activity** (process/lock detection with explicit “unknown” results that fail closed) if browser/IDE providers are pursued.
- Keep provider discovery read-only and metadata-only; forbid reading arbitrary config contents unless explicitly declared and validated.
- Define failure behavior per item: provider validation errors block that candidate; unexpected layout inside cache root skips/halts according to policy; unknown cache-like directories remain Unknown (never executable).
- Decide update governance: compiled-in providers change only with app releases; store evidence/version in audit records so old cleanups can be interpreted.
- Defer user-added providers, remote rule bundles, and tool-invoked cleanup (SC-Q9, ADR-0002 Q8) to separate security designs.

---

## 10. Go Package Architecture Review

### 10.1 Assessment

The proposed layout is mostly well designed:

- **Dependency direction is sound:** platform packages are leaves; domain packages depend on consumer-owned interfaces; `internal/app` is the only composition root and the only place importing Wails; frontend never touches filesystem directly.
- **`internal/app` is the right composition boundary.** Keeping Wails bindings, command validation, session registry, event throttling, persistence wiring, and dependency injection in one composition layer keeps domain packages Wails-independent and testable. No change recommended.
- **Executor as sole mutation path** with planner/providers declarative and mutation sink injected is the right shape; dry-run via simulating sink is testable.
- **Audit as a near-leaf port** is appropriate; the writer implementation belongs at the composition boundary/platform adapter.

Issues requiring resolution (L-02 and related decisions):

1. **Remove duplicate policy nodes:** `cleanup/rules` should be removed; `classifier/protected` should fold into `safety/policy`. One owner for protected-path/classification policy avoids drift.
2. **Define interface contracts and error taxonomy early:** `AR-Q4` must produce concrete Go interfaces for filesystem queries, identity, mount facts, safe mutation, trash capability, app activity, audit sink, stroke limits; error categories should be typed and map to UI/audit.
3. **Persistence port ownership:** The current tree has no persistence package, while `internal/app` is said to own persistence wiring. Add an explicit `internal/persistence` (or `internal/history`) package with narrow ports for audit append/read, scan-history summary, and single-instance lock; SQLite/JSONL implementation details stay behind it. `app` wires it; domain consumes ports.
4. **Platform capability contracts:** Decide between a tiny shared `platform` contract package vs consumer-owned interfaces (AR-Q11/ADR4 Q5). Recommendation: consumer-owned interfaces where only one consumer exists; a small shared `platform/contract` for the mandatory safe-mutation/handle interface and common identity/mount facts needed by both scanner and safety validation, with contract tests. Avoid a god-interface `Filesystem`; split by capability (read metadata, traverse, mutate, mount facts, recovery, app activity).
5. **Package-level safety invariants:** Enforce with architecture/static tests: no import of `os.RemoveAll`/`exec.Command`/shell in cleanup/executor or providers; no Wails import outside `app`; platform packages import no domain packages; only executor depends on the real mutation sink; dry-run target uses simulating sink.
6. **Provider schema:** `cleanup/providers` needs a concrete, test-friendly data model (pure Go structs vs embedded declarative files) and deterministic fixture IDs before implementation.
7. **Internal vs public SDK:** Recommend keeping everything under `internal/` for P0 (`AR-Q13`); exposing a public SDK now multiplies compatibility/support obligations. Revisit only with a concrete external consumer.

### 10.2 Error handling and concurrency boundaries

- Use typed sentinel/category errors with wrapping, mapping platform errors to normalized classes (permission denied, not found/vanished, I/O, unsupported, changed-since-preview, blocked, cancelled, store failure, elevation required/denied) as architecture §7.3 proposes. Avoid string matching.
- Concurrency ownership: one scan coordinator owns scheduling/state; its workers own no shared mutable maps without synchronization; aggregators are single-writer or synchronized; session registry serializes lifecycle transitions; executor serializes mutation per target and globally by policy. Race tests (`-race`) are mandatory.
- Do not let context cancellation be conflated with errors: cancellation is a distinct terminal state in both scan and cleanup, and partial results are retained.

---

## 11. Wails and Frontend Integration Review

### 11.1 Sufficiency of commands and events

The 13 proposed commands and 7 events are a reasonable conceptual vocabulary but **not sufficient as-is**. Required additions/definitions:

- **Confirmation issuance command** (or server-side confirmation handle): missing entirely (H-02).
- **Authoritative status queries:** add `GetScanStatus(scanId)` and `GetCleanupStatus(cleanupId)` (or make results commands return active state) so reload/reconnect never depends on events (H-03).
- **Preview/dry-run lifecycle:** define whether previews/dry-runs are stateful sessions with queryable state, when they expire, how selection changes invalidate them, and how failures are returned. `GenerateCleanupPreview` selection input should reference candidate IDs from `DiscoverCaches`; clarify the flow so backend state, not UI lists, drives binding.
- **Cancellation terminal event:** define exactly one terminal event per cleanup and scan. Recommended: `cleanup:completed` carries `outcome` including `cancelled`, and `cleanup:error` only for failed/pre-execution errors; never both. Or add distinct `cleanup:cancelled` but guarantee exactly one terminal event. Update event table and UI state machine.
- **Duplicate requests / idempotency:** define idempotency keys or operation IDs for scan start/cleanup execute; duplicate execute returns existing operation result or rejection, never re-executes (AC-SC-15).
- **Backend validation:** every Wails-bound method validates IDs, session ownership, enum values, numeric bounds (concurrency), pagination limits, and string lengths; never accept paths for deletion; never trust frontend-computed classification/estimates.
- **Frontend disconnect/reload:** events are advisory; UI on mount queries active sessions/results. Include sequence numbers in event envelopes and allow UI to detect gaps (already proposed). Ensure active sessions survive UI reload (same app process) and shutdown behavior is explicit.
- **Application shutdown:** define Wails `OnShutdown`/lifecycle hook that cancels active scan safely and coordinates cleanup shutdown per H-03 (no silent process kill mid-audit).
- **Multiple simultaneous scans/previews:** define policy; recommended P0: one active scan and one active cleanup per app instance, multiple previews allowed read-only but execution serialized and target-reserved.
- **UI responsiveness:** scanning/cleanup run off the Wails main thread; event emission is throttled/coalesced; paginated queries have bounded page sizes; long result lists must not be sent in one event. The documents already intend this; add explicit page-size/size limits to API contracts.
- **Wails v3 version:** AR-Q8/OV-6 must be resolved with a spike validating current Wails v3 API/bindings, service naming, event API, context handling, and packaging on the P0 OS. Until then, treat command names as product vocabulary, not binding signatures.

### 11.2 Frontend architecture recommendations

- Model UI as explicit state machines driven by authoritative queries and event notifications; never treat a progress event as proof of completion or as authorization.
- The confirmation screen must derive all displayed items, paths, estimates, warnings, and recovery info from backend preview/dry-run responses; do not allow editing paths. Selection changes trigger new preview/dry-run/confirmation.
- Display partial/cancelled/error states prominently, including inaccessible/lower-bound labels and estimate caveats. Do not show delete affordances in analyzer results.
- Implement privacy-aware text (no secrets in toasts/logs; truncation/expand for long paths; exported files warning). Externalize strings early if localization is likely (PI-5).
- Accessibility checks (AC-Q5) should be part of UI acceptance: keyboard navigation of confirmation, screen-reader labels for destructive actions, focus management, color-independent warning semantics.

---

## 12. Persistence and Audit Review

### 12.1 Distinguish ordinary history from security-critical audit

- **Ordinary scan history:** low-risk summaries (scan ID, scope, options, timestamps, completeness, counts) for user convenience. Full scan snapshots may be large and sensitive; default P0 recommendation: keep detailed scan results only in memory for the active session (or a temp session store with automatic cleanup), persist only summaries. If full snapshots persist, define size cap, privacy, retention, and encryption/ACL.
- **Cleanup audit records:** security-critical accountability records for every started execution. Must be durable, append-only via application interfaces, complete for partial/failed/cancelled operations, free of contents/secrets, with per-item outcomes and measurement basis.

### 12.2 Recommended practical approach (no new database dependency in P0)

1. **Active session state (previews, dry-run results, tokens, locks):** in-memory in `internal/app`/session registry; invalidated on app exit. This is safer than persisting tokens and avoids replay after restart. If crash recovery needs notify user of interrupted cleanup, the durable audit start record enables startup reconciliation.
2. **Audit storage:** user-private directory resolved via OS standard config/data dirs; append-only JSON Lines records with a small envelope: schema version, record type (`operation_started`, `item_outcome`, `operation_completed`, etc.), operation ID, timestamp, payload, checksum (e.g., SHA-256 of previous hash + this record for optional tamper-evident chain). Enforce owner-only permissions (0600 on Unix; restricted ACL on Windows). Serialize appends with an exclusive OS file lock and in-process mutex; write each record as one atomic append with `fsync` at safety-critical points: `operation_started` must be durably flushed before the first mutation; final/per-item outcome flushed promptly; on write failure surface error and stop/fail per policy.
3. **Corruption handling:** on startup or read, validate framing/checksum; truncate/ignore only an incomplete trailing record after a crash while surfacing a warning and attempt reconciliation; quarantine corrupt middle records and report history damage rather than silently dropping; never modify prior valid records.
4. **Single-instance / locking:** use a process-level single-instance lock (file lock or local socket) with clear user feedback if another instance is running; never allow two instances to mutate cleanup targets or append to audit simultaneously. Within the app, hold per-target reservations from confirmation through execution and a global cleanup lock per P0 policy.
5. **Retention and privacy:** configurable retention (count/age/size) with explicit user control; clearing history removes records only under user action, never filesystem data; export requires explicit action and warns paths may be sensitive; no file contents or secrets ever stored; default path redaction in logs.
6. **Schema migrations:** every record has schema version; migration on read or forward-compatible additive fields; keep old records readable and never rewrite audit records silently (migration may be view-level). If schema evolves incompatibly, archive old file rather than mutate records.
7. **Low-disk safety:** small records; preflight check for ability to append audit start before mutation; if unavailable, fail closed (proposed) unless product owner approves a different policy; trash should not be required for cleanup to succeed.
8. **When to introduce a database:** only if history volume, query complexity, or transactional needs exceed JSONL/append-file handling; embedded SQLite (pure-Go or reviewed driver) could then be justified behind the persistence port, but it is not needed for P0 and adds migration/locking/review burden.

### 12.3 Audit completeness mapping

Ensure audit records capture: operation/preview/dry-run/scan IDs, app/policy/provider versions, platform summary (minimal), confirmed items with paths/provider/tier/estimate, dry-run summary presented before confirmation, revalidation outcomes/skips, per-item final outcomes and errors, elevation used (none), recovery disposition, estimated vs measured reclaimed space and basis, confirmation metadata (non-secret binding), start/end timestamps, and interrupted/cancelled status. If refused confirmation attempts are logged (SP-Q8), store minimal metadata separately from execution audit to avoid noise/privacy issues.

---

## 13. Product and Scope Assessment

### 13.1 Realistic P0 scope

The current implicit first-release scope (full analyzer + nine providers + cleanup + trash + elevation + three OS + persistence/audit) is too large for a small team to implement safely. Recommended classification:

| Area | P0 — first usable release | P1 — follow-up | P2 — future |
|------|---------------------------|----------------|-------------|
| Platform | **One verified OS (recommended Linux)**; other OSes show unsupported/unavailable | Second OS with full adapter contract tests | Third OS after its own sign-off |
| Analyzer | Volume discovery/usage; scoped scan; directory summary/details (chosen result model); large files (top-K/paged with explicit semantics); file-type distribution; bounded treemap; permission/I/O error reporting + partial labels; progress/cancellation; summary scan history | Full persisted scan snapshots/export; richer visualizations; network/FUSE awareness | Advanced search/content indexing (separate module) |
| Cleanup workflow | Provider discovery/classification; preview; dry run; confirmation; revalidation; safe execution; measurement; audit; cancellation; single active cleanup | Trash/recovery integration; export/history filters; non-overlapping concurrent cleanups | Restore from trash; automation |
| Providers | Verified simple subset: npm, uv, Composer, mise (default paths only) | aws-cli-cache, tracker-cache (Linux), vscode-cache, chrome-http-crx-cache after activity/exception validation | JetBrains, other tools, system caches (requires elevation design), user-defined providers |
| Safety/platform | Mandatory mutation primitive for chosen OS; normative protected-root resolver; no elevation; no shell; no arbitrary paths | Per-OS mutation contract expansion; app-activity capability; trash capability | Elevated helper (separate ADR), remote provider bundles |
| Persistence | In-memory active sessions + durable JSONL audit + summary history; single-instance lock | Full snapshot storage if demanded; retention UI/export | Database if justified |
| UI | Minimal Wails/React shell: Analyzer, Cleanup workflow, Settings (user protected paths/exclusions/concurrency) | Localization, accessibility polish, richer UX | Additional modules (M01/M02/etc.) |

### 13.2 Defer explicitly

- Trash/recovery implementation (unless owner selects it instead of permanent cache cleanup; even then only one OS mechanism) — keep honest “irreversible” warnings in P0.
- Elevation and privileged helper.
- Browser and IDE cache providers (Chrome, VS Code, JetBrains) until app-activity detection and profile/path validation exist.
- Windows and macOS support until each has adapter tests, VM infrastructure, and a verified platform matrix.
- User-added providers, remote updates, tool-invoked cleanup, system package caches, scan result full persistence by default, localization beyond English, telemetry.
- Multi-platform “cross-platform” marketing/support claims until verified.

### 13.3 Scope guardrails

- Do not add modules or providers to satisfy perceived completeness; every addition needs a safety proposal and tests.
- Do not let UI convenience weaken gates (no one-click pre-selected Tier 1 execution; selection changes always regenerate preview/dry run/confirmation).
- Do not implement any arbitrary-path deletion feature under the analyzer; keep it out of scope as specified.

---

## 14. Proposed Specification and ADR Changes (Not Applied)

Per review change control, the following exact amendments are proposed for the product owner/engineering to apply later. Line/heading references match the reviewed documents.

### A-01 — Mandatory safe mutation contract (Cleanup Safety Policy P-06/P-07, Smart Cleanup SC-07/SC-08, ADR-0002, ADR-0004)

Replace ambiguous optional language:

- In [Cleanup Safety Policy](../security/cleanup-safety-policy.md) P-07 bullet: replace “Where the platform offers handle-relative/no-follow filesystem primitives, the executor **SHOULD** use them to minimize TOCTOU exposure between validation and mutation.” with: “The executor **MUST** perform validation and mutation through the platform safe-mutation primitive contract: the target root is opened with no-follow semantics; path, identity, mount, and protection checks are performed on the opened handle; descendants are enumerated and removed relative to opened directory handles; every child's type, identity, and mount boundary is checked immediately before removal; symbolic links, reparse points, and mount points are never traversed or removed as contents; and the operation fails closed if any check cannot be performed. Platforms or filesystems that cannot implement this contract **MUST NOT** be enabled for cleanup.”
- Add to [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) SC-07 after rule 4: “Rule 5 — The executor **MUST** use the safe-mutation primitive contract defined in the Cleanup Safety Policy. Path-string validation followed by path-string mutation is prohibited. Residual OS/filesystem TOCTOU exposure is documented per platform in ADR-0004 and covered by adversarial tests.”
- Add to ADR-0004 “Rules”: “Rule 10 — Cleanup capability requires a tested safe-mutation primitive implementing handle-relative no-follow validation, enumeration, and deletion. A platform adapter without this primitive reports cleanup unsupported; scanners may still offer read-only capability if separately verified.”
- Add to [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) AC-SC-06/AC-SC-08 verification: adversarial TOCTOU race tests that swap target and ancestor with symlink/junction/mount between every validate/mutate step and assert no outside mutation.

### A-02 — Recursive descendant contract (Smart Cleanup SC-04/SC-06/SC-07/SC-08, Cache Providers §3.2)

Add to SC-04: “A provider cleanup operation **MUST** declare whether its preview binds (a) a fixed list of entries with identities, or (b) the validated cache root plus a content contract covering entries matching the provider's declared cache layout. For (b), the preview and confirmation **MUST** state that current contents of the validated root will be removed and identify preserved subpaths; execution **MUST** skip any entry that is newly created or changed since preview unless the provider contract explicitly permits deleting ephemeral cache entries, and **MUST** skip any entry not matching the provider's expected cache structure. Per-entry type/identity/no-follow/mount revalidation **MUST** occur immediately before removal within the handle-relative walk.” Add corresponding tests to AC-SC-06 (new file appears after preview; preserved path inside root; unexpected file type; mount inserted inside root).

### A-03 — Normative platform protected-root resolution (Protected Paths §3/§4, P-02, ADR-0004)

Add to Protected Paths §3: “Each platform adapter **MUST** provide a tested protected-root resolver that obtains platform data/application roots from authoritative OS APIs or validated configuration, canonicalizes them under real platform name semantics, and returns the resolved paths plus file identities for roots and ancestors. The minimum protected catalogue for a claimed platform **MUST** be normative and verified by negative tests before release; example paths in this document become normative only through that platform approval. The safety layer **MUST** fail closed when resolver data is incomplete or a protected root cannot be read/identified.” Replace “proposed extensions” for claimed platforms with a per-platform normative table in a future revision.

### A-04 — Scan result retention/index contract (Storage Analyzer SA-03/SA-04/SA-19/SA-20, AC-SA-03/04/14)

Choose one option and encode it:
- Option 1 (disk snapshot): Replace SA-19 rule 1 with an explicit bounded-memory + bounded-disk snapshot requirement: “The scanner **MUST NOT** hold the complete tree in memory. It **MAY** maintain a session-scoped on-disk snapshot/index for queryable directory details and paginated results under a documented size budget and cleanup lifecycle; in-memory structures remain bounded.” Clarify SA-03 rule 6 and SA-04 pagination semantics against the snapshot.
- Option 2 (bounded memory only): Amend SA-03 rule 6/SA-04 to state explicit caps and query limitations: results above cap are reported as truncated with counts; directory details for paths not retained return an explicit unavailable/no-longer-in-session response rather than re-walking. Revise AC-SA-03/04 accordingly.
- In either case, define error-list capping/spooling and stable ordering/pagination keys.

### A-05 — Hard-link identity strategy (Storage Analyzer SA-09/SA-19, AC-SA-08/14)

Add: “Hard-link identity tracking **MUST** either use a bounded/partitioned on-disk strategy with documented resource limits or enforce an explicit configured cap; if the cap is reached, the scan **MUST** mark hard-link deduplication incomplete/unavailable for affected totals rather than double-count or omit the limitation. Attribution order **MUST** be deterministic under concurrent traversal.” Define numerical limits after prototype benchmarking (SA-Q4/SA-Q11).

### A-06 — Wails API and lifecycle additions (Storage Module Architecture §8)

Add commands: `IssueCleanupConfirmation` (or define server-side confirmation handle returned only after explicit confirmation action and atomic consume), `GetScanStatus`, `GetCleanupStatus` (or extend results queries to cover active state). Define terminal events: exactly one of `storage:scan:completed`/`storage:scan:error` per scan; exactly one of `cleanup:completed` (with outcome enum including `cancelled`) or `cleanup:error` per cleanup; state shutdown behavior; define idempotency key for ExecuteCleanup; define bounded page sizes and session expiry. Update AC-SC-05/AC-SC-12/AC-SC-15.

### A-07 — Persistence and audit requirements (Smart Cleanup SC-10, P-12, SA-17, AC-SC-11)

Add normative clauses: durable `operation_started` record flushed before first mutation; atomic append under process lock; checksum/framing and corruption reporting; startup reconciliation of interrupted operations; single-instance lock; retention/export policy; user-private permissions; no database dependency required; active tokens/previews invalidated on restart. Update AC-SC-11/AC-Q3/AC-Q6 and SC-Q2/Q3/Q7.

### A-08 — Elevation scope and P0 platform/provider scope (SC-13, OV-1/OV-5, CP-Q3, ADR-0004)

Amend SC-13/AC-SC-13 to state that if the first delivery includes no elevated operations (recommended), tests verify no elevation prompt exists and no privileged helper is built; remove any implication that an elevated helper must be implemented for P0. Amend overview/acceptance to record the approved P0 OS and provider subset; mark unverified platforms/providers explicitly unavailable.

### A-09 — Measurement method (Smart Cleanup SC-09, AC-SC-10, AC-Q4)

Add an algorithm subsection specifying per-item attributable bytes vs volume free-space delta, handling of hard links/clones/trash/concurrent activity, tolerance (owner-approved number), and UI/API labeling. Add deterministic tests for hard-link, sparse, trash, and simulated activity cases.

### A-10 — Acceptance criteria coverage adjustments

Once above decisions are made: revise AC-SA-03/04/14 for the chosen snapshot model and hardlink caps; add AC-SC tests for confirmation issuance/consume atomicity, recursive new-entry/preserved-entry behavior, handle-relative race injection, audit crash/fail-closed behavior, single-instance locking, and platform protected-root resolver negative tests; align provisional targets with [Section 7](#73-proposed-benchmark-protocol-and-targets-not-measured) once measured.

---

## 15. Verification of This Review

- All 19 original repository files were read before producing this review; no existing file was modified.
- Relative link, requirement-ID, acceptance-coverage, and table-shape checks were run on the repository and on the three new review documents.
- No code, scaffolding, dependencies, commits, or pushes were created.
- The review intentionally does not assert measured performance, platform verification, or approval status that does not exist.

