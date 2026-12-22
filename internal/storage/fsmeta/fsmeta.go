// Package fsmeta contains pure filesystem metadata value types shared between
// future platform adapters, scanning, and analysis. It performs no I/O and
// exposes no handles or mutation operations.
package fsmeta

import (
	"errors"
	"strings"
)

var (
	// ErrSafetyViolation marks any fatal fail-closed filesystem safety
	// invariant failure (such as TOCTOU replacement, symlink escape, or
	// missing required identity verification).
	ErrSafetyViolation = errors.New("fsmeta: filesystem safety invariant violated")

	// ErrUnsupportedCapability marks a missing required platform/kernel safety
	// guarantee (such as openat2, statx, or mount identity).
	ErrUnsupportedCapability = errors.New("fsmeta: required filesystem safety capability unavailable")

	// ErrBudgetExceeded indicates a fixed internal scan-wide transient memory
	// budget could not accommodate a path or batch allocation.
	ErrBudgetExceeded = errors.New("fsmeta: transient memory budget exceeded")
)

// EntryKind classifies a metadata entry without following symlinks.
type EntryKind string

const (
	EntryKindRegular   EntryKind = "regular"
	EntryKindDirectory EntryKind = "directory"
	EntryKindSymlink   EntryKind = "symlink"
	EntryKindOther     EntryKind = "other"
)

// Valid reports whether k is an approved entry kind.
func (k EntryKind) Valid() bool {
	switch k {
	case EntryKindRegular, EntryKindDirectory, EntryKindSymlink, EntryKindOther:
		return true
	default:
		return false
	}
}

// IdentityAvailability records whether stable file identity and link metadata
// could be obtained. Unsupported means the platform lacks the capability;
// unavailable means this entry's metadata could not be read reliably.
type IdentityAvailability string

const (
	IdentityAvailable   IdentityAvailability = "available"
	IdentityUnavailable IdentityAvailability = "unavailable"
	IdentityUnsupported IdentityAvailability = "unsupported"
)

// Valid reports whether a is an approved identity availability value.
func (a IdentityAvailability) Valid() bool {
	switch a {
	case IdentityAvailable, IdentityUnavailable, IdentityUnsupported:
		return true
	default:
		return false
	}
}

// FileIdentity is a filesystem-scoped identity pair plus metadata link count.
// It is not a content hash. Links of zero means the link count is unknown.
type FileIdentity struct {
	VolumeID     uint64
	FileID       uint64
	Links        uint64
	Availability IdentityAvailability
}

// HasLinkCount reports whether a trustworthy positive link count is available.
func (f FileIdentity) HasLinkCount() bool {
	return f.Availability == IdentityAvailable && f.Links > 0
}

// MountIDKind identifies the source of a mount identity value. Device fallback
// is exposed for capability honesty and is not equivalent to mount-ID support.
type MountIDKind string

const (
	MountIDUnique MountIDKind = "linux_mnt_id_unique"
	MountIDBasic  MountIDKind = "linux_mnt_id"
	MountIDDevice MountIDKind = "device_fallback"
	MountIDNone   MountIDKind = "unavailable"
)

// MountIdentity is an opaque mount identity provided by a platform adapter.
type MountIdentity struct {
	Kind  MountIDKind
	Value uint64
}

// Valid reports whether the mount identity has a known kind and consistent
// value. The none kind requires a zero value.
func (m MountIdentity) Valid() bool {
	switch m.Kind {
	case MountIDUnique, MountIDBasic, MountIDDevice:
		return true
	case MountIDNone:
		return m.Value == 0
	default:
		return false
	}
}

// Available reports whether a trustworthy non-none mount identity is present.
func (m MountIdentity) Available() bool {
	return m.Valid() && m.Kind != MountIDNone
}

// Entry is a metadata-only observation. Path is local display context and must
// never be persisted in history or emitted to telemetry.
type Entry struct {
	Path          string
	Kind          EntryKind
	Size          int64
	AllocatedSize int64
	// AllocatedSizeUnavailable is true when the platform could not provide
	// trustworthy allocated-block metadata for a regular file. In that case
	// AllocatedSize is zero but must not be treated as a measured zero.
	AllocatedSizeUnavailable bool
	ModTime                  int64 // Unix nanoseconds UTC
	Identity                 FileIdentity
	Mount                    MountIdentity
}

// RootRequest identifies a caller-supplied scan root path to be validated and
// anchored by a platform adapter.
type RootRequest struct {
	Path string
}

// DirNode is an immutable, parent-linked directory component carrying the file
// identity verified when that component was discovered. Sibling tasks share
// the same Parent pointer in O(1) without copying ancestor slices or retaining
// duplicated full path strings.
type DirNode struct {
	Parent           *DirNode
	Name             string
	ExpectedIdentity FileIdentity
	Depth            int // 1 for a direct child of the scan root
}

