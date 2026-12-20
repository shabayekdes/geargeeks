# ADR-0002: Cleanup Safety Model

- **Status:** Proposed — owner decisions recorded; safety contracts, tests, and formal ratification pending
- **Date:** 2026-12-20
- **Deciders:** Project owner (decision log 2026-12-21); engineering/security ratification pending
- **Related:** [Cleanup Safety Policy](../security/cleanup-safety-policy.md) · [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md) · [Protected Paths](../specifications/storage-management/protected-paths.md) · [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) · [ADR-0003](ADR-0003-cache-provider-registry.md)

## Context

Cleanup is the most dangerous capability in GearGeeks. The product principles require rootless-first operation, safety-first behavior, transparent actions, no arbitrary file deletion, no generic recursive deletion, no shell deletion commands, no following symlinks during cleanup, target revalidation before operations, and audit records for every cleanup.

The real-world Ubuntu reference cleanup demonstrated why size- and name-based heuristics are unacceptable:

- Large directories (`~/.local`, `~/dev`, browser profiles, JetBrains user data) contained valuable, costly-to-recreate data and were preserved.
- Only specific, provider-defined caches (npm, uv, Composer, mise, AWS CLI cache, Tracker, Chrome HTTP/CRX cache, VS Code, JetBrains caches) were cleaned.
- Live PostgreSQL/MySQL databases, Docker volumes and container data, Podman storage, Lerd storage, swapfile, and sensitive user data were protected.
- About 7.35 GB (7,347 MB) was recovered from a nearly full root filesystem; naive cleanup could have destroyed far more value than it recovered.

GearGeeks needs a cleanup model that lets users reclaim known cache space without ever becoming a weapon against their own data. This ADR records the proposed safety model; the normative details live in the [Cleanup Safety Policy](../security/cleanup-safety-policy.md) and [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md).

## Decision Drivers

1. **No data loss for protected or user-authored data** — safety beats convenience in every trade-off.
2. **No arbitrary deletion primitive** — even a well-intentioned UI must not have a backend path for deleting whatever the user points at.
3. **Explicit, informed consent** — users must understand paths, estimates, consequences, and recovery before execution.
4. **Resistance to races and filesystem aliasing** — a preview can go stale or a path can be swapped; execution must not trust prior checks.
5. **Least privilege** — rootless app, no mandatory privileged daemon, on-demand narrowly scoped native elevation only.
6. **Auditability** — every mutating cleanup is accounted for.
7. **Testability** — safety gates must be enforceable and provable with deterministic tests.

## Considered Options

### Option A — Path blocklist plus generic recursive delete (rejected)

Maintain a list of protected directories and let cleanup delete any other selected path recursively (perhaps with confirmation), using OS deletion calls or shell commands.

**Why rejected:** This is exactly the dangerous cleaner pattern GearGeeks exists to replace. Blocklists are incomplete and bypassable through aliases/symlinks/mounts/races; a generic recursive delete over an arbitrary path cannot distinguish a project's build files from its sources; one bug or crafted request causes irreversible data loss. It violates the "no arbitrary file deletion" principle.

### Option B — User-selected arbitrary paths with strong confirmations (rejected for first delivery)

Allow users to pick any file/directory from the analyzer and delete it after warnings and confirmation.

**Why rejected for this scope:** A general-purpose file manager deletion flow may be a legitimate separate product feature someday, but it is not Smart Cleanup. It conflicts with "no arbitrary file deletion" and would make the safety model depend on the user correctly interpreting risk for every file. The analyzer is explicitly not permission to delete. Any future arbitrary-deletion feature would require its own approved security model and is out of scope.

### Option C — Provider-scoped candidates, four-tier classification, and a gated backend pipeline (proposed)

Only reviewed cache providers can produce candidates. Candidates receive a four-way classification (Tier 1 Known Safe Cache, Tier 2 Review Required, Tier 3 Protected/Sensitive, Unknown). Cleanup runs through backend-enforced stages: discovery, classification, estimation, preview, dry run, explicit confirmation, per-item revalidation, guarded execution through a single executor, measurement, and append-only audit. Protected paths are absolute; Tier 1 still requires explicit approval; unknown/name-only caches are never executable; no shell deletion; no symlink following; elevation is narrow and on-demand.

