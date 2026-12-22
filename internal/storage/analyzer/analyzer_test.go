package analyzer

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

func regular(path string, size, allocated int64, identity fsmeta.FileIdentity) fsmeta.Entry {
	return fsmeta.Entry{
		Path:          path,
		Kind:          fsmeta.EntryKindRegular,
		Size:          size,
		AllocatedSize: allocated,
		ModTime:       42,
		Identity:      identity,
	}
}

func uniqueIdentity(vol, file uint64) fsmeta.FileIdentity {
	return fsmeta.FileIdentity{
		VolumeID:     vol,
		FileID:       file,
		Links:        1,
		Availability: fsmeta.IdentityAvailable,
	}
}

func linkedIdentity(vol, file, links uint64) fsmeta.FileIdentity {
	return fsmeta.FileIdentity{
		VolumeID:     vol,
		FileID:       file,
		Links:        links,
		Availability: fsmeta.IdentityAvailable,
	}
}

func TestNewRejectsNegativeCapacities(t *testing.T) {
	if _, err := New(Config{HardlinkCapacity: -1}); !errors.Is(err, ErrInvalidCapacity) {
		t.Fatalf("negative hardlink capacity error = %v, want ErrInvalidCapacity", err)
	}
	if _, err := New(Config{TopFileCapacity: -1}); !errors.Is(err, ErrInvalidCapacity) {
		t.Fatalf("negative top-file capacity error = %v, want ErrInvalidCapacity", err)
	}
	if _, err := New(Config{}); err != nil {
		t.Fatalf("zero capacities should be accepted: %v", err)
	}
}

func TestAggregateKeepsFourSizeMeasuresAndDedupsHardLinks(t *testing.T) {
	a, err := New(Config{HardlinkCapacity: 10, TopFileCapacity: 10})
	if err != nil {
		t.Fatal(err)
	}
	entries := []fsmeta.Entry{
		{Path: "/root", Kind: fsmeta.EntryKindDirectory},
		regular("/root/a", 100, 4096, uniqueIdentity(1, 10)),
		regular("/root/link-a", 200, 8192, linkedIdentity(1, 20, 2)),
		regular("/root/link-b", 200, 8192, linkedIdentity(1, 20, 2)),
		regular("/root/b", 50, 4096, uniqueIdentity(1, 30)),
	}
	if err := a.AddEntries(entries); err != nil {
		t.Fatalf("AddEntries: %v", err)
	}
	got := a.Result()
	want := scanmodel.Aggregate{
		Files:       4,
		Directories: 1,
		Sizes: scanmodel.SizeMeasures{
			LogicalBytes:               550,
			AllocatedBytes:             24576,
			DeduplicatedLogicalBytes:   350,
			DeduplicatedAllocatedBytes: 16384,
		},
		DedupState: scanmodel.DedupExact,
	}
	if !reflect.DeepEqual(got.Aggregate, want) {
		t.Fatalf("aggregate = %+v, want %+v", got.Aggregate, want)
	}
	if got.HardlinkSavingsLogical != 200 {
		t.Fatalf("hardlink savings = %d, want 200", got.HardlinkSavingsLogical)
	}
}

func TestHardlinkCapBoundary(t *testing.T) {
	t.Run("exactly at capacity is exact", func(t *testing.T) {
		a, _ := New(Config{HardlinkCapacity: 2})
		for i := uint64(1); i <= 2; i++ {
			id := linkedIdentity(1, i, 2)
			if err := a.AddEntry(regular("/a", 10, 100, id)); err != nil {
				t.Fatal(err)
			}
			if err := a.AddEntry(regular("/b", 10, 100, id)); err != nil {
				t.Fatal(err)
			}
		}
		got := a.Result()
		if got.Aggregate.DedupState != scanmodel.DedupExact {
			t.Fatalf("dedup state = %q, want exact", got.Aggregate.DedupState)
		}
		if got.Aggregate.Sizes.DeduplicatedLogicalBytes != 20 || got.Aggregate.Sizes.DeduplicatedAllocatedBytes != 200 {
			t.Fatalf("dedup sizes = %+v, want logical 20 allocated 200", got.Aggregate.Sizes)
		}
	})

	t.Run("one over capacity marks capped and keeps conservative totals", func(t *testing.T) {
		a, _ := New(Config{HardlinkCapacity: 2})
		for i := uint64(1); i <= 3; i++ {
			id := linkedIdentity(1, i, 2)
			if err := a.AddEntry(regular("/a", 10, 100, id)); err != nil {
				t.Fatal(err)
			}
			if err := a.AddEntry(regular("/b", 10, 100, id)); err != nil {
				t.Fatal(err)
			}
		}
		got := a.Result()
		if got.Aggregate.DedupState != scanmodel.DedupCapped {
			t.Fatalf("dedup state = %q, want capped", got.Aggregate.DedupState)
		}
		// First two identities dedup to one path each (40); third identity is
		// over-counted per path (40) because it could not be tracked.
		if got.Aggregate.Sizes.LogicalBytes != 60 {
			t.Fatalf("logical = %d, want 60", got.Aggregate.Sizes.LogicalBytes)
		}
		if got.Aggregate.Sizes.DeduplicatedLogicalBytes != 40 {
			t.Fatalf("deduplicated logical = %d, want 40", got.Aggregate.Sizes.DeduplicatedLogicalBytes)
		}
		if got.Aggregate.Sizes.DeduplicatedAllocatedBytes != 400 {
			t.Fatalf("deduplicated allocated = %d, want 400", got.Aggregate.Sizes.DeduplicatedAllocatedBytes)
		}
	})
}

