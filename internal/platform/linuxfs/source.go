//go:build linux && amd64

package linuxfs

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"path"
	"strings"
	"sync"
	"syscall"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

const (
	// getdentsBufSize bounds per-directory getdents64 memory regardless of how
	// many entries a directory contains.
	getdentsBufSize = 32 * 1024

	// dirent64HeaderSize is the fixed header size of Linux struct linux_dirent64
	// (d_ino:8 + d_off:8 + d_reclen:2 + d_type:1).
	dirent64HeaderSize = 19

	// Transient-memory accounting constants (x86_64):
	//   - entryStructBytes: sizeof(fsmeta.Entry) = 120 bytes
	//   - stringHeaderBytes: sizeof(string) = 16 bytes
	//   - dirNodePtrBytes: sizeof(*fsmeta.DirNode) = 8 bytes
	//   - maxBatchTransientBytes: per-batch soft flush cap so one worker on a
	//     deep tree cannot hoard transient budget inside an un-flushed batch.
	entryStructBytes       = int64(120)
	stringHeaderBytes      = int64(16)
	dirNodePtrBytes        = int64(8)
	maxBatchTransientBytes = int64(256 * 1024)

	statxBlockBytes = 512

	nsecPerSec = int64(1_000_000_000)

	// Exact Unix-nanosecond representable bounds for int64:
	//   math.MaxInt64 =  9223372036 * 1e9 + 854775807
	//   math.MinInt64 = -9223372037 * 1e9 + 145224192
	maxUnixNanoSec    = int64(9_223_372_036)
	maxUnixNanoRem    = uint32(854_775_807)
	minUnixNanoSec    = int64(-9_223_372_037)
	minUnixNanoMinRem = uint32(145_224_192)
)

// Source is the read-only Linux filesystem metadata adapter.
type Source struct {
	ops kernelOps
}

// NewSource creates a Linux metadata source backed by direct kernel syscalls.
func NewSource() *Source {
	return &Source{ops: rawOps{}}
}

func (s *Source) kernel() kernelOps {
	if s != nil && s.ops != nil {
		return s.ops
	}
	return rawOps{}
}

// RootAnchor is the coordinator-owned root directory handle. It is opened once
// without following symlinks and verified via statx before traversal begins.
type RootAnchor struct {
	mu      sync.RWMutex
	fd      int
	path    string
	fileID  fsmeta.FileIdentity
	mountID fsmeta.MountIdentity
	modTime int64
	ops     kernelOps
}

// FileIdentity returns the verified file identity of the anchored root.
func (a *RootAnchor) FileIdentity() fsmeta.FileIdentity {
	if a == nil {
		return fsmeta.FileIdentity{Availability: fsmeta.IdentityUnavailable}
	}
	return a.fileID
}

// MountIdentity returns the verified statx mount identity of the anchored root.
func (a *RootAnchor) MountIdentity() fsmeta.MountIdentity {
	if a == nil {
		return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}
	}
	return a.mountID
}

// Path returns the validated local display path of the anchored root.
func (a *RootAnchor) Path() string {
	if a == nil {
		return ""
	}
	return a.path
}

// Close closes the underlying root file descriptor. It is idempotent and safe
// to call multiple times.
func (a *RootAnchor) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	fd := a.fd
	a.fd = -1
	ops := a.ops
	a.mu.Unlock()
	if fd < 0 {
		return nil
	}
	if ops == nil {
		ops = rawOps{}
	}
	return ops.close(fd)
}

// WorkerRoot is a worker-owned, independently reopened root directory handle
// with its own open file description and independent directory offset.
type WorkerRoot struct {
	mu      sync.RWMutex
	fd      int
	path    string
	fileID  fsmeta.FileIdentity
	mountID fsmeta.MountIdentity
	modTime int64
	ops     kernelOps
}

// FileIdentity returns the verified file identity of the worker root handle.
func (w *WorkerRoot) FileIdentity() fsmeta.FileIdentity {
	if w == nil {
		return fsmeta.FileIdentity{Availability: fsmeta.IdentityUnavailable}
	}
	return w.fileID
}

// MountIdentity returns the verified statx mount identity of the worker root.
func (w *WorkerRoot) MountIdentity() fsmeta.MountIdentity {
	if w == nil {
		return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}
	}
	return w.mountID
}

// Path returns the local display path associated with the worker root.
func (w *WorkerRoot) Path() string {
	if w == nil {
		return ""
	}
	return w.path
}

// Close closes the worker's root file descriptor. It is idempotent and safe on
// every exit path (normal, cancellation, error, or panic).
func (w *WorkerRoot) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	fd := w.fd
	w.fd = -1
	ops := w.ops
	w.mu.Unlock()
	if fd < 0 {
		return nil
	}
	if ops == nil {
		ops = rawOps{}
	}
	return ops.close(fd)
}

