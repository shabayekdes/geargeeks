# GearGeeks

**Your PC, Under Control.**

GearGeeks is a cross-platform desktop application for managing, analyzing, monitoring, and maintaining Windows, macOS, and Linux computers. It is designed for everyday computer users, software developers, and advanced users and system administrators.

> **Project status: documentation phase (pre-implementation).**
> This repository currently contains product and engineering documentation only. No Go code, Wails bindings, React components, or runnable application exist yet. Specifications and proposed decisions in this repository are drafts pending approval and are not implementation commitments.

## Why GearGeeks

PC maintenance is fragmented across platform-specific tools, command-line utilities, and cleaners with opaque behavior. Some of those tools require administrator or root access for the entire session, hide what they will delete, or treat any directory named `cache` as disposable.

GearGeeks takes the opposite approach:

- **Rootless by default.** The application never needs to run as root or Administrator.
- **Safe by design.** Cleanup is provider-scoped, previewed, dry-run, explicitly confirmed, revalidated, and audited.
- **Transparent.** Users see what will happen, where, how much space is involved, and whether recovery is possible — before anything is executed.
- **Cross-platform with clear adapters.** Platform differences are isolated rather than papered over.
- **No mandatory privileged daemon.** Elevation is requested only when necessary, on demand, and for a narrowly scoped operation using native platform mechanisms.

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

None of these modules is implemented yet. M03 and M04 together form the first delivery scope.

## Planned Technology Stack

| Layer | Technology |
|-------|------------|
| Core / backend | Go |
| Desktop framework | Wails v3 |
| Frontend | React + TypeScript |
| Styling | Tailwind CSS |

These technologies are the stated stack for the project. Detailed version floors, supported OS versions, and build tooling have not been approved yet (see the open questions in [Project Identity](docs/product/project-identity.md)).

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

Contributions are welcome. Because the project is at the documentation stage, the most useful contributions are rigorous review, clarifications, platform research, and well-scoped proposals. Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## Security

Do not open a public issue for a potential data-loss or privilege-escalation flaw. Follow the coordinated disclosure process in [SECURITY.md](SECURITY.md).

## License

No license has been selected yet. Until a license is added, the repository is not licensed for redistribution or reuse. License selection is tracked as an open question in [Project Identity](docs/product/project-identity.md#open-questions).