func TestDedupDegradationStates(t *testing.T) {
	t.Run("unavailable", func(t *testing.T) {
		a, _ := New(Config{HardlinkCapacity: 4})
		id := fsmeta.FileIdentity{Availability: fsmeta.IdentityUnavailable}
		if err := a.AddEntry(regular("/x", 5, 10, id)); err != nil {
			t.Fatal(err)
		}
		if got := a.Result().Aggregate.DedupState; got != scanmodel.DedupUnavailable {
			t.Fatalf("dedup state = %q, want unavailable", got)
		}
	})
	t.Run("unsupported", func(t *testing.T) {
		a, _ := New(Config{HardlinkCapacity: 4})
		id := fsmeta.FileIdentity{Availability: fsmeta.IdentityUnsupported}
		if err := a.AddEntry(regular("/x", 5, 10, id)); err != nil {
			t.Fatal(err)
		}
		if got := a.Result().Aggregate.DedupState; got != scanmodel.DedupUnsupported {
			t.Fatalf("dedup state = %q, want unsupported", got)
		}
	})
	t.Run("zero link count means unavailable", func(t *testing.T) {
		a, _ := New(Config{HardlinkCapacity: 4})
		id := fsmeta.FileIdentity{Availability: fsmeta.IdentityAvailable, Links: 0}
		if err := a.AddEntry(regular("/x", 5, 10, id)); err != nil {
			t.Fatal(err)
		}
		if got := a.Result().Aggregate.DedupState; got != scanmodel.DedupUnavailable {
			t.Fatalf("dedup state = %q, want unavailable", got)
		}
	})
}

func TestAddEntryValidatesAndDoesNotWrapOverflow(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 4})
	valid := uniqueIdentity(1, 1)

	for _, tc := range []struct {
		name  string
		entry fsmeta.Entry
	}{
		{name: "invalid kind", entry: fsmeta.Entry{Kind: fsmeta.EntryKind("socket")}},
		{name: "invalid identity availability", entry: regular("/x", 1, 1, fsmeta.FileIdentity{})},
		{name: "negative size", entry: regular("/x", -1, 1, valid)},
		{name: "negative allocated", entry: regular("/x", 1, -1, valid)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := a.AddEntry(tc.entry); !errors.Is(err, ErrInvalidEntry) {
				t.Fatalf("error = %v, want ErrInvalidEntry", err)
			}
		})
	}

	if err := a.AddEntry(regular("/a", math.MaxInt64, 1, uniqueIdentity(1, 2))); err != nil {
		t.Fatal(err)
	}
	if err := a.AddEntry(regular("/b", math.MaxInt64, 1, uniqueIdentity(1, 3))); err != nil {
		t.Fatal(err)
	}
	before := a.Result().Aggregate
	if err := a.AddEntry(regular("/c", math.MaxInt64, 1, uniqueIdentity(1, 4))); !errors.Is(err, ErrOverflow) {
		t.Fatalf("overflow error = %v, want ErrOverflow", err)
	}
	after := a.Result().Aggregate
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("failed overflow entry mutated aggregate: before %+v after %+v", before, after)
	}
}

