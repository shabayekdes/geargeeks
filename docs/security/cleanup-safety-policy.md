# Cleanup Safety Policy

**Status:** Proposed policy — pending approval. Not implemented.
**Applies to:** Every GearGeeks feature that deletes, moves, truncates, or otherwise mutates user or system files, now or in future modules. For the first delivery this means Smart Cleanup (M04) and any shared safety layer used by scanning and classification.
**Related:** [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md) · [Cache Providers](../specifications/storage-management/cache-providers.md) · [Protected Paths](../specifications/storage-management/protected-paths.md) · [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md) · [ADR-0002](../decisions/ADR-0002-cleanup-safety-model.md) · [Security Reporting](../../SECURITY.md)

## 1. Purpose

GearGeeks will manage systems that hold irreplaceable data. A cleanup feature that is merely convenient is not acceptable if its safety depends on a user noticing a warning or on an application behaving perfectly. This policy defines the non-negotiable safety requirements that every deletion-capable design and implementation must satisfy.

It is written in normative language. **MUST** and **MUST NOT** are binding; **SHOULD** and **SHOULD NOT** are strong recommendations where deviation requires documented justification and review; **MAY** is optional. Any change that weakens a MUST-level rule requires an approved ADR and explicit product-owner/security review, not a configuration toggle.

## 2. Core Policy Statement

GearGeeks is **not** a generic file deletion utility. Every cleanup operation must be:

1. **Provider-scoped** — limited to reviewed cache definitions and their declared locations.
2. **User-visible** — presented as a specific preview the user can understand.
3. **Dry-run verified** — simulated without modification before consent.
4. **Explicitly approved** — even for known safe caches; never inferred or pre-authorized.
5. **Revalidated** — immediately before each destructive action, skipping anything that changed.
6. **Narrowly executed** — without symlink following, without arbitrary recursion, without shell deletion commands, and without silent privilege escalation.
7. **Measured and recorded** — actual outcomes and reclaimed space are recorded in an append-only audit history.

The application itself runs as a normal user. Privilege is never held broadly. If an operation truly requires elevation, it is requested on demand for that narrowly scoped operation through the platform's native consent mechanism, and the elevated context revalidates everything it is asked to do.

## 3. Definitions

