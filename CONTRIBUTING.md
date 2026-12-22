# Contributing to GearGeeks

Thank you for your interest in GearGeeks. This project aims to be a serious, long-lived desktop product. That means contributions are judged not only on whether a feature works, but on whether it is safe, transparent, cross-platform, and maintainable.

> **Current phase: read-only Linux baseline implemented; pre-release (updated 2026-12-22).**
> Go packages, Wails v3 bindings, and React components exist for the read-only Linux `amd64` volume-discovery and bounded metadata-scanning baseline. Cleanup/mutation, persistence, packaging, new dependencies, and unverified platforms remain out of scope; P0 release is **NO-GO**. Contributions and review of the read-only baseline and its validation evidence are welcome; see the [Baseline Closure & Platform Validation Report](docs/reports/baseline-closure-platform-validation-report.md).

## Ways to Contribute

- Review specifications and acceptance criteria for gaps, ambiguity, or untestable claims.
- Propose improvements to the architecture or the safety model with clear trade-offs.
- Research platform behavior (Linux, Windows, macOS) needed by the filesystem adapters and cache providers.
- Design synthetic test fixtures and reference scenarios.
- Answer or refine the **Open Questions** recorded in the documentation.
- Review and test the implemented read-only Linux baseline, its validation evidence, and approved specifications.
- Propose changes to deferred capabilities only after their design and validation gates are explicitly approved.

## Before You Start

1. Read the [README](README.md), [Project Identity](docs/product/project-identity.md), and [Cleanup Safety Policy](docs/security/cleanup-safety-policy.md).
2. For a non-trivial change, open an issue describing the problem, the proposed change, and its architectural, security, and maintenance impact. The feature catalog is evolutionary, but new modules and new cleanup providers require explicit review.
3. Do not treat a **Proposed** decision or a proposed API as approved. If you believe an ADR is wrong, say so with reasoning rather than implementing around it.
4. Do not invent product decisions. If something is unresolved, document it under **Open Questions** and explain the implications.

## Core Engineering Principles

Every proposal and, later, every implementation must respect these principles:

1. Rootless-first architecture.
2. Safety-first operations.
3. Transparent operations — users understand what will happen before execution.
4. No arbitrary file deletion.
5. Never require running the entire application as root or Administrator.
6. Elevated permissions are requested only when necessary, on demand, and for narrowly scoped operations.
7. No mandatory privileged background daemon.
8. Use platform-native permission mechanisms: Polkit on Linux, UAC on Windows, and appropriate authorization mechanisms on macOS.
9. Cross-platform architecture with clear platform-specific adapters.
10. Testable, modular, maintainable code.

## Documentation Conventions

- Use requirement IDs (`SA-`, `SC-`, `AC-SA-`, `AC-SC-`) and reference them when adding or changing requirements.
- Use **MUST**, **MUST NOT**, **SHOULD**, **SHOULD NOT**, and **MAY** in the normative sense (RFC 2119 style) where behavior is mandatory or recommended. Explain the rationale when a rule exists for safety.
- State the status of a document or decision explicitly. Unapproved decisions stay **Proposed**.
- Use relative Markdown links between documents so they work in any checkout.
- Never claim that a capability is implemented, supported, or tested unless code and tests exist. Cross-platform support is only claimed after implementation and verification on that platform.
- Distinguish measured facts, reference observations, estimates, and proposals. The Ubuntu cleanup figures in [the reference scenarios](docs/testing/ubuntu-cleanup-reference-scenarios.md) are reference observations, not product guarantees or test thresholds.
- When changing a requirement, check the linked acceptance criteria, ADRs, safety policy, and architecture document for consistency.

## Adding or Changing a Cleanup Provider

Cleanup providers are the most safety-sensitive part of GearGeeks. A provider proposal must include:

- The provider's discovery rules and the exact paths or queries it relies on.
- Why the data is regenerable and what consumes it.
- Validation rules that prevent symlink traversal, mount-boundary surprises, and protected-path conflicts.
- What is explicitly **not** touched (configuration, credentials, user data, databases, volumes, profiles, projects).
- Required preconditions (for example, whether the application using the cache must be closed).
- Classification tier, cleaning strategy, recovery behavior, and failure handling.
- Cross-platform path research with sources, and fixture designs for each rule.
- Threat analysis following the [Cleanup Safety Policy](docs/security/cleanup-safety-policy.md).

Providers that delete by pattern, invoke shell commands, or depend on user-supplied configuration will receive additional scrutiny and may need an ADR.

## Testing Expectations

- Use the Go, frontend, and Wails validation commands recorded in the [Baseline Closure & Platform Validation Report](docs/reports/baseline-closure-platform-validation-report.md). Headless CI and jsdom tests do not replace real Ubuntu GNOME/GTK4/WebKitGTK desktop smoke.
- Prefer deterministic unit tests and synthetic fixtures over tests against a contributor's real machine.
- Destructive tests must operate only on temporary fixture trees and must guard against escaping their test root.
- Real-system validation is opt-in, documented, and run on a dedicated machine, VM, or container — never on a contributor's everyday environment without explicit consent.
- Never test cleanup against real databases, container volumes, browser profiles, or source checkouts.
- Scanner tests must cover permission errors, symlinks, hard links, sparse files, mount boundaries, and cancellation.
- Cleanup tests must prove that dry runs modify nothing and that changed targets are skipped after preview.

## Pull Request Process

- Keep changes focused and explain the motivation, scope, and any open questions.
- Link the related issue, specification, or ADR.
- Do not include unrelated formatting churn or generated artifacts.
- Ensure links are valid and no document claims unverified implementation.
- A maintainer reviews documentation changes for consistency with the safety model and the product boundaries.
- Do not create commits or push on another contributor's behalf without their approval.

## Current Scope Boundaries

Out of scope until explicitly approved:

- Destructive cleanup or any filesystem mutation, provider cleanup enablement, elevation/helper/daemon, or arbitrary path deletion.
- SQLite/history persistence, retained scan-detail/query surfaces (including largest-files RPC), and cleanup confirmation/audit storage.
- OS single-instance locking changes, packaging/signing, or release claims.
- New dependencies, toolchain changes, or CI hosting policy changes beyond the recorded minimal workflow.
- Claims of Windows/macOS support, Ubuntu 24.04 live validation, non-ext4/non-GNOME support, or production readiness without recorded evidence.

## Security Reports

Do not open a public issue for vulnerabilities or data-loss risks. Follow [SECURITY.md](SECURITY.md).

## Licensing and Code of Conduct

Apache License 2.0 has been selected by the project owner (D-01), but the canonical `LICENSE` file has not yet been added and a Code of Conduct has not yet been adopted. Until the canonical license file is present, do not treat the repository as having a complete license grant; contributions cannot be formally licensed until the license file and governance/CoC are in place. See the [Owner Decision Log](docs/reviews/owner-decision-log.md).
