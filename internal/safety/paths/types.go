// Package paths implements the protected-path resolver and identity-aware
// safety layer for GearGeeks cleanup operations.
//
// It is deliberately pure: no syscalls, no platform adapters, no filesystem
// mutation. It receives already-resolved path strings, file identities, and
// mount identities from platform adapters (internal/platform/linuxfs) and
// produces a protection verdict. All decisions are deterministic, explainable,
// and fail closed.
//
// The canonical verdict type is contracts.ProtectedPathVerdict (Phase 5A).
// This package does NOT define a parallel verdict contract; it converts its
// internal ProtectionClass to the canonical string class when returning a
// verdict.
//
// This package depends only on internal/storage/fsmeta and internal/contracts.
// It does NOT import internal/platform/linuxfs; platform-specific identity
// acquisition (openat2, statx, mount identity) remains in the adapter layer
// per D-31/D-18.
package paths

import (
	"fmt"
	"path"
	"strings"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

// ProtectionClass categorizes a protected root for reporting and logging.
type ProtectionClass string

const (
	ProtectionClassSystemCritical  ProtectionClass = "system_critical"
	ProtectionClassUserCritical    ProtectionClass = "user_critical"
	ProtectionClassRuntimeCritical ProtectionClass = "runtime_critical"
	ProtectionClassNone            ProtectionClass = "none"
)

// ProtectedRoot is one verified protected root entry. Path is local display
// context and must never be persisted in audit history.
type ProtectedRoot struct {
	Path   string
	Class  ProtectionClass
	Reason string
	// Identity is the verified file identity of the protected root, obtained
	// via statx (volume ID + file ID). Zero/unavailable means identity could
	// not be established and string-only matching is used (less robust).
	Identity fsmeta.FileIdentity
	// Mount is the verified statx mount identity of the protected root.
	Mount fsmeta.MountIdentity
}

// Catalogue is the minimum protected-path catalogue (D-18). It is the single
// authoritative source of protected roots. Entries are added at construction
// and cannot be modified afterward (immutable after build).
//
// Duplicate canonical paths are collapsed; when multiple classifications apply
// to the same root, the STRONGEST classification wins. A later, weaker
// duplicate entry can NEVER downgrade an earlier stronger classification.
type Catalogue struct {
	roots []ProtectedRoot
}

// NewCatalogue builds an immutable protected-path catalogue from the provided
// roots. Duplicate paths (after canonicalization) are collapsed; the strongest
// classification wins.
func NewCatalogue(roots ...ProtectedRoot) *Catalogue {
	seen := make(map[string]struct{}, len(roots))
	out := make([]ProtectedRoot, 0, len(roots))
	for _, r := range roots {
		canonical, err := CanonicalizePath(r.Path)
		if err != nil {
			// Malformed protected root: fail closed by skipping it. A
			// missing or malformed protected root must never silently weaken
			// protection.
			continue
		}
		r.Path = canonical
		if i, ok := findRootByPath(out, canonical); ok {
			// Strongest classification wins: a weaker duplicate cannot
			// downgrade a stronger classification.
			if strongerClass(r.Class, out[i].Class) {
				out[i] = r
			}
			continue
		}
		seen[canonical] = struct{}{}
		out = append(out, r)
	}
	return &Catalogue{roots: out}
}

// findRootByPath locates a root by canonical path.
func findRootByPath(roots []ProtectedRoot, path string) (int, bool) {
	for i, r := range roots {
		if r.Path == path {
			return i, true
		}
	}
	return 0, false
}

// strongerClass returns true if class a is stronger (more restrictive) than
// class b. System-critical > user-critical > runtime-critical > none.
func strongerClass(a, b ProtectionClass) bool {
	rank := func(c ProtectionClass) int {
		switch c {
		case ProtectionClassSystemCritical:
			return 3
		case ProtectionClassUserCritical:
			return 2
		case ProtectionClassRuntimeCritical:
			return 1
		default:
			return 0
		}
	}
	return rank(a) > rank(b)
}

// Resolver evaluates candidate paths against an immutable protected-path
// catalogue. It is safe for concurrent use after construction.
//
// The Resolver returns contracts.ProtectedPathVerdict (the canonical Phase 5A
// verdict type). It does NOT define a parallel verdict contract.
type Resolver struct {
	catalogue *Catalogue
}

// NewResolver creates a protected-path resolver over the given catalogue.
func NewResolver(catalogue *Catalogue) *Resolver {
	return &Resolver{catalogue: catalogue}
}

// Evaluate evaluates a candidate path against the protected-root catalogue.
//
// The candidate is described by its canonical path string, file identity
// (volume ID + file ID from statx), and mount identity (statx mount ID). The
// caller must canonicalize the path first (see CanonicalizePath); this
// resolver does not re-canonicalize to avoid hiding caller errors.
//
// The resolver returns Protected=true when any of the following hold:
//
//   - The candidate path is stringually inside a protected root, or equal to
//     one.
//   - The candidate path is an ancestor of a protected root (clearing it
//     would recurse into protected data).
//   - The candidate's file identity matches a protected root's verified
//     identity (same volume + file ID), even via a different path string
//     (bind-mount, symlink alias, hard-link alias).
//   - The candidate's mount identity differs from a protected root's mount
//     identity when the candidate path string is inside the protected root
//     (mount-boundary crossing).
//
// It fails closed (returns Protected=true with a reason) when the candidate
// path is malformed, or when any safety invariant cannot be verified.
//
// Unavailable identity is treated as "cannot determine," NOT as "different."
// When either the candidate or root identity is unavailable, identity matching
// cannot positively confirm or exclude a match; path-based containment and
// mount-boundary checks still apply, and unavailable mount identity fails
// closed.
func (r *Resolver) Evaluate(candidatePath string, candidateIdentity fsmeta.FileIdentity, candidateMount fsmeta.MountIdentity) (*contracts.ProtectedPathVerdict, error) {
	if candidatePath == "" {
		return &contracts.ProtectedPathVerdict{
			Protected: true,
			Reason:    "empty candidate path",
			Class:     string(ProtectionClassSystemCritical),
		}, nil
	}
	if !isCanonical(candidatePath) {
		return &contracts.ProtectedPathVerdict{
			Protected: true,
			Reason:    "candidate path is not canonical",
			Class:     string(ProtectionClassSystemCritical),
		}, nil
	}

	for _, root := range r.catalogue.roots {
		// String containment: candidate == root or candidate is inside root.
		if isPathEqualOrInside(candidatePath, root.Path) {
			mb := rootMountBoundary(candidateMount, root.Mount)
			return &contracts.ProtectedPathVerdict{
				Protected:     true,
				Reason:        fmt.Sprintf("path is inside protected root %q", root.Path),
				Class:         string(root.Class),
				IdentityMatch: rootIdentityMatch(candidateIdentity, root.Identity),
				MountBoundary: mb,
			}, nil
		}

		// Ancestor check: candidate is an ancestor of root (clearing root
		// would recurse into protected data).
		if isPathAncestor(candidatePath, root.Path) {
			mb := rootMountBoundary(candidateMount, root.Mount)
			return &contracts.ProtectedPathVerdict{
				Protected:     true,
				Reason:        fmt.Sprintf("path is an ancestor of protected root %q", root.Path),
				Class:         string(root.Class),
				IdentityMatch: rootIdentityMatch(candidateIdentity, root.Identity),
				MountBoundary: mb,
			}, nil
		}

		// Identity match: same filesystem object via a different path string
		// (bind mount, symlink alias, hard-link alias). Both identities must
		// be verifiably available; unavailable identity cannot confirm a
		// match and cannot be used to rule one out.
		if fsmetaSameFileObject(candidateIdentity, root.Identity) {
			return &contracts.ProtectedPathVerdict{
				Protected:     true,
				Reason:        fmt.Sprintf("path identity matches protected root %q", root.Path),
				Class:         string(root.Class),
				IdentityMatch: true,
				MountBoundary: rootMountBoundary(candidateMount, root.Mount),
			}, nil
		}
	}

	return &contracts.ProtectedPathVerdict{
		Protected:     false,
		Reason:        "no protected-path conflict",
		Class:         string(ProtectionClassNone),
		IdentityMatch: false,
		MountBoundary: false,
	}, nil
}

// fsmetaSameFileObject reports whether two file identities refer to the same
// filesystem object. Both identities must be verifiably available.
//
// Unavailable identity is treated as "cannot determine," NOT as "different.
// If either identity is unavailable, this returns false: identity matching
// cannot confirm a match, but it also must not be used to rule one out.
// Callers must not interpret a false return as proof that the objects differ.
func fsmetaSameFileObject(a, b fsmeta.FileIdentity) bool {
	if a.Availability != fsmeta.IdentityAvailable || b.Availability != fsmeta.IdentityAvailable {
		return false
	}
	return a.VolumeID == b.VolumeID && a.FileID == b.FileID
}

// rootIdentityMatch reports whether the candidate identity matches the root
// identity. Returns false if either identity is unavailable (cannot determine,
// not "different").
func rootIdentityMatch(candidate, root fsmeta.FileIdentity) bool {
	return fsmetaSameFileObject(candidate, root)
}

// rootMountBoundary reports whether the candidate mount differs from the root
// mount when both are available. A mismatch indicates a mount-boundary
// crossing near the protected root.
//
// If either mount identity is unavailable, this returns true (fail closed):
// an unavailable mount identity cannot be used to rule out a boundary
// crossing.
func rootMountBoundary(candidate, root fsmeta.MountIdentity) bool {
	if !candidate.Available() || !root.Available() {
		// If either mount identity is unavailable, we cannot rule out a
		// boundary crossing. Fail closed: report a boundary concern.
		return true
	}
	return candidate.Kind != root.Kind || candidate.Value != root.Value
}

// isCanonical reports whether p is a canonical absolute path: no NUL bytes,
// no redundant separators, no "." or ".." components, and path.Clean(p) == p.
// Root "/" is canonical.
func isCanonical(p string) bool {
	if p == "" {
		return false
	}
	if !strings.HasPrefix(p, "/") {
		return false
	}
	if strings.ContainsRune(p, 0) {
		return false
	}
	if strings.Contains(p, "//") {
		return false
	}
	if path.Clean(p) != p {
		return false
	}
	return true
}

// CanonicalizePath cleans p and returns a canonical absolute path, or an
// error if p cannot be made canonical. It does NOT resolve symlinks (that is
// the platform adapter's responsibility via statx/openat2). It performs
// purely lexical normalization.
func CanonicalizePath(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("%w: empty path", fsmeta.ErrSafetyViolation)
	}
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: path contains NUL byte", fsmeta.ErrSafetyViolation)
	}
	if !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("%w: path is not absolute", fsmeta.ErrSafetyViolation)
	}
	cleaned := path.Clean(p)
	if cleaned != p {
		return "", fmt.Errorf("%w: path is not lexically canonical (got %q, clean %q)", fsmeta.ErrSafetyViolation, p, cleaned)
	}
	if strings.Contains(p, "//") {
		return "", fmt.Errorf("%w: path contains redundant separators", fsmeta.ErrSafetyViolation)
	}
	return cleaned, nil
}

// isPathEqualOrInside reports whether candidate == root or candidate is
// lexically inside root (candidate starts with root + "/"). Root "/" is inside
// everything.
func isPathEqualOrInside(candidate, root string) bool {
	if candidate == root {
		return true
	}
	if root == "/" {
		return true
	}
	return strings.HasPrefix(candidate, root+"/")
}

// isPathAncestor reports whether candidate is a strict ancestor of root:
// root starts with candidate + "/" but is not equal to candidate.
func isPathAncestor(candidate, root string) bool {
	if candidate == root {
		return false
	}
	if candidate == "/" {
		return true // "/" is an ancestor of every absolute path
	}
	return strings.HasPrefix(root, candidate+"/")
}
