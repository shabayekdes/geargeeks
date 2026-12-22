//go:build linux && amd64

// Package linuxfs implements the read-only, metadata-only Linux filesystem
// adapter using descriptor-relative traversal (openat2, statx, getdents64).
// It imports only internal/storage/fsmeta and safe standard-library packages
// (never os, os/exec, Wails, SQL, or domain packages).
package linuxfs

import (
	"errors"
	"fmt"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

var (
	// ErrInvalidRoot indicates the caller supplied an empty, relative,
	// unclean, or NUL-containing root path.
	ErrInvalidRoot = errors.New("linuxfs: invalid root path")

	// ErrSymlinkRejected indicates a symlink or procfs magic-link was
	// encountered where only a real directory is permitted.
	ErrSymlinkRejected = errors.New("linuxfs: symlink or magic-link rejected")

	// ErrNotDirectory indicates the target is not a directory.
	ErrNotDirectory = errors.New("linuxfs: target is not a directory")

	// ErrUnsupportedKernel indicates the kernel does not support required
	// openat2 or statx safety primitives; traversal fails closed.
	ErrUnsupportedKernel = fmt.Errorf("%w: kernel lacks required openat2/statx safety support", fsmeta.ErrUnsupportedCapability)

	// ErrMountIdentityUnavailable indicates statx did not supply a trustworthy
	// mount identity; traversal fails closed rather than falling back to st_dev.
	ErrMountIdentityUnavailable = fmt.Errorf("%w: trustworthy statx mount identity unavailable", fsmeta.ErrUnsupportedCapability)

	// ErrRootIdentityChanged indicates a reopened worker root handle did not
	// match the root anchor's verified file or mount identity.
	ErrRootIdentityChanged = errors.New("linuxfs: root identity or mount changed")

	// ErrChildIdentityChanged indicates a child directory changed identity,
	// type, or mount between discovery and descriptor-relative opening.
	ErrChildIdentityChanged = errors.New("linuxfs: child directory replaced or identity changed")

	// ErrMountBoundaryCrossed indicates an open attempted to cross a mount
	// boundary unexpectedly.
	ErrMountBoundaryCrossed = errors.New("linuxfs: unexpected mount boundary crossing")

	// ErrSafetyViolation aliases fsmeta.ErrSafetyViolation so domain layers
	// can enforce safety-first fatal error precedence without importing linuxfs.
	ErrSafetyViolation = fsmeta.ErrSafetyViolation

	// ErrHandleClosed indicates an operation was attempted on a nil or closed
	// RootAnchor or WorkerRoot handle.
	ErrHandleClosed = errors.New("linuxfs: handle is closed")

	// ErrPermissionDenied indicates permission was denied accessing a target.
	ErrPermissionDenied = errors.New("linuxfs: permission denied")

	// ErrNotFound indicates a target did not exist or vanished concurrently.
	ErrNotFound = errors.New("linuxfs: not found")

	// ErrIO indicates a classified filesystem I/O error.
	ErrIO = errors.New("linuxfs: filesystem I/O error")

	// ErrResourceLimit indicates an OS descriptor or kernel resource limit was
	// reached.
	ErrResourceLimit = errors.New("linuxfs: resource limit reached")

	// ErrInvalidBatchSize indicates batchSize was not positive.
	ErrInvalidBatchSize = errors.New("linuxfs: batch size must be positive")

	// ErrMalformedDirectory indicates getdents64 returned a corrupt record.
	ErrMalformedDirectory = errors.New("linuxfs: malformed directory entry stream")
)
