// Package analyzer performs pure, deterministic metadata aggregation and
// bounded largest-file queries. It performs no I/O and owns no lifecycle or
// platform state.
package analyzer

import (
	"container/heap"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

var (
	ErrInvalidCapacity = errors.New("analyzer: invalid capacity")
	ErrInvalidEntry    = errors.New("analyzer: invalid entry")
	ErrOverflow        = errors.New("analyzer: arithmetic overflow")
	ErrInvalidLimit    = errors.New("analyzer: invalid query limit")
	ErrInvalidCursor   = errors.New("analyzer: invalid query cursor")
	ErrInvalidMetric   = errors.New("analyzer: invalid query metric")
	ErrSealed          = errors.New("analyzer: analyzer is sealed")
)

// Metric identifies the explicit size measure used to rank largest-file
// queries. D-29 (default ranking measure) remains an open product decision;
// the zero/empty Metric resolves to MetricLogical provisionally.
type Metric string

const (
	MetricLogical   Metric = "logical"
	MetricAllocated Metric = "allocated"
)

// DefaultMetric is the provisional ranking default until D-29 is approved.
const DefaultMetric = MetricLogical

// Valid reports whether m is a supported ranking metric.
func (m Metric) Valid() bool {
	return m == MetricLogical || m == MetricAllocated
}

// Resolve validates m, mapping the empty value to the provisional default.
func (m Metric) Resolve() (Metric, error) {
	if m == "" {
		return DefaultMetric, nil
	}
	if !m.Valid() {
		return "", ErrInvalidMetric
	}
	return m, nil
}

// Config contains caller-provided bounds. No production numeric limits are
// assumed by this package. Setting MaxIndexedDirectories to 0 disables
// directory indexing for callers that only need scan-wide aggregates and
// largest-file candidates.
type Config struct {
	RootPath                      string
	HardlinkCapacity              int
	TopFileCapacity               int
	MaxIndexedDirectories         int
	MaxDirectChildrenPerDir       int
	MaxTotalRetainedDirectEntries int
}

// MaxQueryLimit is the explicit maximum page size accepted by LargestFiles.
// It is an API safety cap for one request, not a measured production
// candidate-set capacity; TopFileCapacity remains caller-provided.
const MaxQueryLimit = 1000

// File is a bounded largest-file candidate. Path is local display context and
// must not be persisted in history.
type File struct {
	Path               string
	LogicalSizeBytes   uint64
	AllocatedSizeBytes uint64
	// AllocatedSizeUnavailable distinguishes a missing allocated size from a
	// measured zero.
	AllocatedSizeUnavailable bool
	ModTime                  int64
	LinkCount                uint64
	Linked                   bool
	// CountedInTotals reports whether this path contributed to deduplicated
	// totals. Duplicate hard-link paths are retained for display with this
	// false while physical allocation is counted once.
	CountedInTotals bool
}

// Result is the pure aggregation output.
type Result struct {
	Aggregate                     scanmodel.Aggregate
	HardlinkSavingsLogical        uint64
	CandidateTruncated            bool
	AllocatedCandidateTruncated   bool
	CandidateCapacity             int
	AllocatedSizeUnavailableFiles uint64
}

// Query selects a bounded page from the retained largest-file candidates.
// Metric is explicit; empty resolves provisionally to MetricLogical.
type Query struct {
	Metric       Metric
	MinSizeBytes uint64
	Cursor       string
	Limit        int
}

// LargestFilesResult reports a deterministic page. MoreAvailable and
// NextCursor refer to retained candidates; Truncated reports that at least one
// omitted candidate also meets MinSizeBytes for the selected metric.
type LargestFilesResult struct {
	Files                         []File
	NextCursor                    string
	MoreAvailable                 bool
	Truncated                     bool
	Metric                        Metric
	CandidateCapacity             int
	AllocatedSizeUnavailableFiles uint64
}

type identityKey struct {
	volumeID uint64
	fileID   uint64
}

type trackedIdentity struct {
	ownerPath     string
	ownerDirID    uint32
	ownerIsDirect bool
	hasDirOwner   bool
	logical       uint64
	allocated     uint64
}

type candidateSet struct {
	metric          Metric
	heap            candidateHeap
	truncated       bool
	maxExcludedSize uint64
	maxExcludedSet  bool
}

// Analyzer is a pure streaming aggregator. Its exported methods are safe for
// concurrent use so live queries may run while scan workers append entries.
type Analyzer struct {
	mu                        sync.RWMutex
	sealed                    bool
	hardlinkCapacity          int
	topFileCapacity           int
	identities                map[identityKey]trackedIdentity
	aggregate                 scanmodel.Aggregate
	logicalCandidates         candidateSet
	allocatedCandidates       candidateSet
	allocatedUnavailableFiles uint64
	dirIndex                  *dirIndex
}

// New creates an analyzer with caller-provided capacities.
func New(cfg Config) (*Analyzer, error) {
	if cfg.HardlinkCapacity < 0 ||
		cfg.TopFileCapacity < 0 ||
		cfg.MaxIndexedDirectories < 0 ||
		cfg.MaxDirectChildrenPerDir < 0 ||
		cfg.MaxTotalRetainedDirectEntries < 0 {
		return nil, ErrInvalidCapacity
	}
	var idx *dirIndex
	if cfg.MaxIndexedDirectories > 0 {
		idx = newDirIndex(
			cfg.RootPath,
			cfg.MaxIndexedDirectories,
			cfg.MaxDirectChildrenPerDir,
			cfg.MaxTotalRetainedDirectEntries,
		)
	}
	return &Analyzer{
		hardlinkCapacity: cfg.HardlinkCapacity,
		topFileCapacity:  cfg.TopFileCapacity,
		identities:       make(map[identityKey]trackedIdentity),
		logicalCandidates: candidateSet{
			metric: MetricLogical,
			heap:   candidateHeap{metric: MetricLogical},
		},
		allocatedCandidates: candidateSet{
			metric: MetricAllocated,
			heap:   candidateHeap{metric: MetricAllocated},
		},
		aggregate: scanmodel.Aggregate{
			DedupState: scanmodel.DedupExact,
		},
		dirIndex: idx,
	}, nil
}

// AddEntries adds entries in order. An error leaves the failing entry
// unapplied; earlier entries remain applied.
func (a *Analyzer) AddEntries(entries []fsmeta.Entry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, entry := range entries {
		if err := a.addEntryLocked(entry); err != nil {
			return err
		}
	}
	return nil
}

// AddEntry validates and aggregates one metadata entry. It performs all checks
// before committing, so a rejected entry does not partially mutate state.
func (a *Analyzer) AddEntry(entry fsmeta.Entry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.addEntryLocked(entry)
}

// Seal marks the analyzer immutable after scan completion and releases the
// temporary hardlink identity index so retained completed scans only keep the
// bounded candidate heaps, optional directory index, and aggregate totals in
// memory. It is idempotent.
func (a *Analyzer) Seal() {
	a.mu.Lock()
	a.sealed = true
	a.identities = nil
	a.mu.Unlock()
}

// ReleaseDirectoryIndex drops the in-memory directory index while preserving
// lightweight aggregate totals and bounded LargestFiles candidates. It is
// idempotent and safe for concurrent readers.
func (a *Analyzer) ReleaseDirectoryIndex() {
	a.mu.Lock()
	a.dirIndex = nil
	a.mu.Unlock()
}

// AddIssue records a recoverable traversal issue (open_dir, read_dir, or
// stat_entry) into the directory index so unreadable directories report
// unknown size and ancestor directories reflect lower-bound completeness.
func (a *Analyzer) AddIssue(issue fsmeta.DirIssue) error {
	if !validIssueKind(issue.Kind) || !validIssueOp(issue.Op) {
		return ErrInvalidIssue
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sealed {
		return ErrSealed
	}
	if a.dirIndex != nil {
		a.dirIndex.addIssue(issue)
	}
	return nil
}

// QueryDirectory returns a deterministic bounded page of direct children and
// subtree metadata for q.Path from the retained in-memory directory index.
func (a *Analyzer) QueryDirectory(q DirectoryQuery, scanStatus scanmodel.Status) (DirectoryResult, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.dirIndex == nil {
		return DirectoryResult{}, ErrDirectoryIndexUnavailable
	}
	return a.dirIndex.query(q, a.aggregate.DedupState, scanStatus)
}

func (a *Analyzer) addEntryLocked(entry fsmeta.Entry) error {
	if a.sealed {
		return ErrSealed
	}
	if !entry.Kind.Valid() {
		return ErrInvalidEntry
	}
	switch entry.Kind {
	case fsmeta.EntryKindDirectory:
		dirs, err := increment(a.aggregate.Directories)
		if err != nil {
			return err
		}
		a.aggregate.Directories = dirs
		if a.dirIndex != nil {
			a.dirIndex.addDirectory(entry)
		}
		return nil
	case fsmeta.EntryKindSymlink, fsmeta.EntryKindOther:
		if a.dirIndex != nil {
			a.dirIndex.addNonRegular(entry)
		}
		return nil
	case fsmeta.EntryKindRegular:
		// Continue below.
	default:
		return ErrInvalidEntry
	}

	if entry.Size < 0 || entry.AllocatedSize < 0 {
		return ErrInvalidEntry
	}
	if entry.AllocatedSizeUnavailable && entry.AllocatedSize != 0 {
		return ErrInvalidEntry
	}
	if !entry.Identity.Availability.Valid() {
		return ErrInvalidEntry
	}

	files, err := increment(a.aggregate.Files)
	if err != nil {
		return err
	}
	logical, err := addBytes(a.aggregate.Sizes.LogicalBytes, entry.Size)
	if err != nil {
		return err
	}
	allocated, err := addBytes(a.aggregate.Sizes.AllocatedBytes, entry.AllocatedSize)
	if err != nil {
		return err
	}
	unavailableFiles := a.allocatedUnavailableFiles
	if entry.AllocatedSizeUnavailable {
		unavailableFiles, err = increment(unavailableFiles)
		if err != nil {
			return err
		}
	}

	dedupState := a.aggregate.DedupState
	countInDedup := true
	isMultiLink := false
	var insertKey identityKey
	insertIdentity := false
	transferWinner := false
	var prevTracked trackedIdentity

	switch entry.Identity.Availability {
	case fsmeta.IdentityUnavailable:
		dedupState = worseDedup(dedupState, scanmodel.DedupUnavailable)
	case fsmeta.IdentityUnsupported:
		dedupState = worseDedup(dedupState, scanmodel.DedupUnsupported)
	case fsmeta.IdentityAvailable:
		if entry.Identity.Links == 0 {
			dedupState = worseDedup(dedupState, scanmodel.DedupUnavailable)
		} else if entry.Identity.Links > 1 {
			isMultiLink = true
			key := identityKey{
				volumeID: entry.Identity.VolumeID,
				fileID:   entry.Identity.FileID,
			}
			if existing, seen := a.identities[key]; seen {
				// When directory indexing is enabled, enforce deterministic
				// lexicographic-path attribution across directories (OD-4B-2)
				// so results are invariant across worker concurrency levels.
				if a.dirIndex != nil && entry.Path != "" && existing.ownerPath != "" && entry.Path < existing.ownerPath {
					transferWinner = true
					prevTracked = existing
					insertKey = key
					countInDedup = true
				} else {
					countInDedup = false
				}
			} else if len(a.identities) >= a.hardlinkCapacity {
				dedupState = worseDedup(dedupState, scanmodel.DedupCapped)
			} else {
				insertKey = key
				insertIdentity = true
			}
		}
	default:
		return ErrInvalidEntry
	}

	dedupLogical := a.aggregate.Sizes.DeduplicatedLogicalBytes
	dedupAllocated := a.aggregate.Sizes.DeduplicatedAllocatedBytes
	if transferWinner {
		// Replace the previous owner's deduplicated contribution with the
		// lexicographically smaller path's sizes (no-op when sizes match,
		// checked against overflow if a live file grew concurrently).
		baseLogical := safeSubUint64(dedupLogical, prevTracked.logical)
		dedupLogical, err = addBytes(baseLogical, entry.Size)
		if err != nil {
			return err
		}
		baseAllocated := safeSubUint64(dedupAllocated, prevTracked.allocated)
		dedupAllocated, err = addBytes(baseAllocated, entry.AllocatedSize)
		if err != nil {
			return err
		}
	} else if countInDedup {
		dedupLogical, err = addBytes(dedupLogical, entry.Size)
		if err != nil {
			return err
		}
		dedupAllocated, err = addBytes(dedupAllocated, entry.AllocatedSize)
		if err != nil {
			return err
		}
	}

	// Commit only after all validations and checked arithmetic succeeded.
	a.aggregate.Files = files
	a.aggregate.Sizes.LogicalBytes = logical
	a.aggregate.Sizes.AllocatedBytes = allocated
	a.aggregate.Sizes.DeduplicatedLogicalBytes = dedupLogical
	a.aggregate.Sizes.DeduplicatedAllocatedBytes = dedupAllocated
	a.aggregate.DedupState = dedupState
	a.allocatedUnavailableFiles = unavailableFiles

	var (
		ownerDirID    uint32
		ownerIsDirect bool
		hasDirOwner   bool
	)
	if a.dirIndex != nil {
		ownerDirID, ownerIsDirect, hasDirOwner = a.dirIndex.addRegular(entry, countInDedup, isMultiLink)
		if transferWinner && prevTracked.hasDirOwner {
			oldBase := prevTracked.ownerPath
			if slash := strings.LastIndexByte(oldBase, '/'); slash >= 0 {
				oldBase = oldBase[slash+1:]
			}
			a.dirIndex.revokeHardlinkCredit(
				prevTracked.ownerDirID,
				prevTracked.ownerIsDirect,
				oldBase,
				prevTracked.logical,
				prevTracked.allocated,
			)
		}
	}

	if transferWinner {
		a.markCandidateNotCountedLocked(prevTracked.ownerPath)
		a.identities[insertKey] = trackedIdentity{
			ownerPath:     entry.Path,
			ownerDirID:    ownerDirID,
			ownerIsDirect: ownerIsDirect,
			hasDirOwner:   hasDirOwner,
			logical:       uint64(entry.Size),
			allocated:     uint64(entry.AllocatedSize),
		}
	} else if insertIdentity {
		a.identities[insertKey] = trackedIdentity{
			ownerPath:     entry.Path,
			ownerDirID:    ownerDirID,
			ownerIsDirect: ownerIsDirect,
			hasDirOwner:   hasDirOwner,
			logical:       uint64(entry.Size),
			allocated:     uint64(entry.AllocatedSize),
		}
	}
	a.addCandidate(fileFromEntry(entry, countInDedup))
	return nil
}

func (a *Analyzer) markCandidateNotCountedLocked(targetPath string) {
	if targetPath == "" {
		return
	}
	for _, set := range []*candidateSet{&a.logicalCandidates, &a.allocatedCandidates} {
		for i := range set.heap.files {
			if set.heap.files[i].Path == targetPath && set.heap.files[i].CountedInTotals {
				set.heap.files[i].CountedInTotals = false
				heap.Fix(&set.heap, i)
			}
		}
	}
}

// Aggregate returns the current authoritative aggregate without duplicating
// state. It lets *Analyzer satisfy scan.AggregateSink directly.
func (a *Analyzer) Aggregate() scanmodel.Aggregate {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.aggregate
}

// Result returns the current aggregate value.
func (a *Analyzer) Result() Result {
	a.mu.RLock()
	defer a.mu.RUnlock()
	agg := a.aggregate
	savings := uint64(0)
	if agg.Sizes.LogicalBytes >= agg.Sizes.DeduplicatedLogicalBytes {
		savings = agg.Sizes.LogicalBytes - agg.Sizes.DeduplicatedLogicalBytes
	}
	return Result{
		Aggregate:                     agg,
		HardlinkSavingsLogical:        savings,
		CandidateTruncated:            a.logicalCandidates.truncated,
		AllocatedCandidateTruncated:   a.allocatedCandidates.truncated,
		CandidateCapacity:             a.topFileCapacity,
		AllocatedSizeUnavailableFiles: a.allocatedUnavailableFiles,
	}
}

// LargestFiles returns a deterministic, bounded page of retained candidates.
// Ordering is the selected metric size descending, then path ascending, with
// deterministic tie-breakers.
func (a *Analyzer) LargestFiles(query Query) (LargestFilesResult, error) {
	metric, err := query.Metric.Resolve()
	if err != nil {
		return LargestFilesResult{}, err
	}
	if query.Limit <= 0 || query.Limit > MaxQueryLimit {
		return LargestFilesResult{}, ErrInvalidLimit
	}
	offset, err := parseCursor(query.Cursor)
	if err != nil {
		return LargestFilesResult{}, err
	}

	a.mu.RLock()
	defer a.mu.RUnlock()

	var set *candidateSet
	if metric == MetricAllocated {
		set = &a.allocatedCandidates
	} else {
		set = &a.logicalCandidates
	}

	matches := make([]File, 0, len(set.heap.files))
	for _, f := range set.heap.files {
		if metricSize(metric, f) >= query.MinSizeBytes {
			matches = append(matches, f)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		return compareFilesForMetric(metric, matches[i], matches[j]) < 0
	})
	if offset > len(matches) {
		return LargestFilesResult{}, ErrInvalidCursor
	}
	end := len(matches)
	if query.Limit < len(matches)-offset {
		end = offset + query.Limit
	}
	files := make([]File, end-offset)
	copy(files, matches[offset:end])
	more := end < len(matches)
	next := ""
	if more {
		next = "v1:" + strconv.Itoa(end)
	}
	return LargestFilesResult{
		Files:                         files,
		NextCursor:                    next,
		MoreAvailable:                 more,
		Truncated:                     set.maxExcludedSet && set.maxExcludedSize >= query.MinSizeBytes,
		Metric:                        metric,
		CandidateCapacity:             a.topFileCapacity,
		AllocatedSizeUnavailableFiles: a.allocatedUnavailableFiles,
	}, nil
}

func parseCursor(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	if !strings.HasPrefix(cursor, "v1:") {
		return 0, ErrInvalidCursor
	}
	raw := strings.TrimPrefix(cursor, "v1:")
	if raw == "" {
		return 0, ErrInvalidCursor
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, ErrInvalidCursor
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || strconv.Itoa(n) != raw {
		return 0, ErrInvalidCursor
	}
	return n, nil
}

func fileFromEntry(entry fsmeta.Entry, countedInTotals bool) File {
	links := uint64(0)
	if entry.Identity.HasLinkCount() {
		links = entry.Identity.Links
	}
	return File{
		Path:                     entry.Path,
		LogicalSizeBytes:         uint64(entry.Size),
		AllocatedSizeBytes:       uint64(entry.AllocatedSize),
		AllocatedSizeUnavailable: entry.AllocatedSizeUnavailable,
		ModTime:                  entry.ModTime,
		LinkCount:                links,
		Linked:                   links > 1,
		CountedInTotals:          countedInTotals,
	}
}

func (a *Analyzer) addCandidate(f File) {
	a.addCandidateTo(&a.logicalCandidates, f)
	if !f.AllocatedSizeUnavailable {
		a.addCandidateTo(&a.allocatedCandidates, f)
	}
}

func (a *Analyzer) addCandidateTo(set *candidateSet, f File) {
	metric := set.metric
	set.heap.metric = metric
	size := metricSize(metric, f)
	if a.topFileCapacity == 0 {
		set.truncated = true
		set.recordExcluded(size)
		return
	}
	if len(set.heap.files) < a.topFileCapacity {
		heap.Push(&set.heap, f)
		return
	}
	worst := set.heap.files[0]
	if compareFilesForMetric(metric, f, worst) < 0 {
		set.heap.files[0] = f
		heap.Fix(&set.heap, 0)
		set.truncated = true
		set.recordExcluded(metricSize(metric, worst))
		return
	}
	set.truncated = true
	set.recordExcluded(size)
}

func (s *candidateSet) recordExcluded(size uint64) {
	if !s.maxExcludedSet || size > s.maxExcludedSize {
		s.maxExcludedSize = size
		s.maxExcludedSet = true
	}
}

func metricSize(metric Metric, f File) uint64 {
	if metric == MetricAllocated {
		return f.AllocatedSizeBytes
	}
	return f.LogicalSizeBytes
}

func addBytes(total uint64, delta int64) (uint64, error) {
	if delta < 0 {
		return 0, ErrInvalidEntry
	}
	add := uint64(delta)
	if math.MaxUint64-total < add {
		return 0, ErrOverflow
	}
	return total + add, nil
}

func increment(total uint64) (uint64, error) {
	if total == math.MaxUint64 {
		return 0, ErrOverflow
	}
	return total + 1, nil
}

func worseDedup(current, candidate scanmodel.DedupState) scanmodel.DedupState {
	if dedupSeverity(candidate) > dedupSeverity(current) {
		return candidate
	}
	return current
}

func dedupSeverity(state scanmodel.DedupState) int {
	switch state {
	case scanmodel.DedupExact:
		return 0
	case scanmodel.DedupCapped:
		return 1
	case scanmodel.DedupUnavailable:
		return 2
	case scanmodel.DedupUnsupported:
		return 3
	default:
		return 4
	}
}

// compareFiles returns -1 when a precedes b in deterministic logical-metric
// output order, +1 when a follows b, and 0 when their retained ordering keys
// are equal.
func compareFiles(a, b File) int {
	return compareFilesForMetric(MetricLogical, a, b)
}

// compareFilesForMetric returns -1 when a precedes b for metric, +1 when a
// follows b, and 0 when their retained ordering keys are equal.
func compareFilesForMetric(metric Metric, a, b File) int {
	if metric == MetricAllocated {
		if a.AllocatedSizeBytes != b.AllocatedSizeBytes {
			if a.AllocatedSizeBytes > b.AllocatedSizeBytes {
				return -1
			}
			return 1
		}
		if a.Path != b.Path {
			if a.Path < b.Path {
				return -1
			}
			return 1
		}
		if a.LogicalSizeBytes != b.LogicalSizeBytes {
			if a.LogicalSizeBytes > b.LogicalSizeBytes {
				return -1
			}
			return 1
		}
	} else {
		if a.LogicalSizeBytes != b.LogicalSizeBytes {
			if a.LogicalSizeBytes > b.LogicalSizeBytes {
				return -1
			}
			return 1
		}
		if a.Path != b.Path {
			if a.Path < b.Path {
				return -1
			}
			return 1
		}
		if a.AllocatedSizeUnavailable != b.AllocatedSizeUnavailable {
			if !a.AllocatedSizeUnavailable {
				return -1
			}
			return 1
		}
		if a.AllocatedSizeBytes != b.AllocatedSizeBytes {
			if a.AllocatedSizeBytes > b.AllocatedSizeBytes {
				return -1
			}
			return 1
		}
	}
	if a.ModTime != b.ModTime {
		if a.ModTime > b.ModTime {
			return -1
		}
		return 1
	}
	if a.LinkCount != b.LinkCount {
		if a.LinkCount > b.LinkCount {
			return -1
		}
		return 1
	}
	if a.Linked != b.Linked {
		if a.Linked {
			return -1
		}
		return 1
	}
	if a.CountedInTotals != b.CountedInTotals {
		if a.CountedInTotals {
			return -1
		}
		return 1
	}
	return 0
}

type candidateHeap struct {
	metric Metric
	files  []File
}

func (h candidateHeap) Len() int { return len(h.files) }

// Less orders the worst candidate at the root so root is replaced first.
func (h candidateHeap) Less(i, j int) bool {
	return compareFilesForMetric(h.metric, h.files[i], h.files[j]) > 0
}

func (h candidateHeap) Swap(i, j int) { h.files[i], h.files[j] = h.files[j], h.files[i] }

func (h *candidateHeap) Push(x any) { h.files = append(h.files, x.(File)) }

func (h *candidateHeap) Pop() any {
	old := h.files
	n := len(old)
	item := old[n-1]
	h.files = old[:n-1]
	return item
}
