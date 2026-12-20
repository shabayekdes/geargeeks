# GearGeeks — Product Owner Decision Log

**Decision session:** 2026-12-21  
**Status:** Decisions recorded from explicit product-owner approvals in the project conversation. This log is the canonical record of those approvals. It does not claim that implementation, platform verification, legal review, or ADR ratification has occurred.  
**Scope:** Documentation reconciliation only. No application code or implementation artifacts are approved by this log.

## Status semantics

- **Approved (product decision):** The product owner explicitly selected the policy or scope.
- **Approved in principle — validation pending:** The direction is selected, but compatibility, feasibility, or platform evidence must still be demonstrated.
- **Deferred:** Deliberately postponed; not an implementation blocker for unrelated capabilities.
- **Not approved:** A proposal or partial discussion must not be treated as a decision.

## 1. Approved product decisions

### D-01 — Project license

**Status:** Approved — Apache License 2.0.

- Use Apache-2.0 for the open-source project.
- Commercial use, modification, and redistribution are permitted under the license terms.
- No mandatory revenue share or prior commercial permission.
- Trademark and logo usage remain governed separately; the license does not grant trademark rights.
- Potential project revenue may come from support, sponsorships, or enterprise services.
- DCO is the preferred lightweight contribution-signoff direction; a CLA is not a prerequisite at this stage.

**Documentation follow-up:** Add the canonical Apache-2.0 LICENSE text and update repository license metadata before describing the repository as licensed. This log records the selection; it is not a substitute for the license file.

### D-03 — P0 platform and filesystem matrix

**Status:** Approved — P0 scope.

- Official desktop platforms: Ubuntu 24.04 LTS Desktop and Ubuntu 26.04 LTS Desktop.
- Architecture: x86_64 only. ARM64 is deferred.
- Ubuntu Server and WSL are outside P0.
- GNOME is the officially tested desktop environment. KDE, XFCE, and other desktop environments are best-effort only.
- ext4 is the official P0 filesystem: scanning/analysis is supported; cleanup is limited to individually approved providers and paths.
- XFS, Btrfs, NTFS, and exFAT are read-only best-effort for scanning/analysis; cleanup is disabled.
- Internal drives may be scanned and analyzed; cleanup is allowed only for approved provider scopes.
- External drives are scan-only.
- NFS/SMB and network filesystems are out of P0.
- No automatic mounting. No mount-boundary crossing. Bind and nested mounts are excluded from traversal.
- A separately selected volume may be a scan root, but selection does not grant cleanup permission.
- Volume/mount identity must be checked; path strings alone are insufficient.
- P0 remains rootless. No sudo, Polkit, privileged helper, or privileged daemon is used.
- Any provider requiring elevation is disabled in P0.
- Hardware minimums and numeric performance targets remain subject to benchmark evidence.

### D-04 — Go version and dependency policy

**Status:** Approved in principle — compatibility validation pending.

- Minimum Go version: 1.26.
- Development and CI version: Go 1.27.
- CI should test the latest patch release of both supported Go lines.
- Code must not use language or standard-library features newer than the declared minimum.
- Raising the minimum requires a documented decision.
- Dependencies must be pinned and recorded in go.mod/go.sum, use stable releases, undergo license and security review, and be checked with govulncheck.
- Prefer the standard library; justify additional dependencies and keep them behind narrow adapters where appropriate.

**Validation gate:** Confirm actual Go toolchain availability and Wails v3 compatibility during the feasibility spike. This approval does not claim that the chosen versions have already been tested together.

### D-11 — Scan history and result persistence

**Status:** Approved — P0 policy.

- Retain the latest 30 scan summaries per user; older summaries are removed automatically. Manual deletion is available.
- History is local only. No cloud synchronization, automatic backup, or external transmission in P0.
- Persist summary/statistical information only. Do not persist per-file names, paths, or sizes as durable history.
- Per-file and directory detail is session-scoped and is removed when the application closes.
- Use local SQLite with WAL mode, transactions, and restrictive user-private file permissions.
- Perform an integrity check at startup. If corruption is detected, attempt recovery; if recovery fails, quarantine the damaged database and create a new one. Never silently delete the damaged database.
- Summary fields include scan ID, UTC timestamps, duration, status, files/directories scanned, analyzed size, category counts, and errors/warnings.
- Persist category counts and aggregate sizes with stable category IDs and a schema version; use migrations.
- P0 history comparison compares summaries, category distribution, counts, status, errors, and warnings.
- P0 summary export supports JSON, CSV, and HTML. Export contains summary/statistics only, excludes paths and filenames, is local-only, warns before export, requires a user-selected destination, and confirms overwrite.
- Scan-result import is deferred.

### D-12 — Cleanup audit

**Status:** Approved — P0 policy.

