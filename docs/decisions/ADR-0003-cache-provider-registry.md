# ADR-0003: Cache Provider Registry

- **Status:** Proposed — owner decisions recorded; provider evidence and formal ratification pending
- **Date:** 2026-12-20
- **Deciders:** Project owner (decision log 2026-12-21); engineering ratification pending
- **Related:** [Cache Providers Specification](../specifications/storage-management/cache-providers.md) · [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md) · [Cleanup Safety Policy](../security/cleanup-safety-policy.md) · [ADR-0002](ADR-0002-cleanup-safety-model.md)

## Context

Smart Cleanup must discover known caches without using name- or size-based heuristics. The Ubuntu reference scenario identified nine cache sources worth cleaning (npm, uv, Composer, mise, AWS CLI cache, Tracker, Chrome HTTP/CRX cache, VS Code, and JetBrains caches) while preserving other large or cache-containing locations (complete browser profiles, JetBrains data, development projects, databases, container storage, swapfile).

Each cache source differs in:

- Where its cache lives on Linux, Windows, and macOS (and sometimes where it relocates to).
- How to distinguish its cache from adjacent user data, settings, credentials, or plugins.
- Whether the owning application must be closed.
- Which entries/symlinks/hard links are expected and which should be preserved.
- Whether recovery through trash is appropriate and possible.

GearGeeks needs a provider model that makes adding and maintaining cache knowledge safe, reviewable, and testable, and that cannot be hijacked to delete arbitrary paths. This ADR decides how provider definitions are supplied, trusted, versioned, and evaluated.

## Decision Drivers

1. **Trust and safety:** provider rules directly guide deletion, so only reviewed rules may be executable.
2. **Auditability and explainability:** users and audits must know which provider and rule version produced a candidate.
3. **Testability:** each rule must have deterministic fixtures and clear expected outcomes.
4. **Maintainability:** application cache layouts change; rules must be easy to update and review.
5. **No unnecessary runtime infrastructure:** no server, no remote code fetching, no mandatory network access.
6. **Least privilege and no arbitrary code execution:** provider definitions must not be able to run commands or mutate files themselves.

## Considered Options

### Option A — Compiled-in, versioned provider registry (proposed)

Provider definitions are first-party, reviewed definitions stored in the application source and compiled into the GearGeeks binary. Each definition declares metadata, platforms, tier, discovery inputs, allowed roots, validators, preserved paths, preconditions, estimation scope, cleaning-operation contract, recovery expectation, references, and tests. The executor owns the actual mutation primitives; providers describe and validate, but do not execute.

Updates ship with application releases through the normal code-review and release process. Every preview, dry run, and audit record references the provider ID and rule version used.

**Strengths:** strongest trust model; no runtime loading or network dependency; definitions are versioned with code and tested in CI; impossible for a user/attacker to drop in a malicious provider file; safety review is part of code review. **Costs:** adding or fixing provider paths requires a new app release; users cannot add custom providers in the first delivery; less flexible for unusual environments.

### Option B — Declarative provider files shipped with the app and loaded at runtime from a system directory

Providers are data files (YAML/JSON/TOML) in a trusted install directory, perhaps with signed updates.

**Strengths:** rule updates could ship without rebuilding the app; easier for non-Go contributors to author; definitions separable from code. **Costs:** runtime schema and validation complexity; a tampered/writable file location or update channel becomes a deletion vector; install-directory permissions and signing/verification need platform-specific work; tests still needed; no clear safety gain for the first delivery. Rejected for first delivery.

### Option C — User-defined or community-downloaded providers / plugin system

Allow users to author providers or fetch them from a registry, possibly with executable plugins.

**Strengths:** extensibility for niche caches and environments; community growth. **Costs:** arbitrary user-defined cleanup rules are effectively arbitrary deletion with extra steps; executable plugins would run with app privileges and violate the no-arbitrary-deletion/no-shell guarantees unless heavily sandboxed; remote update trust, moderation, signing, versioning, and malicious-rule response are major security problems. Rejected for the first delivery; any future support would require a separate threat model and approval.

### Option D — Hard-coded cleanup flows per tool (no shared registry)

Implement each cache's discovery and cleanup as bespoke code in its own package, without a common provider contract.

**Strengths:** maximum per-tool flexibility. **Weaknesses:** repeated ad hoc logic, inconsistent classification/reporting, harder to audit all cleanup paths, higher risk that bespoke code bypasses common safety gates. Rejected; a shared contract with declarative metadata and centralized execution is safer.

## Proposed Decision

Adopt **Option A**: a compiled-in, versioned, first-party cache provider registry.

### Contract Summary

Each provider definition (schema to be finalized during implementation planning) includes:

- Stable `id`, display name, semantic `version`, description, rationale.
- Declared platforms where the provider is supported and validated.
- Classification tier (Tier 1 or Tier 2 for executable providers).
- Declarative discovery: known roots, platform/profile templates, and an explicit allowlist of read-only configuration/environment inputs (if approved). No shell execution or invoking owning applications.
- Allowed roots and validation rules: real directory, user ownership, expected markers/structure, containment, no symlink/reparse point/mount point, not protected, preconditions.
- Explicit preserved subpaths/entry types that must never be removed.
- Estimation scope and cleaning operation contract over the provider-owned cache scope, plus rules for symlinks, hard links, unexpected entries, and root handling.
- Recovery expectation and user-facing consequences/warnings.
- References/sources used to establish paths and behavior, and required tests/fixtures.

### Registry Rules