// OpenRoot validates req.Path and opens a RootAnchor via openat2 with
// RESOLVE_NO_SYMLINKS|RESOLVE_NO_MAGICLINKS, then verifies directory type,
// file identity, and statx mount identity. Any missing kernel guarantee fails
// closed.
func (s *Source) OpenRoot(ctx context.Context, req fsmeta.RootRequest) (*RootAnchor, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateRootPath(req.Path); err != nil {
		return nil, err
	}

	ops := s.kernel()
	how := openHow{
		Flags:   dirOpenFlags,
		Mode:    0,
		Resolve: rootResolveFlags,
	}
	fd, err := openat2Ctx(ctx, ops, atFDCWD, req.Path, how)
	if err != nil {
		if errors.Is(err, syscall.ENOTDIR) && isSymlinkViaStatx(ctx, ops, atFDCWD, req.Path) {
			return nil, ErrSymlinkRejected
		}
		return nil, classifyRootOpenError(err)
	}

	rec, err := statxCtx(ctx, ops, fd, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
	if err != nil {
		_ = ops.close(fd)
		return nil, classifyStatxError(err)
	}

	kind, err := entryKindFromStatx(rec)
	if err != nil {
		_ = ops.close(fd)
		return nil, err
	}
	if kind != fsmeta.EntryKindDirectory {
		_ = ops.close(fd)
		return nil, ErrNotDirectory
	}

	mountID, err := mountIdentityFromStatx(rec)
	if err != nil {
		_ = ops.close(fd)
		return nil, err
	}
	fileID := fileIdentityFromStatx(rec)
	if fileID.Availability != fsmeta.IdentityAvailable || fileID.FileID == 0 || fileID.VolumeID == 0 {
		_ = ops.close(fd)
		return nil, fmt.Errorf("%w: root file identity unavailable", ErrSafetyViolation)
	}

	return &RootAnchor{
		fd:      fd,
		path:    req.Path,
		fileID:  fileID,
		mountID: mountID,
		modTime: modTimeFromStatx(rec),
		ops:     ops,
	}, nil
}

// Statfs returns filesystem statistics for path using statfs. This is used to
// determine filesystem type (e.g. ext4) for provider discovery eligibility.
// The path is resolved by the OS; symlinks in the path are followed by the
// kernel for mount identification purposes only (not for cleanup targeting).
func (s *Source) Statfs(path string) (*syscall.Statfs_t, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// Fstatfs returns filesystem statistics for an open file descriptor using
// fstatfs. Unlike Statfs, this operates on an already-opened file descriptor
// and cannot be subject to TOCTOU path replacement. Use this when the path has
// already been validated with openat2(RESOLVE_NO_SYMLINKS) and you need
// filesystem metadata for the same object.
func (s *Source) Fstatfs(fd int) (*syscall.Statfs_t, error) {
	var st syscall.Statfs_t
	if err := syscall.Fstatfs(fd, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// IsExt4 returns true if the filesystem at path is ext4 (magic number 0xEF53).
// Deprecated: use StatAndStatfs instead to avoid TOCTOU between statx and
// statfs. Statfs follows symlinks in the path, which can race with Stat().
func (s *Source) IsExt4(path string) (bool, error) {
	st, err := s.Statfs(path)
	if err != nil {
		return false, err
	}
	return st.Type == 0xEF53, nil
}

// StatAndStatfs performs statx and statfs on the same opened file descriptor,
// ensuring both refer to the same filesystem object. This prevents TOCTOU
// races where the path could be replaced between the statx and statfs calls.
// The path is resolved with openat2(RESOLVE_NO_SYMLINKS), so symlinks in the
// path are rejected before any metadata is read.
func (s *Source) StatAndStatfs(ctx context.Context, path string) (*StatResult, *syscall.Statfs_t, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := validateRootPath(path); err != nil {
		return nil, nil, err
	}

	ops := s.kernel()
	how := openHow{
		Flags:   syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOCTTY,
		Mode:    0,
		Resolve: rootResolveFlags,
	}
	fd, err := openat2Ctx(ctx, ops, atFDCWD, path, how)
	if err != nil {
		// ENOENT means the path does not exist; ELOOP means a symlink loop;
		// both are returned directly to the caller for status determination.
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ELOOP) {
			return nil, nil, err
		}
		// ENOTDIR can mean a path component is a symlink; check via statx.
		if errors.Is(err, syscall.ENOTDIR) && isSymlinkViaStatx(ctx, ops, atFDCWD, path) {
			return nil, nil, err
		}
		return nil, nil, classifyRootOpenError(err)
	}
	defer ops.close(fd)

	rec, err := statxCtx(ctx, ops, fd, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
	if err != nil {
		return nil, nil, classifyStatxError(err)
	}

	kind, err := entryKindFromStatx(rec)
	if err != nil {
		return nil, nil, err
	}

	mountID, err := mountIdentityFromStatx(rec)
	if err != nil {
		mountID = fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}
	}

	var size int64
	if rec.Mask&statxSize != 0 {
		size = int64(rec.Size)
	}

	var allocated int64
	allocatedAvailable := false
	if rec.Mask&statxBlocks != 0 {
		allocated = int64(rec.Blocks * statxBlockBytes)
		allocatedAvailable = true
	}

	// statfs on the SAME file descriptor - no TOCTOU possible because the
	// fd was opened with RESOLVE_NO_SYMLINKS and refers to a specific
	// filesystem object that cannot be swapped out.
	var st syscall.Statfs_t
	if err := syscall.Fstatfs(fd, &st); err != nil {
		return nil, nil, err
	}

	return &StatResult{
		Path:               path,
		Kind:               kind,
		Mode:               uint16(rec.Mode & 0o7777),
		UID:                rec.UID,
		GID:                rec.GID,
		Nlink:              uint64(rec.Nlink),
		Inode:              rec.Inode,
		DevMajor:           rec.DevMajor,
		DevMinor:           rec.DevMinor,
		Size:               size,
		AllocatedBytes:     allocated,
		AllocatedAvailable: allocatedAvailable,
		MountID:            rec.MountID,
		MountIDKind:        mountID.Kind,
		MtimeSec:           rec.MtimeSec,
		MtimeNsec:          rec.MtimeNsec,
		Automount:          rec.AttributesMask&statxAttrAutomount != 0 && rec.Attributes&statxAttrAutomount != 0,
	}, &st, nil
}

// StatResult holds complete statx metadata for a path, obtained without
// following symlinks (AT_SYMLINK_NOFOLLOW). If the path is a symlink, Kind
// reports EntryKindSymlink and the caller can decide how to handle it.
type StatResult struct {
	Path               string
	Kind               fsmeta.EntryKind
	Mode               uint16
	UID                uint32
	GID                uint32
	Nlink              uint64
	Inode              uint64
	DevMajor           uint32
	DevMinor           uint32
	Size               int64
	AllocatedBytes     int64
	AllocatedAvailable bool
	MountID            uint64
	MountIDKind        fsmeta.MountIDKind
	MtimeSec           int64
	MtimeNsec          uint32
	Automount          bool
}

// Stat performs statx on path with AT_SYMLINK_NOFOLLOW and returns complete
// metadata without following symlinks. If path is a symlink, Kind reports
// EntryKindSymlink and the caller can decide how to handle it. If the path
// does not exist, the error from statx is returned directly.
func (s *Source) Stat(ctx context.Context, path string) (*StatResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateRootPath(path); err != nil {
		return nil, err
	}

	ops := s.kernel()
	how := openHow{
		Flags:   syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOCTTY,
		Mode:    0,
		Resolve: rootResolveFlags,
	}
	fd, err := openat2Ctx(ctx, ops, atFDCWD, path, how)
	if err != nil {
		// ENOENT means the path does not exist; ELOOP means a symlink loop;
		// both are returned directly to the caller for status determination.
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ELOOP) {
			return nil, err
		}
		// ENOTDIR can mean a path component is a symlink; check via statx.
		if errors.Is(err, syscall.ENOTDIR) && isSymlinkViaStatx(ctx, ops, atFDCWD, path) {
			return nil, err
		}
		return nil, classifyRootOpenError(err)
	}
	defer ops.close(fd)

	rec, err := statxCtx(ctx, ops, fd, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
	if err != nil {
		return nil, classifyStatxError(err)
	}

	kind, err := entryKindFromStatx(rec)
	if err != nil {
		return nil, err
	}

	mountID, err := mountIdentityFromStatx(rec)
	if err != nil {
		mountID = fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}
	}

	var size int64
	if rec.Mask&statxSize != 0 {
		size = int64(rec.Size)
	}

	var allocated int64
	allocatedAvailable := false
	if rec.Mask&statxBlocks != 0 {
		allocated = int64(rec.Blocks * statxBlockBytes)
		allocatedAvailable = true
	}

	return &StatResult{
		Path:               path,
		Kind:               kind,
		Mode:               uint16(rec.Mode & 0o7777),
		UID:                rec.UID,
		GID:                rec.GID,
		Nlink:              uint64(rec.Nlink),
		Inode:              rec.Inode,
		DevMajor:           rec.DevMajor,
		DevMinor:           rec.DevMinor,
		Size:               size,
		AllocatedBytes:     allocated,
		AllocatedAvailable: allocatedAvailable,
		MountID:            rec.MountID,
		MountIDKind:        mountID.Kind,
		MtimeSec:           rec.MtimeSec,
		MtimeNsec:          rec.MtimeNsec,
		Automount:          rec.AttributesMask&statxAttrAutomount != 0 && rec.Attributes&statxAttrAutomount != 0,
	}, nil
}

// IsNotExist reports whether err indicates the path does not exist (ENOENT).
func (s *Source) IsNotExist(err error) bool {
	return errors.Is(err, syscall.ENOENT)
}

// IsSymlinkLoop reports whether err indicates a symlink loop (ELOOP).
func (s *Source) IsSymlinkLoop(err error) bool {
	return errors.Is(err, syscall.ELOOP)
}

// IsSymlinkCandidate reports whether err indicates the path or an ancestor is
// a symlink (ENOTDIR resolved via statx). Callers should treat this as a
// symlink detection, not a hard failure.
func (s *Source) IsSymlinkCandidate(err error) bool {
	if !errors.Is(err, syscall.ENOTDIR) {
		return false
	}
	// This is a best-effort check; if statx also fails, we conservatively
	// treat it as a possible symlink.
	return true
}

// OpenWorkerRoot creates an independent open file description for the anchored
// root directory via openat2(anchor.fd, ".", RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS|
// RESOLVE_NO_MAGICLINKS|RESOLVE_NO_XDEV) and verifies both file identity and
// mount identity via statx. It never relies on dup() and never re-walks the
// root path string.
func (s *Source) OpenWorkerRoot(ctx context.Context, anchor *RootAnchor) (*WorkerRoot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if anchor == nil {
		return nil, ErrHandleClosed
	}

	ops := s.kernel()
	how := openHow{
		Flags:   dirOpenFlags,
		Mode:    0,
		Resolve: childResolveFlags,
	}

	anchor.mu.RLock()
	if anchor.fd < 0 {
		anchor.mu.RUnlock()
		return nil, ErrHandleClosed
	}
	fd, err := openat2Ctx(ctx, ops, anchor.fd, ".", how)
	anchorFileID := anchor.fileID
	anchorMountID := anchor.mountID
	anchorPath := anchor.path
	anchor.mu.RUnlock()
	if err != nil {
		return nil, classifyWorkerReopenError(err)
	}

	rec, err := statxCtx(ctx, ops, fd, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
	if err != nil {
		_ = ops.close(fd)
		return nil, classifyStatxError(err)
	}

	kind, err := entryKindFromStatx(rec)
	if err != nil {
		_ = ops.close(fd)
		return nil, err
	}
	if kind != fsmeta.EntryKindDirectory {
		_ = ops.close(fd)
		return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrRootIdentityChanged)
	}

	mountID, err := mountIdentityFromStatx(rec)
	if err != nil {
		_ = ops.close(fd)
		return nil, err
	}
	if mountID != anchorMountID {
		_ = ops.close(fd)
		return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrRootIdentityChanged)
	}

	fileID := fileIdentityFromStatx(rec)
	if !sameFileObject(fileID, anchorFileID) {
		_ = ops.close(fd)
		return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrRootIdentityChanged)
	}

	return &WorkerRoot{
		fd:      fd,
		path:    anchorPath,
		fileID:  fileID,
		mountID: mountID,
		modTime: modTimeFromStatx(rec),
		ops:     ops,
	}, nil
}