// NewChildNode creates an immutable child DirNode sharing parent in O(1).
func NewChildNode(parent *DirNode, name string, expected FileIdentity) *DirNode {
	depth := 1
	if parent != nil {
		depth = parent.Depth + 1
	}
	return &DirNode{
		Parent:           parent,
		Name:             name,
		ExpectedIdentity: expected,
		Depth:            depth,
	}
}

// SelfBytes returns the conservative retained memory footprint of this single
// DirNode (struct header + Name bytes), excluding shared ancestors.
func (n *DirNode) SelfBytes() int64 {
	if n == nil {
		return 0
	}
	// 8 (Parent ptr) + 16 (Name header) + 40 (FileIdentity) + 8 (Depth) = 72 bytes.
	return 72 + int64(len(n.Name))
}

// Components materializes the root-to-node ancestor chain into a transient
// slice on demand. Returns nil if n is nil or structurally inconsistent.
func (n *DirNode) Components() []*DirNode {
	if n == nil || n.Depth <= 0 {
		return nil
	}
	out := make([]*DirNode, n.Depth)
	cur := n
	for i := n.Depth - 1; i >= 0; i-- {
		if cur == nil || cur.Depth != i+1 {
			return nil
		}
		out[i] = cur
		cur = cur.Parent
	}
	if cur != nil {
		return nil
	}
	return out
}

// RelPath reconstructs the slash-separated relative path on demand.
func (n *DirNode) RelPath() string {
	comps := n.Components()
	if len(comps) == 0 {
		return ""
	}
	total := len(comps) - 1
	for _, c := range comps {
		total += len(c.Name)
	}
	var b strings.Builder
	b.Grow(total)
	for i, c := range comps {
		if i > 0 {
			b.WriteByte('/')
		}
		b.WriteString(c.Name)
	}
	return b.String()
}

// DisplayPath reconstructs the local display path under rootPath on demand.
func (n *DirNode) DisplayPath(rootPath string) string {
	rel := n.RelPath()
	if rel == "" {
		return rootPath
	}
	if rootPath == "/" {
		return "/" + rel
	}
	return rootPath + "/" + rel
}

// DirTask identifies a discovered subdirectory relative to the scan root via
// an immutable shared *DirNode ancestry chain. A nil Node identifies the root
// directory itself. DirTask retains no ancestor slices, no duplicated full
// path strings, and no OS descriptors.
type DirTask struct {
	Node             *DirNode
	ExpectedIdentity FileIdentity
	ExpectedMount    MountIdentity
}

// IssueKind classifies a recoverable per-entry or per-directory traversal
// error without exposing raw OS error text.
type IssueKind string

const (
	IssuePermissionDenied IssueKind = "permission_denied"
	IssueNotFound         IssueKind = "not_found"
	IssueIO               IssueKind = "io"
	IssueUnsupported      IssueKind = "unsupported"
	IssueResourceLimit    IssueKind = "resource_limit"
)

// IssueOp identifies the metadata operation that encountered an issue.
type IssueOp string

const (
	IssueOpOpenDir   IssueOp = "open_dir"
	IssueOpReadDir   IssueOp = "read_dir"
	IssueOpStatEntry IssueOp = "stat_entry"
)

// DirIssue is a recoverable traversal issue observed while reading a
// directory. Path is local display context only and must never be persisted.
type DirIssue struct {
	Kind IssueKind
	Op   IssueOp
	Path string
}

// SkipCounts records intentional non-error traversal skips.
type SkipCounts struct {
	Symlinks        uint64
	MountBoundaries uint64
}

// TransientBudget accounts for scan-wide transient path and batch memory
// shared across all workers and nested inline-drain frames.
type TransientBudget interface {
	Reserve(bytes int64) error
	Release(bytes int64)
}

// DirSink receives bounded streaming outputs from ReadDir so platform adapters
// never accumulate unbounded entry, subdirectory, or issue slices in memory.
//
// OnEntries ownership, lifetime, and cancellation contract:
//   - The emitted []Entry slice and its Entry.Path strings remain accounted
//     against Budget only for the duration of the OnEntries call; their
//     transient budget reservation is released as soon as OnEntries returns.
//   - Callbacks that rely on the scan-wide transient memory bound must not
//     retain the emitted []Entry slice or Entry.Path strings after returning
//     (bounded domain consumers such as Analyzer or Coordinator manage their
//     own explicit retention capacities separately).
//   - OnEntries must be bounded and non-blocking; because it receives no
//     context, cooperative cancellation cannot preempt an in-flight blocked
//     callback, which holds its batch reservation until it returns.
type DirSink struct {
	OnEntries func([]Entry) error
	OnSubdir  func(DirTask) error
	OnIssue   func(DirIssue) error
	Budget    TransientBudget
}