func TestOverflowInAllocatedBytesIsChecked(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 4})
	if err := a.AddEntry(regular("/a", 1, math.MaxInt64, uniqueIdentity(1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := a.AddEntry(regular("/b", 1, math.MaxInt64, uniqueIdentity(1, 2))); err != nil {
		t.Fatal(err)
	}
	if err := a.AddEntry(regular("/c", 1, math.MaxInt64, uniqueIdentity(1, 3))); !errors.Is(err, ErrOverflow) {
		t.Fatalf("overflow error = %v, want ErrOverflow", err)
	}
}

func TestLargestFilesDeterministicOrderingThresholdAndPagination(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 10, TopFileCapacity: 2})
	files := []fsmeta.Entry{
		regular("/a", 100, 10, uniqueIdentity(1, 1)),
		regular("/b", 90, 10, uniqueIdentity(1, 2)),
		regular("/c", 80, 10, uniqueIdentity(1, 3)),
	}
	if err := a.AddEntries(files); err != nil {
		t.Fatal(err)
	}
	if !a.Result().CandidateTruncated {
		t.Fatal("candidate set should report truncation")
	}

	page1, err := a.LargestFiles(Query{MinSizeBytes: 0, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page1.Files) != 1 || page1.Files[0].Path != "/a" {
		t.Fatalf("page1 = %+v, want [/a]", page1.Files)
	}
	if !page1.MoreAvailable || page1.NextCursor == "" || !page1.Truncated {
		t.Fatalf("page1 flags = more:%v next:%q truncated:%v, want true/non-empty/true", page1.MoreAvailable, page1.NextCursor, page1.Truncated)
	}

	page2, err := a.LargestFiles(Query{MinSizeBytes: 0, Cursor: page1.NextCursor, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Files) != 1 || page2.Files[0].Path != "/b" {
		t.Fatalf("page2 = %+v, want [/b]", page2.Files)
	}
	if page2.MoreAvailable || page2.NextCursor != "" || !page2.Truncated {
		t.Fatalf("page2 flags = more:%v next:%q truncated:%v, want false/empty/true", page2.MoreAvailable, page2.NextCursor, page2.Truncated)
	}

	highThreshold, err := a.LargestFiles(Query{MinSizeBytes: 85, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(highThreshold.Files); !reflect.DeepEqual(got, []string{"/a", "/b"}) {
		t.Fatalf("threshold paths = %v, want [/a /b]", got)
	}
	if highThreshold.Truncated || highThreshold.MoreAvailable || highThreshold.NextCursor != "" {
		t.Fatalf("high threshold flags = %+v, want complete page", highThreshold)
	}
	boundaryThreshold, err := a.LargestFiles(Query{MinSizeBytes: 80, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !boundaryThreshold.Truncated {
		t.Fatal("threshold equal to excluded size must still report truncation")
	}
}

func TestLargestFilesTieBreakAndHardlinkPathsRetained(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 10, TopFileCapacity: 4})
	id := linkedIdentity(1, 77, 2)
	entries := []fsmeta.Entry{
		regular("/z", 100, 10, uniqueIdentity(1, 1)),
		regular("/a", 100, 10, uniqueIdentity(1, 2)),
		regular("/link-1", 100, 10, id),
		regular("/link-2", 100, 10, id),
	}
	if err := a.AddEntries(entries); err != nil {
		t.Fatal(err)
	}
	result, err := a.LargestFiles(Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	wantPaths := []string{"/a", "/link-1", "/link-2", "/z"}
	if got := paths(result.Files); !reflect.DeepEqual(got, wantPaths) {
		t.Fatalf("paths = %v, want %v", got, wantPaths)
	}
	linked := 0
	for _, f := range result.Files {
		if f.Linked {
			linked++
			if f.LinkCount != 2 {
				t.Fatalf("link count = %d, want 2", f.LinkCount)
			}
		}
	}
	if linked != 2 {
		t.Fatalf("linked entries = %d, want 2", linked)
	}
}

func TestLargestFilesCapacityZeroAndQueryValidation(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 1, TopFileCapacity: 0})
	if err := a.AddEntry(regular("/a", 5, 10, uniqueIdentity(1, 1))); err != nil {
		t.Fatal(err)
	}
	res, err := a.LargestFiles(Query{MinSizeBytes: 0, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 0 || !res.Truncated || res.MoreAvailable {
		t.Fatalf("capacity-zero result = %+v, want empty and truncated", res)
	}
	res, err = a.LargestFiles(Query{MinSizeBytes: 6, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if res.Truncated {
		t.Fatal("excluded file below threshold must not mark query truncated")
	}
	if res.Files == nil {
		t.Fatal("empty result slice must be non-nil")
	}

	if _, err := a.LargestFiles(Query{Limit: 0}); !errors.Is(err, ErrInvalidLimit) {
		t.Fatalf("limit 0 error = %v, want ErrInvalidLimit", err)
	}
	if _, err := a.LargestFiles(Query{Limit: -1}); !errors.Is(err, ErrInvalidLimit) {
		t.Fatalf("negative limit error = %v, want ErrInvalidLimit", err)
	}
	for _, cursor := range []string{"bad", "v1:", "v1:-1", "v1:abc", "v1:99"} {
		if _, err := a.LargestFiles(Query{Limit: 1, Cursor: cursor}); !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("cursor %q error = %v, want ErrInvalidCursor", cursor, err)
		}
	}
}

func TestEmptyAnalyzerQueryReturnsNonNilSlices(t *testing.T) {
	a, _ := New(Config{})
	res, err := a.LargestFiles(Query{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Files == nil {
		t.Fatal("Files must be an initialized empty slice")
	}
	if res.MoreAvailable || res.Truncated || res.NextCursor != "" {
		t.Fatalf("empty result flags = %+v", res)
	}
}

func paths(files []File) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func TestSameFileIDOnDifferentVolumeIDsDoesNotDeduplicate(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 10, TopFileCapacity: 10})
	entries := []fsmeta.Entry{
		regular("/vol1/a", 100, 1000, linkedIdentity(1, 42, 2)),
		regular("/vol2/b", 100, 1000, linkedIdentity(2, 42, 2)),
	}
	if err := a.AddEntries(entries); err != nil {
		t.Fatalf("AddEntries: %v", err)
	}
	got := a.Result().Aggregate
	want := scanmodel.Aggregate{
		Files: 2,
		Sizes: scanmodel.SizeMeasures{
			LogicalBytes:               200,
			AllocatedBytes:             2000,
			DeduplicatedLogicalBytes:   200,
			DeduplicatedAllocatedBytes: 2000,
		},
		DedupState: scanmodel.DedupExact,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("aggregate = %+v, want %+v", got, want)
	}
	if len(a.identities) != 2 {
		t.Fatalf("tracked identities = %d, want 2 across distinct volumes", len(a.identities))
	}
}

func TestHardlinkCapacityZeroAndRepeatedOverCapIdentities(t *testing.T) {
	t.Run("capacity zero remains conservative", func(t *testing.T) {
		a, _ := New(Config{HardlinkCapacity: 0, TopFileCapacity: 10})
		id := linkedIdentity(1, 1, 2)
		if err := a.AddEntries([]fsmeta.Entry{
			regular("/a", 10, 100, id),
			regular("/b", 10, 100, id),
		}); err != nil {
			t.Fatal(err)
		}
		got := a.Result().Aggregate
		if got.DedupState != scanmodel.DedupCapped {
			t.Fatalf("dedup state = %q, want capped", got.DedupState)
		}
		if got.Sizes.LogicalBytes != 20 ||
			got.Sizes.DeduplicatedLogicalBytes != 20 ||
			got.Sizes.AllocatedBytes != 200 ||
			got.Sizes.DeduplicatedAllocatedBytes != 200 {
			t.Fatalf("sizes = %+v, want conservative over-count", got.Sizes)
		}
	})

	t.Run("repeated over-cap identity stays conservative", func(t *testing.T) {
		a, _ := New(Config{HardlinkCapacity: 1, TopFileCapacity: 10})
		tracked := linkedIdentity(1, 1, 2)
		over := linkedIdentity(1, 2, 2)
		if err := a.AddEntries([]fsmeta.Entry{
			regular("/t1", 10, 100, tracked),
			regular("/t2", 10, 100, tracked),
			regular("/o1", 10, 100, over),
			regular("/o2", 10, 100, over),
			regular("/o3", 10, 100, over),
		}); err != nil {
			t.Fatal(err)
		}
		got := a.Result().Aggregate
		if got.DedupState != scanmodel.DedupCapped {
			t.Fatalf("dedup state = %q, want capped", got.DedupState)
		}
		if got.Sizes.LogicalBytes != 50 ||
			got.Sizes.DeduplicatedLogicalBytes != 40 ||
			got.Sizes.AllocatedBytes != 500 ||
			got.Sizes.DeduplicatedAllocatedBytes != 400 {
			t.Fatalf("sizes = %+v, want tracked once plus all over-cap paths", got.Sizes)
		}
		if len(a.identities) != 1 {
			t.Fatalf("tracked identities = %d, want 1 (over-cap identity not stored)", len(a.identities))
		}
	})
}

func TestDedupDegradationStatePrecedence(t *testing.T) {
	unavailable := regular("/u", 1, 1, fsmeta.FileIdentity{Availability: fsmeta.IdentityUnavailable})
	unsupported := regular("/s", 1, 1, fsmeta.FileIdentity{Availability: fsmeta.IdentityUnsupported})
	capped := regular("/c", 1, 1, linkedIdentity(1, 99, 2))
	orders := []struct {
		name    string
		entries []fsmeta.Entry
		want    scanmodel.DedupState
	}{
		{"unsupported after unavailable and capped", []fsmeta.Entry{capped, unavailable, unsupported}, scanmodel.DedupUnsupported},
		{"unsupported first then others", []fsmeta.Entry{unsupported, capped, unavailable}, scanmodel.DedupUnsupported},
		{"unavailable after capped", []fsmeta.Entry{capped, unavailable}, scanmodel.DedupUnavailable},
		{"unavailable before capped", []fsmeta.Entry{unavailable, capped}, scanmodel.DedupUnavailable},
	}
	for _, tc := range orders {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := New(Config{HardlinkCapacity: 0, TopFileCapacity: 10})
			if err := a.AddEntries(tc.entries); err != nil {
				t.Fatal(err)
			}
			got := a.Result().Aggregate.DedupState
			if got != tc.want {
				t.Fatalf("dedup state = %q, want %q", got, tc.want)
			}
			if !got.DegradesAccounting() {
				t.Fatalf("dedup state %q must degrade accounting", got)
			}
		})
	}
}

func TestFourSizeMeasuresForUnavailableAndUnsupportedIdentities(t *testing.T) {
	cases := []struct {
		name      string
		identity  fsmeta.FileIdentity
		wantState scanmodel.DedupState
	}{
		{
			name:      "unavailable",
			identity:  fsmeta.FileIdentity{Availability: fsmeta.IdentityUnavailable},
			wantState: scanmodel.DedupUnavailable,
		},
		{
			name:      "unsupported",
			identity:  fsmeta.FileIdentity{Availability: fsmeta.IdentityUnsupported},
			wantState: scanmodel.DedupUnsupported,
		},
		{
			name:      "available with zero links means unavailable",
			identity:  fsmeta.FileIdentity{Availability: fsmeta.IdentityAvailable, Links: 0},
			wantState: scanmodel.DedupUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := New(Config{HardlinkCapacity: 4, TopFileCapacity: 4})
			if err := a.AddEntries([]fsmeta.Entry{
				regular("/a", 100, 4096, tc.identity),
				regular("/b", 50, 8192, tc.identity),
			}); err != nil {
				t.Fatal(err)
			}
			got := a.Result().Aggregate
			want := scanmodel.Aggregate{
				Files: 2,
				Sizes: scanmodel.SizeMeasures{
					LogicalBytes:               150,
					AllocatedBytes:             12288,
					DeduplicatedLogicalBytes:   150,
					DeduplicatedAllocatedBytes: 12288,
				},
				DedupState: tc.wantState,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("aggregate = %+v, want %+v", got, want)
			}
		})
	}
}

type analyzerStateSnapshot struct {
	aggregate          scanmodel.Aggregate
	identities         map[identityKey]struct{}
	candidates         []File
	candidateTruncated bool
	maxExcludedSize    uint64
	maxExcludedSet     bool
}

func captureAnalyzerState(a *Analyzer) analyzerStateSnapshot {
	identities := make(map[identityKey]struct{}, len(a.identities))
	for key := range a.identities {
		identities[key] = struct{}{}
	}
	candidates := make([]File, len(a.candidates))
	copy(candidates, a.candidates)
	return analyzerStateSnapshot{
		aggregate:          a.aggregate,
		identities:         identities,
		candidates:         candidates,
		candidateTruncated: a.candidateTruncated,
		maxExcludedSize:    a.maxExcludedSize,
		maxExcludedSet:     a.maxExcludedSet,
	}
}

func TestCounterOverflowLeavesStateUnchanged(t *testing.T) {
	t.Run("directory counter overflow", func(t *testing.T) {
		a, _ := New(Config{HardlinkCapacity: 4, TopFileCapacity: 4})
		if err := a.AddEntry(regular("/linked", 10, 100, linkedIdentity(1, 7, 2))); err != nil {
			t.Fatal(err)
		}
		a.aggregate.Directories = math.MaxUint64
		before := captureAnalyzerState(a)
		err := a.AddEntry(fsmeta.Entry{Path: "/overflow-dir", Kind: fsmeta.EntryKindDirectory})
		if !errors.Is(err, ErrOverflow) {
			t.Fatalf("directory overflow error = %v, want ErrOverflow", err)
		}
		if after := captureAnalyzerState(a); !reflect.DeepEqual(after, before) {
			t.Fatalf("directory overflow mutated state: before %+v after %+v", before, after)
		}
	})

	t.Run("file counter overflow", func(t *testing.T) {
		a, _ := New(Config{HardlinkCapacity: 4, TopFileCapacity: 4})
		if err := a.AddEntry(regular("/linked", 10, 100, linkedIdentity(1, 7, 2))); err != nil {
			t.Fatal(err)
		}
		a.aggregate.Files = math.MaxUint64
		before := captureAnalyzerState(a)
		err := a.AddEntry(regular("/overflow-file", 10, 100, linkedIdentity(1, 8, 2)))
		if !errors.Is(err, ErrOverflow) {
			t.Fatalf("file overflow error = %v, want ErrOverflow", err)
		}
		if after := captureAnalyzerState(a); !reflect.DeepEqual(after, before) {
			t.Fatalf("file overflow mutated state: before %+v after %+v", before, after)
		}
	})
}

func TestAllocatedOverflowLeavesAllStateUnchanged(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 4, TopFileCapacity: 2})
	if err := a.AddEntries([]fsmeta.Entry{
		regular("/a", 10, math.MaxInt64, linkedIdentity(1, 1, 2)),
		regular("/b", 10, math.MaxInt64, linkedIdentity(1, 2, 2)),
	}); err != nil {
		t.Fatal(err)
	}
	before := captureAnalyzerState(a)
	beforeResult := a.Result()
	err := a.AddEntry(regular("/c", 10, 2, linkedIdentity(1, 3, 2)))
	if !errors.Is(err, ErrOverflow) {
		t.Fatalf("allocated overflow error = %v, want ErrOverflow", err)
	}
	if after := captureAnalyzerState(a); !reflect.DeepEqual(after, before) {
		t.Fatalf("allocated overflow mutated state: before %+v after %+v", before, after)
	}
	if afterResult := a.Result(); !reflect.DeepEqual(afterResult, beforeResult) {
		t.Fatalf("allocated overflow changed result: before %+v after %+v", beforeResult, afterResult)
	}
}

func TestAddEntriesPartialBatchStopsAtError(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 4, TopFileCapacity: 4})
	entries := []fsmeta.Entry{
		regular("/first", 100, 1000, uniqueIdentity(1, 1)),
		regular("/invalid", -1, 1000, uniqueIdentity(1, 2)),
		regular("/third", 200, 2000, uniqueIdentity(1, 3)),
	}
	err := a.AddEntries(entries)
	if !errors.Is(err, ErrInvalidEntry) {
		t.Fatalf("AddEntries error = %v, want ErrInvalidEntry", err)
	}
	got := a.Result()
	want := scanmodel.Aggregate{
		Files: 1,
		Sizes: scanmodel.SizeMeasures{
			LogicalBytes:               100,
			AllocatedBytes:             1000,
			DeduplicatedLogicalBytes:   100,
			DeduplicatedAllocatedBytes: 1000,
		},
		DedupState: scanmodel.DedupExact,
	}
	if !reflect.DeepEqual(got.Aggregate, want) {
		t.Fatalf("aggregate = %+v, want only first entry %+v", got.Aggregate, want)
	}
	page, err := a.LargestFiles(Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if gotPaths := paths(page.Files); !reflect.DeepEqual(gotPaths, []string{"/first"}) {
		t.Fatalf("candidate paths = %v, want [/first]", gotPaths)
	}
	if len(a.identities) != 0 {
		t.Fatalf("identities = %d, want 0", len(a.identities))
	}
}