// ReadDir opens one worker-owned directory handle by stepping component-by-
// component relative to root (supporting depths exceeding PATH_MAX while
// holding at most two descriptors during stepping and one during enumeration),
// verifies file and mount identity at every component, streams entries,
// discovered subdirectories, and recoverable issues through sink without
// unbounded in-memory accumulation, and closes the directory handle on every
// exit path.
func (s *Source) ReadDir(
	ctx context.Context,
	root *WorkerRoot,
	task fsmeta.DirTask,
	batchSize int,
	sink fsmeta.DirSink,
) (fsmeta.SkipCounts, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if batchSize <= 0 {
		return fsmeta.SkipCounts{}, ErrInvalidBatchSize
	}
	if root == nil {
		return fsmeta.SkipCounts{}, ErrHandleClosed
	}
	if err := ctx.Err(); err != nil {
		return fsmeta.SkipCounts{}, err
	}

	ops := s.kernel()
	dirFD, rootMount, displayPath, displayPathBytes, openIssue, err := openTaskDir(ctx, ops, root, task, sink.Budget)
	if err != nil {
		return fsmeta.SkipCounts{}, err
	}
	defer releaseBudget(sink.Budget, displayPathBytes)
	if openIssue != nil {
		if sink.OnIssue != nil {
			if err := sink.OnIssue(*openIssue); err != nil {
				return fsmeta.SkipCounts{}, err
			}
		}
		return fsmeta.SkipCounts{}, nil
	}
	defer ops.close(dirFD)

	emitter := &batchEmitter{
		batchSize: batchSize,
		budget:    sink.Budget,
		emit:      sink.OnEntries,
	}
	defer emitter.release()

	var skipped fsmeta.SkipCounts
	if err := reserveBudget(sink.Budget, getdentsBufSize); err != nil {
		return skipped, err
	}
	defer releaseBudget(sink.Budget, getdentsBufSize)
	buf := make([]byte, getdentsBufSize)

	processChild := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		childPathBytes := childDisplayPathByteLen(displayPath, name)
		if err := reserveBudget(sink.Budget, childPathBytes); err != nil {
			if flushErr := emitter.flush(); flushErr != nil {
				return flushErr
			}
			if err := reserveBudget(sink.Budget, childPathBytes); err != nil {
				return err
			}
		}
		pathReleased := false
		defer func() {
			if !pathReleased {
				releaseBudget(sink.Budget, childPathBytes)
			}
		}()

		childDisplay := joinDisplayPath(displayPath, name)
		entry, skipKind, issue, err := inspectChildEntry(ctx, ops, dirFD, name, childDisplay, rootMount)
		if err != nil {
			return err
		}
		if issue != nil {
			if sink.OnIssue != nil {
				if err := sink.OnIssue(*issue); err != nil {
					return err
				}
			}
			return nil
		}
		if skipKind == skipMountBoundary {
			skipped.MountBoundaries++
			return nil
		}
		if entry.Kind == fsmeta.EntryKindSymlink {
			skipped.Symlinks++
		}
		// Transfer childPathBytes ownership to emitter.push.
		pathReleased = true
		if err := emitter.push(entry, childPathBytes); err != nil {
			return err
		}
		if entry.Kind == fsmeta.EntryKindDirectory && sink.OnSubdir != nil {
			// Flush and drop emitter backing array before handing off to
			// OnSubdir so paused inline frames retain zero batch memory.
			if err := emitter.flush(); err != nil {
				return err
			}
			// Share immutable parent *DirNode in O(1); never copy ancestor
			// slices or retain full RelPath/DisplayPath strings on DirTask.
			childTask := fsmeta.DirTask{
				Node:             fsmeta.NewChildNode(task.Node, name, entry.Identity),
				ExpectedIdentity: entry.Identity,
				ExpectedMount:    entry.Mount,
			}
			if err := sink.OnSubdir(childTask); err != nil {
				return err
			}
		}
		return nil
	}

	processChunk := func(raw []byte) error {
		count, nameBytes, err := measureDirentNames(raw)
		if err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
		chunkBytes := int64(count)*stringHeaderBytes + nameBytes
		if err := reserveBudget(sink.Budget, chunkBytes); err != nil {
			if flushErr := emitter.flush(); flushErr != nil {
				return flushErr
			}
			if err := reserveBudget(sink.Budget, chunkBytes); err != nil {
				return err
			}
		}
		defer releaseBudget(sink.Budget, chunkBytes)

		names, err := parseDirentNamesWithCount(raw, count)
		if err != nil {
			return err
		}
		for _, name := range names {
			if err := processChild(name); err != nil {
				return err
			}
		}
		return nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return skipped, err
		}
		n, err := getdentsCtx(ctx, ops, dirFD, buf)
		if err != nil {
			issue, fatalErr := classifyGetdentsError(err, displayPath)
			if fatalErr != nil {
				return skipped, fatalErr
			}
			if issue != nil && sink.OnIssue != nil {
				if err := sink.OnIssue(*issue); err != nil {
					return skipped, err
				}
			}
			break
		}
		if n == 0 {
			break
		}
		if err := processChunk(buf[:n]); err != nil {
			return skipped, err
		}
	}

	if err := emitter.flush(); err != nil {
		return skipped, err
	}
	return skipped, nil
}

