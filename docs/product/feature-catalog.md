# Feature Catalog

**Status:** Draft product catalog — evolutionary, not a delivery commitment. Only a narrow read-only Linux `amd64` slice of M03 (Storage Overview and bounded metadata scanning) is implemented; M04 cleanup/mutation and all other modules are not implemented. P0 release remains NO-GO.

GearGeeks organizes its functionality into numbered modules. Module IDs are stable identifiers for planning, specifications, and future issues; they do not imply an implementation order beyond what is explicitly approved.

## Catalog Rules

- The catalog is **evolutionary**. New modules may be proposed later (using the next free `M` identifier) provided their architectural, security, and maintenance impact is evaluated and approved.
- An entry in this catalog is a **scope description**, not a claim that functionality exists.
- Module boundaries may be refined through approved proposals. Scope overlaps are resolved explicitly rather than duplicated in code.
- Safety-sensitive capabilities (deletion, privilege, system modification, automation) must comply with the [Cleanup Safety Policy](../security/cleanup-safety-policy.md) and the [Project Identity](project-identity.md) principles regardless of which module owns them.
- Proposed sequencing below requires product-owner approval and is not a committed roadmap.

## Priority Groups

| Group | Meaning |
|-------|---------|
| **First delivery** | Part of the initial major development scope: Storage Analyzer + Smart Cleanup. |
| **Foundational (proposed)** | Likely needed around the first delivery to provide a usable shell, settings, or read-only context. Scope is not approved. |
| **Later** | Planned modules that follow the first delivery. |
| **Cross-cutting** | Modules that apply across the application and need dedicated design before implementation. |

## Summary

| ID | Module | Primary Outcome | Proposed Group |
|----|--------|-----------------|----------------|
| M01 | System Dashboard | At-a-glance health and resource overview | Foundational (proposed) |
| M02 | Health Check | Guided diagnostics with explainable findings | Later |
| M03 | Storage Management | Understand disks, volumes, directories, and files | **First delivery** |
| M04 | System Cleanup | Safely reclaim known cache space | **First delivery** |
| M05 | Process Manager | Inspect and manage running processes | Later |
| M06 | Startup Manager | Inspect and manage startup entries | Later |
| M07 | Application Manager | Inventory installed applications and manage them | Later |
| M08 | Developer Tools | Developer environment insights and utilities | Later |
| M09 | Docker Manager | Inspect and manage Docker resources safely | Later |
| M10 | Security & Permissions Center | Understand permissions, elevation, and sensitive data | Cross-cutting |
| M11 | Smart Boost & Optimization | Explainable, reversible optimization recommendations | Later |
| M12 | Toolbox | Focused utilities under the same safety model | Later |
| M13 | Automation & Scheduling | Scheduled scans, reports, and approved workflows | Later |
| M14 | Settings & Personalization | Application settings, preferences, and privacy controls | Foundational (proposed) |
| M15 | Resource Monitor | Real-time and historical resource usage | Later |
| M16 | Services Manager | Inspect and manage system services | Later |
| M17 | Package Manager Center | Manage software through native package managers | Later |
| M18 | Advanced Search | Find files using structured criteria | Later |
| M19 | System Information | Detailed hardware, OS, and configuration inventory | Foundational (proposed) |
| M20 | Desktop Integration | Native notifications, tray, and desktop conventions | Foundational (proposed) |

---

## Module Details

### M01 — System Dashboard

**Purpose:** Give a single landing view of system status and quick access to deeper modules.

**Conceptual capabilities:**
- Summary cards for CPU, memory, storage, and basic system health.
- Disk-space warnings when a volume is nearly full or inode usage is high.
- Shortcuts to the active scan, cleanup history, and recent findings.
- Read-only by default; any action navigates to the owning module's confirmation flow.

**Interactions:** Aggregates data from M15, M02, M03, and M19. Does not implement its own scanner or cleanup logic.

**Safety notes:** Must not present stale data as live without a timestamp or show estimates as measured facts.

---

### M02 — Health Check

**Purpose:** Run a set of diagnostic checks and present prioritized, understandable findings.

**Conceptual capabilities:**
- Checks across storage pressure, permission problems, failed services, excessive resource use, and configuration issues.
- Each finding explains what was observed, why it matters, and what the user can do.
- Optional suggested fixes are always user-triggered and executed through the owning module's safe flow.

**Interactions:** Consumes M03, M15, M16, M19, and possibly platform health APIs. Findings may link to M04 cleanup previews when appropriate, but never bypass them.

**Safety notes:** No automatic "fix everything". Checks are read-only unless the user explicitly runs a remediation.

---

### M03 — Storage Management

**Purpose:** Help users understand what occupies storage across disks, volumes, directories, and files.