func TestSymlinkAndOtherEntriesDoNotAffectTotalsOrCandidates(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 2, TopFileCapacity: 2})
	entries := []fsmeta.Entry{
		{
			Path:          "/symlink",
			Kind:          fsmeta.EntryKindSymlink,
			Size:          123,
			AllocatedSize: 456,
			Identity:      linkedIdentity(1, 1, 2),
		},
		{
			Path:          "/other",
			Kind:          fsmeta.EntryKindOther,
			Size:          789,
			AllocatedSize: 999,
			Identity:      uniqueIdentity(1, 2),
		},
	}
	if err := a.AddEntries(entries); err != nil {
		t.Fatalf("AddEntries: %v", err)
	}
	got := a.Result()
	want := scanmodel.Aggregate{DedupState: scanmodel.DedupExact}
	if !reflect.DeepEqual(got.Aggregate, want) || got.CandidateTruncated {
		t.Fatalf("result = %+v, want empty exact aggregate without truncation", got)
	}
	page, err := a.LargestFiles(Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Files) != 0 {
		t.Fatalf("candidates = %+v, want none", page.Files)
	}
	if len(a.identities) != 0 {
		t.Fatalf("identities = %d, want 0", len(a.identities))
	}
}

func TestCompareFilesCompleteTieBreakHierarchy(t *testing.T) {
	cases := []struct {
		name string
		a, b File
	}{
		{
			name: "logical size descending",
			a:    File{LogicalSizeBytes: 200, Path: "/z"},
			b:    File{LogicalSizeBytes: 100, Path: "/a"},
		},
		{
			name: "path ascending",
			a:    File{LogicalSizeBytes: 100, Path: "/a", AllocatedSizeBytes: 1},
			b:    File{LogicalSizeBytes: 100, Path: "/b", AllocatedSizeBytes: 999},
		},
		{
			name: "allocated size descending",
			a:    File{LogicalSizeBytes: 100, Path: "/same", AllocatedSizeBytes: 20},
			b:    File{LogicalSizeBytes: 100, Path: "/same", AllocatedSizeBytes: 10},
		},
		{
			name: "mod time descending",
			a:    File{LogicalSizeBytes: 100, Path: "/same", AllocatedSizeBytes: 10, ModTime: 20},
			b:    File{LogicalSizeBytes: 100, Path: "/same", AllocatedSizeBytes: 10, ModTime: 10},
		},
		{
			name: "link count descending",
			a:    File{LogicalSizeBytes: 100, Path: "/same", AllocatedSizeBytes: 10, ModTime: 10, LinkCount: 3},
			b:    File{LogicalSizeBytes: 100, Path: "/same", AllocatedSizeBytes: 10, ModTime: 10, LinkCount: 2},
		},
		{
			name: "linked before unlinked",
			a:    File{LogicalSizeBytes: 100, Path: "/same", AllocatedSizeBytes: 10, ModTime: 10, LinkCount: 2, Linked: true},
			b:    File{LogicalSizeBytes: 100, Path: "/same", AllocatedSizeBytes: 10, ModTime: 10, LinkCount: 2, Linked: false},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := compareFiles(tc.a, tc.b); got >= 0 {
				t.Fatalf("compareFiles(a,b) = %d, want < 0 (a before b)", got)
			}
			if got := compareFiles(tc.b, tc.a); got <= 0 {
				t.Fatalf("compareFiles(b,a) = %d, want > 0 (b after a)", got)
			}
		})
	}
}