**Strengths:** matches the product principles and reference lessons directly; concentrates mutation in one auditable component; testable via fixtures and mutation-sink simulation; allows a clean UX that explains what is known and what is uncertain. **Costs:** more workflow steps and UI design; slower to add providers; needs robust state/persistence for previews and tokens; some large cleanup tasks need honest "estimate vs measured" reporting.

### Option D — Delegate cleanup to each application's own cache-clean command (rejected for first delivery)

For tools that offer a cache-clean command (npm, uv, Composer, etc.), invoke the tool with its clean command instead of removing files directly.

**Why rejected for the first delivery:** Invoking external tools introduces process execution, binary discovery/trust, argument handling, output parsing, different privilege scopes, concurrent-use hazards, and inconsistent behavior across versions/platforms. It can also remove more or different data than the provider declares, making previews and protection guarantees hard to enforce. Direct, validated, no-follow filesystem operations over provider-declared cache directories are more controllable. A future provider mechanism for tool-invoked cleanup would require a separate design and security review; it must not bypass the safety gates.

## Proposed Decision

Adopt **Option C**: provider-scoped, tiered, backend-enforced cleanup. The model consists of these linked decisions:

### 1. Candidates come only from reviewed providers

There is no arbitrary-path deletion API. Providers (see [ADR-0003](ADR-0003-cache-provider-registry.md)) define allowed cache locations, validators, preserved subpaths, preconditions, tier, and allowed cleaning operation. Discovery and selection flow use backend-generated item IDs; preview/dry-run/execution requests cannot introduce paths. The frontend is untrusted for safety enforcement.

### 2. Four-way classification with restrictive precedence

- **Tier 1 — Known Safe Cache:** only a reviewed provider can grant Tier 1; still requires explicit user approval.
- **Tier 2 — Review Required:** eligible only with per-item review and explicit approval; never auto-selected.
- **Tier 3 — Protected/Sensitive:** never a cleanup candidate or executable; enforced server-side. Includes system directories, databases, Docker volumes/container data, Podman/Lerd storage, development projects, browser profiles (except narrow approved cache exceptions), swapfile, and sensitive data.
- **Unknown:** never executable; includes directories merely named `cache`.

The effective tier is the most restrictive of provider tier, protected-path/policy checks, and runtime validation. Checks fail closed.

### 3. Backend-owned safety pipeline with distinct gates

The ten stages are mandatory and distinct: discover → classify → estimate → preview → dry run → explicit confirmation → revalidation → execute → measure actual reclaimed space → write audit history. Preview, dry run, and confirmation are backend-state operations with identifiers, expiry, item identities, and version binding. Dry run and execution share validation/planning but inject different mutation sinks: a simulating sink that must make no filesystem changes, and the real executor sink.

### 4. Explicit confirmation is always required and bound

Even Tier 1 requires affirmative user confirmation after preview and dry run. Confirmation is represented to the backend by a single-use, expiring token/attestation bound to the preview and exact dry-run-verified selection. Changing selection invalidates it; replay or double execution is prevented.

### 5. Revalidation immediately before every destructive action

The executor and any elevated context revalidate path canonicalization, no symlink/reparse ancestors or targets, protected-path status, file identity, file type, mount layout, provider preconditions, and expected metadata immediately before each item's mutation. Targets that changed since preview are skipped and reported/audited. Platforms with handle-relative operations should use them to reduce TOCTOU windows.

### 6. Single guarded executor; no generic recursion, no shell, no link following

The executor is the only component allowed to mutate files. It performs only provider-defined bounded operations via platform primitives; never shells out to deletion commands; never follows symlinks/reparse points; never crosses mount boundaries or removes mount points/filesystem roots; preserves unowned/unexpected entries; reports permission/io errors; halts on unexpected state. Recovery moves (OS trash) occur through the executor using recovery capability adapters where approved.

### 7. Protected paths are absolute and identity-aware

