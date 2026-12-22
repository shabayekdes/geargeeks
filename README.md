# GearGeeks

**Your PC, Under Control.**

GearGeeks is a cross-platform desktop application for managing, analyzing, monitoring, and maintaining computers. The approved P0 support target is Ubuntu 24.04 LTS Desktop and Ubuntu 26.04 LTS Desktop on x86_64; Windows and macOS are future platform targets, not current support claims. It is designed for everyday computer users, software developers, and advanced users and system administrators.

> **Project status: read-only Linux baseline implemented (pre-release; no cleanup; updated 2026-12-22).**
> The repository now contains Go packages, Wails v3 bindings, React components, and a runnable read-only Linux `amd64` Storage Analyzer baseline (volume discovery and bounded metadata scanning). Cleanup/mutation, persistence, packaging, and release approval are not implemented; P0 release remains **NO-GO**. Automated validation and a live GTK4/WebKitGTK desktop smoke were exercised on Ubuntu 26.04 LTS x86_64; Ubuntu 24.04 LTS live validation remains pending. See the [Owner Decision Log](docs/reviews/owner-decision-log.md) and [Baseline Closure & Platform Validation Report](docs/reports/baseline-closure-platform-validation-report.md); earlier documentation-phase status is retained in dated reports.

## Why GearGeeks

PC maintenance is fragmented across platform-specific tools, command-line utilities, and cleaners with opaque behavior. Some of those tools require administrator or root access for the entire session, hide what they will delete, or treat any directory named `cache` as disposable.

GearGeeks takes the opposite approach:

- **Rootless by default.** The application never needs to run as root or Administrator.
- **Safe by design.** Cleanup is provider-scoped, previewed, dry-run, explicitly confirmed, revalidated, and audited.
- **Transparent.** Users see what will happen, where, how much space is involved, and whether recovery is possible — before anything is executed.
- **Cross-platform with clear adapters.** Platform differences are isolated rather than papered over.
- **No elevation in P0.** The first delivery never requests sudo/Polkit or uses a privileged helper/daemon. Any future elevated capability requires a separate threat model and approval.

## Initial Product Focus

The first major development scope is **Storage Analyzer + Smart Cleanup**:

1. Discover disks and volumes and show accurate usage.
2. Analyze directory sizes, large files, file types, and storage distribution.
3. Discover known caches using **provider-specific rules**.
4. Classify items as known safe cache, review required, protected/sensitive, or unclassified.
5. Generate a preview and estimate reclaimed space.
6. Execute a **dry run** without modifying anything.
7. Obtain explicit user confirmation.
8. Revalidate targets and execute the cleanup safely.
9. Measure actual reclaimed space and record audit history.

See the [Storage Management specification](docs/specifications/storage-management/overview.md) for the full requirements.

## Feature Catalog

The product catalog is evolutionary. The current modules are documented in the [Feature Catalog](docs/product/feature-catalog.md):

| ID | Module | ID | Module |
|----|--------|----|--------|
| M01 | System Dashboard | M11 | Smart Boost & Optimization |
| M02 | Health Check | M12 | Toolbox |
| M03 | Storage Management | M13 | Automation & Scheduling |
| M04 | System Cleanup | M14 | Settings & Personalization |
| M05 | Process Manager | M15 | Resource Monitor |
| M06 | Startup Manager | M16 | Services Manager |
| M07 | Application Manager | M17 | Package Manager Center |
| M08 | Developer Tools | M18 | Advanced Search |
| M09 | Docker Manager | M19 | System Information |
| M10 | Security & Permissions Center | M20 | Desktop Integration |

Only a narrow read-only Linux `amd64` slice of M03 (Storage Overview and bounded metadata scanning) is implemented. M04 destructive cleanup and the remaining analyzer, query, persistence, and UI surfaces are not implemented; cleanup remains **NO-GO**. M03 and M04 together form the first delivery scope.

## Planned Technology Stack

| Layer | Technology |
|-------|------------|
| Core / backend | Go |
| Desktop framework | Wails v3 |
| Frontend | React + TypeScript |
| Styling | Tailwind CSS |

The approved direction is Go (minimum 1.26; development/CI 1.27, subject to compatibility validation), Wails v3, React 19, TypeScript, and Tailwind CSS 4. See the [Owner Decision Log](docs/reviews/owner-decision-log.md) for the P0 platform matrix and validation gates.

## Documentation

| Area | Documents |
|------|-----------|
| Product | [Project Identity](docs/product/project-identity.md) · [Feature Catalog](docs/product/feature-catalog.md) |
| Storage specification | [Overview](docs/specifications/storage-management/overview.md) · [Storage Analyzer](docs/specifications/storage-management/storage-analyzer.md) · [Smart Cleanup](docs/specifications/storage-management/smart-cleanup.md) · [Cache Providers](docs/specifications/storage-management/cache-providers.md) · [Protected Paths](docs/specifications/storage-management/protected-paths.md) · [Acceptance Criteria](docs/specifications/storage-management/acceptance-criteria.md) |
| Architecture | [Storage Module Architecture](docs/architecture/storage-module-architecture.md) |
| Security | [Cleanup Safety Policy](docs/security/cleanup-safety-policy.md) · [Security Reporting](SECURITY.md) |
| Decisions | [ADR-0001: Storage Scanning Architecture](docs/decisions/ADR-0001-storage-scanning-architecture.md) · [ADR-0002: Cleanup Safety Model](docs/decisions/ADR-0002-cleanup-safety-model.md) · [ADR-0003: Cache Provider Registry](docs/decisions/ADR-0003-cache-provider-registry.md) · [ADR-0004: Cross-Platform Filesystem Abstraction](docs/decisions/ADR-0004-cross-platform-filesystem-abstraction.md) |
| Testing | [Ubuntu Cleanup Reference Scenarios](docs/testing/ubuntu-cleanup-reference-scenarios.md) |

All decisions marked **Proposed** have not been ratified. Open questions that need product-owner input are listed inside each document.

## Contributing

Contributions are welcome. The active implementation baseline is the read-only Linux `amd64` storage analyzer; cleanup/mutation, persistence, new dependencies, and unverified platforms remain out of scope until separately approved. Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## Security

Do not open a public issue for a potential data-loss or privilege-escalation flaw. Follow the coordinated disclosure process in [SECURITY.md](SECURITY.md).

## License

Apache License 2.0 has been selected by the project owner. The canonical LICENSE file still needs to be added; until that file is present, do not treat this repository as having a complete license grant. See the [Owner Decision Log](docs/reviews/owner-decision-log.md).


## Current P0 Platform Scope

See [Owner Decision Log](docs/reviews/owner-decision-log.md) for the authoritative platform/filesystem matrix, safety gates, and unresolved technical validation. The historical independent review is retained unchanged.