The definitions in the [Storage Management Overview](../specifications/storage-management/overview.md#5-shared-terminology) apply. In addition:

- **Mutation sink** — the internal execution interface through which the cleanup executor performs filesystem changes. The dry-run path uses a simulating sink with no mutating capability.
- **Revalidation** — rechecking path, ancestry, identity, mount layout, protected-path status, and provider preconditions immediately before a destructive action.
- **Fail closed** — when a required check cannot be completed reliably, the operation is blocked or the item skipped; the system does not assume safety.
- **Provider cache exception** — an explicitly reviewed allowance for a specific provider-owned cache subdirectory inside an otherwise protected category (for example Chrome cache subdirectories inside a protected browser profile root, or the AWS CLI cache inside protected `~/.aws`). Exceptions are defined centrally by policy, not by providers or users.

## 4. Safety Invariants

### P-01 — No Arbitrary File Deletion

- GearGeeks **MUST NOT** expose any command, event, UI affordance, configuration option, script, or internal API that accepts an arbitrary filesystem path as a deletion target.
- Cleanup targets **MUST** originate only from enabled, reviewed providers in the compiled-in registry.
- Selection/preview identifiers **MUST** reference backend-generated items; the backend **MUST** independently verify provider ownership, classification, protected paths, and identity. Frontend state or user-supplied path lists are never authoritative.
- Generic recursive deletion helpers **MUST NOT** be part of the cleanup mutation interface. Each provider's allowed mutation is explicit and bounded.

### P-02 — Protected Paths Are Absolute

- Cleanup **MUST NOT** delete, move, truncate, chmod, or otherwise modify a protected path, anything inside it, or an ancestor of it, except for centrally approved, narrowly scoped provider cache exceptions.
- Protected-path determination **MUST** use canonical paths and file identities, account for symlinks/reparse points, bind mounts, case/Unicode normalization, ancestors/descendants, and aliases, and fail closed on errors.
- Minimum protections **MUST NOT** be configurable off, waived by a provider, weakened by settings, or bypassed by elevation.
- Users may add protections; only a reviewed policy change may remove one. (Whether any user override should exist is an open question; this policy proposes none.)
- Protection from cleanup does not restrict read-only scanning where the user has permission, but protected items must not become executable cleanup candidates.

### P-03 — Classification Never Upgrades by Heuristic

- Only a reviewed provider rule can establish Tier 1. A directory's name, size, age, or resemblance to a cache **MUST NOT** upgrade its classification.
- The effective tier **MUST** be the most restrictive of provider tier, policy/protected checks, and runtime validation. Runtime checks may block or downgrade; they never upgrade.
- Tier 3 (Protected/Sensitive) and Unknown items **MUST NOT** be selectable, executable, or accepted by preview/dry-run/execution APIs.
- Validation errors **MUST** fail closed.

### P-04 — Tier 1 Still Requires Explicit Approval

- No cleanup execution may happen without explicit, affirmative user confirmation after preview and dry run.
- Pre-existing settings, prior approvals, default selections, automation, or opening a screen **MUST NOT** count as confirmation. The proposed default is no pre-selected items.
- Confirmation **MUST** be required server-side through a bound, single-use token/attestation referencing the preview and exact selection; the frontend alone must not be the enforcement point.

### P-05 — Preview, Dry Run, Confirmation, and Revalidation Are Distinct Gates

- Preview, dry run, confirmation, and revalidation **MUST** be distinct backend-enforced stages. None may be skipped, merged away for convenience, or inferred from another.
- A confirmation is valid only for the preview, dry-run-verified selection, and item identities it was issued for. Changing the selection invalidates it and requires regenerated preview/dry run and new confirmation.
- Previews and confirmation tokens **MUST** expire. Expired, consumed, mismatched, or tampered confirmations **MUST** be rejected without filesystem modification.
- Dry run **MUST** make zero filesystem modifications and trigger no elevation prompts. It does not itself authorize execution.
- Execution MUST revalidate immediately before each destructive action and MUST skip targets whose state has changed since preview. See P-06.

### P-06 — Revalidation and Skip-on-Change

Immediately before each destructive action, and again inside any elevated context, the system **MUST** revalidate:

- The target exists and resolves (without following symlinks) to the previewed path; its real path is still within the provider's allowed root.
- No ancestor or target has been replaced by a symlink, junction/reparse point, mount point, or different filesystem object; protected-path checks still pass.
- File identity (device/inode, volume file ID, or platform equivalent) and file type match the preview for each target entry.
- Required metadata and provider preconditions still hold (markers, ownership, expected structure, link counts as contracted, application-closed condition).
- Mount layout and policy have not changed in a way that affects safety.

If any check fails or cannot be performed, the target **MUST** be skipped or execution halted as appropriate, with the reason reported and audited. No retry is made to force it through.

### P-07 — Never Follow Symlinks or Redirecting Reparse Points During Cleanup

- Cleanup **MUST NOT** follow symbolic links, Windows junctions, or other redirecting reparse points at any point — not as candidates, not as ancestors, not inside a target directory, and not during deletion.
- A candidate root or ancestor that is a symlink/reparse point **MUST** be rejected.
- Entries that are symlinks/reparse points encountered inside a cache location are handled according to the provider's approved contract (typically skipped or link-entry removal only); their targets **MUST NOT** be modified or traversed.
- Scanning follows the same no-follow rule by default. Any future opt-in scan-follow feature must not affect cleanup, which never follows links.
- Where the platform offers handle-relative/no-follow filesystem primitives, the executor **SHOULD** use them to minimize TOCTOU exposure between validation and mutation.

### P-08 — Narrow Mutation Operations; No Shell Deletion

- The executor **MUST** perform only provider-defined operations over declared, user-owned cache locations. It **MUST NOT** run a generic recursive delete over an arbitrary directory or wildcard.
- Cleanup **MUST NOT** be implemented by invoking shells or external commands such as `rm -rf`, `sh -c`, `sudo rm -rf`, PowerShell `Remove-Item -Recurse`, or equivalent. Paths **MUST NOT** be interpolated into command strings.
- If a future provider proposes invoking an application's own cleanup tool, that requires a separate approved design covering process invocation, argument construction, output handling, privilege scope, and security testing. It is not part of the first-delivery contract.
- The executor **MUST NOT** remove mount points, filesystem roots, provider roots themselves (unless the approved provider contract explicitly says the root is cached data and it is validated), or anything outside the validated target scope.
- Unrecognized entries or unexpected filesystem layouts inside a cache location **MUST** be preserved or cause the target to be skipped; the executor must not blanket-delete files outside the provider's contract.
- Hard links with unexpected link counts **SHOULD** be skipped/flagged unless the provider explicitly documents safe handling; deleting a link must not be reported as freed space when other links remain, and protected data must not be modified.

### P-09 — Permission Errors Are Never Silently Bypassed

- Permission errors, I/O errors, vanished entries, and unsupported conditions **MUST** be reported per item and in summaries/audit. They **MUST NOT** be converted into success or silently skipped without explanation.
- Scanning reports inaccessible paths as errors/unknown and marks results partial; they are never reported as empty or zero.
- Cleanup **MUST NOT** automatically re-run an entire operation elevated after a permission failure, and must not silently broaden privileges to make an item succeed.
- If the current user lacks permission for a provider's target, that item is reported as skipped/failed (with a clear reason). Elevation is considered only when an approved operation genuinely requires it and only via P-10.

### P-10 — Elevation Is On-Demand, Narrow, Native, and Revalidated

- The application **MUST NOT** run as root or Administrator. A mandatory privileged background daemon **MUST NOT** be required for any feature.
- Routine scanning, discovery, preview, dry run, and cleanup of user-owned caches **MUST** work without elevation. No elevation prompt occurs during scan, preview, or dry run.
- When an operation genuinely requires elevation:
  - It **MUST** use the platform-native consent mechanism (Polkit on Linux, UAC on Windows, appropriate system authorization on macOS).
  - The request **MUST** occur on demand at the moment of the specific operation, limited to the validated targets and specific provider operation.
  - The elevated helper **MUST NOT** accept arbitrary commands, arbitrary shell access, or arbitrary paths over IPC. It **MUST** accept only a narrowly structured request and re-run provider, protected-path, symlink/mount, and identity validation itself before mutating anything.
  - Denial is a normal outcome: the item is skipped/blocked, and the application **MUST NOT** loop prompts or retry through alternative privilege mechanisms.
  - The user **MUST** be told, before the native prompt, what requires elevation and why.
- Local IPC to an elevated helper (if any) must be designed against spoofing/confused-deputy attacks; concrete transport and authorization design require separate approval.

### P-11 — Preserve User Data

- Cleanup **MUST** remove only data covered by the provider's approved cache contract. Configuration, credentials/tokens, databases, container volumes/data, browser profiles, development projects, IDE settings/plugins/user data, swapfiles, and other protected data **MUST** be preserved.
- Provider definitions **MUST** explicitly list preserved subpaths; preservation is enforced by validation, not documentation alone.
- Running applications **MUST NOT** be killed to satisfy a cleanup precondition unless a separately approved feature provides that action with its own consent. Cleanup must respect provider preconditions (for example application closed) or skip the item.
- Recovery via OS trash **SHOULD** be used where technically appropriate and approved; see P-13.

### P-12 — Every Cleanup Operation Is Recorded

- Every cleanup execution attempt that begins after confirmation — successful, partially successful, failed, or cancelled — **MUST** produce an append-only audit record meeting the fields in [SC-10](../specifications/storage-management/smart-cleanup.md#sc-10-audit-history).
- Records **MUST** accurately reflect per-item outcomes, skips due to changed targets, errors, elevation use, recovery disposition, and estimated versus measured reclaimed space. They **MUST NOT** be edited to hide skips/failures or deleted by cleanup operations.
- Audit records **MUST NOT** contain file contents, credentials, tokens, or confirmation secrets. Paths are recorded as part of accountability and are subject to local privacy controls/retention policy.
- If audit storage cannot be written, the failure **MUST** be surfaced. The proposed default is that an operation **MUST NOT** begin if its audit record cannot be durably started (fail closed); this is an open question requiring approval.

### P-13 — Recovery and Irreversibility Must Be Explained

- Where trash/recovery is technically appropriate and available, cleanup **SHOULD** use it. Content moved to trash **MUST** be reported as moved-to-trash, not as immediately freed space.
- Recovery **MUST NOT** be promised when it cannot occur (permanent provider removal, unavailable trash, cross-mount restrictions, capacity limitations, or disabled trash).
- Before confirmation, the user **MUST** be told per item and overall whether recovery is possible, where items go, and when removal is irreversible.
- Cleanup **MUST NOT** move protected paths to trash or rename them to satisfy preconditions.

### P-14 — Cancellation and Failure Are Safe and Honest

- Running cleanups and scans **MUST** be cancellable. Cancellation stops new destructive work as soon as safely possible; an in-flight atomic action may finish and is reported.
- The system **MUST NOT** imply cleanup is atomic or rolled back. Partial outcomes are recorded per item and in the audit record.
- Unexpected states (unvalidated mount/symlink change, policy conflict, unrecoverable error, unexpected layout) **MUST** halt execution safely and report remaining items as not attempted.
- Failures on one item do not authorize touching anything outside its scope or bypassing revalidation for other items.

### P-15 — Concurrency, Replay, and Stale State

- Conflicting cleanup operations on the same or overlapping targets **MUST** be serialized or rejected. A duplicate or replayed execution request for the same confirmation **MUST NOT** execute the cleanup twice; tokens are single-use and operations have stable IDs.
- Previews expire; previews generated under a superseded provider or policy version **MUST** be invalidated. Results of an old preview can never authorize cleanup under a new policy/provider version without regeneration.
- Scans and previews do not authorize cleanup and may observe changing state; revalidation is always required at execution.

### P-16 — Truthful Reporting

- Estimates **MUST** be labeled as estimates and state their basis (allocated bytes; caveats for hard links, clones/reflinks, compression, snapshots, trash). Logical sizes **MUST NOT** be presented as reclaimable space.
- Actual reclaimed space **MUST** be measured and reported distinctly from the estimate, including the limitations of free-space delta measurement.
- Partial scans, skipped items, failed items, moved-to-trash items, and unavailable measurements **MUST** be labeled clearly. Inaccessible content is never reported as zero or complete.
- Filesystem usage statistics and scan totals are separate measurements and **MUST NOT** be added together or substituted for one another.

### P-17 — Fail Closed and Least Surprise

- Missing policy data, unreadable protected-path configuration, unsupported platform capability, unexpected filesystem layout, or unverifiable identity **MUST** block cleanup rather than proceed.
- No safety check may be disabled by an undocumented flag, configuration key, environment variable, or developer override in production builds. Test-only seams must be compiled/structured so they cannot be used in production.
- Any request to weaken a safety invariant requires a written security/architecture review (ADR) and product-owner approval.

## 5. Threat Model

| Threat | Example | Primary Mitigations | Residual Risk / Notes |
|--------|---------|---------------------|-----------------------|
| Path heuristic data loss | Provider or user deletes a large project directory because it is big or named `cache` | Provider-only discovery (P-01/P-03), size never used for Tier 1, protected dev projects, explicit approval | New provider mistakes possible; mitigated by review/tests |
| Path traversal / lexical bypass | Crafted preview ID or path containing `..` escapes allowed root; case variant on Windows/macOS | Backend item IDs only (no paths from frontend), normalization, canonical containment, case/Unicode-aware matching, reject escapes | Platform-specific quirks must be tested |
| Symlink/reparse swap (TOCTOU) | Target replaced by symlink between validation and deletion, pointing to `/home` or system directory | No-follow validation immediately before action, reject symlinked ancestors, handle-relative operations where supported, fail closed on change | Filesystem APIs/platform limits; use safest available implementation per OS |
| Path replaced/recreated with different object | File/dir removed and recreated between preview and cleaning | Identity-bound previews, per-entry identity revalidation, skip changed targets | Some batch directory operations may require narrow check-to-action windows; must be minimized and documented |
| Bind mount / mount alias escape | A directory inside cache is made a bind mount of a protected directory; deleting contents crosses into it | Mount-boundary checks, identity/mount layout revalidation, never remove mount points, halt on unexpected mounts | Requires solid platform mount info; tests on Linux/Windows/macOS |
| Hard-link abuse | A protected user file is hard-linked into a cache directory; cleanup touches it or misreports freed space | Skip/flag unexpected link counts, never modify target outside cache entries, measure actual freed space honestly | Deleting a link alone does not modify other links, but provider contract must prevent surprises |
| Race with running application | Cleaning browser/IDE cache while the app is writing it causes corruption or lost state | Provider preconditions (app closed) revalidated before execution; no killing apps; skip if busy | App-specific lock detection needs validation per provider |
| Provider definition error or malicious provider | Wrong path, overly broad wildcard, preserved subpath missing | Compiled-in reviewed registry, versioned providers, explicit preserve list, fixture tests, no runtime code loading | Supply-chain/compromise of app update is outside this threat's mitigation scope |
| Command injection | Path interpolated into `rm -rf`/shell command | No shell/recursive command usage (P-08); direct API calls with validated handles/paths; fixed operation primitives | Future external-tool providers require new design |
| Elevation/helper abuse | Unprivileged caller asks privileged helper to delete arbitrary path or run command | No elevated app/daemon; native consent; helper accepts only narrow structured requests; revalidates everything; no arbitrary commands | IPC transport/auth design not yet specified; must be security-reviewed |
| Stale/misbound confirmation | Old token reused after selection change or after target mutation | Single-use bound tokens, expiry, preview versioning, dry-run binding, revalidation | Token lifetime policy open |
| Double execution | User double-click or retry executes cleanup twice | Single-use token, idempotent operation IDs, per-target locking | Concurrency policy must be tested |
| Protected-path config failure | Policy file unreadable/corrupt; cleanup continues with empty protection list | Fail closed on missing/unreadable policy; minimum protections compiled into app, not only external config | External policy storage must be integrity-protected |
| Permission error suppression | Unreadable scan subtree shown as 0 bytes, or cleanup silently skips and reports cleaned | Explicit error model, partial-scan labels, per-item outcomes, audit | Error wording/UX must be verified |
| Audit tampering/exposure | Cleanup modifies history; sensitive paths leak to other users or exports | Append-only interfaces, restricted file permissions, privacy review, no contents/secrets | Local admin can alter local storage; strong tamper evidence is an open question |
| Cancellation/failure misunderstanding | User thinks cancelled cleanup rolled back removed files | Honest partial-outcome reporting, audit, no rollback claims | UI copy and timing must be tested |
| Misleading space estimates | Hard links/clones/compressed/trash cause actual freed space to differ | Labeled estimates, allocated vs logical, measured free-space delta, caveats | Measurement itself is affected by concurrent system activity |
| Over-privileged desktop app / compromised renderer | Frontend invokes backend with crafted arbitrary targets | Rootless app, backend authority, no arbitrary path APIs, server-side validation, minimal Wails surface | Full frontend compromise still gets the backend API; API must be safe by construction |
| Unmount/volume change during execution | Filesystem unmounted or remounted between validation and action | Identity/mount revalidation; fail closed; skip/halt | Platform errors must be treated as blocks |

## 6. Enforcement Points

Every gate must be enforced in the Go backend. The frontend may display, explain, and collect input, but cannot grant authority.

| Stage | Required safety checks |
|-------|------------------------|
| Discovery | Provider registry only; allowed roots; user ownership; protected-path check; preconditions; read-only |
| Classification | Provider tier as upper bound; protection forced Tier 3/block; Unknown not executable; fail closed |
| Estimate | Deduplicated target entries; allocated size or unavailable; labeled estimate; no logical-as-reclaimable |
| Preview | Backend-owned ID/expiry/item identities; exact paths/warnings/recovery info; blocked items separated; no arbitrary paths |
| Dry run | Same validation/planning as execution with simulating mutation sink; zero filesystem changes; no elevation |
| Confirmation | Explicit user action bound to preview + dry-run-verified selection + single-use token; backend-issued; expiry |
| Revalidation | Per-item immediately before action; identity, ancestry, no-symlink, mount, protection, preconditions; skip-on-change; inside elevated context too |
| Execution | Sole executor/mutation sink; provider-defined bounded operations; no shell/generic recursion; errors surfaced; halt on unexpected state |
| Recovery | OS trash capability where approved/appropriate; accurate moved-vs-freed reporting; no protected-path moves |
| Measurement | Allocated removed bytes and/or free-space delta; honest caveats; no fabricated numbers |
| Audit | Append-only complete record for every started execution; pre-execution store failure surfaced/fail closed |

### 6.1 What the Dry-Run Simulation Must Prove

The dry-run path and real path should share the same validation/planning code, differing only in the mutation sink injected by the executor. Tests must prove the simulating sink never calls a mutating OS operation and that dry run produces the same validation decisions as an unchanged real execution would.

## 7. Provider and Change Governance

- Adding or changing a provider requires a written proposal, security review, versioned rules, deterministic positive/negative fixtures, and approval before implementation (see [Cache Providers](../specifications/storage-management/cache-providers.md#6-adding-or-changing-a-provider)).
- Providers **MUST NOT** perform filesystem mutations themselves. They describe allowed operations and validation rules; the executor performs the mutation.
- Changes to the minimum protected list, classification semantics, confirmation model, elevation model, audit guarantees, or mutation primitives require an ADR and explicit product-owner/security review.
- Any feature that deletes or modifies data outside the cleanup module (for example Docker pruning, startup configuration edits, process termination) must comply with the equivalent safety principles: explicit consent, preview/explanation, scoped action, audit, and no arbitrary destructive primitives. The specific gates for those modules must be designed separately.
- Test-only mutation/injection seams must not be reachable in production builds.

## 8. Privacy and Data Handling

- Scan results, audit histories, and previews can reveal sensitive filenames and directory structure. They must be stored in user-private locations and displayed only to the local user; export features must require explicit action and warn about path disclosure.
- File contents are never read by the analyzer or cleanup and are never stored in events, history, or audit records. Provider discovery may read only what its approved contract specifies.
- Secrets (credentials, tokens, SSO caches) are protected from cleanup and never included in logs/audit. Confirmation tokens are recorded only as non-reversible operation references, not raw secrets.
- Notifications and exports must avoid exposing sensitive paths by default on shared/lock-screen surfaces.

## 9. Incident Handling

- Any bug that could cause unintended deletion, protected-path bypass, symlink/mount escape, confirmation bypass, privilege escalation, or audit falsification is a security issue under [SECURITY.md](../../SECURITY.md) and must be handled through private coordinated disclosure.
- A confirmed data-loss bug must be treated as release-blocking for affected versions/providers. Affected provider rules must be disabled or fixed, and the limitation documented honestly.
- Users must be able to identify affected cleanup operations from audit history if a provider rule is later found unsafe.

## 10. Verification of This Policy

The policy is verified by the Smart Cleanup acceptance criteria in [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md), especially:

- AC-SC-01 provider-specific discovery
- AC-SC-02 classification and protected paths
- AC-SC-03 preview estimates
- AC-SC-04 dry-run non-modification
- AC-SC-05 explicit confirmation binding
- AC-SC-06 revalidation and skip-on-change
- AC-SC-07 safe failure
- AC-SC-08 no symlink following / no arbitrary deletion
- AC-SC-09 narrow cache exceptions
- AC-SC-10 measurement
- AC-SC-11 audit
- AC-SC-12 cancellation
- AC-SC-13 elevation
- AC-SC-14 recovery transparency
- AC-SC-15 concurrency/replay
- AC-SC-16 cross-platform verification

No policy invariant should be considered "implemented" until its corresponding negative and positive tests exist and pass on the claimed platforms.

## 11. Open Questions

| # | Question | Implication |
|---|----------|-------------|
| SP-Q1 | Should any user-facing override of protected paths exist? | This policy proposes none; an override would require a much higher confirmation/audit bar and owner approval. |
| SP-Q2 | What audit-store durability, retention, and tamper-evidence requirements apply? | Needs product/security decision; affects whether pre-execution audit write failures block cleanup (proposed: yes). |
| SP-Q3 | Which operations, if any, are permitted during the first delivery that require elevation? | Seed providers are user-owned and need none; check-only or future modules may. |
| SP-Q4 | What IPC/transport and authorization design will an elevated helper (if introduced) use on each platform? | Requires dedicated threat model and security review. |
| SP-Q5 | Should trash be mandatory where available, or are there providers where permanent deletion is the approved default? | Affects space reclamation expectations and recovery messaging (see SC-Q1). |
| SP-Q6 | How should audit/history and previews be stored to remain usable on an almost-full disk? | Affects persistence design and cleanup of large items when free space is tiny. |
| SP-Q7 | What is the harm model for compromised frontend/renderer beyond API validation? | Backend must remain safe by construction; additional Wails hardening may need review. |
| SP-Q8 | Should failed/rejected confirmation attempts be logged for security visibility? | Privacy vs. accountability trade-off; not required as cleanup audit records currently. |
| SP-Q9 | How should safety checker failures be surfaced to the user without leaking sensitive details? | Error wording/UX design. |

## 12. References

- [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md)
- [Protected Paths](../specifications/storage-management/protected-paths.md)
- [Cache Providers](../specifications/storage-management/cache-providers.md)
- [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md)
- [ADR-0002 — Cleanup Safety Model](../decisions/ADR-0002-cleanup-safety-model.md)
- [ADR-0003 — Cache Provider Registry](../decisions/ADR-0003-cache-provider-registry.md)
- [ADR-0004 — Cross-Platform Filesystem Abstraction](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md)
- [SECURITY.md](../../SECURITY.md)


---

## 13. Owner Decision and Mandatory Enforcement Addendum — 2026-12-21

See [Product Owner Decision Log](../reviews/owner-decision-log.md). This addendum supersedes optional wording wherever it would permit cleanup without the mandatory checks below.

### Mandatory safe-mutation contract (C-01)
For every platform/filesystem combination where cleanup is enabled:
- Use stable directory/file handles and handle-relative validation/mutation wherever exposed by the OS.
- A path-only check followed by path-only deletion is not an acceptable safety boundary.
- Do not follow symlinks/reparse points. Revalidate identity, ancestry, mount identity, protected-path verdict, provider scope, and required preconditions immediately before each mutation.
- Fail closed when identity or capability cannot be verified. Unsupported combinations are scan-only or unsupported for cleanup.
- Document residual OS/filesystem race limits and test them. Never claim absolute or impossible-to-bypass safety.

### Recursive cleanup contract (C-02)
- Cleanup must operate from an immutable per-entry manifest, never generic recursive deletion.
- Bind provider ID, approved scope, relative entry path, object identity/type, size, and relevant metadata into the manifest; bind its hash to preview and confirmation.
- Revalidate each entry before mutation. New, changed, unexpected, protected, linked, or unverifiable entries are skipped or cause a safe stop.
- Provider scope cannot expand during execution. Record per-item outcomes without personal paths.

### Protected-path resolution (C-03/D-18)
Protection is hierarchical, default-deny, and identity-aware; path strings alone are insufficient. Do not follow symlinks or cross mount boundaries. Unknown/unverifiable targets are protected. Use the approved P0 catalogue in Protected Paths, with Ubuntu-specific canonicalization and negative fixtures before cleanup activation.

### P0 destructive-operation gates
- No elevation, helper, or privileged daemon in P0.
- A single-use five-minute confirmation token is bound to the exact immutable manifest and consumed atomically.
- Durable audit intent must be written before the first mutation. Untrusted/corrupt audit state blocks cleanup.
- One cleanup at a time with OS-level locking and overlap protection.
