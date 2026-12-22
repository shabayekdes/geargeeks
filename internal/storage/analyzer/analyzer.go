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

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

var (
	ErrInvalidCapacity = errors.New("analyzer: invalid capacity")
	ErrInvalidEntry    = errors.New("analyzer: invalid entry")
	ErrOverflow        = errors.New("analyzer: arithmetic overflow")
	ErrInvalidLimit    = errors.New("analyzer: invalid query limit")
	ErrInvalidCursor   = errors.New("analyzer: invalid query cursor")
)

// Config contains caller-provided bounds. No production numeric limits are
// assumed by this package.
type Config struct {
	HardlinkCapacity int
	TopFileCapacity  int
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
	ModTime            int64
	LinkCount          uint64
	Linked             bool
}

// Result is the pure aggregation output.
type Result struct {
	Aggregate              scanmodel.Aggregate
	HardlinkSavingsLogical uint64
	CandidateTruncated     bool
}

// Query selects a bounded page from the retained largest-file candidates.
type Query struct {
	MinSizeBytes uint64
	Cursor       string
	Limit        int
}

// LargestFilesResult reports a deterministic page. MoreAvailable and
// NextCursor refer to retained candidates; Truncated reports that at least one
// omitted candidate also meets MinSizeBytes.
type LargestFilesResult struct {
	Files         []File
	NextCursor    string
	MoreAvailable bool
	Truncated     bool
}

type identityKey struct {
	volumeID uint64
	fileID   uint64
}

// Analyzer is a pure streaming aggregator. It is not safe for concurrent use;
// the scan coordinator owns serialization.
type Analyzer struct {
	hardlinkCapacity   int
	topFileCapacity    int
	identities         map[identityKey]struct{}
	aggregate          scanmodel.Aggregate
	candidates         candidateHeap
	candidateTruncated bool
	maxExcludedSize    uint64
	maxExcludedSet     bool
}

// New creates an analyzer with caller-provided capacities.
func New(cfg Config) (*Analyzer, error) {
	if cfg.HardlinkCapacity < 0 || cfg.TopFileCapacity < 0 {
		return nil, ErrInvalidCapacity
	}
	return &Analyzer{
		hardlinkCapacity: cfg.HardlinkCapacity,
		topFileCapacity:  cfg.TopFileCapacity,
		identities:       make(map[identityKey]struct{}),
		aggregate: scanmodel.Aggregate{
			DedupState: scanmodel.DedupExact,
		},
	}, nil
}

// AddEntries adds entries in order. An error leaves the failing entry
// unapplied; earlier entries remain applied.
func (a *Analyzer) AddEntries(entries []fsmeta.Entry) error {
	for _, entry := range entries {
		if err := a.AddEntry(entry); err != nil {
			return err
		}
	}
	return nil
}