func TestLargestFilesTieBreakObservedThroughQuery(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 10, TopFileCapacity: 10})
	entries := []fsmeta.Entry{
		regular("/logical-big", 200, 10, uniqueIdentity(1, 1)),
		// Same logical size: path order wins over allocated size.
		regular("/path-b", 100, 9999, uniqueIdentity(1, 2)),
		regular("/path-a", 100, 1, uniqueIdentity(1, 3)),
		// Same path and logical size: allocated size, mod time, and link count apply.
		{Path: "/dup", Kind: fsmeta.EntryKindRegular, Size: 100, AllocatedSize: 10, ModTime: 10, Identity: uniqueIdentity(1, 4)},
		{Path: "/dup", Kind: fsmeta.EntryKindRegular, Size: 100, AllocatedSize: 20, ModTime: 10, Identity: uniqueIdentity(1, 5)},
		{Path: "/dup", Kind: fsmeta.EntryKindRegular, Size: 100, AllocatedSize: 20, ModTime: 10, Identity: linkedIdentity(1, 6, 3)},
		{Path: "/dup", Kind: fsmeta.EntryKindRegular, Size: 100, AllocatedSize: 20, ModTime: 20, Identity: uniqueIdentity(1, 7)},
	}
	if err := a.AddEntries(entries); err != nil {
		t.Fatal(err)
	}
	result, err := a.LargestFiles(Query{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	got := paths(result.Files)
	want := []string{"/logical-big", "/dup", "/dup", "/dup", "/dup", "/path-a", "/path-b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ordered paths = %v, want %v", got, want)
	}
	if result.Files[1].AllocatedSizeBytes != 20 || result.Files[1].ModTime != 20 {
		t.Fatalf("highest duplicate first = %+v, want allocated 20 modtime 20", result.Files[1])
	}
	if result.Files[2].AllocatedSizeBytes != 20 || result.Files[2].ModTime != 10 || result.Files[2].LinkCount != 3 {
		t.Fatalf("second duplicate = %+v, want allocated 20 modtime 10 linkcount 3", result.Files[2])
	}
	if result.Files[3].AllocatedSizeBytes != 20 || result.Files[3].ModTime != 10 || result.Files[3].LinkCount != 1 {
		t.Fatalf("third duplicate = %+v, want allocated 20 modtime 10 linkcount 1", result.Files[3])
	}
	if result.Files[4].AllocatedSizeBytes != 10 {
		t.Fatalf("last duplicate = %+v, want allocated 10", result.Files[4])
	}
}