**Conceptual capabilities:**
- Disk and volume discovery with capacity, usage, free space, and inode information where available.
- Directory size analysis, large-file discovery, file-type distribution, and treemap visualization.
- Permission-aware scanning that reports partial results and errors honestly.
- Scan cancellation, history, and saved results.
- The first delivery is planned to include the Storage Analyzer. See the [Storage Analyzer specification](../specifications/storage-management/storage-analyzer.md).

**Interactions:** Uses M19 for volume metadata where helpful; feeds candidate discovery for M04; shares platform filesystem adapters with other modules.

**Safety notes:** Scanning is read-only. It does not follow symlinks by default and does not silently elevate. Analysis is not permission to delete.

---

### M04 — System Cleanup

**Purpose:** Reclaim disk space from known, regenerable caches using a safe, transparent workflow.

**Conceptual capabilities:**
- Provider-specific cache discovery (not name-based heuristics).
- Four-way classification: Tier 1 Known Safe Cache, Tier 2 Review Required, Tier 3 Protected/Sensitive, Unknown.
- Preview with explainable estimates.
- Dry run with zero filesystem modification.
- Explicit confirmation, target revalidation, safe execution, actual-space measurement, and audit history.
- Recovery through trash where technically appropriate; explicit explanation when recovery is impossible.
- The first delivery is planned to include Smart Cleanup. See the [Smart Cleanup specification](../specifications/storage-management/smart-cleanup.md).

**Interactions:** Consumes analyzer/volume data and the provider registry; relies on the safety layer; writes audit records. Other modules that delete files (for example M09, M11, M17) must use the same safety gates rather than their own deletion paths.

**Safety notes:** No arbitrary recursive deletion, no automatic deletion of Docker volumes, no cleanup without explicit approval even for Tier 1.

---

### M05 — Process Manager

**Purpose:** Show what is running and allow careful process management.

**Conceptual capabilities:**
- List processes with resource usage, ownership, parent relationships, and executable path.
- Inspect details and search/filter.
- Request polite termination first; force termination requires explicit confirmation and ownership/elevation checks.
- Explain when a process belongs to another user or a protected system service.

**Interactions:** Shares data and conventions with M15. Uses platform adapters for process enumeration and signals.

**Safety notes:** Process actions can lose unsaved work. Never kill system-critical or other users' processes without clear warning and required platform privileges.

---

### M06 — Startup Manager

**Purpose:** Make startup entries visible and controllable across platforms.

**Conceptual capabilities:**
- Inventory of login items, systemd user units, desktop autostart entries, Windows Run keys and scheduled tasks, macOS launch agents, and similar mechanisms through platform adapters.
- Show origin, impact, and enabled/disabled state.
- Enable/disable actions with explicit confirmation, backups where appropriate, and audit records.

**Interactions:** Overlaps M16 for services; M06 focuses on per-user/login startup, M16 on system services. Shared platform adapters.

**Safety notes:** Editing startup configuration can break login or system behavior. Changes must be reversible, scoped, and never execute arbitrary commands from imported configuration.

---

### M07 — Application Manager

**Purpose:** Show installed applications and support controlled uninstallation.

**Conceptual capabilities:**
- Inventory of installed applications with publisher, version, install location, and size estimates.
- Uninstall through native package managers or application uninstall mechanisms where available.
- Review of likely leftover user data before removal, with explicit per-item choices — never blind leftover deletion.

**Interactions:** Shares native package-manager integration with M17; leftover review uses safe classification and M04's guarded operations if cleanup is involved.

**Safety notes:** Uninstalling must not silently remove user documents or configuration. Unsupported or portable applications must be clearly identified rather than guessed at.

---

### M08 — Developer Tools

**Purpose:** Provide visibility into developer environments and toolchains.

**Conceptual capabilities:**
- Inventory of installed toolchains and versions managed by common tools.
- Detection of large development-related storage areas and caches, surfaced through M03 and M04 rather than a separate deletion engine.
- Environment diagnostics that help identify conflicts and misconfiguration.

**Interactions:** Feeds M04 cache providers for developer caches; uses M03 for storage views. Any future utility actions must follow the safety policy.

**Safety notes:** Must not modify project files, package manifests, or installed toolchains without explicit user action. Cache cleanup is delegated to M04.

---

### M09 — Docker Manager

**Purpose:** Inspect and manage Docker resources: containers, images, networks, and volumes.

**Conceptual capabilities:**
- Connect to the local Docker daemon/socket when available and show resource usage.
- Start, stop, inspect, and remove resources through Docker's own API.
- Prune unused images/build cache through an explicit preview and confirmation flow with clear warnings.
- Clearly distinguish images/build cache (potentially reclaimable) from volumes and container data (protected).

**Interactions:** Uses Docker APIs, not raw deletion of Docker's storage directories. May rely on audit and the safety approval flow. Interacts conceptually with M16 for the Docker service.

