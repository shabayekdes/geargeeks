# Project Identity

**Status:** Draft product documentation — updated 2026-12-22 for the implemented read-only Linux `amd64` baseline. Product-owner decisions are recorded in [Owner Decision Log](../reviews/owner-decision-log.md); cleanup/mutation and P0 release remain NO-GO, and Ubuntu 24.04 live validation remains pending. The earlier pre-implementation framing is preserved in dated review reports and the [Baseline Closure & Platform Validation Report](../reports/baseline-closure-platform-validation-report.md).

## At a Glance

| Field | Value |
|-------|-------|
| Name | GearGeeks |
| Tagline | *Your PC, Under Control.* |
| Description | Cross-platform PC management suite |
| Repository | <https://github.com/shabayekdes/geargeeks> |
| Platforms (intended) | Linux, Windows, macOS |
| Backend / core | Go |
| Desktop framework | Wails v3 |
| Frontend | React, TypeScript, Tailwind CSS |
| Target users | Everyday computer users, software developers, advanced users and system administrators |
| Current phase | Read-only Linux `amd64` Storage Analyzer baseline implemented and validated on Ubuntu 26.04; P0 release NO-GO |
| First development scope | Storage Analyzer + Smart Cleanup (modules M03 and M04); only narrow read-only M03 slice implemented |
| License | Apache-2.0 selected (D-01); canonical LICENSE file still required |

## Purpose

GearGeeks exists to give people a single, trustworthy desktop application for understanding and maintaining their computers across Linux, Windows, and macOS.

System information, storage analysis, cleanup, process management, startup configuration, developer tooling, and container management are usually spread across unrelated tools with inconsistent terminology and uneven safety guarantees. Cleanup tools in particular are often opaque: they may require full administrator rights, hide what they intend to remove, rely on fragile directory-name heuristics, or fail to distinguish a disposable cache from a database or a source repository.

GearGeeks aims to replace that fragmentation with software that is:

- **Understandable** — it explains what it found, what it proposes to do, and what the consequences are.
- **Safe** — it refuses arbitrary deletion and treats user data as something to preserve, not something to reclaim.
- **Rootless by default** — it works within the user's normal privileges and asks for narrowly scoped elevation only when an operation genuinely requires it.
- **Cross-platform** — it shares one architecture while respecting the real differences between operating systems rather than assuming Unix semantics everywhere.
- **Maintainable** — it is modular and testable, so features can evolve without weakening the safety model.

## Vision

A computer should not require a collection of privileged, destructive scripts to stay healthy. GearGeeks should become the desktop tool a user opens when they want to know what is happening on their machine, reclaim space safely, diagnose a problem, or manage system resources — and never have to wonder what it is about to delete.

## Target Users

### Everyday Computer Users

They want their machine to stay fast, healthy, and uncluttered without learning command-line tools or risking important files. They need plain-language explanations, strong defaults, and clear confirmation of anything destructive.

What GearGeeks should offer them:

- A clear view of disk space and what is using it.
- Safe, explained cleanup of known caches with a preview and dry run.
- Health checks and information without jargon or hidden changes.
- No requirement to run the application as Administrator or root.

### Software Developers

Developers accumulate large toolchains, package manager caches, container images and volumes, IDE data, and source trees. A large directory is often expensive to recreate and must not be treated as waste.

What GearGeeks should offer them:

- Storage analysis that distinguishes caches from projects and knows about developer toolchains.
- Provider-specific cache discovery (for example npm, uv, Composer, mise, and IDE caches) with precise boundaries.
- Docker and Podman awareness that respects volumes and container data.
- Developer-oriented diagnostics, without interfering with running builds or losing uncommitted work.

### Advanced Users and System Administrators

They understand system internals and expect precision, auditability, and control. They will notice if a size number is misleading, if permission errors are hidden, or if an operation quietly runs with more privilege than needed.

What GearGeeks should offer them:

- Accurate logical versus allocated size reporting and honest partial-scan results.
- Transparent, narrowly scoped elevation through native mechanisms.
- Auditable cleanup history with measured outcomes.
- Extensible, reviewable rules rather than opaque heuristics.