1. The registry is closed by default: only providers compiled into the release and enabled for the current platform are considered.
2. Providers cannot mutate filesystem objects themselves. They return validated candidates and declare allowed operations; the single executor applies provider-defined operations after safety gates and revalidation.
3. Providers cannot override protected-path rules or declare cache exceptions on their own. Narrow exceptions inside protected roots (e.g., Chrome cache subdirs, AWS CLI cache) are centrally approved entries in the protection policy paired with a provider.
4. Provider discovery is read-only and executes no shell commands/owning tools.
5. Provider rule changes (paths, preserved subpaths, cleaning behavior, preconditions) require a version bump, security review, fixture updates, and code review. The version used is recorded in previews, dry runs, and audit records.
6. If a provider's rule cannot be validated at runtime, it fails closed for that item. A disabled/unavailable provider is reported as not applicable on unsupported platforms.
7. Provider enablement may be restricted by policy (for example disabling a provider found unsafe) via an application update; no remote kill switch is required by this decision.
8. New provider proposals follow the process in [Cache Providers Section 6](../specifications/storage-management/cache-providers.md#6-adding-or-changing-a-provider).

### Where Definitions Live in Code (proposal)

The initial package layout places registry mechanics and provider definitions under `cleanup/providers`, with definitions expressed as Go data structures (and possibly embedded declarative data) subject to architecture review. The exact encoding (pure Go vs. embedded YAML/JSON validated at startup) and package split are implementation-plan decisions; the trust characteristics above are the decision.

## Consequences

### Positive

- Single, reviewable source of truth for what GearGeeks considers a cache.
- No runtime provider loading means no user-writable or remote rule file can expand deletion scope.
- Providers are testable with deterministic fixtures and tied to acceptance criteria.
- Audits/previews can explain exactly which rule version produced a candidate.
- Safety gates stay centralized in the executor and policy layer.

### Negative / Costs

- Provider updates require a GearGeeks release; caches that move/change in new app versions need timely maintenance.
- Adding a provider has a higher contribution barrier (intended).
- No user extensibility for unusual cache locations in the first delivery.
- The provider schema must be designed carefully to be expressive enough for browser profile and IDE layouts without becoming a general-purpose deletion language.

### Follow-up Work (when approved)

- Finalize provider schema and validation API.
- Validate each seed provider's paths/behavior per platform; approve which are in the first delivery.
- Build fixture suites for every provider, including negative/sensitive-sibling cases.
- Define how providers are represented in discovery/preview DTOs and audit records.

## Verification

- AC-SC-01 (provider-specific discovery), AC-SC-02 (classification/protected), AC-SC-08 (no arbitrary deletion/symlink following), AC-SC-09 (narrow exceptions preserve sensitive data), and AC-SC-16 (cross-platform verification) in [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md).
- Static/review checks that provider discovery does not invoke shell commands and provider code has no mutation capability.
- Seed provider fixtures documented in [Cache Providers](../specifications/storage-management/cache-providers.md).

## Open Questions

| # | Question | Implication |
|---|----------|-------------|
| Q1 | Should provider definitions be pure Go structures, embedded declarative files, or a hybrid? | Affects contributor ergonomics, reviewability, and code structure; trust model stays compiled-in either way. |
| Q2 | Should users ever be able to add custom cache locations/providers? | Not in the first delivery; any future mechanism must not become arbitrary deletion and needs security design. |
| Q3 | Should providers be updatable remotely (signed rule bundles) in the future? | Would require signing, rollback protection, and trust design; rejected for now. |
| Q4 | Which seed providers are approved for the first delivery, and what is the final tier for JetBrains caches? | Needs platform research and product-owner decision. |
| Q5 | Should provider definitions honor relocated cache directories (environment/config)? | Affects schema, validation, and security of configuration input. |
| Q6 | How should provider deprecation/disablement be handled in releases? | Affects audit/history interpretation and user communication. |

## References

- [Cache Providers Specification](../specifications/storage-management/cache-providers.md)
- [Smart Cleanup Specification](../specifications/storage-management/smart-cleanup.md)
- [Cleanup Safety Policy](../security/cleanup-safety-policy.md)
- [ADR-0002 — Cleanup Safety Model](ADR-0002-cleanup-safety-model.md)
- [Acceptance Criteria](../specifications/storage-management/acceptance-criteria.md)


---

## Owner Decision Addendum — 2026-12-21

See [Product Owner Decision Log](../reviews/owner-decision-log.md). This ADR remains Proposed pending provider evidence and engineering ratification.

### P0 provider policy (D-22)
- P0 uses built-in, compiled-in providers only. External plugins and user-defined providers are excluded.
- Scan capability and cleanup capability are separate. The generic storage scanner is scan-only and never authorizes deletion.
- Provider paths and scopes are fixed by reviewed definitions; users may enable/disable a provider but cannot edit paths or widen scope.
- No provider is enabled for cleanup until exact paths, supported OS/filesystem versions, application-version assumptions, preserved entries, symlink/hard-link behavior, and positive/negative fixtures are verified and recorded.
- If application-closed state is required but cannot be reliably established, block/skip cleanup. Never terminate an application to satisfy a provider precondition.
- Provider failures are isolated. A provider cannot expand another provider's scope or fall back to generic recursive deletion.
- A confirmed provider safety defect requires quarantine and disablement.

### Provider evidence requirement (L-04)
Each provider must record verified platforms/versions, application version range where relevant, exact validated paths, preserved subpaths, positive and negative fixture results, symlink/hard-link/unexpected-entry behavior, verification date, reviewer/owner, and supporting sources. Unverified providers remain disabled for cleanup.
