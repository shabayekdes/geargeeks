# Security Policy

GearGeeks is a system-management suite that will analyze filesystems and, in carefully scoped cases, delete cache data. Security and data-loss bugs are treated as serious defects.

> **Project status (updated 2026-12-22):** read-only Linux `amd64` baseline implemented; pre-release. No cleanup, mutation, persistence, privilege escalation, or release packaging exists yet. This policy describes how security reports are handled and what the project considers security-relevant; it does not imply that unimplemented features are available. See the [Baseline Closure & Platform Validation Report](docs/reports/baseline-closure-platform-validation-report.md).

## Supported Versions

No versions have been released. The current read-only Linux baseline and documentation drafts are pre-release material and are not a supported release.

## Reporting a Vulnerability

Do **not** open a public GitHub issue for a potential security or data-loss vulnerability.

Use GitHub's private vulnerability reporting for this repository:

<https://github.com/shabayekdes/geargeeks/security/advisories/new>

If private reporting is unavailable, contact the repository owner through GitHub and ask for a private channel before sharing details.

Please include:

- A clear description of the issue and the affected document, proposed component, or (in the future) version.
- Reproduction steps or a concrete scenario.
- The expected behavior and the actual or predicted unsafe behavior.
- Potential impact: data loss, privilege escalation, bypass of confirmation, exposure of sensitive paths or credentials, and so on.
- Any suggested mitigation.
- Whether you plan to publish or demonstrate the issue elsewhere.

Do **not** include real secrets, credentials, personal file contents, or other people's data in a report. Use synthetic examples.

## What Counts as a Security Issue

The following categories are treated as security-relevant for the implemented read-only baseline and, when separately approved, future cleanup and other features:

- Unintended deletion or modification of user data.
- Deleting, modifying, or bypassing **protected paths**.
- Following symlinks, Windows junctions, or other reparse points during cleanup or in a way that escapes the scan or cleanup scope.
- Time-of-check-to-time-of-use (TOCTOU) races that cause a different file or directory to be affected than the one that was previewed and confirmed.
- Path traversal, path normalization, case-folding, alias, bind-mount, or mount-boundary escapes.
- Any API or configuration path that enables arbitrary file deletion.
- Bypassing explicit confirmation, dry-run, or preview binding.
- Unrequested, persistent, or overly broad elevation (running the whole application elevated, a privileged daemon, or a helper accepting arbitrary commands or paths).
- Creating or invoking shell commands with user-controlled or path-controlled input.
- Provider discovery that touches credentials, authentication caches, browser profiles, IDE settings, databases, or container volumes outside the documented contract.
- Silent suppression of permission errors that causes a partial scan to be presented as complete or empty.
- Audit records that misrepresent what was deleted or can be trivially altered or removed by an unprivileged cleanup.
- Exposure of sensitive path information, scan results, or audit history to other local users.

Design-stage reports are also welcome: a flaw in the safety model, an ambiguous requirement that would lead to unsafe implementation, or a missing threat in the [Cleanup Safety Policy](docs/security/cleanup-safety-policy.md).

## Out of Scope for This Phase

- Issues that require access to a machine the reporter does not own or have permission to test.
- Reports about unimplemented features that are already documented as open questions or known limitations.
- Social engineering, physical access, or denial-of-service against hosting infrastructure.
- Generic dependency scanner output without a demonstrated impact on GearGeeks.

## Handling and Disclosure

- Maintainers will acknowledge a report as soon as practical and will coordinate a fix and disclosure timeline with the reporter. No fixed response-time service level is promised while the project is pre-release.
- Reporters are asked to give the maintainers a reasonable opportunity to address the issue before public disclosure.
- Good-faith research that follows this policy and avoids privacy violations, data destruction, and service disruption is welcome and will not be pursued by the project.
- Credit will be given to reporters who want it, unless they prefer to remain anonymous.
- No bug bounty or payment is offered or implied.

## Safe Research Guidelines

- Test only on systems you own or are authorized to use.
- Prefer synthetic fixtures over real user data.
- Never demonstrate a cleanup flaw by deleting data you do not own or cannot restore.
- Avoid broad scans or destructive tests on shared or production systems.
- Stop and report immediately if you encounter real credentials or personal data.

## Related Documents

- [Cleanup Safety Policy](docs/security/cleanup-safety-policy.md)
- [Protected Paths](docs/specifications/storage-management/protected-paths.md)
- [Smart Cleanup Specification](docs/specifications/storage-management/smart-cleanup.md)
- [Acceptance Criteria](docs/specifications/storage-management/acceptance-criteria.md)
- [Baseline Closure & Platform Validation Report](docs/reports/baseline-closure-platform-validation-report.md)