// openTaskDir opens task relative to root component-by-component using the
// shared immutable *DirNode chain, validating openat2 constraints and statx
// file/mount identities at every single step, and closing every intermediate
// descriptor immediately before stepping further. Display paths are built once
// in linear time via a pre-sized strings.Builder and accounted against budget
// before allocation.
func openTaskDir(
	ctx context.Context,
	ops kernelOps,
	root *WorkerRoot,
	task fsmeta.DirTask,
	budget fsmeta.TransientBudget,
) (dirFD int, rootMount fsmeta.MountIdentity, displayPath string, displayPathBytes int64, openIssue *fsmeta.DirIssue, err error) {
	how := openHow{
		Flags:   dirOpenFlags,
		Mode:    0,
		Resolve: childResolveFlags,
	}

	if task.Node == nil {
		root.mu.RLock()
		if root.fd < 0 {
			root.mu.RUnlock()
			return -1, fsmeta.MountIdentity{}, "", 0, nil, ErrHandleClosed
		}
		fd, openErr := openat2Ctx(ctx, ops, root.fd, ".", how)
		rootMount = root.mountID
		rootPath := root.path
		rootFileID := root.fileID
		root.mu.RUnlock()

		displayPath = rootPath
		if openErr != nil {
			if kind, recoverable := classifyRecoverableChildOpenErrno(openErr); recoverable {
				pathBytes := int64(len(displayPath))
				if err := reserveBudget(budget, pathBytes); err != nil {
					return -1, fsmeta.MountIdentity{}, "", 0, nil, err
				}
				issue := fsmeta.DirIssue{
					Kind: kind,
					Op:   fsmeta.IssueOpOpenDir,
					Path: displayPath,
				}
				return -1, rootMount, displayPath, pathBytes, &issue, nil
			}
			return -1, fsmeta.MountIdentity{}, "", 0, nil, classifyFatalChildOpenError(openErr)
		}

		expectedID := task.ExpectedIdentity
		if expectedID == (fsmeta.FileIdentity{}) {
			expectedID = rootFileID
		}
		rec, statErr := statxCtx(ctx, ops, fd, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
		if statErr != nil {
			_ = ops.close(fd)
			return -1, fsmeta.MountIdentity{}, "", 0, nil, classifyStatxError(statErr)
		}
		if err := verifyOpenedDir(rec, rootMount, expectedID); err != nil {
			_ = ops.close(fd)
			return -1, fsmeta.MountIdentity{}, "", 0, nil, err
		}
		pathBytes := int64(len(displayPath))
		if err := reserveBudget(budget, pathBytes); err != nil {
			_ = ops.close(fd)
			return -1, fsmeta.MountIdentity{}, "", 0, nil, err
		}
		return fd, rootMount, displayPath, pathBytes, nil, nil
	}

	if task.Node.Depth <= 0 {
		return -1, fsmeta.MountIdentity{}, "", 0, nil, fmt.Errorf("%w: malformed directory ancestry node", ErrSafetyViolation)
	}
	compsSliceBytes := int64(task.Node.Depth) * dirNodePtrBytes
	if err := reserveBudget(budget, compsSliceBytes); err != nil {
		return -1, fsmeta.MountIdentity{}, "", 0, nil, err
	}
	defer releaseBudget(budget, compsSliceBytes)

	comps, err := resolveTaskNodes(task)
	if err != nil {
		return -1, fsmeta.MountIdentity{}, "", 0, nil, err
	}

	// Step 0: open the first component relative to workerRoot.fd under RLock.
	root.mu.RLock()
	if root.fd < 0 {
		root.mu.RUnlock()
		return -1, fsmeta.MountIdentity{}, "", 0, nil, ErrHandleClosed
	}
	rootMount = root.mountID
	rootPath := root.path
	curFD, openErr := openat2Ctx(ctx, ops, root.fd, comps[0].Name, how)
	if openErr != nil {
		if errors.Is(openErr, syscall.ENOTDIR) && isSymlinkViaStatx(ctx, ops, root.fd, comps[0].Name) {
			root.mu.RUnlock()
			return -1, fsmeta.MountIdentity{}, "", 0, nil, fmt.Errorf("%w: %w: %w", ErrSafetyViolation, ErrSymlinkRejected, ErrChildIdentityChanged)
		}
		root.mu.RUnlock()
		if kind, recoverable := classifyRecoverableChildOpenErrno(openErr); recoverable {
			errPathBytes := displayPathByteLen(rootPath, comps[:1])
			if err := reserveBudget(budget, errPathBytes); err != nil {
				return -1, fsmeta.MountIdentity{}, "", 0, nil, err
			}
			stepPath := buildDisplayPath(rootPath, comps[:1])
			issue := fsmeta.DirIssue{
				Kind: kind,
				Op:   fsmeta.IssueOpOpenDir,
				Path: stepPath,
			}
			return -1, rootMount, stepPath, errPathBytes, &issue, nil
		}
		return -1, fsmeta.MountIdentity{}, "", 0, nil, classifyFatalChildOpenError(openErr)
	}
	root.mu.RUnlock()

	// Ensure curFD is closed if any subsequent step fails or panics.
	stepCompleted := false
	defer func() {
		if !stepCompleted && curFD >= 0 {
			_ = ops.close(curFD)
		}
	}()

	rec, statErr := statxCtx(ctx, ops, curFD, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
	if statErr != nil {
		return -1, fsmeta.MountIdentity{}, "", 0, nil, classifyStatxError(statErr)
	}
	if err := verifyOpenedDir(rec, rootMount, comps[0].ExpectedIdentity); err != nil {
		return -1, fsmeta.MountIdentity{}, "", 0, nil, err
	}

	// Step i = 1..N-1: open each remaining component relative to curFD,
	// immediately closing the previous intermediate FD. No display path string
	// is constructed during the loop unless a recoverable step error occurs.
	for i := 1; i < len(comps); i++ {
		if err := ctx.Err(); err != nil {
			return -1, fsmeta.MountIdentity{}, "", 0, nil, err
		}
		comp := comps[i]

		nextFD, openErr := openat2Ctx(ctx, ops, curFD, comp.Name, how)
		if openErr != nil {
			if errors.Is(openErr, syscall.ENOTDIR) && isSymlinkViaStatx(ctx, ops, curFD, comp.Name) {
				return -1, fsmeta.MountIdentity{}, "", 0, nil, fmt.Errorf("%w: %w: %w", ErrSafetyViolation, ErrSymlinkRejected, ErrChildIdentityChanged)
			}
			if kind, recoverable := classifyRecoverableChildOpenErrno(openErr); recoverable {
				errPathBytes := displayPathByteLen(rootPath, comps[:i+1])
				if err := reserveBudget(budget, errPathBytes); err != nil {
					return -1, fsmeta.MountIdentity{}, "", 0, nil, err
				}
				stepPath := buildDisplayPath(rootPath, comps[:i+1])
				issue := fsmeta.DirIssue{
					Kind: kind,
					Op:   fsmeta.IssueOpOpenDir,
					Path: stepPath,
				}
				return -1, rootMount, stepPath, errPathBytes, &issue, nil
			}
			return -1, fsmeta.MountIdentity{}, "", 0, nil, classifyFatalChildOpenError(openErr)
		}
		// Close previous intermediate handle immediately before verifying nextFD
		// so at most two descriptors exist during stepping.
		_ = ops.close(curFD)
		curFD = nextFD

		rec, statErr := statxCtx(ctx, ops, curFD, "", atEmptyPath|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
		if statErr != nil {
			return -1, fsmeta.MountIdentity{}, "", 0, nil, classifyStatxError(statErr)
		}
		if err := verifyOpenedDir(rec, rootMount, comp.ExpectedIdentity); err != nil {
			return -1, fsmeta.MountIdentity{}, "", 0, nil, err
		}
	}

	if err := ctx.Err(); err != nil {
		return -1, fsmeta.MountIdentity{}, "", 0, nil, err
	}
	pathBytes := displayPathByteLen(rootPath, comps)
	if err := reserveBudget(budget, pathBytes); err != nil {
		return -1, fsmeta.MountIdentity{}, "", 0, nil, err
	}
	displayPath = buildDisplayPath(rootPath, comps)
	stepCompleted = true
	return curFD, rootMount, displayPath, pathBytes, nil, nil
}

func resolveTaskNodes(task fsmeta.DirTask) ([]*fsmeta.DirNode, error) {
	comps := task.Node.Components()
	if len(comps) == 0 {
		return nil, fmt.Errorf("%w: malformed directory ancestry node", ErrSafetyViolation)
	}
	for _, c := range comps {
		if err := validateComponentName(c.Name); err != nil {
			return nil, err
		}
		if !hasVerifiableIdentity(c.ExpectedIdentity) {
			return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrChildIdentityChanged)
		}
	}
	if task.ExpectedIdentity != (fsmeta.FileIdentity{}) && !sameFileObject(comps[len(comps)-1].ExpectedIdentity, task.ExpectedIdentity) {
		return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrChildIdentityChanged)
	}
	return comps, nil
}

func validateComponentName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, '/') || strings.ContainsRune(name, 0) {
		return fmt.Errorf("%w: invalid relative path component", ErrSafetyViolation)
	}
	return nil
}

