// Package paths implements the protected-path resolver and identity-aware
// safety layer for GearGeeks cleanup operations.
//
// Policy.go defines the minimum protected-path catalogue (D-18). Entries are
// the approved P0 minimum: user-critical, system-critical, and runtime-critical
// paths. The catalogue is compiled-in and immutable after construction; it
// cannot be weakened through settings, provider rules, or API parameters.
//
// Paths are local display context and must never be persisted in audit
// history. Exact per-platform canonicalization and negative fixtures are
// required before cleanup activation (D-18); this file defines the catalogue
// structure and the P0 minimum, pending platform-specific verification.

package paths

import (
	"fmt"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

// MinimumProtectedCatalogue returns the D-18 P0 minimum protected-path
// catalogue. These paths are the required minimum; platform-specific
// equivalents and additional locations are pending per-platform verification
// and must not be added without owner approval.
//
// User-critical paths are protected from cleanup but may be read-only scanned.
// System-critical and runtime-critical paths are protected from cleanup.
//
// Narrow cache exceptions (e.g. Chrome HTTP/CRX cache subdirectories, AWS CLI
// cache inside ~/.aws) are NOT included here; they are centrally approved
// policy entries paired with specific providers (D-17), not provider
// declarations.
func MinimumProtectedCatalogue() *Catalogue {
	roots := []ProtectedRoot{
		// User-critical: personal data directories.
		{mustRoot("/home/user/Documents"), ProtectionClassUserCritical, "user documents", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/home/user/Desktop"), ProtectionClassUserCritical, "user desktop", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/home/user/Downloads"), ProtectionClassUserCritical, "user downloads", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/home/user/Pictures"), ProtectionClassUserCritical, "user pictures", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/home/user/Videos"), ProtectionClassUserCritical, "user videos", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/home/user/Music"), ProtectionClassUserCritical, "user music", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/home/user/.ssh"), ProtectionClassUserCritical, "SSH keys and config", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/home/user/.gnupg"), ProtectionClassUserCritical, "GPG data", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/home/user/.config"), ProtectionClassUserCritical, "user configuration", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/home/user/.local/share"), ProtectionClassUserCritical, "user local application data", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},

		// System-critical: operating system and boot components.
		{mustRoot("/etc"), ProtectionClassSystemCritical, "system configuration", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/boot"), ProtectionClassSystemCritical, "boot files", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/usr"), ProtectionClassSystemCritical, "system binaries and libraries", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/bin"), ProtectionClassSystemCritical, "system binaries (merged-/usr alias)", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/sbin"), ProtectionClassSystemCritical, "system administration binaries", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/lib"), ProtectionClassSystemCritical, "system libraries (merged-/usr alias)", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/lib64"), ProtectionClassSystemCritical, "64-bit system libraries", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/root"), ProtectionClassSystemCritical, "root home directory", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/var/lib"), ProtectionClassSystemCritical, "system state including databases and container runtimes", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/var/log"), ProtectionClassSystemCritical, "system logs", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},

		// Runtime-critical: kernel and process interfaces.
		{mustRoot("/run"), ProtectionClassRuntimeCritical, "runtime data", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/proc"), ProtectionClassRuntimeCritical, "process and kernel interface", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/sys"), ProtectionClassRuntimeCritical, "kernel and device interface", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/dev"), ProtectionClassRuntimeCritical, "device files", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/var/run"), ProtectionClassRuntimeCritical, "runtime data (alias)", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
		{mustRoot("/tmp"), ProtectionClassRuntimeCritical, "temporary files (never cleaned by GearGeeks in P0)", fsmeta.FileIdentity{}, fsmeta.MountIdentity{}},
	}

	return NewCatalogue(roots...)
}

// mustRoot canonicalizes a protected root path and panics on error. Protected
// roots are compile-time constants; a malformed root here is a programming
// error, not a runtime condition.
func mustRoot(p string) string {
	canonical, err := CanonicalizePath(p)
	if err != nil {
		panic(fmt.Sprintf("invalid protected root %q: %v", p, err))
	}
	return canonical
}