## Core Engineering Principles

These principles are binding for every module and every future contribution. They are expanded with normative safety rules in the [Cleanup Safety Policy](../security/cleanup-safety-policy.md).

### 1. Rootless-first architecture

The application runs as the logged-in user under normal privileges. All features must be designed to work without root or Administrator rights; any operation that genuinely cannot is an exception that must be narrowly scoped.

### 2. Safety-first operations

When safety and convenience conflict, safety wins. A scan may be partial; a cleanup may refuse an item, stop, or ask the user to do something first. It must never trade user data for a smoother experience.

### 3. Transparent operations

Before execution, users must understand what will happen: which paths are affected, how much space may be reclaimed, whether the action is reversible, and what might still be running. Results must distinguish facts from estimates.

### 4. No arbitrary file deletion

GearGeeks is not a general-purpose file deletion tool. Cleanup targets come only from explicitly defined, reviewed providers and must pass the safety gates. There is no "delete this path" command or UI affordance.

### 5. Never require running the entire application as root or Administrator

The desktop application itself is never launched elevated. Elevating the whole process would give every module and every UI component system-wide power.

### 6. Elevated permissions only when necessary, on demand, and narrowly scoped

When an operation truly needs elevation, GearGeeks asks for it at the moment of the operation and limits the request to that specific, already-validated task.

### 7. No mandatory privileged background daemon

GearGeeks does not require an always-on service running as root or Administrator to function. Features that would benefit from background execution must be designed without that requirement.

### 8. Platform-native permission mechanisms

Elevation uses the operating system's own consent mechanism:

| Platform | Intended mechanism |
|----------|--------------------|
| Linux | Polkit when elevation is needed |
| Windows | User Account Control (UAC) when elevation is needed |
| macOS | Appropriate system authorization mechanisms |

The concrete integration for each platform is not yet designed and must be validated before it is claimed as supported.

### 9. Cross-platform architecture with clear platform-specific adapters

Shared domain logic should be platform-neutral. Differences in filesystem behavior, permissions, elevation, trash/recovery, and system APIs live in clearly bounded adapters. Cross-platform support is a testing commitment: a platform is only claimed as supported after implementation and verification on that platform.

### 10. Testable, modular, maintainable code

Safety-critical behavior — path validation, cleanup eligibility, dry-run guarantees, revalidation — must be testable in isolation with deterministic fixtures. Package boundaries and dependency direction are evaluated before implementation (see the [Storage Module Architecture](../architecture/storage-module-architecture.md)).

## Platform Intent

The target platforms are Linux, Windows, and macOS. At this stage these are **intended** platforms, not verified support claims.

Known areas where behavior differs materially and must be handled by adapters:

- Path syntax, separators, case sensitivity, and Unicode normalization.
- Symlinks, Windows junctions and reparse points, and macOS aliases.
- File identity (device/inode versus volume/file ID) and hard-link accounting.
- Allocated space for sparse, compressed, cloned, or copy-on-write files.
- Mount and volume boundaries, including bind mounts, APFS volumes, and network shares.
- Filesystem metadata and permission models.
- Trash/recovery facilities and whether they work across volumes.
- Elevation and authorization mechanisms.

## Scope and Anti-Goals

In scope for the product: system analysis, monitoring, maintenance, and safe management of the local computer through a desktop UI.

Explicit anti-goals derived from the engineering principles:

- Running the entire desktop application as root or Administrator.
- Installing a mandatory privileged daemon.
- Providing a generic recursive-deletion or arbitrary-path deletion feature.
- Adding any feature that requires root or Administrator access as a precondition for ordinary use.
- Claiming cross-platform support without implementation and testing.
- Treating the existence of a directory named `cache`, or large directory size, as proof that data is safe to delete.

Additional product boundaries (for example, whether GearGeeks will ever include backup, antivirus, or partitioning features) have not been decided and are not assumed by this documentation.

## Current Phase

The repository began in a documentation-first phase with five goals: establish product identity and the feature catalog, specify Storage Analyzer + Smart Cleanup, evaluate proposed architecture decisions, capture cleanup reference scenarios, and surface open questions instead of inventing answers.