type entrySkipKind uint8

const (
	skipNone entrySkipKind = iota
	skipMountBoundary
)

func inspectChildEntry(
	ctx context.Context,
	ops kernelOps,
	dirFD int,
	name string,
	displayPath string,
	rootMount fsmeta.MountIdentity,
) (fsmeta.Entry, entrySkipKind, *fsmeta.DirIssue, error) {
	rec, err := statxCtx(ctx, ops, dirFD, name, atSymlinkNofollow|atNoAutomount|atStatxSyncAsStat, statxRequestMask)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return fsmeta.Entry{}, skipNone, nil, err
		}
		if isUnsupportedKernelErrno(err) {
			return fsmeta.Entry{}, skipNone, nil, ErrUnsupportedKernel
		}
		if errors.Is(err, syscall.EBADF) {
			return fsmeta.Entry{}, skipNone, nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrHandleClosed)
		}
		issue := fsmeta.DirIssue{
			Kind: classifyRecoverableErrno(err),
			Op:   fsmeta.IssueOpStatEntry,
			Path: displayPath,
		}
		return fsmeta.Entry{}, skipNone, &issue, nil
	}

	kind, err := entryKindFromStatx(rec)
	if err != nil {
		return fsmeta.Entry{}, skipNone, nil, err
	}

	mountID, err := mountIdentityFromStatx(rec)
	if err != nil {
		return fsmeta.Entry{}, skipNone, nil, err
	}
	if mountID.Kind != rootMount.Kind {
		return fsmeta.Entry{}, skipNone, nil, ErrMountIdentityUnavailable
	}
	if isAutomountTrigger(rec) || mountID.Value != rootMount.Value {
		return fsmeta.Entry{}, skipMountBoundary, nil, nil
	}

	size, allocated, allocatedUnavailable, err := sizesFromStatx(rec, kind)
	if err != nil {
		return fsmeta.Entry{}, skipNone, nil, err
	}

	identity := fileIdentityFromStatx(rec)
	// Directories require verifiable identity so reopening can enforce TOCTOU
	// detection; fail closed if directory identity cannot be established.
	if kind == fsmeta.EntryKindDirectory && !hasVerifiableIdentity(identity) {
		return fsmeta.Entry{}, skipNone, nil, fmt.Errorf("%w: child directory file identity unavailable", ErrSafetyViolation)
	}

	entry := fsmeta.Entry{
		Path:                     displayPath,
		Kind:                     kind,
		Size:                     size,
		AllocatedSize:            allocated,
		AllocatedSizeUnavailable: allocatedUnavailable,
		ModTime:                  modTimeFromStatx(rec),
		Identity:                 identity,
		Mount:                    mountID,
	}
	return entry, skipNone, nil, nil
}

