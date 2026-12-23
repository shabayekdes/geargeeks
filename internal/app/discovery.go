// Package app contains the application composition root and service layer for GearGeeks.
//
// This file adds Phase 5C read-only provider discovery capabilities.
// Discovery is read-only: it inspects metadata via statx/statfs and evaluates
// candidates against the protected-path resolver, but never reads file
// contents, never mutates the filesystem, and never enables a provider for
// cleanup.
package app

import (
	"context"
	"fmt"
	"os/user"
	"path/filepath"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/platform/linuxfs"
	"github.com/shabayekdes/geargeeks/internal/safety/paths"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

// npmCacheID is the sole Phase 5C provider candidate ID.
const npmCacheID = "npm-cache"

// defaultNpmCacheRoot is the documented default npm cache root on Linux,
// relative to the user's home directory. It is a documentation value only;
// the actual path on a running system is determined by statx discovery at
// runtime.
const defaultNpmCacheRoot = ".npm/_cacache"

// DiscoveryEngine performs read-only discovery of provider cache candidates.
type DiscoveryEngine struct {
	source   *linuxfs.Source
	resolver *paths.Resolver
}

// NewEngine creates a discovery engine backed by src (for metadata
// acquisition) and r (for protected-path evaluation).
func NewEngine(source *linuxfs.Source, resolver *paths.Resolver) *DiscoveryEngine {
	return &DiscoveryEngine{source: source, resolver: resolver}
}

// DiscoverProvider discovers cache candidates for the given provider ID and
// returns read-only discovery evidence. The provider remains disabled
// (Enabled: false) regardless of discovery results.
//
// Only "npm-cache" is supported; any other provider ID returns an error.
func (e *DiscoveryEngine) DiscoverProvider(ctx context.Context, providerID string) (*contracts.DiscoveryResult, error) {
	if providerID != npmCacheID {
		return nil, fmt.Errorf("discovery: unknown provider %q", providerID)
	}

	homeDir, err := userHomeDir()
	if err != nil {
		homeDir = ""
	}

	candidatePaths := []string{}
	if homeDir != "" {
		candidatePaths = append(candidatePaths, filepath.Join(homeDir, defaultNpmCacheRoot))
	}

	result := &contracts.DiscoveryResult{
		ProviderID:   npmCacheID,
		ProviderName: "npm download cache",
		Candidates:   nil,
		ScanErrors:   nil,
	}

	for _, p := range candidatePaths {
		cand := e.discoverCandidate(ctx, p)
		result.Candidates = append(result.Candidates, cand)
	}

	result.OverallStatus = resultOverallStatus(result.Candidates)
	return result, nil
}

// discoverCandidate inspects a single candidate path and returns read-only
// evidence. It never mutates the filesystem and never reads file contents.
func (e *DiscoveryEngine) discoverCandidate(ctx context.Context, path string) contracts.DiscoveryCandidate {
	cand := contracts.DiscoveryCandidate{
		Path:    path,
		Status:  contracts.DiscoveryStatusUnverifiable,
		Reasons: nil,
		Verdict: nil,
	}

	// Step 1: stat the path and get filesystem stats on the SAME open file
	// descriptor, preventing TOCTOU between statx (identity/mount) and statfs
	// (filesystem type). The fd is opened with RESOLVE_NO_SYMLINKS, so any
	// symlink in the path is rejected before metadata is read.
	sr, st, err := e.source.StatAndStatfs(ctx, path)
	if err != nil {
		switch {
		case e.source.IsNotExist(err):
			cand.Status = contracts.DiscoveryStatusAbsent
			cand.Reasons = append(cand.Reasons, "path does not exist")
		case e.source.IsSymlinkLoop(err):
			cand.Status = contracts.DiscoveryStatusUnverifiable
			cand.Evidence.SymlinkDetected = true
			cand.Reasons = append(cand.Reasons, "symlink loop detected")
		case e.source.IsSymlinkCandidate(err):
			cand.Status = contracts.DiscoveryStatusUnverifiable
			cand.Evidence.SymlinkDetected = true
			cand.Reasons = append(cand.Reasons, "path component is a symlink")
		default:
			cand.Status = contracts.DiscoveryStatusInaccessible
			cand.Reasons = append(cand.Reasons, fmt.Sprintf("stat error: %v", err))
		}
		return cand
	}

	// Step 2: check if the path itself is a symlink.
	if sr.Kind == fsmeta.EntryKindSymlink {
		cand.Status = contracts.DiscoveryStatusUnverifiable
		cand.Evidence.SymlinkDetected = true
		cand.Reasons = append(cand.Reasons, "path is a symlink")
		return cand
	}

	// Step 3: filesystem type from the SAME fd as statx - no TOCTOU possible.
	cand.Evidence.FilesystemType = filesystemType(uint64(st.Type))
	cand.Evidence.IsExt4 = st.Type == 0xEF53

	// Step 4: populate evidence from statx result.
	cand.Evidence.UID = sr.UID
	cand.Evidence.GID = sr.GID
	cand.Evidence.Mode = sr.Mode & 0o7777
	cand.Evidence.VolumeID = mkdev(sr.DevMajor, sr.DevMinor)
	cand.Evidence.FileID = sr.Inode
	cand.Evidence.LinkCount = sr.Nlink
	cand.Evidence.AllocatedBytes = uint64(sr.AllocatedBytes)
	cand.Evidence.AllocatedAvailable = sr.AllocatedAvailable
	cand.Evidence.MountID = sr.MountID
	cand.Evidence.MountIDKind = string(sr.MountIDKind)

	// Step 5: evaluate against protected paths.
	identity := fsmeta.FileIdentity{
		VolumeID:     cand.Evidence.VolumeID,
		FileID:       cand.Evidence.FileID,
		Links:        sr.Nlink,
		Availability: fsmeta.IdentityAvailable,
	}
	mount := fsmeta.MountIdentity{
		Kind:  sr.MountIDKind,
		Value: sr.MountID,
	}

	verdict, err := e.resolver.Evaluate(path, identity, mount)
	if err != nil {
		cand.Status = contracts.DiscoveryStatusInaccessible
		cand.Reasons = append(cand.Reasons, fmt.Sprintf("protected-path evaluation error: %v", err))
		return cand
	}
	cand.Verdict = verdict

	if verdict.Protected {
		cand.Status = contracts.DiscoveryStatusInaccessible
		cand.Reasons = append(cand.Reasons, fmt.Sprintf("protected path: %v", verdict.Reason))
		return cand
	}

	// Step 6: check filesystem type for P0 eligibility.
	if !cand.Evidence.IsExt4 {
		cand.Status = contracts.DiscoveryStatusUnverifiable
		cand.Reasons = append(cand.Reasons, fmt.Sprintf("filesystem %s is not ext4 (P0 supported)", cand.Evidence.FilesystemType))
		return cand
	}

	cand.Status = contracts.DiscoveryStatusPresent
	cand.Reasons = append(cand.Reasons, "candidate present and verified")
	return cand
}

// mkdev encodes device major/minor numbers into a single uint64, matching
// the Linux MKDEV macro.
func mkdev(major, minor uint32) uint64 {
	return (uint64(major) << 8) | uint64(minor)
}

// filesystemType converts a statfs magic number to a human-readable string.
// Unknown values return the decimal representation.
func filesystemType(magic uint64) string {
	switch magic {
	case 0xEF53:
		return "ext4"
	case 0x58465342:
		return "xfs"
	case 0x00001195:
		return "tmpfs"
	case 0x00000052:
		return "ntfs"
	case 0x00004d5a:
		return "exfat"
	default:
		return fmt.Sprintf("unknown(0x%x)", magic)
	}
}

// resultOverallStatus computes the overall discovery status from candidates.
func resultOverallStatus(cands []contracts.DiscoveryCandidate) contracts.DiscoveryStatus {
	hasPresent := false
	for _, c := range cands {
		switch c.Status {
		case contracts.DiscoveryStatusPresent:
			hasPresent = true
		case contracts.DiscoveryStatusInaccessible:
			return contracts.DiscoveryStatusInaccessible
		}
	}
	if hasPresent {
		return contracts.DiscoveryStatusPresent
	}
	return contracts.DiscoveryStatusAbsent
}

// userHomeDir returns the current user's home directory for path
// construction. It is used only to form the documented candidate path;
// actual existence is verified by statx discovery at runtime.
func userHomeDir() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}
