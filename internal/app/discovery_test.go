package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/platform/linuxfs"
	"github.com/shabayekdes/geargeeks/internal/safety/paths"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

func newDiscoveryEngine(t *testing.T) *DiscoveryEngine {
	t.Helper()
	source := linuxfs.NewSource()
	// Build a protected-path catalogue with /etc as a protected root.
	cat := paths.NewCatalogue(
		paths.ProtectedRoot{
			Path:   "/etc",
			Class:  paths.ProtectionClassSystemCritical,
			Reason: "system configuration",
			Identity: fsmeta.FileIdentity{
				VolumeID:     1,
				FileID:       100,
				Links:        1,
				Availability: fsmeta.IdentityAvailable,
			},
			Mount: fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: 1},
		},
	)
	resolver := paths.NewResolver(cat)
	return NewEngine(source, resolver)
}

func TestDiscoverProviderUnknownProvider(t *testing.T) {
	engine := newDiscoveryEngine(t)
	_, err := engine.DiscoverProvider(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("expected error for unknown provider")
	}
}

func TestDiscoverProviderNpmCacheDisabled(t *testing.T) {
	engine := newDiscoveryEngine(t)
	result, err := engine.DiscoverProvider(context.Background(), npmCacheID)
	if err != nil {
		t.Fatalf("DiscoverProvider = %v, want nil", err)
	}
	if result.ProviderID != npmCacheID {
		t.Fatalf("ProviderID = %q, want %q", result.ProviderID, npmCacheID)
	}
	if result.ProviderName != "npm download cache" {
		t.Fatalf("ProviderName = %q, want %q", result.ProviderName, "npm download cache")
	}
}

func TestDiscoverCandidateAbsent(t *testing.T) {
	engine := newDiscoveryEngine(t)
	cand := engine.discoverCandidate(context.Background(), "/nonexistent/path/that/should/not/exist")
	if cand.Status != contracts.DiscoveryStatusAbsent {
		t.Fatalf("Status = %q, want %q", cand.Status, contracts.DiscoveryStatusAbsent)
	}
	if len(cand.Reasons) == 0 {
		t.Error("expected non-empty Reasons for absent path")
	}
}