As of 2026-12-22, the baseline has moved into a narrow **read-only Linux `amd64` implementation phase**:

- **Implemented:** rootless volume discovery for verified ext4 volumes, bounded metadata-only directory scanning with cooperative cancellation and hard-link accounting, a minimal Wails v3/React Storage Overview and scan UI, generated bindings, automated Go/Vitest tests, and a minimal headless CI workflow.
- **Validation:** automated suites and a live GNOME GTK4/WebKitGTK desktop smoke were exercised on Ubuntu 26.04 LTS x86_64. Ubuntu 24.04 LTS live validation, hosted CI execution, performance acceptance, and formal ADR ratification remain pending. See the [Baseline Closure & Platform Validation Report](../reports/baseline-closure-platform-validation-report.md).
- **Not implemented:** destructive cleanup/mutation, cache providers, SQLite/history persistence, protected-path enforcement for cleanup, OS single-instance lock, largest-files/query RPC surfaces, packaging/signing, and Windows/macOS adapters.
- **Release status:** **NO-GO** for P0 release and cleanup; the owner decision log and implementation readiness gates remain authoritative.

## Open Questions

The questions below are preserved from the original documentation phase. Many now have recorded owner decisions in the [Owner Decision Log](../reviews/owner-decision-log.md) (including D-01, D-03, D-04, and D-11); the table remains as historical framing of unresolved product questions.

| # | Question | Implication |
|---|----------|-------------|
| PI-1 | Which license will the project use? | Apache-2.0 selected (D-01); canonical `LICENSE`, attribution, and dependency-license review still pending before a complete license grant. |
| PI-2 | What governance, maintainer roles, and Code of Conduct will apply? | Affects contribution process, enforcement, and decision-making authority. |
| PI-3 | What are the minimum supported OS versions and architectures? | D-03 selects Ubuntu 24.04/26.04 LTS Desktop x86_64 with GNOME/ext4; Ubuntu 24.04 live validation remains pending and drives adapter/test claims. |
| PI-4 | Will the application collect telemetry or crash reports? | Must be decided before any networking, privacy notice, or diagnostics design; local-first operation is assumed but not formally decided. |
| PI-5 | Which languages and locales are required at launch? | Affects UI architecture, event/error messages, and documentation. |
| PI-6 | What release, versioning, and signing/notarization strategy will be used? | Affects packaging and trust; not part of the current phase. |
| PI-7 | Which module comes after M03/M04, and which supporting modules are required for the first usable release? | The feature catalog proposes sequencing, but it is not approved. |

## Related Documents

- [Feature Catalog](feature-catalog.md)
- [Storage Management Specification](../specifications/storage-management/overview.md)
- [Cleanup Safety Policy](../security/cleanup-safety-policy.md)
- [Storage Module Architecture](../architecture/storage-module-architecture.md)
- [Contributing Guide](../../CONTRIBUTING.md)


## 10. Owner Decision Addendum — 2026-12-21

See [Owner Decision Log](../reviews/owner-decision-log.md) for the authoritative record.

- License selected: Apache License 2.0. The repository still requires the canonical LICENSE file before the license grant is complete.
- P0 platform: Ubuntu 24.04 LTS Desktop and Ubuntu 26.04 LTS Desktop, x86_64. GNOME is the officially targeted desktop environment (test status is tracked in the validation reports; Ubuntu 24.04 LTS live validation remains pending); other desktop environments best-effort.
- P0 filesystem: ext4 official; XFS/Btrfs/NTFS/exFAT scan-only best-effort. External drives scan-only; network filesystems, Ubuntu Server, WSL, ARM64, Windows, and macOS outside P0.
- Technology direction: Go 1.26 minimum, Go 1.27 development/CI (compatibility validation pending), Wails v3, React 19, TypeScript, Tailwind CSS 4.
- P0 is rootless and offline-first; no elevation, telemetry, usage tracking, or remote crash reporting.
- These decisions do not mean the platform adapters, Wails integration, provider paths, or cleanup safety mechanisms have been implemented or verified.