**Safety notes:** **Docker volumes and container data must never be automatically deleted.** No cleanup rule in M04 may delete Docker storage files directly. Docker availability differs by platform and setup; connection failures must be reported honestly.

---

### M10 — Security & Permissions Center

**Purpose:** Make permissions, elevated operations, sensitive locations, and the audit trail understandable.

**Conceptual capabilities:**
- View protected-path configuration and why paths are protected.
- View cleanup/audit history and elevation requests that occurred.
- Inspect file permissions for selected paths and surface risky configurations without changing them silently.
- Explain which operations need elevation and how the native prompt works.

**Interactions:** Reads audit records and safety policy; presents information from other modules. May provide permission-related diagnostics to M02.

**Safety notes:** Read-only by default. Any remediation is explicit and audited. Must not expose other users' sensitive file contents or secrets.

---

### M11 — Smart Boost & Optimization

**Purpose:** Offer explainable optimization suggestions without "magic" destructive tuning.

**Conceptual capabilities:**
- Recommendations based on observed resource usage, startup load, and storage pressure.
- Each recommendation explains expected benefit, risk, and how to reverse it.
- Actions are executed through the owning module's safe flow (for example startup changes via M06, cache cleanup via M04).

**Interactions:** Consumes data from M15, M06, M03, and M04.

**Safety notes:** No registry "cleaners", no uninspectable system tweaks, no disabling security features, no automatic execution. Every change must be reversible or explicitly warned as not reversible.

---

### M12 — Toolbox

**Purpose:** Host small, focused utilities that do not warrant their own module.

**Conceptual capabilities:** To be defined by approved proposals. Candidate utilities might include checksums, file metadata inspection, or network diagnostics, but none is approved yet.

**Interactions:** Uses shared platform adapters and UI patterns.

**Safety notes:** Any utility that modifies or deletes user data must follow the [Cleanup Safety Policy](../security/cleanup-safety-policy.md) and classification model. Utilities must be local, explainable, and free of arbitrary command execution.

---

### M13 — Automation & Scheduling

**Purpose:** Let users schedule recurring analysis and reporting workflows.

**Conceptual capabilities:**
- Scheduled scans and health checks with notification of results.
- User-defined workflows built from existing safe operations.
- History of scheduled runs and failures.

**Interactions:** Uses M03, M02, M04, M14, M20. Scheduling must not require a privileged background daemon; implementation approach is undecided.

**Safety notes:** **Explicit confirmation for cleanup is a core principle.** A schedule must not bypass the preview/dry-run/confirmation/revalidation workflow. Any future unattended behavior requires a separate approved policy decision and must never automatically delete Docker volumes, databases, profiles, projects, or other protected data.

---

### M14 — Settings & Personalization

**Purpose:** Centralize application configuration and user preferences.

**Conceptual capabilities:**
- General settings, appearance, language, notification preferences, and privacy controls.
- Scan exclusions and user-added protected paths (subject to safety policy).
- Audit history retention settings within policy limits.
- Storage location for app preferences and history, clearly documented.

**Interactions:** Read by all modules; platform-specific location handled by adapters.

**Safety notes:** Settings must not be able to disable minimum protected-path guarantees or the confirmation workflow. Configuration changes that weaken safety require an approved policy change, not a hidden preference.

---

### M15 — Resource Monitor

**Purpose:** Show real-time and recent-history resource usage.

**Conceptual capabilities:**
- CPU, memory, disk I/O, network throughput, and possibly GPU utilization where available.
- Per-process or per-volume breakdowns with sampling intervals.
- Pause/resume and configurable history window.
- Charts with clear sampling and accuracy notes.

**Interactions:** Shares platform data collection with M01 and M05; does not perform cleanup or process termination itself.

**Safety notes:** Read-only monitoring. No privileged daemon; collection runs within the application process.

---

### M16 — Services Manager

**Purpose:** Inventory and control system services (systemd units, Windows services, launchd services) through native interfaces.

**Conceptual capabilities:**
- List services with state, startup type, description, and owning unit/package where available.
- Start, stop, restart, enable, or disable with confirmation and clear impact warnings.
- Show recent failures and dependency hints.

**Interactions:** Uses native service APIs; elevation on demand through platform mechanisms. Complements M06.

**Safety notes:** System-critical services must be clearly marked; actions require native authorization and audit records. Never edit service definitions by raw text manipulation when a native interface exists.

---

### M17 — Package Manager Center

**Purpose:** Provide a unified view over native package managers and software sources.

**Conceptual capabilities:**
- Inventory installed packages and available updates from supported native managers on each platform.
- Search and install/uninstall via the native package manager's own interfaces.
- Package cache management is delegated to M04 cache providers; no direct deletion of package databases.

**Interactions:** Native package-manager adapters; shares inventory concepts with M07; M04 for package-manager caches.