func verifyOpenedDir(rec statxRecord, rootMount fsmeta.MountIdentity, expectedIdentity fsmeta.FileIdentity) error {
	if !hasVerifiableIdentity(expectedIdentity) {
		return fmt.Errorf("%w: %w", ErrSafetyViolation, ErrChildIdentityChanged)
	}
	kind, err := entryKindFromStatx(rec)
	if err != nil {
		return err
	}
	if kind != fsmeta.EntryKindDirectory {
		return fmt.Errorf("%w: %w", ErrSafetyViolation, ErrChildIdentityChanged)
	}
	mountID, err := mountIdentityFromStatx(rec)
	if err != nil {
		return err
	}
	if mountID != rootMount {
		return fmt.Errorf("%w: %w: %w", ErrSafetyViolation, ErrMountBoundaryCrossed, ErrChildIdentityChanged)
	}
	if isAutomountTrigger(rec) {
		return fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMountBoundaryCrossed)
	}
	openedID := fileIdentityFromStatx(rec)
	if !sameFileObject(openedID, expectedIdentity) {
		return fmt.Errorf("%w: %w", ErrSafetyViolation, ErrChildIdentityChanged)
	}
	return nil
}

func hasVerifiableIdentity(id fsmeta.FileIdentity) bool {
	return id.Availability == fsmeta.IdentityAvailable && id.VolumeID != 0 && id.FileID != 0
}

func validateRootPath(p string) error {
	if p == "" || !strings.HasPrefix(p, "/") {
		return ErrInvalidRoot
	}
	if strings.ContainsRune(p, 0) {
		return ErrInvalidRoot
	}
	if strings.Contains(p, "//") {
		return ErrInvalidRoot
	}
	if path.Clean(p) != p {
		return ErrInvalidRoot
	}
	return nil
}

func validateRelPath(rel string) error {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.HasSuffix(rel, "/") || strings.ContainsRune(rel, 0) || strings.Contains(rel, "//") {
		return fmt.Errorf("%w: invalid relative directory path", ErrSafetyViolation)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: invalid relative path component", ErrSafetyViolation)
		}
	}
	return nil
}

func reserveBudget(budget fsmeta.TransientBudget, n int64) error {
	if budget == nil || n <= 0 {
		return nil
	}
	return budget.Reserve(n)
}

func releaseBudget(budget fsmeta.TransientBudget, n int64) {
	if budget == nil || n <= 0 {
		return
	}
	budget.Release(n)
}

func displayPathByteLen(rootPath string, comps []*fsmeta.DirNode) int64 {
	if len(comps) == 0 {
		return int64(len(rootPath))
	}
	var total int64
	if rootPath != "/" {
		total = int64(len(rootPath))
	}
	for _, c := range comps {
		total += 1 + int64(len(c.Name))
	}
	return total
}

func buildDisplayPath(rootPath string, comps []*fsmeta.DirNode) string {
	if len(comps) == 0 {
		return rootPath
	}
	total := displayPathByteLen(rootPath, comps)
	var b strings.Builder
	b.Grow(int(total))
	if rootPath != "/" {
		b.WriteString(rootPath)
	}
	for _, c := range comps {
		b.WriteByte('/')
		b.WriteString(c.Name)
	}
	return b.String()
}

func childDisplayPathByteLen(parent, child string) int64 {
	if parent == "/" {
		return 1 + int64(len(child))
	}
	return int64(len(parent)) + 1 + int64(len(child))
}

func joinDisplayPath(parent, child string) string {
	if parent == "/" {
		return "/" + child
	}
	return parent + "/" + child
}

func measureDirentNames(buf []byte) (count int, nameBytes int64, err error) {
	for offset := 0; offset < len(buf); {
		if len(buf)-offset < dirent64HeaderSize {
			return 0, 0, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
		}
		recLen := int(binary.LittleEndian.Uint16(buf[offset+16 : offset+18]))
		if recLen < dirent64HeaderSize || offset+recLen > len(buf) {
			return 0, 0, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
		}
		nameSlice := buf[offset+dirent64HeaderSize : offset+recLen]
		nul := -1
		for i, b := range nameSlice {
			if b == 0 {
				nul = i
				break
			}
		}
		if nul < 0 {
			return 0, 0, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
		}
		raw := nameSlice[:nul]
		offset += recLen
		if (len(raw) == 1 && raw[0] == '.') || (len(raw) == 2 && raw[0] == '.' && raw[1] == '.') {
			continue
		}
		if len(raw) == 0 {
			return 0, 0, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
		}
		for _, b := range raw {
			if b == '/' || b == 0 {
				return 0, 0, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
			}
		}
		count++
		nameBytes += int64(len(raw))
	}
	return count, nameBytes, nil
}

func parseDirentNames(buf []byte) ([]string, error) {
	count, _, err := measureDirentNames(buf)
	if err != nil {
		return nil, err
	}
	return parseDirentNamesWithCount(buf, count)
}

func parseDirentNamesWithCount(buf []byte, count int) ([]string, error) {
	if count == 0 {
		return nil, nil
	}
	names := make([]string, 0, count)
	for offset := 0; offset < len(buf); {
		if len(buf)-offset < dirent64HeaderSize {
			return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
		}
		recLen := int(binary.LittleEndian.Uint16(buf[offset+16 : offset+18]))
		if recLen < dirent64HeaderSize || offset+recLen > len(buf) {
			return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
		}
		nameBytes := buf[offset+dirent64HeaderSize : offset+recLen]
		nul := -1
		for i, b := range nameBytes {
			if b == 0 {
				nul = i
				break
			}
		}
		if nul < 0 {
			return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
		}
		raw := nameBytes[:nul]
		offset += recLen
		if (len(raw) == 1 && raw[0] == '.') || (len(raw) == 2 && raw[0] == '.' && raw[1] == '.') {
			continue
		}
		if len(raw) == 0 {
			return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
		}
		for _, b := range raw {
			if b == '/' || b == 0 {
				return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrMalformedDirectory)
			}
		}
		names = append(names, string(raw))
	}
	return names, nil
}