func referenceLess(a, b File) bool {
	if a.LogicalSizeBytes != b.LogicalSizeBytes {
		return a.LogicalSizeBytes > b.LogicalSizeBytes
	}
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	if a.AllocatedSizeBytes != b.AllocatedSizeBytes {
		return a.AllocatedSizeBytes > b.AllocatedSizeBytes
	}
	if a.ModTime != b.ModTime {
		return a.ModTime > b.ModTime
	}
	if a.LinkCount != b.LinkCount {
		return a.LinkCount > b.LinkCount
	}
	if a.Linked != b.Linked {
		return a.Linked
	}
	return false
}

func TestLargestFilesMatchesBruteForceReference(t *testing.T) {
	const (
		totalEntries = 40
		capacity     = 7
	)
	type sample struct {
		entry fsmeta.Entry
		file  File
	}
	samples := make([]sample, 0, totalEntries)
	for i := 0; i < totalEntries; i++ {
		links := uint64(1 + i%4)
		entry := fsmeta.Entry{
			Path:          fmt.Sprintf("/root/file-%02d", i/2),
			Kind:          fsmeta.EntryKindRegular,
			Size:          int64(100 + ((i*37)%5)*10),
			AllocatedSize: int64(4096 * ((i * 53) % 7)),
			ModTime:       int64((i*29)%5) * 1_000_000_000,
			Identity: fsmeta.FileIdentity{
				VolumeID:     1,
				FileID:       uint64(100 + i),
				Links:        links,
				Availability: fsmeta.IdentityAvailable,
			},
		}
		samples = append(samples, sample{
			entry: entry,
			file: File{
				Path:               entry.Path,
				LogicalSizeBytes:   uint64(entry.Size),
				AllocatedSizeBytes: uint64(entry.AllocatedSize),
				ModTime:            entry.ModTime,
				LinkCount:          links,
				Linked:             links > 1,
			},
		})
	}

	allFiles := make([]File, 0, totalEntries)
	for _, s := range samples {
		allFiles = append(allFiles, s.file)
	}
	sort.SliceStable(allFiles, func(i, j int) bool {
		return referenceLess(allFiles[i], allFiles[j])
	})
	wantTop := allFiles[:capacity]

	a, _ := New(Config{HardlinkCapacity: 100, TopFileCapacity: capacity})
	for i := len(samples) - 1; i >= 0; i-- {
		if err := a.AddEntry(samples[i].entry); err != nil {
			t.Fatal(err)
		}
	}
	if !a.Result().CandidateTruncated {
		t.Fatal("candidate set should report truncation")
	}
	got, err := a.LargestFiles(Query{Limit: capacity})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Files, wantTop) {
		t.Fatalf("top-K files = %+v, want brute-force reference %+v", got.Files, wantTop)
	}
	if got.MoreAvailable || got.NextCursor != "" || !got.Truncated {
		t.Fatalf("full-page flags = %+v, want no more and explicit truncation", got)
	}

	var paged []File
	cursor := ""
	for pageNumber := 0; pageNumber < 3; pageNumber++ {
		page, err := a.LargestFiles(Query{Limit: 3, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", pageNumber, err)
		}
		paged = append(paged, page.Files...)
		if pageNumber < 2 {
			if !page.MoreAvailable || page.NextCursor == "" {
				t.Fatalf("page %d flags = %+v, want more available", pageNumber, page)
			}
		} else if page.MoreAvailable || page.NextCursor != "" || len(page.Files) != 1 {
			t.Fatalf("last page = %+v, want final single item without more", page)
		}
		cursor = page.NextCursor
	}
	if !reflect.DeepEqual(paged, wantTop) {
		t.Fatalf("paged files = %+v, want %+v", paged, wantTop)
	}
}