Minimum protected categories are enforced in the backend, evaluated with canonical paths and file identities to catch aliases, case variants, `..`, bind mounts, and symlinks, and include both "target inside protected" and "target is an ancestor of protected" blocks. They cannot be disabled through settings or provider rules. Narrow cache exceptions (for example Chrome cache subdirs, AWS CLI cache inside `~/.aws`) are centrally approved policy entries, not provider declarations.

### 8. Rootless with on-demand, narrowly scoped elevation

The desktop application never runs elevated and requires no privileged background daemon. User-owned seed cache providers work without elevation. If an approved future operation requires elevation, it uses native platform consent at the moment of operation, scopes the request to validated targets, revalidates inside the elevated context, and cannot accept arbitrary commands/paths. Denial is a normal skip.

### 9. Honest measurement, recovery disclosure, and audit

Estimates use allocated bytes where available and are labeled as estimates with caveats (hard links, clones, sparse/compressed files, trash). Actual reclaimed space is measured and distinguished from the estimate; trash moves are reported as not-yet-freed. Before confirmation, the user is told when recovery is impossible. Every started execution (success, partial, failure, cancellation) produces an append-only audit record with the required fields; audit failure is surfaced (proposed fail-closed before execution).

### 10. Concurrency and replay safety

Overlapping cleanups are serialized/rejected; confirmation tokens are single-use; operation IDs are idempotent against duplicate submissions; stale previews/provider versions cannot authorize execution.

## Consequences

### Positive

- The backend has no arbitrary-deletion primitive, so a UI bug or compromised renderer cannot easily turn into arbitrary deletion.
- Users get a transparent workflow consistent with the product identity.
- Safety behavior is testable through fixtures, crafted API requests, mutation hooks, and simulated sinks.
- Protected data requirements from the reference cleanup are enforced systematically.
- Audit trail gives accountability and history.

### Negative / Costs

- More UI steps than a one-click cleaner; requires careful UX design to stay understandable.
- Every cleanup feature must be expressed as a reviewed provider with tests; slower provider expansion.
- Requires backend persistence for previews, confirmation tokens, and audit history (design open).
- Some cleanups may be skipped or partial because of races/preconditions/permission errors — by design, but requires clear messaging.
- Measurement of reclaimed space is inherently approximate at the system level (free-space delta) though item removal can be accounted in allocated bytes.

### Follow-up Work (when approved)

- Approve or revise protected-path list and narrow exceptions.
- Design confirmation-token issuance/handshake in the Wails API.
- Decide persistence, retention, and tamper-evidence for previews/audit.
- Build fixture-based acceptance tests for all gates before/with implementation.
- Design elevation helper contracts only if an approved operation needs elevation.
- Design recovery/trash behavior per platform/provider.

## Verification

This decision is enforced by all Smart Cleanup acceptance criteria (AC-SC-01 through AC-SC-16), especially: provider-only discovery (AC-SC-01), classification/protected blocking including crafted requests (AC-SC-02), preview estimates (AC-SC-03), dry-run non-modification (AC-SC-04), confirmation binding (AC-SC-05), revalidation/skip-on-change (AC-SC-06), safe failures (AC-SC-07), no symlink following/arbitrary recursive deletion (AC-SC-08), narrow exceptions (AC-SC-09), measurement (AC-SC-10), audit (AC-SC-11), cancellation (AC-SC-12), elevation (AC-SC-13), recovery transparency (AC-SC-14), concurrency/replay (AC-SC-15), and cross-platform verification (AC-SC-16). See [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md).

## Open Questions

| # | Question | Implication |
|---|----------|-------------|
| Q1 | Are the minimum protected list and narrow cache exceptions approved as specified? | Directly determines what can never be cleaned. |
| Q2 | Should any user override of protected paths exist? | Proposed: no; would require a major safety-model revision. |
| Q3 | Is trash the default recovery mechanism where supported, and for which providers? | Affects space-freed expectations and UX copy. |
| Q4 | How is the confirmation token issued and bound in the Wails API? | Must close the gap between dry run and `ExecuteCleanup` without a bypass. |
| Q5 | Where and how are previews, tokens, and audit records persisted, and what is the retention/tamper-evidence policy? | Required for restart resilience and audit integrity. |
| Q6 | Should audit-store failure block execution? | Proposed yes; needs approval. |
| Q7 | Will any first-delivery operation require elevation, and if so what is the native helper/IPC design? | Seed provider scope is user-owned; future modules will need a design. |
| Q8 | Should a future mechanism allow tool-invoked cleanup (Option D) under strict constraints? | Would require a separate security design; not in first delivery. |
| Q9 | What selection UX makes explicit confirmation unambiguous while remaining usable? | UI design and accessibility work. |