// AddEntry validates and aggregates one metadata entry. It performs all checks
// before committing, so a rejected entry does not partially mutate state.
func (a *Analyzer) AddEntry(entry fsmeta.Entry) error {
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
		return nil
	case fsmeta.EntryKindSymlink, fsmeta.EntryKindOther:
		return nil
	case fsmeta.EntryKindRegular:
		// Continue below.
	default:
		return ErrInvalidEntry
	}

	if entry.Size < 0 || entry.AllocatedSize < 0 {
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

	dedupState := a.aggregate.DedupState
	countInDedup := true
	var insertKey identityKey
	insertIdentity := false

	switch entry.Identity.Availability {
	case fsmeta.IdentityUnavailable:
		dedupState = worseDedup(dedupState, scanmodel.DedupUnavailable)
	case fsmeta.IdentityUnsupported:
		dedupState = worseDedup(dedupState, scanmodel.DedupUnsupported)
	case fsmeta.IdentityAvailable:
		if entry.Identity.Links == 0 {
			dedupState = worseDedup(dedupState, scanmodel.DedupUnavailable)
		} else if entry.Identity.Links > 1 {
			key := identityKey{
				volumeID: entry.Identity.VolumeID,
				fileID:   entry.Identity.FileID,
			}
			if _, seen := a.identities[key]; seen {
				countInDedup = false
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
	if countInDedup {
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
	if insertIdentity {
		a.identities[insertKey] = struct{}{}
	}
	a.addCandidate(fileFromEntry(entry))
	return nil
}

// Aggregate returns the current authoritative aggregate without duplicating
// state. It lets *Analyzer satisfy scan.AggregateSink directly.
func (a *Analyzer) Aggregate() scanmodel.Aggregate {
	return a.aggregate
}

// Result returns the current aggregate value.
func (a *Analyzer) Result() Result {
	agg := a.aggregate
	savings := uint64(0)
	if agg.Sizes.LogicalBytes >= agg.Sizes.DeduplicatedLogicalBytes {
		savings = agg.Sizes.LogicalBytes - agg.Sizes.DeduplicatedLogicalBytes
	}
	return Result{
		Aggregate:              agg,
		HardlinkSavingsLogical: savings,
		CandidateTruncated:     a.candidateTruncated,
	}
}

// LargestFiles returns a deterministic, bounded page of retained candidates.
// Ordering is logical size descending, then path ascending.
func (a *Analyzer) LargestFiles(query Query) (LargestFilesResult, error) {
	if query.Limit <= 0 || query.Limit > MaxQueryLimit {
		return LargestFilesResult{}, ErrInvalidLimit
	}
	offset, err := parseCursor(query.Cursor)
	if err != nil {
		return LargestFilesResult{}, err
	}

	matches := make([]File, 0, len(a.candidates))
	for _, f := range a.candidates {
		if f.LogicalSizeBytes >= query.MinSizeBytes {
			matches = append(matches, f)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		return compareFiles(matches[i], matches[j]) < 0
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
		Files:         files,
		NextCursor:    next,
		MoreAvailable: more,
		Truncated:     a.maxExcludedSet && a.maxExcludedSize >= query.MinSizeBytes,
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

func fileFromEntry(entry fsmeta.Entry) File {
	links := uint64(0)
	if entry.Identity.HasLinkCount() {
		links = entry.Identity.Links
	}
	return File{
		Path:               entry.Path,
		LogicalSizeBytes:   uint64(entry.Size),
		AllocatedSizeBytes: uint64(entry.AllocatedSize),
		ModTime:            entry.ModTime,
		LinkCount:          links,
		Linked:             links > 1,
	}
}

func (a *Analyzer) addCandidate(f File) {
	if a.topFileCapacity == 0 {
		a.candidateTruncated = true
		a.recordExcluded(f.LogicalSizeBytes)
		return
	}
	if len(a.candidates) < a.topFileCapacity {
		heap.Push(&a.candidates, f)
		return
	}
	worst := a.candidates[0]
	if compareFiles(f, worst) < 0 {
		a.candidates[0] = f
		heap.Fix(&a.candidates, 0)
		a.candidateTruncated = true
		a.recordExcluded(worst.LogicalSizeBytes)
		return
	}
	a.candidateTruncated = true
	a.recordExcluded(f.LogicalSizeBytes)
}

func (a *Analyzer) recordExcluded(size uint64) {
	if !a.maxExcludedSet || size > a.maxExcludedSize {
		a.maxExcludedSize = size
		a.maxExcludedSet = true
	}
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

// compareFiles returns -1 when a precedes b in deterministic output order,
// +1 when a follows b, and 0 when their retained ordering keys are equal.
func compareFiles(a, b File) int {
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
	if a.AllocatedSizeBytes != b.AllocatedSizeBytes {
		if a.AllocatedSizeBytes > b.AllocatedSizeBytes {
			return -1
		}
		return 1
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
	return 0
}

type candidateHeap []File

func (h candidateHeap) Len() int { return len(h) }

// Less orders the worst candidate at the root so root is replaced first.
func (h candidateHeap) Less(i, j int) bool {
	return compareFiles(h[i], h[j]) > 0
}

func (h candidateHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *candidateHeap) Push(x any) { *h = append(*h, x.(File)) }

func (h *candidateHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}