func entryKindFromStatx(rec statxRecord) (fsmeta.EntryKind, error) {
	if rec.Mask&statxType == 0 {
		return "", fmt.Errorf("%w: statx missing entry type", ErrSafetyViolation)
	}
	switch rec.Mode & syscall.S_IFMT {
	case syscall.S_IFREG:
		return fsmeta.EntryKindRegular, nil
	case syscall.S_IFDIR:
		return fsmeta.EntryKindDirectory, nil
	case syscall.S_IFLNK:
		return fsmeta.EntryKindSymlink, nil
	default:
		return fsmeta.EntryKindOther, nil
	}
}

func mountIdentityFromStatx(rec statxRecord) (fsmeta.MountIdentity, error) {
	if rec.Mask&statxMntIDUnique != 0 && rec.MountID != 0 {
		return fsmeta.MountIdentity{
			Kind:  fsmeta.MountIDUnique,
			Value: rec.MountID,
		}, nil
	}
	if rec.Mask&statxMntID != 0 && rec.MountID != 0 {
		return fsmeta.MountIdentity{
			Kind:  fsmeta.MountIDBasic,
			Value: rec.MountID,
		}, nil
	}
	return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone}, ErrMountIdentityUnavailable
}

func isAutomountTrigger(rec statxRecord) bool {
	return rec.AttributesMask&statxAttrAutomount != 0 && rec.Attributes&statxAttrAutomount != 0
}

func fileIdentityFromStatx(rec statxRecord) fsmeta.FileIdentity {
	if rec.Mask&statxIno == 0 || rec.Inode == 0 {
		return fsmeta.FileIdentity{Availability: fsmeta.IdentityUnavailable}
	}
	vol := mkdev(rec.DevMajor, rec.DevMinor)
	if vol == 0 {
		return fsmeta.FileIdentity{Availability: fsmeta.IdentityUnavailable}
	}
	links := uint64(0)
	if rec.Mask&statxNlink != 0 {
		links = uint64(rec.Nlink)
	}
	return fsmeta.FileIdentity{
		VolumeID:     vol,
		FileID:       rec.Inode,
		Links:        links,
		Availability: fsmeta.IdentityAvailable,
	}
}

func sameFileObject(a, b fsmeta.FileIdentity) bool {
	return hasVerifiableIdentity(a) &&
		hasVerifiableIdentity(b) &&
		a.VolumeID == b.VolumeID &&
		a.FileID == b.FileID
}

func sizesFromStatx(rec statxRecord, kind fsmeta.EntryKind) (int64, int64, bool, error) {
	if kind != fsmeta.EntryKindRegular {
		return 0, 0, false, nil
	}
	var size int64
	if rec.Mask&statxSize != 0 {
		if rec.Size > math.MaxInt64 {
			return 0, 0, false, fmt.Errorf("%w: file size exceeds int64", ErrSafetyViolation)
		}
		size = int64(rec.Size)
	}
	var allocated int64
	allocatedUnavailable := true
	if rec.Mask&statxBlocks != 0 {
		if rec.Blocks > math.MaxInt64/statxBlockBytes {
			return 0, 0, false, fmt.Errorf("%w: allocated size exceeds int64", ErrSafetyViolation)
		}
		allocated = int64(rec.Blocks * statxBlockBytes)
		allocatedUnavailable = false
	}
	return size, allocated, allocatedUnavailable, nil
}

// modTimeFromStatx converts a statx_timestamp to Unix nanoseconds UTC with
// checked overflow bounds. Invalid nanoseconds (>= 1e9) or unrepresentable
// timestamps outside [math.MinInt64, math.MaxInt64] return 0 deterministically
// without wrapping.
func modTimeFromStatx(rec statxRecord) int64 {
	if rec.Mask&statxMtime == 0 {
		return 0
	}
	if rec.MtimeNsec >= uint32(nsecPerSec) {
		return 0
	}
	sec := rec.MtimeSec
	nsec := rec.MtimeNsec
	if sec > maxUnixNanoSec || (sec == maxUnixNanoSec && nsec > maxUnixNanoRem) {
		return 0
	}
	if sec < minUnixNanoSec || (sec == minUnixNanoSec && nsec < minUnixNanoMinRem) {
		return 0
	}
	if sec == minUnixNanoSec {
		return math.MinInt64 + int64(nsec-minUnixNanoMinRem)
	}
	return sec*nsecPerSec + int64(nsec)
}

func openat2Ctx(ctx context.Context, ops kernelOps, dirfd int, path string, how openHow) (int, error) {
	for {
		if err := ctx.Err(); err != nil {
			return -1, err
		}
		fd, err := ops.openat2(dirfd, path, how)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return fd, err
	}
}

func statxCtx(ctx context.Context, ops kernelOps, dirfd int, path string, flags int, mask uint32) (statxRecord, error) {
	for {
		if err := ctx.Err(); err != nil {
			return statxRecord{}, err
		}
		rec, err := ops.statx(dirfd, path, flags, mask)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return rec, err
	}
}

func getdentsCtx(ctx context.Context, ops kernelOps, fd int, buf []byte) (int, error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := ops.getdents(fd, buf)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return n, err
	}
}

func isUnsupportedKernelErrno(err error) bool {
	return errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EINVAL)
}

func isSymlinkViaStatx(ctx context.Context, ops kernelOps, dirfd int, target string) bool {
	rec, err := statxCtx(ctx, ops, dirfd, target, atSymlinkNofollow|atNoAutomount|atStatxSyncAsStat, statxType)
	if err != nil {
		return false
	}
	return rec.Mask&statxType != 0 && rec.Mode&syscall.S_IFMT == syscall.S_IFLNK
}

