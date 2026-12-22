package analyzer

import (
	"container/heap"
	"errors"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

var (
	ErrDirectoryIndexUnavailable = errors.New("analyzer: directory index unavailable")
	ErrDirectoryNotFound         = errors.New("analyzer: directory not found")
	ErrInvalidDirectoryPath      = errors.New("analyzer: invalid directory path")
	ErrInvalidIssue              = errors.New("analyzer: invalid traversal issue")
)

// Explicit directory-index API and error-retention safety bounds.
const (
	MaxDirectoryPageLimit = 500
	MaxDirectErrorsPerDir = 50
	MaxTotalDirectErrors  = 10_000
)

// AccessState reports whether a directory could be opened for enumeration.
type AccessState string

const (
	AccessAccessible AccessState = "accessible"
	AccessUnreadable AccessState = "unreadable"
)

// Completeness reports whether a directory's subtree aggregate is complete, a
// lower bound due to errors/degraded accounting/incomplete scan, or unreadable
// (size unknown).
type Completeness string

const (
	CompletenessComplete      Completeness = "complete"
	CompletenessLowerBound    Completeness = "lower_bound"
	CompletenessUnreadable    Completeness = "unreadable"
	CompletenessNotApplicable Completeness = "not_applicable"
)

// AllocatedSizeState distinguishes trustworthy allocated sizes from partial or
// completely unavailable allocation metadata.
type AllocatedSizeState string

const (
	AllocatedAvailable   AllocatedSizeState = "available"
	AllocatedPartial     AllocatedSizeState = "partial"
	AllocatedUnavailable AllocatedSizeState = "unavailable"
)

// ChildKind classifies one direct child entry in a directory query result.
type ChildKind string

const (
	ChildKindDirectory ChildKind = "directory"
	ChildKindRegular   ChildKind = "regular"
	ChildKindSymlink   ChildKind = "symlink"
	ChildKindOther     ChildKind = "other"
	ChildKindError     ChildKind = "error"
)

// DirectoryQuery selects a bounded deterministic page of direct children for
// Path within an active or retained scan session. Empty Path selects the scan
// root directory.
type DirectoryQuery struct {
	Path   string
	Metric Metric
	Cursor string
	Limit  int
}

// DirectoryBreadcrumb identifies one ancestor from scan root to the selected
// directory. Path is local-only display context and must never be persisted.
type DirectoryBreadcrumb struct {
	Name string
	Path string
}

// DirectorySummary reports aggregate counts, sizes, completeness, error state,
// and explicit capping/omission reconciliation for one indexed directory.
type DirectorySummary struct {
	Path                             string
	Name                             string
	ParentPath                       string
	Depth                            uint64
	Sizes                            scanmodel.SizeMeasures
	SubtreeFiles                     uint64
	SubtreeDirectories               uint64
	DirectFiles                      uint64
	DirectDirectories                uint64
	SubtreeSymlinks                  uint64
	SubtreeOtherEntries              uint64
	AccessState                      AccessState
	SizeKnown                        bool
	Completeness                     Completeness
	AllocatedSizeState               AllocatedSizeState
	AllocatedUnavailableFiles        uint64
	DirectErrorCount                 uint64
	SubtreeErrorCount                uint64
	InaccessibleDirectoryCount       uint64
	EntryErrorClass                  scanmodel.ErrorClass
	EntryErrorOp                     scanmodel.ErrorOp
	SharedHardlinkRefs               uint64
	DuplicateHardlinkRefs            uint64
	IndexTruncated                   bool
	OmittedSubdirectories            uint64
	DirectChildrenTruncated          bool
	OmittedDirectEntries             uint64
	OmittedDirectLogicalBytes        uint64
	OmittedDirectAllocatedBytes      uint64
	OmittedDirectDedupLogicalBytes   uint64
	OmittedDirectDedupAllocatedBytes uint64
	OmittedDirectAllocUnavailable    uint64
	OmittedDirectErrors              uint64
}

// DirectoryChildItem represents one direct child entry of a queried directory.
type DirectoryChildItem struct {
	Name                      string
	Path                      string
	Kind                      ChildKind
	Navigable                 bool
	Sizes                     scanmodel.SizeMeasures
	SizeKnown                 bool
	AllocatedSizeState        AllocatedSizeState
	AllocatedUnavailableFiles uint64
	ModTime                   int64
	LinkCount                 uint64
	Linked                    bool
	CountedInTotals           bool
	SubtreeFiles              uint64
	SubtreeDirectories        uint64
	Completeness              Completeness
	ErrorCount                uint64
	ErrorClass                scanmodel.ErrorClass
	ErrorOp                   scanmodel.ErrorOp
}

// DirectoryResult reports the selected directory's summary, ancestor
// breadcrumbs, and a bounded deterministic page of direct children.
type DirectoryResult struct {
	RootPath                string
	DedupState              scanmodel.DedupState
	Metric                  Metric
	Directory               DirectorySummary
	Ancestors               []DirectoryBreadcrumb
	Children                []DirectoryChildItem
	TotalRetainedChildren   uint64
	NextCursor              string
	MoreAvailable           bool
	DirectoryIndexTruncated bool
}

type childDirKey struct {
	parent uint32
	name   string
}

type directEntry struct {
	name                     string
	kind                     ChildKind
	logicalBytes             uint64
	allocatedBytes           uint64
	allocatedSizeUnavailable bool
	modTime                  int64
	linkCount                uint64
	linked                   bool
	countedInTotals          bool
}

type directErrorEntry struct {
	name       string
	errorClass scanmodel.ErrorClass
	errorOp    scanmodel.ErrorOp
}

type directEntryHeap struct {
	metric  Metric
	entries []directEntry
}

func (h directEntryHeap) Len() int { return len(h.entries) }
func (h directEntryHeap) Less(i, j int) bool {
	return compareDirectEntriesForMetric(h.metric, h.entries[i], h.entries[j]) > 0
}
func (h directEntryHeap) Swap(i, j int) { h.entries[i], h.entries[j] = h.entries[j], h.entries[i] }
func (h *directEntryHeap) Push(x any)   { h.entries = append(h.entries, x.(directEntry)) }
func (h *directEntryHeap) Pop() any {
	old := h.entries
	n := len(old)
	item := old[n-1]
	h.entries = old[:n-1]
	return item
}

type dirNode struct {
	parentID uint32
	depth    uint16
	name     string
	modTime  int64
	implicit bool // created on demand before explicit directory entry arrived

	childDirIDs []uint32

	// Direct non-directory child retention.
	// In flat mode (cappedByPerDir == false), directEntries holds up to
	// maxDirectPerDir entries directly. Once a directory exceeds
	// maxDirectPerDir, it upgrades to cappedByPerDir == true and retains
	// dual-metric top-K heaps (logicalTop + allocatedTop) whose combined slot
	// count never exceeds maxDirectPerDir.
	cappedByPerDir bool
	directEntries  []directEntry
	logicalTop     directEntryHeap
	allocatedTop   directEntryHeap
	directErrors   []directErrorEntry

	// Exact subtree and direct aggregates.
	sizes                   scanmodel.SizeMeasures
	directLogicalBytes      uint64
	directAllocatedBytes    uint64
	directDedupLogicalBytes uint64
	directDedupAllocBytes   uint64

	subtreeFiles            uint64
	subtreeDirs             uint64
	directFiles             uint64
	directDirs              uint64
	directNonDirCount       uint64
	subtreeSymlinks         uint64
	subtreeOther            uint64
	subtreeAllocUnavailable uint64
	directAllocUnavailable  uint64
	subtreeSharedLinks      uint64
	subtreeDupLinks         uint64

	// Error and completeness state.
	openFailed           bool
	readIncomplete       bool
	entryErrorClass      scanmodel.ErrorClass
	entryErrorOp         scanmodel.ErrorOp
	directErrorCount     uint64
	subtreeErrorCount    uint64
	inaccessibleDirCount uint64
	omittedDirectErrors  uint64

	// Explicit index-cap state.
	indexTruncated bool
	omittedSubdirs uint64
}

type dirIndex struct {
	configuredRootPath     string
	rootPath               string
	rootInitialized        bool
	maxDirs                int
	maxDirectPerDir        int
	maxTotalRetainedDirect int
	totalRetainedDirect    int
	totalRetainedErrors    int
	indexTruncated         bool

	nodes       []dirNode
	childLookup map[childDirKey]uint32
}

func newDirIndex(rootPath string, maxDirs, maxDirectPerDir, maxTotalRetainedDirect int) *dirIndex {
	return &dirIndex{
		configuredRootPath:     rootPath,
		maxDirs:                maxDirs,
		maxDirectPerDir:        maxDirectPerDir,
		maxTotalRetainedDirect: maxTotalRetainedDirect,
		nodes:                  make([]dirNode, 0, minInt(maxDirs, 64)),
		childLookup:            make(map[childDirKey]uint32, minInt(maxDirs, 64)),
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (idx *dirIndex) initRoot(rootPath string) {
	if idx.rootInitialized {
		return
	}
	idx.rootPath = rootPath
	idx.rootInitialized = true
	idx.nodes = append(idx.nodes, dirNode{
		parentID: 0,
		depth:    0,
		name:     "",
	})
}

func (idx *dirIndex) ensureRootFromPath(entryPath string, kind fsmeta.EntryKind) {
	if idx.rootInitialized {
		return
	}
	if idx.configuredRootPath != "" {
		idx.initRoot(idx.configuredRootPath)
		return
	}
	if entryPath == "" {
		return
	}
	if kind == fsmeta.EntryKindDirectory {
		idx.initRoot(entryPath)
		return
	}
	parent := path.Dir(entryPath)
	if parent == "." || parent == "" {
		parent = "/"
	}
	idx.initRoot(parent)
}

func (idx *dirIndex) relativeToRoot(p string) (string, bool) {
	if !idx.rootInitialized || p == "" {
		return "", false
	}
	if p == idx.rootPath {
		return "", true
	}
	if idx.rootPath == "/" {
		if !strings.HasPrefix(p, "/") {
			return "", false
		}
		return p[1:], true
	}
	if len(p) <= len(idx.rootPath) || !strings.HasPrefix(p, idx.rootPath) || p[len(idx.rootPath)] != '/' {
		return "", false
	}
	return p[len(idx.rootPath)+1:], true
}

func (idx *dirIndex) fullPath(id uint32) string {
	if !idx.rootInitialized || int(id) >= len(idx.nodes) {
		return ""
	}
	if id == 0 {
		return idx.rootPath
	}
	depth := int(idx.nodes[id].depth)
	parts := make([]string, depth)
	cur := id
	for i := depth - 1; i >= 0; i-- {
		parts[i] = idx.nodes[cur].name
		cur = idx.nodes[cur].parentID
	}
	total := len(idx.rootPath)
	if idx.rootPath == "/" {
		total = 0
	}
	for _, seg := range parts {
		total += 1 + len(seg)
	}
	var b strings.Builder
	b.Grow(total)
	if idx.rootPath != "/" {
		b.WriteString(idx.rootPath)
	}
	for _, seg := range parts {
		b.WriteByte('/')
		b.WriteString(seg)
	}
	return b.String()
}

func (idx *dirIndex) dirDisplayName(id uint32) string {
	if id == 0 {
		return idx.rootPath
	}
	return idx.nodes[id].name
}

func (idx *dirIndex) breadcrumbs(id uint32) []DirectoryBreadcrumb {
	if !idx.rootInitialized || int(id) >= len(idx.nodes) {
		return make([]DirectoryBreadcrumb, 0)
	}
	depth := int(idx.nodes[id].depth)
	chain := make([]uint32, depth+1)
	cur := id
	for i := depth; i >= 0; i-- {
		chain[i] = cur
		if cur == 0 {
			break
		}
		cur = idx.nodes[cur].parentID
	}
	out := make([]DirectoryBreadcrumb, len(chain))
	var b strings.Builder
	for i, nodeID := range chain {
		if i == 0 {
			b.WriteString(idx.rootPath)
			out[0] = DirectoryBreadcrumb{
				Name: idx.rootPath,
				Path: idx.rootPath,
			}
			continue
		}
		seg := idx.nodes[nodeID].name
		if idx.rootPath != "/" || i > 1 {
			b.WriteByte('/')
		}
		b.WriteString(seg)
		out[i] = DirectoryBreadcrumb{
			Name: seg,
			Path: b.String(),
		}
	}
	return out
}

// walkDirSegments walks directory segments in relDir (which may be "" for root)
// without allocating a segment slice. When createMissing is true, missing
// intermediate nodes are created up to maxDirs. Returns the deepest indexed
// directory ID and whether relDir matched an exact indexed node.
func (idx *dirIndex) walkDirSegments(relDir string, createMissing bool) (uint32, bool) {
	if !idx.rootInitialized {
		return 0, false
	}
	if relDir == "" {
		return 0, true
	}
	cur := uint32(0)
	start := 0
	for start < len(relDir) {
		slash := strings.IndexByte(relDir[start:], '/')
		var seg string
		if slash < 0 {
			seg = relDir[start:]
			start = len(relDir)
		} else {
			seg = relDir[start : start+slash]
			start += slash + 1
		}
		if seg == "" {
			return cur, false
		}
		next, ok := idx.childLookup[childDirKey{parent: cur, name: seg}]
		if ok {
			cur = next
			continue
		}
		if !createMissing {
			return cur, false
		}
		if len(idx.nodes) >= idx.maxDirs {
			idx.indexTruncated = true
			idx.nodes[cur].indexTruncated = true
			return cur, false
		}
		newID := idx.appendChildDir(cur, seg, 0, true)
		cur = newID
	}
	return cur, true
}

func (idx *dirIndex) appendChildDir(parentID uint32, name string, modTime int64, implicit bool) uint32 {
	newID := uint32(len(idx.nodes))
	depth := idx.nodes[parentID].depth + 1
	idx.nodes = append(idx.nodes, dirNode{
		parentID: parentID,
		depth:    depth,
		name:     name,
		modTime:  modTime,
		implicit: implicit,
	})
	idx.childLookup[childDirKey{parent: parentID, name: name}] = newID
	idx.nodes[parentID].childDirIDs = append(idx.nodes[parentID].childDirIDs, newID)
	idx.nodes[parentID].directDirs++
	idx.addSubtreeDirs(parentID, 1)
	return newID
}

func (idx *dirIndex) addSubtreeDirs(startID uint32, delta uint64) {
	cur := startID
	for {
		idx.nodes[cur].subtreeDirs += delta
		if cur == 0 {
			break
		}
		cur = idx.nodes[cur].parentID
	}
}

func (idx *dirIndex) addDirectory(entry fsmeta.Entry) {
	idx.ensureRootFromPath(entry.Path, fsmeta.EntryKindDirectory)
	rel, ok := idx.relativeToRoot(entry.Path)
	if !ok {
		return
	}
	if rel == "" {
		idx.nodes[0].modTime = entry.ModTime
		idx.nodes[0].implicit = false
		return
	}
	lastSlash := strings.LastIndexByte(rel, '/')
	var parentRel, name string
	if lastSlash < 0 {
		parentRel = ""
		name = rel
	} else {
		parentRel = rel[:lastSlash]
		name = rel[lastSlash+1:]
	}
	if name == "" {
		return
	}
	parentID, exactParent := idx.walkDirSegments(parentRel, true)
	if !exactParent {
		idx.indexTruncated = true
		idx.nodes[parentID].indexTruncated = true
		idx.nodes[parentID].omittedSubdirs++
		idx.addSubtreeDirs(parentID, 1)
		return
	}
	if existingID, exists := idx.childLookup[childDirKey{parent: parentID, name: name}]; exists {
		idx.nodes[existingID].modTime = entry.ModTime
		idx.nodes[existingID].implicit = false
		return
	}
	if len(idx.nodes) >= idx.maxDirs {
		idx.indexTruncated = true
		idx.nodes[parentID].indexTruncated = true
		idx.nodes[parentID].omittedSubdirs++
		idx.addSubtreeDirs(parentID, 1)
		return
	}
	idx.appendChildDir(parentID, name, entry.ModTime, false)
}

func (idx *dirIndex) resolveParentForEntry(entryPath string) (parentID uint32, name string, isDirect bool, ok bool) {
	rel, valid := idx.relativeToRoot(entryPath)
	if !valid || rel == "" {
		return 0, "", false, false
	}
	lastSlash := strings.LastIndexByte(rel, '/')
	var parentRel string
	if lastSlash < 0 {
		parentRel = ""
		name = rel
	} else {
		parentRel = rel[:lastSlash]
		name = rel[lastSlash+1:]
	}
	if name == "" {
		return 0, "", false, false
	}
	deepestID, exact := idx.walkDirSegments(parentRel, true)
	return deepestID, name, exact, true
}

func (idx *dirIndex) addRegular(
	entry fsmeta.Entry,
	countInDedup bool,
	isMultiLink bool,
) (ownerDirID uint32, isDirect bool, ok bool) {
	idx.ensureRootFromPath(entry.Path, fsmeta.EntryKindRegular)
	parentID, name, exactParent, valid := idx.resolveParentForEntry(entry.Path)
	if !valid {
		return 0, false, false
	}

	logical := uint64(entry.Size)
	allocated := uint64(entry.AllocatedSize)
	dedupLogical := uint64(0)
	dedupAllocated := uint64(0)
	if countInDedup {
		dedupLogical = logical
		dedupAllocated = allocated
	}

	if exactParent {
		n := &idx.nodes[parentID]
		n.directFiles++
		n.directNonDirCount++
		n.directLogicalBytes += logical
		n.directAllocatedBytes += allocated
		n.directDedupLogicalBytes += dedupLogical
		n.directDedupAllocBytes += dedupAllocated
		if entry.AllocatedSizeUnavailable {
			n.directAllocUnavailable++
		}
		links := uint64(0)
		if entry.Identity.HasLinkCount() {
			links = entry.Identity.Links
		}
		idx.retainDirectEntry(parentID, directEntry{
			name:                     name,
			kind:                     ChildKindRegular,
			logicalBytes:             logical,
			allocatedBytes:           allocated,
			allocatedSizeUnavailable: entry.AllocatedSizeUnavailable,
			modTime:                  entry.ModTime,
			linkCount:                links,
			linked:                   links > 1,
			countedInTotals:          countInDedup,
		})
	}

	cur := parentID
	for {
		n := &idx.nodes[cur]
		n.subtreeFiles++
		n.sizes.LogicalBytes += logical
		n.sizes.AllocatedBytes += allocated
		n.sizes.DeduplicatedLogicalBytes += dedupLogical
		n.sizes.DeduplicatedAllocatedBytes += dedupAllocated
		if entry.AllocatedSizeUnavailable {
			n.subtreeAllocUnavailable++
		}
		if isMultiLink {
			n.subtreeSharedLinks++
			if !countInDedup {
				n.subtreeDupLinks++
			}
		}
		if cur == 0 {
			break
		}
		cur = n.parentID
	}
	return parentID, exactParent, true
}

// revokeHardlinkCredit removes previously attributed deduplicated byte credit
// from oldDirID and its ancestors when a lexicographically smaller path is
// discovered for an already-tracked multi-link inode, keeping cross-directory
// deduplicated totals invariant across worker concurrency levels.
func (idx *dirIndex) revokeHardlinkCredit(
	oldDirID uint32,
	oldIsDirect bool,
	oldBaseName string,
	oldLogical uint64,
	oldAllocated uint64,
) {
	if !idx.rootInitialized || int(oldDirID) >= len(idx.nodes) {
		return
	}
	if oldIsDirect {
		n := &idx.nodes[oldDirID]
		n.directDedupLogicalBytes = safeSubUint64(n.directDedupLogicalBytes, oldLogical)
		n.directDedupAllocBytes = safeSubUint64(n.directDedupAllocBytes, oldAllocated)
		idx.setDirectEntryCounted(oldDirID, oldBaseName, false)
	}
	cur := oldDirID
	for {
		n := &idx.nodes[cur]
		n.sizes.DeduplicatedLogicalBytes = safeSubUint64(n.sizes.DeduplicatedLogicalBytes, oldLogical)
		n.sizes.DeduplicatedAllocatedBytes = safeSubUint64(n.sizes.DeduplicatedAllocatedBytes, oldAllocated)
		n.subtreeDupLinks++
		if cur == 0 {
			break
		}
		cur = n.parentID
	}
}

func (idx *dirIndex) setDirectEntryCounted(dirID uint32, name string, counted bool) {
	n := &idx.nodes[dirID]
	if !n.cappedByPerDir {
		for i := range n.directEntries {
			if n.directEntries[i].name == name {
				n.directEntries[i].countedInTotals = counted
			}
		}
		return
	}
	for i := range n.logicalTop.entries {
		if n.logicalTop.entries[i].name == name {
			n.logicalTop.entries[i].countedInTotals = counted
			heap.Fix(&n.logicalTop, i)
		}
	}
	for i := range n.allocatedTop.entries {
		if n.allocatedTop.entries[i].name == name {
			n.allocatedTop.entries[i].countedInTotals = counted
			heap.Fix(&n.allocatedTop, i)
		}
	}
}

func (idx *dirIndex) addNonRegular(entry fsmeta.Entry) {
	idx.ensureRootFromPath(entry.Path, entry.Kind)
	parentID, name, exactParent, valid := idx.resolveParentForEntry(entry.Path)
	if !valid {
		return
	}
	childKind := ChildKindOther
	if entry.Kind == fsmeta.EntryKindSymlink {
		childKind = ChildKindSymlink
	}
	if exactParent {
		n := &idx.nodes[parentID]
		n.directNonDirCount++
		idx.retainDirectEntry(parentID, directEntry{
			name:            name,
			kind:            childKind,
			modTime:         entry.ModTime,
			countedInTotals: true,
		})
	}
	cur := parentID
	for {
		n := &idx.nodes[cur]
		if childKind == ChildKindSymlink {
			n.subtreeSymlinks++
		} else {
			n.subtreeOther++
		}
		if cur == 0 {
			break
		}
		cur = n.parentID
	}
}

func (idx *dirIndex) addIssue(issue fsmeta.DirIssue) {
	class := mapIssueKind(issue.Kind)
	op := mapIssueOp(issue.Op)
	if issue.Path == "" {
		return
	}
	if !idx.rootInitialized {
		if idx.configuredRootPath != "" {
			idx.initRoot(idx.configuredRootPath)
		} else if issue.Op == fsmeta.IssueOpOpenDir || issue.Op == fsmeta.IssueOpReadDir {
			idx.initRoot(issue.Path)
		} else {
			parent := path.Dir(issue.Path)
			if parent == "." || parent == "" {
				parent = "/"
			}
			idx.initRoot(parent)
		}
	}

	switch issue.Op {
	case fsmeta.IssueOpOpenDir:
		rel, ok := idx.relativeToRoot(issue.Path)
		if !ok {
			return
		}
		targetID, exact := idx.walkDirSegments(rel, true)
		if exact {
			n := &idx.nodes[targetID]
			alreadyUnreadable := n.openFailed
			n.openFailed = true
			if n.entryErrorClass == "" {
				n.entryErrorClass = class
				n.entryErrorOp = op
			}
			n.directErrorCount++
			idx.propagateError(targetID, !alreadyUnreadable)
			return
		}
		// Unreadable directory was below the MaxIndexedDirectories cap:
		// propagate error and inaccessible-dir counts to deepest indexed ancestor.
		idx.nodes[targetID].directErrorCount++
		idx.propagateError(targetID, true)

	case fsmeta.IssueOpReadDir:
		rel, ok := idx.relativeToRoot(issue.Path)
		if !ok {
			return
		}
		targetID, _ := idx.walkDirSegments(rel, true)
		idx.nodes[targetID].readIncomplete = true
		idx.nodes[targetID].directErrorCount++
		idx.propagateError(targetID, false)

	case fsmeta.IssueOpStatEntry:
		parentID, name, exactParent, valid := idx.resolveParentForEntry(issue.Path)
		if !valid {
			return
		}
		n := &idx.nodes[parentID]
		n.directErrorCount++
		if exactParent {
			if len(n.directErrors) < MaxDirectErrorsPerDir && idx.totalRetainedErrors < MaxTotalDirectErrors {
				n.directErrors = append(n.directErrors, directErrorEntry{
					name:       name,
					errorClass: class,
					errorOp:    op,
				})
				idx.totalRetainedErrors++
			} else {
				n.omittedDirectErrors++
			}
		}
		idx.propagateError(parentID, false)
	}
}

func (idx *dirIndex) propagateError(startID uint32, inaccessibleDir bool) {
	cur := startID
	for {
		n := &idx.nodes[cur]
		n.subtreeErrorCount++
		if inaccessibleDir {
			n.inaccessibleDirCount++
		}
		if cur == 0 {
			break
		}
		cur = n.parentID
	}
}

func (idx *dirIndex) retainDirectEntry(dirID uint32, entry directEntry) {
	if idx.maxDirectPerDir <= 0 || idx.maxTotalRetainedDirect <= 0 {
		return
	}
	n := &idx.nodes[dirID]
	if !n.cappedByPerDir {
		if len(n.directEntries) < idx.maxDirectPerDir {
			if idx.totalRetainedDirect < idx.maxTotalRetainedDirect {
				n.directEntries = append(n.directEntries, entry)
				idx.totalRetainedDirect++
			}
			return
		}
		// Upgrade this directory to dual-metric bounded top-K mode, keeping
		// total retained slots <= maxDirectPerDir without exceeding global cap.
		idx.upgradeDirToCapped(dirID)
	}
	idx.pushToCappedDir(dirID, entry)
}

func (idx *dirIndex) cappedHeapCapacities() (logicalCap, allocatedCap int) {
	if idx.maxDirectPerDir <= 0 {
		return 0, 0
	}
	if idx.maxDirectPerDir == 1 {
		return 1, 0
	}
	logicalCap = idx.maxDirectPerDir / 2
	allocatedCap = idx.maxDirectPerDir - logicalCap
	return logicalCap, allocatedCap
}

func (idx *dirIndex) upgradeDirToCapped(dirID uint32) {
	n := &idx.nodes[dirID]
	if n.cappedByPerDir {
		return
	}
	existing := n.directEntries
	prevCount := len(existing)
	n.directEntries = nil
	n.cappedByPerDir = true
	n.logicalTop = directEntryHeap{metric: MetricLogical}
	n.allocatedTop = directEntryHeap{metric: MetricAllocated}

	// Reclaim previous flat slots before refilling bounded dual heaps.
	idx.totalRetainedDirect -= prevCount
	if idx.totalRetainedDirect < 0 {
		idx.totalRetainedDirect = 0
	}
	for _, e := range existing {
		idx.pushToCappedDir(dirID, e)
	}
}

func (idx *dirIndex) pushToCappedDir(dirID uint32, entry directEntry) {
	n := &idx.nodes[dirID]
	logicalCap, allocatedCap := idx.cappedHeapCapacities()
	idx.pushToDirectHeap(&n.logicalTop, logicalCap, entry)
	if allocatedCap > 0 {
		idx.pushToDirectHeap(&n.allocatedTop, allocatedCap, entry)
	}
}

func (idx *dirIndex) pushToDirectHeap(h *directEntryHeap, limit int, entry directEntry) {
	if limit <= 0 {
		return
	}
	if len(h.entries) < limit {
		if idx.totalRetainedDirect >= idx.maxTotalRetainedDirect {
			return
		}
		heap.Push(h, entry)
		idx.totalRetainedDirect++
		return
	}
	worst := h.entries[0]
	if compareDirectEntriesForMetric(h.metric, entry, worst) < 0 {
		h.entries[0] = entry
		heap.Fix(h, 0)
	}
}

func (idx *dirIndex) query(
	q DirectoryQuery,
	dedupState scanmodel.DedupState,
	scanStatus scanmodel.Status,
) (DirectoryResult, error) {
	metric, err := q.Metric.Resolve()
	if err != nil {
		return DirectoryResult{}, err
	}
	if q.Limit <= 0 || q.Limit > MaxDirectoryPageLimit {
		return DirectoryResult{}, ErrInvalidLimit
	}
	offset, err := parseCursor(q.Cursor)
	if err != nil {
		return DirectoryResult{}, err
	}
	if !idx.rootInitialized {
		return DirectoryResult{}, ErrDirectoryNotFound
	}

	targetID := uint32(0)
	if q.Path != "" {
		if err := validateDirectoryQueryPath(q.Path); err != nil {
			return DirectoryResult{}, err
		}
		rel, ok := idx.relativeToRoot(q.Path)
		if !ok {
			return DirectoryResult{}, ErrDirectoryNotFound
		}
		id, exact := idx.walkDirSegments(rel, false)
		if !exact {
			return DirectoryResult{}, ErrDirectoryNotFound
		}
		targetID = id
	}

	node := &idx.nodes[targetID]
	dirPath := idx.fullPath(targetID)
	parentPath := ""
	if targetID != 0 {
		parentPath = idx.fullPath(node.parentID)
	}

	// Build retained direct non-directory slice for the requested metric and
	// derive exact omitted counts/bytes directly from node direct totals.
	var retainedNonDirs []directEntry
	if !node.cappedByPerDir {
		retainedNonDirs = node.directEntries
	} else if metric == MetricAllocated {
		if len(node.allocatedTop.entries) > 0 || idx.maxDirectPerDir > 1 {
			retainedNonDirs = node.allocatedTop.entries
		} else {
			retainedNonDirs = node.logicalTop.entries
		}
	} else {
		retainedNonDirs = node.logicalTop.entries
	}

	var (
		retainedLogical          uint64
		retainedAllocated        uint64
		retainedDedupLogical     uint64
		retainedDedupAllocated   uint64
		retainedAllocUnavailable uint64
	)
	for _, e := range retainedNonDirs {
		retainedLogical += e.logicalBytes
		retainedAllocated += e.allocatedBytes
		if e.countedInTotals {
			retainedDedupLogical += e.logicalBytes
			retainedDedupAllocated += e.allocatedBytes
		}
		if e.allocatedSizeUnavailable {
			retainedAllocUnavailable++
		}
	}

	omittedEntries := safeSubUint64(node.directNonDirCount, uint64(len(retainedNonDirs)))
	omittedLogical := safeSubUint64(node.directLogicalBytes, retainedLogical)
	omittedAllocated := safeSubUint64(node.directAllocatedBytes, retainedAllocated)
	omittedDedupLogical := safeSubUint64(node.directDedupLogicalBytes, retainedDedupLogical)
	omittedDedupAllocated := safeSubUint64(node.directDedupAllocBytes, retainedDedupAllocated)
	omittedAllocUnavailable := safeSubUint64(node.directAllocUnavailable, retainedAllocUnavailable)

	summary := DirectorySummary{
		Path:                             dirPath,
		Name:                             idx.dirDisplayName(targetID),
		ParentPath:                       parentPath,
		Depth:                            uint64(node.depth),
		Sizes:                            node.sizes,
		SubtreeFiles:                     node.subtreeFiles,
		SubtreeDirectories:               node.subtreeDirs,
		DirectFiles:                      node.directFiles,
		DirectDirectories:                node.directDirs,
		SubtreeSymlinks:                  node.subtreeSymlinks,
		SubtreeOtherEntries:              node.subtreeOther,
		AccessState:                      nodeAccessState(node),
		SizeKnown:                        !node.openFailed,
		Completeness:                     nodeCompleteness(node, dedupState, scanStatus),
		AllocatedSizeState:               nodeAllocatedState(node),
		AllocatedUnavailableFiles:        node.subtreeAllocUnavailable,
		DirectErrorCount:                 node.directErrorCount,
		SubtreeErrorCount:                node.subtreeErrorCount,
		InaccessibleDirectoryCount:       node.inaccessibleDirCount,
		EntryErrorClass:                  node.entryErrorClass,
		EntryErrorOp:                     node.entryErrorOp,
		SharedHardlinkRefs:               node.subtreeSharedLinks,
		DuplicateHardlinkRefs:            node.subtreeDupLinks,
		IndexTruncated:                   node.indexTruncated,
		OmittedSubdirectories:            node.omittedSubdirs,
		DirectChildrenTruncated:          omittedEntries > 0 || node.omittedDirectErrors > 0,
		OmittedDirectEntries:             omittedEntries,
		OmittedDirectLogicalBytes:        omittedLogical,
		OmittedDirectAllocatedBytes:      omittedAllocated,
		OmittedDirectDedupLogicalBytes:   omittedDedupLogical,
		OmittedDirectDedupAllocatedBytes: omittedDedupAllocated,
		OmittedDirectAllocUnavailable:    omittedAllocUnavailable,
		OmittedDirectErrors:              node.omittedDirectErrors,
	}

	// Build direct children list: indexed subdirectories + retained non-dirs +
	// direct stat_entry error rows.
	totalChildren := len(node.childDirIDs) + len(retainedNonDirs) + len(node.directErrors)
	children := make([]DirectoryChildItem, 0, totalChildren)

	for _, childID := range node.childDirIDs {
		cn := &idx.nodes[childID]
		children = append(children, DirectoryChildItem{
			Name:                      cn.name,
			Path:                      joinChildPath(dirPath, cn.name),
			Kind:                      ChildKindDirectory,
			Navigable:                 true,
			Sizes:                     cn.sizes,
			SizeKnown:                 !cn.openFailed,
			AllocatedSizeState:        nodeAllocatedState(cn),
			AllocatedUnavailableFiles: cn.subtreeAllocUnavailable,
			ModTime:                   cn.modTime,
			SubtreeFiles:              cn.subtreeFiles,
			SubtreeDirectories:        cn.subtreeDirs,
			Completeness:              nodeCompleteness(cn, dedupState, scanStatus),
			ErrorCount:                cn.subtreeErrorCount,
			ErrorClass:                cn.entryErrorClass,
			ErrorOp:                   cn.entryErrorOp,
		})
	}

	for _, e := range retainedNonDirs {
		dedupLogical := uint64(0)
		dedupAllocated := uint64(0)
		if e.countedInTotals {
			dedupLogical = e.logicalBytes
			dedupAllocated = e.allocatedBytes
		}
		allocState := AllocatedAvailable
		allocUnavail := uint64(0)
		if e.allocatedSizeUnavailable {
			allocState = AllocatedUnavailable
			allocUnavail = 1
		}
		children = append(children, DirectoryChildItem{
			Name:      e.name,
			Path:      joinChildPath(dirPath, e.name),
			Kind:      e.kind,
			Navigable: false,
			Sizes: scanmodel.SizeMeasures{
				LogicalBytes:               e.logicalBytes,
				AllocatedBytes:             e.allocatedBytes,
				DeduplicatedLogicalBytes:   dedupLogical,
				DeduplicatedAllocatedBytes: dedupAllocated,
			},
			SizeKnown:                 true,
			AllocatedSizeState:        allocState,
			AllocatedUnavailableFiles: allocUnavail,
			ModTime:                   e.modTime,
			LinkCount:                 e.linkCount,
			Linked:                    e.linked,
			CountedInTotals:           e.countedInTotals,
			Completeness:              CompletenessNotApplicable,
		})
	}

	for _, e := range node.directErrors {
		children = append(children, DirectoryChildItem{
			Name:               e.name,
			Path:               joinChildPath(dirPath, e.name),
			Kind:               ChildKindError,
			Navigable:          false,
			SizeKnown:          false,
			AllocatedSizeState: AllocatedUnavailable,
			Completeness:       CompletenessUnreadable,
			ErrorCount:         1,
			ErrorClass:         e.errorClass,
			ErrorOp:            e.errorOp,
		})
	}

	sort.Slice(children, func(i, j int) bool {
		return compareChildItemsForMetric(metric, children[i], children[j]) < 0
	})

	if offset > len(children) {
		return DirectoryResult{}, ErrInvalidCursor
	}
	end := len(children)
	if q.Limit < len(children)-offset {
		end = offset + q.Limit
	}
	page := make([]DirectoryChildItem, end-offset)
	copy(page, children[offset:end])
	more := end < len(children)
	nextCursor := ""
	if more {
		nextCursor = "v1:" + strconv.Itoa(end)
	}

	return DirectoryResult{
		RootPath:                idx.rootPath,
		DedupState:              dedupState,
		Metric:                  metric,
		Directory:               summary,
		Ancestors:               idx.breadcrumbs(targetID),
		Children:                page,
		TotalRetainedChildren:   uint64(len(children)),
		NextCursor:              nextCursor,
		MoreAvailable:           more,
		DirectoryIndexTruncated: idx.indexTruncated,
	}, nil
}

func validateDirectoryQueryPath(p string) error {
	if !strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) || strings.Contains(p, "//") {
		return ErrInvalidDirectoryPath
	}
	if path.Clean(p) != p {
		return ErrInvalidDirectoryPath
	}
	return nil
}

func joinChildPath(parentPath, name string) string {
	if parentPath == "/" {
		return "/" + name
	}
	return parentPath + "/" + name
}

func nodeAccessState(n *dirNode) AccessState {
	if n.openFailed {
		return AccessUnreadable
	}
	return AccessAccessible
}

func nodeCompleteness(n *dirNode, dedupState scanmodel.DedupState, scanStatus scanmodel.Status) Completeness {
	if n.openFailed {
		return CompletenessUnreadable
	}
	if n.subtreeErrorCount > 0 ||
		n.readIncomplete ||
		n.inaccessibleDirCount > 0 ||
		dedupState != scanmodel.DedupExact ||
		scanStatus == scanmodel.StatusRunning ||
		scanStatus == scanmodel.StatusCancelling ||
		scanStatus == scanmodel.StatusCancelled ||
		scanStatus == scanmodel.StatusFailed {
		return CompletenessLowerBound
	}
	return CompletenessComplete
}

func nodeAllocatedState(n *dirNode) AllocatedSizeState {
	if n.openFailed {
		return AllocatedUnavailable
	}
	if n.subtreeAllocUnavailable == 0 {
		return AllocatedAvailable
	}
	if n.subtreeFiles > 0 && n.subtreeAllocUnavailable >= n.subtreeFiles {
		return AllocatedUnavailable
	}
	return AllocatedPartial
}

func childSortMetricSize(metric Metric, item DirectoryChildItem) uint64 {
	if item.Kind == ChildKindDirectory {
		if metric == MetricAllocated {
			return item.Sizes.DeduplicatedAllocatedBytes
		}
		return item.Sizes.DeduplicatedLogicalBytes
	}
	if metric == MetricAllocated {
		return item.Sizes.AllocatedBytes
	}
	return item.Sizes.LogicalBytes
}

func childMetricKnown(metric Metric, item DirectoryChildItem) bool {
	if !item.SizeKnown {
		return false
	}
	if metric == MetricAllocated && item.AllocatedSizeState == AllocatedUnavailable {
		return false
	}
	return true
}

func compareChildItemsForMetric(metric Metric, a, b DirectoryChildItem) int {
	aKnown := childMetricKnown(metric, a)
	bKnown := childMetricKnown(metric, b)
	if aKnown != bKnown {
		if aKnown {
			return -1
		}
		return 1
	}
	if a.SizeKnown != b.SizeKnown {
		if a.SizeKnown {
			return -1
		}
		return 1
	}
	if aKnown {
		aSize := childSortMetricSize(metric, a)
		bSize := childSortMetricSize(metric, b)
		if aSize != bSize {
			if aSize > bSize {
				return -1
			}
			return 1
		}
	}
	if a.Name != b.Name {
		if a.Name < b.Name {
			return -1
		}
		return 1
	}
	if a.Kind != b.Kind {
		if a.Kind < b.Kind {
			return -1
		}
		return 1
	}
	if a.Sizes.LogicalBytes != b.Sizes.LogicalBytes {
		if a.Sizes.LogicalBytes > b.Sizes.LogicalBytes {
			return -1
		}
		return 1
	}
	if a.Sizes.AllocatedBytes != b.Sizes.AllocatedBytes {
		if a.Sizes.AllocatedBytes > b.Sizes.AllocatedBytes {
			return -1
		}
		return 1
	}
	if a.ErrorClass != b.ErrorClass {
		if a.ErrorClass < b.ErrorClass {
			return -1
		}
		return 1
	}
	return 0
}

func compareDirectEntriesForMetric(metric Metric, a, b directEntry) int {
	if metric == MetricAllocated {
		if a.allocatedSizeUnavailable != b.allocatedSizeUnavailable {
			if !a.allocatedSizeUnavailable {
				return -1
			}
			return 1
		}
		if a.allocatedBytes != b.allocatedBytes {
			if a.allocatedBytes > b.allocatedBytes {
				return -1
			}
			return 1
		}
		if a.name != b.name {
			if a.name < b.name {
				return -1
			}
			return 1
		}
		if a.logicalBytes != b.logicalBytes {
			if a.logicalBytes > b.logicalBytes {
				return -1
			}
			return 1
		}
	} else {
		if a.logicalBytes != b.logicalBytes {
			if a.logicalBytes > b.logicalBytes {
				return -1
			}
			return 1
		}
		if a.name != b.name {
			if a.name < b.name {
				return -1
			}
			return 1
		}
		if a.allocatedSizeUnavailable != b.allocatedSizeUnavailable {
			if !a.allocatedSizeUnavailable {
				return -1
			}
			return 1
		}
		if a.allocatedBytes != b.allocatedBytes {
			if a.allocatedBytes > b.allocatedBytes {
				return -1
			}
			return 1
		}
	}
	if a.kind != b.kind {
		if a.kind < b.kind {
			return -1
		}
		return 1
	}
	if a.modTime != b.modTime {
		if a.modTime > b.modTime {
			return -1
		}
		return 1
	}
	if a.countedInTotals != b.countedInTotals {
		if a.countedInTotals {
			return -1
		}
		return 1
	}
	return 0
}

func safeSubUint64(total, sub uint64) uint64 {
	if sub >= total {
		return 0
	}
	return total - sub
}

func mapIssueKind(kind fsmeta.IssueKind) scanmodel.ErrorClass {
	switch kind {
	case fsmeta.IssuePermissionDenied:
		return scanmodel.ErrClassPermissionDenied
	case fsmeta.IssueNotFound:
		return scanmodel.ErrClassNotFound
	case fsmeta.IssueIO:
		return scanmodel.ErrClassIO
	case fsmeta.IssueUnsupported:
		return scanmodel.ErrClassUnsupported
	case fsmeta.IssueResourceLimit:
		return scanmodel.ErrClassResourceLimit
	default:
		return scanmodel.ErrClassInternal
	}
}

func mapIssueOp(op fsmeta.IssueOp) scanmodel.ErrorOp {
	switch op {
	case fsmeta.IssueOpOpenDir:
		return scanmodel.OpOpenDir
	case fsmeta.IssueOpReadDir:
		return scanmodel.OpReadDir
	case fsmeta.IssueOpStatEntry:
		return scanmodel.OpStatEntry
	default:
		return scanmodel.OpStatEntry
	}
}

func validIssueKind(kind fsmeta.IssueKind) bool {
	switch kind {
	case fsmeta.IssuePermissionDenied, fsmeta.IssueNotFound, fsmeta.IssueIO, fsmeta.IssueUnsupported, fsmeta.IssueResourceLimit:
		return true
	default:
		return false
	}
}

func validIssueOp(op fsmeta.IssueOp) bool {
	switch op {
	case fsmeta.IssueOpOpenDir, fsmeta.IssueOpReadDir, fsmeta.IssueOpStatEntry:
		return true
	default:
		return false
	}
}