**Safety notes:** Invoking package managers can run maintainer scripts with elevated privileges; this requires particularly careful scope, user consent, and source trust. No shell interpolation of package names. The scope of supported managers is undecided.

---

### M18 — Advanced Search

**Purpose:** Find files and directories using structured criteria across analyzed locations.

**Conceptual capabilities:**
- Search by name, extension, type, size range, age, and location, using scan data where available.
- Sortable/filterable results and reveal-in-file-manager actions.
- Future content search only if privacy and performance implications are approved.

**Interactions:** Uses indexed results from M03 or performs its own read-only traversal through the same scanner interfaces.

**Safety notes:** Search is read-only. Any deletion from search results is out of scope for the initial design and must never become a generic deletion path; future actions must route through approved operations.

---

### M19 — System Information

**Purpose:** Present detailed hardware, operating system, and configuration information.

**Conceptual capabilities:**
- OS version, kernel, architecture, firmware/BIOS where available, CPU, memory modules, storage devices, graphics, network adapters, and uptime.
- Export/copy summary for support purposes, with a review step before sharing.
- Clearly indicate unavailable or unreliable fields.

**Interactions:** Supplies metadata to M01, M02, and M03; relies on platform adapters.

**Safety notes:** Read-only. Some hardware details may be sensitive identifiers or require elevation on certain platforms; unavailable data must not be fabricated, and collection should avoid unnecessary elevation.

---

### M20 — Desktop Integration

**Purpose:** Fit naturally into each desktop environment.

**Conceptual capabilities:**
- Native notifications for scan or health events, subject to user preferences.
- Tray/menu-bar presence and close-to-tray behavior where supported.
- File manager integration ("reveal in folder"), theme and high-DPI support, keyboard shortcuts.
- Optional auto-start of the user application UI only, never a privileged daemon.

**Interactions:** Used by all modules for notifications and navigation; platform-specific packaging concerns.

**Safety notes:** Notifications must not expose sensitive paths on the lock screen without user consent. Auto-start must remain user-controlled and unprivileged.

---

## Cross-Cutting Capabilities

Several capabilities are not separate modules but must be designed once and reused:

| Capability | Description | Primary References |
|------------|-------------|--------------------|
| Platform adapters | Volume discovery, file identity, allocated size, symlink/reparse handling, permissions, trash, elevation | [ADR-0004](../decisions/ADR-0004-cross-platform-filesystem-abstraction.md) |
| Safety layer | Protected paths, path canonicalization, permission model, revalidation | [Cleanup Safety Policy](../security/cleanup-safety-policy.md) |
| Classification | Tier 1/2/3/Unknown, file categories, protected classification | [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) |
| Provider registry | Reviewed, versioned cache discovery and cleaning rules | [Cache Providers](../specifications/storage-management/cache-providers.md), [ADR-0003](../decisions/ADR-0003-cache-provider-registry.md) |
| Audit | Append-only records of executed operations and outcomes | [Smart Cleanup](../specifications/storage-management/smart-cleanup.md) |
| Event/command boundary | Wails commands and events between Go backend and React frontend | [Storage Module Architecture](../architecture/storage-module-architecture.md) |

## Evolution Process

To propose a new module or a material scope change:

1. Describe the user problem, target users, and why an existing module cannot own it.
2. Evaluate architectural impact: which modules and adapters it touches, whether it fits existing package boundaries, and its state/data needs.
3. Evaluate security impact: whether it reads, modifies, or deletes files; requires elevation; exposes sensitive information; or runs in the background. If it deletes anything, it must comply with the Cleanup Safety Policy.
4. Evaluate maintenance impact: platform differences, dependency additions, test burden, and long-term support.
5. Document unresolved questions and obtain product-owner approval before implementation.

## Open Questions

| # | Question | Implication |
|---|----------|-------------|
| FC-1 | Which modules beyond M03/M04 are required for the first usable release (for example M01, M14, M19)? | Determines scaffolding and minimum UI shell; not yet approved. |
| FC-2 | Should M06 (Startup) and M16 (Services) remain separate? | Overlapping scope on some platforms; affects module boundaries and navigation. |
| FC-3 | Should M02 Health Check own remediation suggestions or only diagnostics? | Affects safety review and how findings connect to M04 and other modules. |
| FC-4 | What utilities, if any, belong in M12 Toolbox? | Scope is intentionally open; each utility requires its own proposal. |
| FC-5 | What is the scope of M18 Advanced Search beyond scan results? | Content search raises privacy, indexing, and performance questions. |
| FC-6 | Which package managers and platforms will M17 support? | Affects adapter effort and security review. |
| FC-7 | How should M13 automation interact with explicit cleanup confirmation? | Cannot be resolved by bypassing the safety workflow; needs a policy decision. |
| FC-8 | What is the approved roadmap ordering after the first delivery? | Current grouping is a proposal only. |