func classifyGetdentsError(err error, displayPath string) (*fsmeta.DirIssue, error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	switch {
	case isUnsupportedKernelErrno(err):
		return nil, ErrUnsupportedKernel
	case errors.Is(err, syscall.EBADF):
		return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrHandleClosed)
	case errors.Is(err, syscall.ENOTDIR):
		return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrChildIdentityChanged)
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return &fsmeta.DirIssue{Kind: fsmeta.IssuePermissionDenied, Op: fsmeta.IssueOpReadDir, Path: displayPath}, nil
	case errors.Is(err, syscall.ENOENT):
		return &fsmeta.DirIssue{Kind: fsmeta.IssueNotFound, Op: fsmeta.IssueOpReadDir, Path: displayPath}, nil
	case errors.Is(err, syscall.EIO), errors.Is(err, syscall.ESTALE):
		return &fsmeta.DirIssue{Kind: fsmeta.IssueIO, Op: fsmeta.IssueOpReadDir, Path: displayPath}, nil
	default:
		return nil, fmt.Errorf("%w: %w", ErrSafetyViolation, ErrIO)
	}
}

func classifyRootOpenError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch {
	case isUnsupportedKernelErrno(err):
		return ErrUnsupportedKernel
	case errors.Is(err, syscall.ELOOP):
		return ErrSymlinkRejected
	case errors.Is(err, syscall.ENOTDIR):
		return ErrNotDirectory
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return ErrPermissionDenied
	case errors.Is(err, syscall.ENOENT):
		return ErrNotFound
	case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE):
		return ErrResourceLimit
	default:
		return ErrIO
	}
}

func classifyWorkerReopenError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch {
	case isUnsupportedKernelErrno(err):
		return ErrUnsupportedKernel
	case errors.Is(err, syscall.ELOOP):
		return fmt.Errorf("%w: %w: %w", ErrSafetyViolation, ErrSymlinkRejected, ErrRootIdentityChanged)
	case errors.Is(err, syscall.EXDEV):
		return fmt.Errorf("%w: %w: %w", ErrSafetyViolation, ErrMountBoundaryCrossed, ErrRootIdentityChanged)
	case errors.Is(err, syscall.ENOTDIR):
		return fmt.Errorf("%w: %w", ErrSafetyViolation, ErrRootIdentityChanged)
	case errors.Is(err, syscall.EBADF):
		return ErrHandleClosed
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return ErrPermissionDenied
	case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE):
		return ErrResourceLimit
	default:
		return ErrIO
	}
}

func classifyRecoverableChildOpenErrno(err error) (fsmeta.IssueKind, bool) {
	switch {
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return fsmeta.IssuePermissionDenied, true
	case errors.Is(err, syscall.ENOENT):
		return fsmeta.IssueNotFound, true
	case errors.Is(err, syscall.EIO), errors.Is(err, syscall.ESTALE):
		return fsmeta.IssueIO, true
	case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE):
		return fsmeta.IssueResourceLimit, true
	default:
		return "", false
	}
}

func classifyFatalChildOpenError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch {
	case isUnsupportedKernelErrno(err):
		return ErrUnsupportedKernel
	case errors.Is(err, syscall.ELOOP):
		return fmt.Errorf("%w: %w: %w", ErrSafetyViolation, ErrSymlinkRejected, ErrChildIdentityChanged)
	case errors.Is(err, syscall.EXDEV):
		return fmt.Errorf("%w: %w: %w", ErrSafetyViolation, ErrMountBoundaryCrossed, ErrChildIdentityChanged)
	case errors.Is(err, syscall.ENOTDIR):
		return fmt.Errorf("%w: %w", ErrSafetyViolation, ErrChildIdentityChanged)
	case errors.Is(err, syscall.EBADF):
		return fmt.Errorf("%w: %w", ErrSafetyViolation, ErrHandleClosed)
	default:
		return fmt.Errorf("%w: %w", ErrSafetyViolation, ErrIO)
	}
}

func classifyStatxError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch {
	case isUnsupportedKernelErrno(err):
		return ErrUnsupportedKernel
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return ErrPermissionDenied
	case errors.Is(err, syscall.ENOENT):
		return ErrNotFound
	case errors.Is(err, syscall.EBADF):
		return fmt.Errorf("%w: %w", ErrSafetyViolation, ErrHandleClosed)
	default:
		return ErrIO
	}
}

func classifyRecoverableErrno(err error) fsmeta.IssueKind {
	switch {
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return fsmeta.IssuePermissionDenied
	case errors.Is(err, syscall.ENOENT):
		return fsmeta.IssueNotFound
	case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE):
		return fsmeta.IssueResourceLimit
	default:
		return fsmeta.IssueIO
	}
}

type batchEmitter struct {
	batchSize     int
	budget        fsmeta.TransientBudget
	buf           []fsmeta.Entry
	capReserved   int64
	pathsReserved int64
	emit          func([]fsmeta.Entry) error
}

func (b *batchEmitter) push(entry fsmeta.Entry, pathBytes int64) error {
	transferred := false
	defer func() {
		if !transferred {
			releaseBudget(b.budget, pathBytes)
		}
	}()

	if b.emit == nil {
		return nil
	}
	if len(b.buf) > 0 && b.capReserved+b.pathsReserved+pathBytes > maxBatchTransientBytes {
		if err := b.flush(); err != nil {
			return err
		}
	}
	if len(b.buf) == cap(b.buf) {
		nextCap := cap(b.buf) * 2
		if nextCap == 0 {
			nextCap = 32
		}
		if nextCap > b.batchSize {
			nextCap = b.batchSize
		}
		nextCapBytes := int64(nextCap) * entryStructBytes
		if err := reserveBudget(b.budget, nextCapBytes); err != nil {
			if len(b.buf) > 0 {
				if flushErr := b.flush(); flushErr != nil {
					return flushErr
				}
			}
			nextCap = 1
			nextCapBytes = entryStructBytes
			if err := reserveBudget(b.budget, nextCapBytes); err != nil {
				return err
			}
		}
		oldCapReserved := b.capReserved
		newBuf := make([]fsmeta.Entry, len(b.buf), nextCap)
		copy(newBuf, b.buf)
		b.buf = newBuf
		b.capReserved = nextCapBytes
		releaseBudget(b.budget, oldCapReserved)
	}
	b.buf = append(b.buf, entry)
	b.pathsReserved += pathBytes
	transferred = true
	if len(b.buf) >= b.batchSize || b.capReserved+b.pathsReserved >= maxBatchTransientBytes {
		return b.flush()
	}
	return nil
}

func (b *batchEmitter) flush() error {
	if len(b.buf) == 0 {
		b.release()
		return nil
	}
	out := b.buf
	reserved := b.capReserved + b.pathsReserved
	b.buf = nil
	b.capReserved = 0
	b.pathsReserved = 0
	defer releaseBudget(b.budget, reserved)
	if b.emit == nil {
		return nil
	}
	return b.emit(out)
}

func (b *batchEmitter) release() {
	reserved := b.capReserved + b.pathsReserved
	b.buf = nil
	b.capReserved = 0
	b.pathsReserved = 0
	releaseBudget(b.budget, reserved)
}