- Audit records cover cleanup attempts only in P0, including In Progress, Success, Failed, Cancelled, Partial, and Interrupted outcomes.
- Retain the latest 100 cleanup operations; older records may be removed automatically, and manual deletion is available.
- Use local SQLite with WAL mode and synchronous FULL.
- Use a hash chain and a checkpoint when retention removes older records.
- Persist the In Progress audit record before the first destructive operation. Persist confirmed per-item outcomes and a terminal state.
- On startup, reconcile orphaned In Progress records as Interrupted.
- Audit data must not contain file paths, filenames, or other personal path details.
- Record audit ID, UTC timestamps, status, item counts, provider ID, failure details, and bytes reclaimed only when measurement is reliable.
- If the audit store is corrupt, tampered with, or cannot be trusted, mark it Untrusted, warn the user, and block cleanup. Do not auto-repair or silently reset it.
- If the pre-execution audit intent cannot be durably stored, cleanup must not begin.
- A hash chain is tamper-evident, not protection against a local administrator rewriting the entire database.

### D-14 — Cleanup confirmation token

**Status:** Approved — P0 policy.

- Every cleanup execution requires a separate confirmation token bound to the exact preview/manifest.
- Tokens are single-use, expire after five minutes, are generated with a cryptographically secure random source, and exist in memory only.
- Bind the token to the preview ID, manifest hash, provider/scope, and issue/expiry timestamps.
- Invalidate it on expiry, reuse, cancellation, application/session close, or any relevant change to provider, scope, selection, or policy.
- Claim/consume atomically to prevent concurrent or replayed execution.
- Once execution starts, expiry does not interrupt that in-flight operation.
- Never log or persist the token. A failed or cancelled execution does not reactivate it.

### D-17 — Protected-path override

**Status:** Approved — P0 policy.

- No general user-facing Force Cleanup or protected-path override in P0.
- System-critical paths are never overridable.
- Only trusted built-in providers may use narrowly enumerated, pre-reviewed exceptions.
- Users may enable/disable built-in providers, but cannot edit their cleanup paths or widen their scopes.
- External provider plugins are excluded from P0.
- Provider scope changes require review, tests, and invalidation of existing previews/tokens.
- A confirmed provider safety vulnerability requires quarantine and disablement.

### D-18 — Protected paths

**Status:** Approved in principle — platform-specific verification pending.

Protection is hierarchical, default-deny, identity-aware, and enforced by the backend. Symlinks are not followed; mount boundaries are not crossed; filesystem/device and inode identity are used where available. Unknown or unverifiable targets are protected.

**User-critical paths:**
- `~/Documents`, `~/Desktop`, `~/Downloads`, `~/Pictures`, `~/Videos`, `~/Music`
- `~/.ssh`, `~/.gnupg`, `~/.config`, `~/.local/share`

**System-critical paths:**
- `/etc`, `/boot`, `/usr`, `/bin`, `/sbin`, `/lib`, `/lib64`, `/root`, `/var/lib`, `/var/log`

**Runtime-critical paths:**
- `/run`, `/proc`, `/sys`, `/dev`, `/var/run`, `/tmp`

Additional rules:
- Do not clean `/tmp` in P0.
- Do not perform blanket cleanup of `~/.cache`.
- `~/.local/share/Trash` is deferred.
- `~/.thumbnails`, `~/.npm/_cacache`, `~/.cache/pip`, and `~/.cache/thumbnails` are candidates only after an individual provider is reviewed and verified.
- No generic directory-cleanup provider.
- The catalogue is authoritative only for the approved P0 platform matrix; resolution and negative tests are still required before cleanup is enabled.

### D-22 — P0 provider model and subset

**Status:** Approved — policy; individual provider activation requires evidence.

- P0 includes built-in, compiled-in providers only.
- Scan capability and cleanup capability are separate.
- The generic storage scanner is scan-only and cannot authorize deletion.
- No external plugins or user-defined providers in P0.
- No provider may widen its own scope or accept arbitrary user-supplied cleanup paths.
- A provider remains disabled for cleanup until its exact paths, platform/version coverage, preserved entries, symlink/hard-link behavior, application-activity preconditions, and negative fixtures have been verified.
- If an application must be closed and its state cannot be verified, skip/block cleanup; never kill the application.
- Provider failures are isolated and cannot expand another provider's scope.

### D-26 — Elevation scope

**Status:** Approved — P0 exclusion.

- No elevated operations, helper binary, privileged daemon, sudo, Polkit, or equivalent privilege escalation in P0.
- Tests must verify that P0 scanning and cleanup do not request elevation.
- Any future elevated capability requires a separate threat model, ADR, narrow native authorization flow, and explicit approval.

### D-28 — Hard-link accounting

**Status:** Approved in principle — benchmark/implementation validation pending.

- Count physical allocation once within a Scan Root while retaining all paths for display.
- Do not count hard links as separate physical files for aggregate allocated-space totals.
- Do not double-count overlapping roots.
- Report Logical Size and Allocated Size separately.
- Reclaimed-space measurement is independent of logical size.
- If exact identity tracking cannot be completed within the resource budget, report deduplication as incomplete; never silently publish inaccurate totals.
- Validate the strategy with deterministic hard-link fixtures and large scan benchmarks.