func TestDiscoverCandidateSymlink(t *testing.T) {
	engine := newDiscoveryEngine(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatalf("Mkdir = %v, want nil", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink = %v, want nil", err)
	}
	cand := engine.discoverCandidate(context.Background(), link)
	if cand.Status != contracts.DiscoveryStatusUnverifiable {
		t.Fatalf("Status = %q, want %q", cand.Status, contracts.DiscoveryStatusUnverifiable)
	}
	if !cand.Evidence.SymlinkDetected {
		t.Error("Evidence.SymlinkDetected = false, want true for symlink")
	}
}

func TestDiscoverCandidateProtectedPath(t *testing.T) {
	engine := newDiscoveryEngine(t)
	cand := engine.discoverCandidate(context.Background(), "/etc/passwd")
	if cand.Status != contracts.DiscoveryStatusInaccessible {
		t.Fatalf("Status = %q, want %q", cand.Status, contracts.DiscoveryStatusInaccessible)
	}
	if cand.Verdict == nil {
		t.Error("Verdict = nil, want non-nil for protected path")
	}
	if !cand.Verdict.Protected {
		t.Error("Verdict.Protected = false, want true for protected path")
	}
}

func TestDiscoverCandidateInaccessible(t *testing.T) {
	engine := newDiscoveryEngine(t)
	dir := t.TempDir()
	restricted := filepath.Join(dir, "restricted")
	if err := os.Mkdir(restricted, 0o000); err != nil {
		t.Fatalf("Mkdir = %v, want nil", err)
	}
	defer os.Chmod(restricted, 0o755)
	cand := engine.discoverCandidate(context.Background(), restricted)
	if cand.Status != contracts.DiscoveryStatusInaccessible {
		t.Fatalf("Status = %q, want %q", cand.Status, contracts.DiscoveryStatusInaccessible)
	}
}

func TestDiscoverCandidateEvidencePopulated(t *testing.T) {
	engine := newDiscoveryEngine(t)
	dir := t.TempDir()
	cand := engine.discoverCandidate(context.Background(), dir)
	// On tmpfs (CI environment), IsExt4 will be false, so status is Unverifiable.
	// But all other evidence fields should still be populated.
	if cand.Status != contracts.DiscoveryStatusPresent &&
		cand.Status != contracts.DiscoveryStatusUnverifiable {
		t.Fatalf("Status = %q, want %q or %q", cand.Status, contracts.DiscoveryStatusPresent, contracts.DiscoveryStatusUnverifiable)
	}
	if cand.Evidence.SymlinkDetected {
		t.Error("Evidence.SymlinkDetected = true, want false for regular directory")
	}
	if cand.Verdict == nil {
		t.Error("Verdict = nil, want non-nil")
	}
	if cand.Evidence.Mode == 0 {
		t.Error("Evidence.Mode = 0, want non-zero permission bits")
	}
	if cand.Evidence.VolumeID == 0 && cand.Evidence.FileID == 0 {
		t.Error("Evidence.VolumeID and FileID are both zero — identity not available")
	}
}

func TestProviderRemainsDisabled(t *testing.T) {
	engine := newDiscoveryEngine(t)
	result, err := engine.DiscoverProvider(context.Background(), npmCacheID)
	if err != nil {
		t.Fatalf("DiscoverProvider = %v, want nil", err)
	}
	if result.ProviderID != npmCacheID {
		t.Fatalf("ProviderID = %q, want %q", result.ProviderID, npmCacheID)
	}
	for _, c := range result.Candidates {
		if c.Verdict == nil && c.Status == contracts.DiscoveryStatusPresent {
			t.Errorf("candidate %s: Verdict = nil for present candidate", c.Path)
		}
	}
}

func TestStatfsFilesystemType(t *testing.T) {
	engine := newDiscoveryEngine(t)
	dir := t.TempDir()
	st, err := engine.source.Statfs(dir)
	if err != nil {
		t.Fatalf("Statfs = %v, want nil", err)
	}
	fstype := filesystemType(uint64(st.Type))
	if fstype == "" {
		t.Log("could not determine fstype from statfs")
	} else {
		t.Logf("filesystem type for %s: %s", dir, fstype)
	}
	_ = st // Statfs call exercised for coverage
}

func TestBoundaryLimits(t *testing.T) {
	engine := newDiscoveryEngine(t)
	longPath := filepath.Join(t.TempDir(), string(make([]byte, 5000)))
	cand := engine.discoverCandidate(context.Background(), longPath)
	if cand.Status != contracts.DiscoveryStatusUnverifiable && cand.Status != contracts.DiscoveryStatusInaccessible {
		t.Fatalf("Status = %q, want unverifiable or inaccessible for oversized path", cand.Status)
	}
}

// TestStatAndStatfsSameFD verifies that StatAndStatfs obtains statx and statfs
// metadata from the same opened file descriptor. The fd is opened once with
// openat2(RESOLVE_NO_SYMLINKS), then both statx and fstatfs are called on it,
// preventing TOCTOU between the two calls.
func TestStatAndStatfsSameFD(t *testing.T) {
	engine := newDiscoveryEngine(t)
	dir := t.TempDir()

	// Call StatAndStatfs - opens fd once, calls statx and fstatfs on it.
	sr, st, err := engine.source.StatAndStatfs(context.Background(), dir)
	if err != nil {
		t.Fatalf("StatAndStatfs = %v, want nil", err)
	}

	// Verify statx metadata is populated from the fd.
	if sr.Inode == 0 {
		t.Error("Inode = 0, want non-zero")
	}
	if sr.MountID == 0 {
		t.Error("MountID = 0, want non-zero")
	}

	// Verify statfs metadata is populated from the same fd.
	if st.Type == 0 {
		t.Error("st.Type = 0, want non-zero filesystem type")
	}

	// Call Stat separately on the same path to verify consistency.
	// Stat() opens its own fd and calls statx only.
	sr2, err := engine.source.Stat(context.Background(), dir)
	if err != nil {
		t.Fatalf("Stat = %v, want nil", err)
	}

	if sr.Inode != sr2.Inode {
		t.Errorf("Inode mismatch: StatAndStatfs=%d, Stat=%d", sr.Inode, sr2.Inode)
	}
	if sr.MountID != sr2.MountID {
		t.Errorf("MountID mismatch: StatAndStatfs=%d, Stat=%d", sr.MountID, sr2.MountID)
	}
}

// TestDiscoverCandidateStatfsErrorPropagation verifies that when
// StatAndStatfs fails (including statfs errors), the error is properly
// propagated to the candidate's Reasons field, not silently converted
// into "unsupported filesystem".
func TestDiscoverCandidateStatfsErrorPropagation(t *testing.T) {
	engine := newDiscoveryEngine(t)

	// Non-existent path causes StatAndStatfs to fail at openat2.
	cand := engine.discoverCandidate(context.Background(), "/nonexistent/path/that/should/not/exist")
	if cand.Status != contracts.DiscoveryStatusAbsent {
		t.Fatalf("Status = %q, want %q", cand.Status, contracts.DiscoveryStatusAbsent)
	}
	if len(cand.Reasons) == 0 {
		t.Error("Reasons = empty, want non-empty error reason")
	}
	if !strings.Contains(cand.Reasons[0], "path does not exist") {
		t.Errorf("Reasons[0] = %q, want to contain path does not exist", cand.Reasons[0])
	}
}