func TestLargestFilesPaginationEdgeCasesAndLimitCap(t *testing.T) {
	a, _ := New(Config{HardlinkCapacity: 10, TopFileCapacity: 10})
	if err := a.AddEntries([]fsmeta.Entry{
		regular("/a", 100, 10, uniqueIdentity(1, 1)),
		regular("/b", 90, 10, uniqueIdentity(1, 2)),
		regular("/c", 80, 10, uniqueIdentity(1, 3)),
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("cursor at end returns empty page", func(t *testing.T) {
		all, err := a.LargestFiles(Query{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(all.Files) != 3 || all.MoreAvailable || all.NextCursor != "" {
			t.Fatalf("full page = %+v, want 3 items without more", all)
		}
		atEnd, err := a.LargestFiles(Query{Limit: 10, Cursor: "v1:3"})
		if err != nil {
			t.Fatalf("cursor at end: %v", err)
		}
		if len(atEnd.Files) != 0 || atEnd.Files == nil || atEnd.MoreAvailable || atEnd.NextCursor != "" {
			t.Fatalf("cursor-at-end result = %+v, want empty non-nil page", atEnd)
		}
		zero, err := a.LargestFiles(Query{Limit: 10, Cursor: "v1:0"})
		if err != nil {
			t.Fatalf("canonical zero cursor: %v", err)
		}
		if len(zero.Files) != 3 {
			t.Fatalf("zero cursor files = %d, want 3", len(zero.Files))
		}
	})

	t.Run("malformed cursor variants rejected", func(t *testing.T) {
		for _, cursor := range []string{
			"v1:+1",
			"v1:01",
			"v1: 1",
			"v1:1x",
			"v1:1:2",
			"v1:-1",
			"v1:-0",
			"v2:1",
			"v1:18446744073709551616",
		} {
			if _, err := a.LargestFiles(Query{Limit: 1, Cursor: cursor}); !errors.Is(err, ErrInvalidCursor) {
				t.Fatalf("cursor %q error = %v, want ErrInvalidCursor", cursor, err)
			}
		}
	})

	t.Run("threshold changes apply before cursor offset", func(t *testing.T) {
		page1, err := a.LargestFiles(Query{MinSizeBytes: 80, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if got := paths(page1.Files); !reflect.DeepEqual(got, []string{"/a"}) || page1.NextCursor != "v1:1" {
			t.Fatalf("threshold page1 = %+v, want [/a] cursor v1:1", page1)
		}
		page2, err := a.LargestFiles(Query{MinSizeBytes: 90, Limit: 1, Cursor: page1.NextCursor})
		if err != nil {
			t.Fatal(err)
		}
		if got := paths(page2.Files); !reflect.DeepEqual(got, []string{"/b"}) || page2.MoreAvailable {
			t.Fatalf("threshold page2 = %+v, want [/b] without more", page2)
		}
		beyond, err := a.LargestFiles(Query{MinSizeBytes: 95, Limit: 1, Cursor: page1.NextCursor})
		if err != nil {
			t.Fatalf("threshold reduction at end: %v", err)
		}
		if len(beyond.Files) != 0 || beyond.MoreAvailable {
			t.Fatalf("threshold beyond result = %+v, want empty page", beyond)
		}
		if _, err := a.LargestFiles(Query{MinSizeBytes: 101, Limit: 1, Cursor: page1.NextCursor}); !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("cursor beyond emptied threshold error = %v, want ErrInvalidCursor", err)
		}
	})

	t.Run("explicit maximum query limit", func(t *testing.T) {
		if MaxQueryLimit <= 0 {
			t.Fatalf("MaxQueryLimit = %d, want positive", MaxQueryLimit)
		}
		if _, err := a.LargestFiles(Query{Limit: MaxQueryLimit}); err != nil {
			t.Fatalf("MaxQueryLimit rejected: %v", err)
		}
		if _, err := a.LargestFiles(Query{Limit: MaxQueryLimit + 1}); !errors.Is(err, ErrInvalidLimit) {
			t.Fatalf("limit above MaxQueryLimit error = %v, want ErrInvalidLimit", err)
		}
	})
}