### D-30 — Session, locking, and cleanup concurrency

**Status:** Approved — P0 policy.

- One active scan session per user/application instance.
- One cleanup execution at a time.
- Conflicting or overlapping cleanup scopes are serialized or rejected.
- Use OS-level locks, not PID-file checks alone, for single-instance and operation coordination.
- Backend enforcement is authoritative; locks are user-bound and have defined crash recovery.
- A scan has a unique ID and monotonically increasing event sequence numbers. The frontend ignores stale/duplicate events and can recover gaps from a backend snapshot.
- The backend is the source of truth for session state.
- Cancellation is cooperative; do not start a second scan until cancellation has completed.
- A session has one terminal outcome. Terminal events must not be lost or changed after emission.
- On graceful shutdown, stop scheduling new work, finish or safely cancel in-flight work, persist trustworthy state, and mark unfinished destructive work accurately in the audit record.

## 2. Additional approved technical/product direction

The following implementation direction was approved in discussion and should guide the relevant architecture documents. It does not replace the feasibility and security gates.

### Frontend and application shell

- React 19, TypeScript, Tailwind CSS 4, and shadcn/ui.
- Zustand for live shared client state; TanStack Query for persisted/server-owned data; React local state for simple local UI state.
- Recharts for charts.
- Vitest, React Testing Library, Playwright, and accessibility tests.
- English in P0 with i18n-ready strings; Arabic/RTL is future scope.
- WCAG 2.2 AA target, keyboard access, reduced-motion support, light/dark themes, dark as the default.
- Wails bindings/events are the bridge; the frontend must not invoke shell commands or perform filesystem mutations.

### Backend contracts and safety

- Go backend is authoritative for validation and all filesystem operations.
- Use versioned JSON Schema contracts as the source of truth where practical; generate TypeScript types and Go structs/validators from the schemas.
- Use DTOs, typed error codes, and UTC timestamps.
- Platform adapters own filesystem-specific behavior. Keep the domain layer independent of OS-specific APIs.
- No telemetry, usage tracking, or remote crash reporting in P0.
- Offline-first; no external transmission of scan data.

### Architecture notes not fully ratified

- The proposed React frontend structure is:
  `frontend/src/{app,features,components,stores,services,contracts,hooks,lib,i18n,styles}`, plus `public/`, `tests/`, and package metadata.
- Zustand/TanStack Query and the UI testing stack are selected directions.
- The exact Go package tree, interface ownership, persistence port placement, and final error taxonomy remain engineering decisions. D-31 is therefore **not fully approved**.
- Wails v3 version/binding behavior must be validated in the feasibility spike.

## 3. Findings triage recorded after the independent review

The 12 remaining Medium/Low findings were triaged as follows. This is a delivery-planning classification, not a claim that the underlying work is complete.

| Finding | Triage | Required gate |
|---|---|---|
| M-01 Elevation helper/IPC | Deferred | No elevation/helper in P0. |
| M-02 Filesystem capability matrix | Deferred | Keep the approved D-03 matrix authoritative; reconcile all specs and test each claimed capability. |
| M-03 Taxonomy/exclusions/units | Deferred | Resolve detailed extensions, exclusions, and presentation rules during scanner implementation. |
| M-04 Provider relocation/extensibility | Deferred | Built-in providers only; no plugins or user-editable provider paths in P0. |
| M-05 Low-disk behavior | Deferred | Never start cleanup without durable audit intent; fail closed when storage is unavailable. |
| M-06 Privacy/logging | Deferred | No telemetry; implement the approved privacy/redaction rules before diagnostics/logging are released. |
| M-07 Application shell scope | Deferred | Reconcile the approved minimal P0 shell with the Feature Catalog. |
| M-08 Test harnesses/benchmarks | Deferred | Build alongside the first platform adapter; safe-mutation/race tests are mandatory before cleanup release. |
| L-01 Duplicated open questions | Deferred | Decision Register remains the canonical question index. |
| L-02 Package layout | Deferred | Final Go package layout is an engineering decision before package implementation. |
| L-03 Ratification metadata | Deferred | Record owner decisions here; formal ADR ratification remains pending. |
| L-04 Provider verification evidence | Deferred | No provider is enabled for cleanup without per-provider evidence. |

## 4. Explicitly unresolved / not ratified

- D-31: exact Go package layout, interface ownership, persistence port placement, and typed error taxonomy.
- Wails v3 version and binding generation (D-05): feasibility validation.
- Governance/maintainer roles and Code of Conduct (D-02).
- Recovery/trash policy (D-16).
- Detailed scan exclusions, taxonomy, thresholds, units, and benchmark-derived resource budgets.
- Per-provider verification and enablement evidence.
- Formal ratification of ADR-0001 through ADR-0004 and the safety policy.
- The independent architecture review remains an immutable record of the state at its review date; this log records subsequent owner decisions and does not rewrite the historical findings.