## References

- [Cleanup Safety Policy](../security/cleanup-safety-policy.md)
- [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md)
- [Protected Paths](../specifications/storage-management/protected-paths.md)
- [Cache Providers](../specifications/storage-management/cache-providers.md)
- [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md)
- [Storage Module Architecture](../architecture/storage-module-architecture.md)
- [ADR-0003 — Cache Provider Registry](ADR-0003-cache-provider-registry.md)
- [Ubuntu Cleanup Reference Scenarios](../testing/ubuntu-cleanup-reference-scenarios.md)


---

## Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../reviews/owner-decision-log.md). This ADR remains Proposed until the engineering safety contracts and tests are complete and it is formally ratified.

### Approved P0 policy
- No general Force Cleanup or protected-path override. Only trusted built-in providers may use narrowly enumerated, reviewed exceptions (D-17).
- No elevation, sudo, Polkit, helper binary, or privileged daemon in P0 (D-26). Any future elevated capability requires a separate threat model and ADR.
- Every cleanup requires a separate single-use confirmation token bound to the exact preview/manifest hash. Token lifetime is five minutes, in-memory only, CSPRNG-generated, atomically claimed, and invalidated by expiry, reuse, cancellation, session close, or relevant provider/scope/policy changes (D-14).
- One cleanup execution at a time; overlapping scopes are serialized or rejected. Single-instance and operation coordination use OS-level locks, not PID files alone (D-30).
- Audit intent must be durably stored before the first mutation. Untrusted/corrupt audit state or inability to persist the intent blocks cleanup (D-12).

### Mandatory safe-mutation contract (C-01)
For any platform/filesystem combination where cleanup is enabled:
- Use stable directory/file handles and handle-relative validation/mutation wherever the OS exposes them.
- A path-only check followed by path-only deletion is not an acceptable safety boundary.
- Do not follow symlinks/reparse points. Revalidate object identity, ancestry, mount identity, protection verdict, and provider scope immediately before each mutation.
- Unknown or unverifiable identity/capability fails closed. Cleanup is disabled where this contract cannot be implemented and tested.
- Document residual OS/filesystem race limitations; never claim absolute or impossible-to-bypass safety.

### Recursive provider cleanup contract (C-02)
- Cleanup is driven by an immutable per-entry manifest, not generic recursive directory deletion.
- Each entry binds provider ID, approved root/scope, relative path, object identity/type, size, and relevant metadata.
- Bind the manifest hash to preview and confirmation. Revalidate each entry immediately before mutation.
- New, changed, unexpected, protected, linked, or unverifiable entries are skipped or cause a safe stop under the provider contract.
- A provider cannot expand its approved scope at execution time. Audit per-item outcomes without personal paths.

### Protected-root resolution (C-03)
Protection is hierarchical, default-deny, and based on platform-resolved identity and mount/filesystem facts, not path strings alone. Do not follow symlinks or cross mount boundaries. Unknown/unverifiable targets are protected. The D-18 catalogue is normative for the P0 Ubuntu matrix, subject to platform-specific negative fixtures.

### Audit and failure behavior
P0 audit uses local SQLite WAL with synchronous FULL, latest 100 operations, hash chain/checkpoint, and startup reconciliation of orphaned In Progress records as Interrupted. Audit contains no paths or filenames. Corrupt, tampered, or untrusted audit state blocks cleanup; do not auto-repair. If durable pre-execution intent cannot be written, no destructive action may begin.

These decisions do not authorize cleanup implementation yet. The contracts require implementation, adversarial race/crash tests, and platform evidence before any cleanup capability is enabled.
