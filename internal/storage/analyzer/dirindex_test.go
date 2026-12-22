package analyzer

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

func newDirIndexedAnalyzer(t *testing.T, root string, maxDirs, maxPerDir, maxTotalDirect int) *Analyzer {
	t.Helper()
	a, err := New(Config{
		RootPath:                      root,
		HardlinkCapacity:              100_000,
		TopFileCapacity:               100,
		MaxIndexedDirectories:         maxDirs,
		MaxDirectChildrenPerDir:       maxPerDir,
		MaxTotalRetainedDirectEntries: maxTotalDirect,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return a
}

func TestDirectoryIndexExactTotalsNavigationAndBreadcrumbs(t *testing.T) {
	a := newDirIndexedAnalyzer(t, "/root", 1000, 200, 10_000)
	entries := []fsmeta.Entry{
		{Path: "/root", Kind: fsmeta.EntryKindDirectory, ModTime: 100},
		{Path: "/root/docs", Kind: fsmeta.EntryKindDirectory, ModTime: 200},
		{Path: "/root/docs/sub", Kind: fsmeta.EntryKindDirectory, ModTime: 300},
		regular("/root/top.bin", 1000, 4096, uniqueIdentity(1, 1)),
		regular("/root/docs/sparse.bin", 1_000_000, 0, uniqueIdentity(1, 2)),
		regular("/root/docs/sub/dense.bin", 5000, 16384, uniqueIdentity(1, 3)),
		{Path: "/root/docs/link.sym", Kind: fsmeta.EntryKindSymlink, ModTime: 400},
		{Path: "/root/docs/pipe.fifo", Kind: fsmeta.EntryKindOther, ModTime: 500},
	}
	if err := a.AddEntries(entries); err != nil {
		t.Fatal(err)
	}

	rootLogical, err := a.QueryDirectory(DirectoryQuery{Limit: 50}, scanmodel.StatusComplete)
	if err != nil {
		t.Fatalf("QueryDirectory root logical: %v", err)
	}
	if rootLogical.Metric != MetricLogical || rootLogical.RootPath != "/root" {
		t.Fatalf("root metric/root = %q / %q", rootLogical.Metric, rootLogical.RootPath)
	}
	if rootLogical.Directory.Path != "/root" || rootLogical.Directory.ParentPath != "" ||
		rootLogical.Directory.SubtreeFiles != 3 || rootLogical.Directory.SubtreeDirectories != 2 ||
		rootLogical.Directory.DirectFiles != 1 || rootLogical.Directory.DirectDirectories != 1 ||
		rootLogical.Directory.SubtreeSymlinks != 1 || rootLogical.Directory.SubtreeOtherEntries != 1 {
		t.Fatalf("root summary counts = %+v", rootLogical.Directory)
	}
	wantSizes := scanmodel.SizeMeasures{
		LogicalBytes:               1_006_000,
		AllocatedBytes:             20480,
		DeduplicatedLogicalBytes:   1_006_000,
		DeduplicatedAllocatedBytes: 20480,
	}
	if rootLogical.Directory.Sizes != wantSizes {
		t.Fatalf("root sizes = %+v, want %+v", rootLogical.Directory.Sizes, wantSizes)
	}
	if rootLogical.Directory.Completeness != CompletenessComplete || !rootLogical.Directory.SizeKnown || rootLogical.Directory.AccessState != AccessAccessible {
		t.Fatalf("root completeness = %+v", rootLogical.Directory)
	}
	if len(rootLogical.Children) != 2 || rootLogical.Children[0].Path != "/root/docs" || rootLogical.Children[1].Path != "/root/top.bin" {
		t.Fatalf("root children logical order = %+v", rootLogical.Children)
	}
	if !rootLogical.Children[0].Navigable || rootLogical.Children[1].Navigable {
		t.Fatalf("navigable flags = %v / %v", rootLogical.Children[0].Navigable, rootLogical.Children[1].Navigable)
	}

	// Allocated metric ranks /root/docs (16384) ahead of /root/top.bin (4096),
	// and inside /root/docs ranks /root/docs/sub (16384) ahead of sparse.bin (0).
	docsAllocated, err := a.QueryDirectory(DirectoryQuery{
		Path:   "/root/docs",
		Metric: MetricAllocated,
		Limit:  50,
	}, scanmodel.StatusComplete)
	if err != nil {
		t.Fatalf("QueryDirectory /root/docs allocated: %v", err)
	}
	if docsAllocated.Directory.ParentPath != "/root" || len(docsAllocated.Ancestors) != 2 ||
		docsAllocated.Ancestors[0].Path != "/root" || docsAllocated.Ancestors[1].Path != "/root/docs" {
		t.Fatalf("docs breadcrumbs = %+v", docsAllocated.Ancestors)
	}
	if len(docsAllocated.Children) != 4 {
		t.Fatalf("docs children = %d, want 4", len(docsAllocated.Children))
	}
	if docsAllocated.Children[0].Name != "sub" || docsAllocated.Children[0].Sizes.DeduplicatedAllocatedBytes != 16384 {
		t.Fatalf("docs allocated top = %+v, want sub(16384)", docsAllocated.Children[0])
	}

	// Logical metric inside /root/docs ranks sparse.bin (1_000_000) ahead of sub (5000).
	docsLogical, err := a.QueryDirectory(DirectoryQuery{
		Path:   "/root/docs",
		Metric: MetricLogical,
		Limit:  50,
	}, scanmodel.StatusComplete)
	if err != nil {
		t.Fatal(err)
	}
	if docsLogical.Children[0].Name != "sparse.bin" || docsLogical.Children[1].Name != "sub" {
		t.Fatalf("docs logical top 2 = %q, %q", docsLogical.Children[0].Name, docsLogical.Children[1].Name)
	}

	// Path validation rejects traversal/malformed/out-of-scope paths.
	for _, badPath := range []string{"relative", "/root/../etc", "/root//docs", "/root/docs/", "/root/bad\x00dir"} {
		if _, err := a.QueryDirectory(DirectoryQuery{Path: badPath, Limit: 10}, scanmodel.StatusComplete); !errors.Is(err, ErrInvalidDirectoryPath) {
			t.Fatalf("path %q error = %v, want ErrInvalidDirectoryPath", badPath, err)
		}
	}
	for _, missing := range []string{"/other", "/root/nonexistent", "/root/top.bin"} {
		if _, err := a.QueryDirectory(DirectoryQuery{Path: missing, Limit: 10}, scanmodel.StatusComplete); !errors.Is(err, ErrDirectoryNotFound) {
			t.Fatalf("path %q error = %v, want ErrDirectoryNotFound", missing, err)
		}
	}
}

func TestDirectoryIndexDeterministicCrossDirHardlinkAttribution(t *testing.T) {
	shared := linkedIdentity(1, 9001, 3)
	entriesForward := []fsmeta.Entry{
		{Path: "/root", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/alpha", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/beta", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/gamma", Kind: fsmeta.EntryKindDirectory},
		regular("/root/alpha/a.bin", 10_000, 16384, shared),
		regular("/root/beta/b.bin", 10_000, 16384, shared),
		regular("/root/gamma/c.bin", 10_000, 16384, shared),
		regular("/root/beta/unique.bin", 2_000, 4096, uniqueIdentity(1, 9002)),
	}
	entriesReverse := []fsmeta.Entry{
		{Path: "/root", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/gamma", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/beta", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/alpha", Kind: fsmeta.EntryKindDirectory},
		regular("/root/gamma/c.bin", 10_000, 16384, shared),
		regular("/root/beta/unique.bin", 2_000, 4096, uniqueIdentity(1, 9002)),
		regular("/root/beta/b.bin", 10_000, 16384, shared),
		regular("/root/alpha/a.bin", 10_000, 16384, shared),
	}

	aFwd := newDirIndexedAnalyzer(t, "/root", 1000, 200, 10_000)
	if err := aFwd.AddEntries(entriesForward); err != nil {
		t.Fatal(err)
	}
	aRev := newDirIndexedAnalyzer(t, "/root", 1000, 200, 10_000)
	if err := aRev.AddEntries(entriesReverse); err != nil {
		t.Fatal(err)
	}

	// Both insertion orders must yield identical directory summaries, children,
	// and LargestFiles CountedInTotals attribution.
	for _, p := range []string{"", "/root/alpha", "/root/beta", "/root/gamma"} {
		resFwd, err := aFwd.QueryDirectory(DirectoryQuery{Path: p, Limit: 50}, scanmodel.StatusComplete)
		if err != nil {
			t.Fatalf("fwd query %q: %v", p, err)
		}
		resRev, err := aRev.QueryDirectory(DirectoryQuery{Path: p, Limit: 50}, scanmodel.StatusComplete)
		if err != nil {
			t.Fatalf("rev query %q: %v", p, err)
		}
		if !reflect.DeepEqual(resFwd, resRev) {
			t.Fatalf("order-dependent directory result for %q:\nfwd=%+v\nrev=%+v", p, resFwd, resRev)
		}
	}

	lfFwd, err := aFwd.LargestFiles(Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	lfRev, err := aRev.LargestFiles(Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(lfFwd, lfRev) {
		t.Fatalf("order-dependent LargestFiles:\nfwd=%+v\nrev=%+v", lfFwd, lfRev)
	}

	// Verify exact reconciliation: alpha gets 10_000/16384, beta gets 2_000/4096,
	// gamma gets 0/0 deduplicated (10_000/16384 apparent).
	rootRes, _ := aRev.QueryDirectory(DirectoryQuery{Limit: 50}, scanmodel.StatusComplete)
	alphaRes, _ := aRev.QueryDirectory(DirectoryQuery{Path: "/root/alpha", Limit: 50}, scanmodel.StatusComplete)
	betaRes, _ := aRev.QueryDirectory(DirectoryQuery{Path: "/root/beta", Limit: 50}, scanmodel.StatusComplete)
	gammaRes, _ := aRev.QueryDirectory(DirectoryQuery{Path: "/root/gamma", Limit: 50}, scanmodel.StatusComplete)

	sumDedupLogical := alphaRes.Directory.Sizes.DeduplicatedLogicalBytes +
		betaRes.Directory.Sizes.DeduplicatedLogicalBytes +
		gammaRes.Directory.Sizes.DeduplicatedLogicalBytes
	sumDedupAlloc := alphaRes.Directory.Sizes.DeduplicatedAllocatedBytes +
		betaRes.Directory.Sizes.DeduplicatedAllocatedBytes +
		gammaRes.Directory.Sizes.DeduplicatedAllocatedBytes
	if sumDedupLogical != rootRes.Directory.Sizes.DeduplicatedLogicalBytes ||
		sumDedupLogical != aRev.Aggregate().Sizes.DeduplicatedLogicalBytes {
		t.Fatalf("dedup logical mismatch: sum=%d root=%d agg=%d",
			sumDedupLogical, rootRes.Directory.Sizes.DeduplicatedLogicalBytes, aRev.Aggregate().Sizes.DeduplicatedLogicalBytes)
	}
	if sumDedupAlloc != rootRes.Directory.Sizes.DeduplicatedAllocatedBytes ||
		sumDedupAlloc != aRev.Aggregate().Sizes.DeduplicatedAllocatedBytes {
		t.Fatalf("dedup allocated mismatch: sum=%d root=%d agg=%d",
			sumDedupAlloc, rootRes.Directory.Sizes.DeduplicatedAllocatedBytes, aRev.Aggregate().Sizes.DeduplicatedAllocatedBytes)
	}
	if alphaRes.Directory.Sizes.DeduplicatedLogicalBytes != 10_000 ||
		betaRes.Directory.Sizes.DeduplicatedLogicalBytes != 2_000 ||
		gammaRes.Directory.Sizes.DeduplicatedLogicalBytes != 0 ||
		gammaRes.Directory.Sizes.LogicalBytes != 10_000 {
		t.Fatalf("per-dir attribution = alpha:%+v beta:%+v gamma:%+v",
			alphaRes.Directory.Sizes, betaRes.Directory.Sizes, gammaRes.Directory.Sizes)
	}
	if !alphaRes.Children[0].CountedInTotals || gammaRes.Children[0].CountedInTotals {
		t.Fatalf("CountedInTotals = alpha:%v gamma:%v, want true/false",
			alphaRes.Children[0].CountedInTotals, gammaRes.Children[0].CountedInTotals)
	}
}

func TestDirectoryIndexHardlinkTransferAcrossOmittedSubtrees(t *testing.T) {
	// Cap at 3 directories: /root (0), /root/a (1), /root/z (2).
	// /root/a/deep is omitted from the directory index, so its files attribute
	// to deepest indexed ancestor /root/a.
	a := newDirIndexedAnalyzer(t, "/root", 3, 200, 10_000)
	shared := linkedIdentity(1, 555, 2)
	if err := a.AddEntries([]fsmeta.Entry{
		{Path: "/root", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/a", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/z", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/a/deep", Kind: fsmeta.EntryKindDirectory},
		regular("/root/z/link.bin", 8000, 8192, shared),
		regular("/root/a/deep/link.bin", 8000, 8192, shared),
	}); err != nil {
		t.Fatal(err)
	}

	resA, err := a.QueryDirectory(DirectoryQuery{Path: "/root/a", Limit: 50}, scanmodel.StatusComplete)
	if err != nil {
		t.Fatal(err)
	}
	resZ, err := a.QueryDirectory(DirectoryQuery{Path: "/root/z", Limit: 50}, scanmodel.StatusComplete)
	if err != nil {
		t.Fatal(err)
	}
	if !resA.Directory.IndexTruncated || resA.Directory.OmittedSubdirectories != 1 {
		t.Fatalf("dir /root/a truncation = %+v", resA.Directory)
	}
	// /root/a/deep/link.bin < /root/z/link.bin, so deduplicated credit transfers
	// cleanly to /root/a even though /root/a/deep exceeded MaxIndexedDirectories.
	if resA.Directory.Sizes.DeduplicatedLogicalBytes != 8000 || resZ.Directory.Sizes.DeduplicatedLogicalBytes != 0 {
		t.Fatalf("omitted-subtree transfer = a:%d z:%d, want 8000/0",
			resA.Directory.Sizes.DeduplicatedLogicalBytes, resZ.Directory.Sizes.DeduplicatedLogicalBytes)
	}
	if resZ.Children[0].CountedInTotals {
		t.Fatal("/root/z/link.bin should have CountedInTotals=false after transfer")
	}
}

func TestDirectoryIndexUnreadableDirectoryAndErrorPropagation(t *testing.T) {
	a := newDirIndexedAnalyzer(t, "/root", 1000, 200, 10_000)
	if err := a.AddEntries([]fsmeta.Entry{
		{Path: "/root", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/ok", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/locked", Kind: fsmeta.EntryKindDirectory},
		regular("/root/ok/file.bin", 4096, 4096, uniqueIdentity(1, 1)),
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.AddIssue(fsmeta.DirIssue{
		Kind: fsmeta.IssuePermissionDenied,
		Op:   fsmeta.IssueOpOpenDir,
		Path: "/root/locked",
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.AddIssue(fsmeta.DirIssue{
		Kind: fsmeta.IssueIO,
		Op:   fsmeta.IssueOpStatEntry,
		Path: "/root/ok/corrupt.dat",
	}); err != nil {
		t.Fatal(err)
	}

	locked, err := a.QueryDirectory(DirectoryQuery{Path: "/root/locked", Limit: 50}, scanmodel.StatusPartial)
	if err != nil {
		t.Fatal(err)
	}
	if locked.Directory.AccessState != AccessUnreadable ||
		locked.Directory.SizeKnown ||
		locked.Directory.Completeness != CompletenessUnreadable ||
		locked.Directory.AllocatedSizeState != AllocatedUnavailable ||
		locked.Directory.EntryErrorClass != scanmodel.ErrClassPermissionDenied ||
		locked.Directory.EntryErrorOp != scanmodel.OpOpenDir {
		t.Fatalf("unreadable dir summary = %+v", locked.Directory)
	}

	root, err := a.QueryDirectory(DirectoryQuery{Limit: 50}, scanmodel.StatusPartial)
	if err != nil {
		t.Fatal(err)
	}
	if root.Directory.Completeness != CompletenessLowerBound ||
		root.Directory.SubtreeErrorCount != 2 ||
		root.Directory.InaccessibleDirectoryCount != 1 {
		t.Fatalf("root error propagation = %+v", root.Directory)
	}
	// /root/ok (known size 4096) sorts ahead of /root/locked (SizeKnown=false).
	if len(root.Children) != 2 || root.Children[0].Name != "ok" || root.Children[1].Name != "locked" || root.Children[1].SizeKnown {
		t.Fatalf("root children = %+v", root.Children)
	}

	okDir, err := a.QueryDirectory(DirectoryQuery{Path: "/root/ok", Limit: 50}, scanmodel.StatusPartial)
	if err != nil {
		t.Fatal(err)
	}
	if okDir.Directory.Completeness != CompletenessLowerBound || okDir.Directory.DirectErrorCount != 1 {
		t.Fatalf("okDir summary = %+v", okDir.Directory)
	}
	if len(okDir.Children) != 2 || okDir.Children[1].Kind != ChildKindError || okDir.Children[1].Name != "corrupt.dat" || okDir.Children[1].SizeKnown {
		t.Fatalf("okDir children = %+v", okDir.Children)
	}
}

func TestDirectoryIndexUnavailableAllocationStates(t *testing.T) {
	a := newDirIndexedAnalyzer(t, "/root", 1000, 200, 10_000)
	if err := a.AddEntries([]fsmeta.Entry{
		{Path: "/root", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/all-unavail", Kind: fsmeta.EntryKindDirectory},
		{Path: "/root/mixed", Kind: fsmeta.EntryKindDirectory},
		{
			Path:                     "/root/all-unavail/a.bin",
			Kind:                     fsmeta.EntryKindRegular,
			Size:                     10_000,
			AllocatedSize:            0,
			AllocatedSizeUnavailable: true,
			Identity:                 uniqueIdentity(1, 1),
		},
		{
			Path:                     "/root/mixed/u.bin",
			Kind:                     fsmeta.EntryKindRegular,
			Size:                     5_000,
			AllocatedSize:            0,
			AllocatedSizeUnavailable: true,
			Identity:                 uniqueIdentity(1, 2),
		},
		regular("/root/mixed/known.bin", 1_000, 4096, uniqueIdentity(1, 3)),
	}); err != nil {
		t.Fatal(err)
	}

	allUnavail, err := a.QueryDirectory(DirectoryQuery{Path: "/root/all-unavail", Metric: MetricAllocated, Limit: 50}, scanmodel.StatusComplete)
	if err != nil {
		t.Fatal(err)
	}
	if allUnavail.Directory.AllocatedSizeState != AllocatedUnavailable || allUnavail.Directory.AllocatedUnavailableFiles != 1 {
		t.Fatalf("all-unavail state = %+v", allUnavail.Directory)
	}

	mixed, err := a.QueryDirectory(DirectoryQuery{Path: "/root/mixed", Metric: MetricAllocated, Limit: 50}, scanmodel.StatusComplete)
	if err != nil {
		t.Fatal(err)
	}
	if mixed.Directory.AllocatedSizeState != AllocatedPartial || mixed.Directory.AllocatedUnavailableFiles != 1 {
		t.Fatalf("mixed state = %+v", mixed.Directory)
	}
	// Under allocated metric, known.bin (4096) ranks before u.bin (unavailable).
	if mixed.Children[0].Name != "known.bin" || mixed.Children[1].Name != "u.bin" || mixed.Children[1].AllocatedSizeState != AllocatedUnavailable {
		t.Fatalf("mixed allocated order = %+v", mixed.Children)
	}
}

func TestDirectoryIndexCapsOmittedReconciliationAndPagination(t *testing.T) {
	// Per-dir cap 10 (5 logical + 5 allocated in Mode 2) and global cap 15.
	a := newDirIndexedAnalyzer(t, "/root", 100, 10, 15)
	if err := a.AddEntry(fsmeta.Entry{Path: "/root", Kind: fsmeta.EntryKindDirectory}); err != nil {
		t.Fatal(err)
	}
	var expectedLogical, expectedAllocated uint64
	for i := 0; i < 40; i++ {
		logical := int64((i + 1) * 100)
		allocated := int64((40 - i) * 4096)
		expectedLogical += uint64(logical)
		expectedAllocated += uint64(allocated)
		if err := a.AddEntry(regular(fmt.Sprintf("/root/f-%02d", i), logical, allocated, uniqueIdentity(1, uint64(i+1)))); err != nil {
			t.Fatal(err)
		}
	}

	for _, metric := range []Metric{MetricLogical, MetricAllocated} {
		var collected []DirectoryChildItem
		cursor := ""
		var last DirectoryResult
		for {
			page, err := a.QueryDirectory(DirectoryQuery{Metric: metric, Cursor: cursor, Limit: 2}, scanmodel.StatusComplete)
			if err != nil {
				t.Fatalf("metric %s cursor %q: %v", metric, cursor, err)
			}
			last = page
			collected = append(collected, page.Children...)
			if !page.MoreAvailable {
				break
			}
			cursor = page.NextCursor
		}
		if len(collected) != 5 {
			t.Fatalf("%s retained children = %d, want 5", metric, len(collected))
		}
		if !last.Directory.DirectChildrenTruncated || last.Directory.OmittedDirectEntries != 35 {
			t.Fatalf("%s omission flags = %+v", metric, last.Directory)
		}
		var shownLogical, shownAllocated uint64
		for _, c := range collected {
			shownLogical += c.Sizes.LogicalBytes
			shownAllocated += c.Sizes.AllocatedBytes
		}
		if shownLogical+last.Directory.OmittedDirectLogicalBytes != expectedLogical {
			t.Fatalf("%s logical reconciliation failed: %d + %d != %d",
				metric, shownLogical, last.Directory.OmittedDirectLogicalBytes, expectedLogical)
		}
		if shownAllocated+last.Directory.OmittedDirectAllocatedBytes != expectedAllocated {
			t.Fatalf("%s allocated reconciliation failed: %d + %d != %d",
				metric, shownAllocated, last.Directory.OmittedDirectAllocatedBytes, expectedAllocated)
		}
	}

	// ReleaseDirectoryIndex drops only the directory index; LargestFiles remains queryable.
	a.ReleaseDirectoryIndex()
	if _, err := a.QueryDirectory(DirectoryQuery{Limit: 10}, scanmodel.StatusComplete); !errors.Is(err, ErrDirectoryIndexUnavailable) {
		t.Fatalf("after ReleaseDirectoryIndex err = %v, want ErrDirectoryIndexUnavailable", err)
	}
	lf, err := a.LargestFiles(Query{Limit: 10})
	if err != nil || len(lf.Files) == 0 {
		t.Fatalf("LargestFiles after ReleaseDirectoryIndex = (%d, %v)", len(lf.Files), err)
	}
}

func TestDirectoryIndexMeasuredMemoryAtConfiguredMaximums(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping configured-maximum memory measurement in -short mode")
	}
	const (
		maxDirs     = 100_000
		maxPerDir   = 200
		maxDirect   = 150_000
		maxHardlink = 100_000
	)

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	a, err := New(Config{
		RootPath:                      "/bench",
		HardlinkCapacity:              maxHardlink,
		TopFileCapacity:               100,
		MaxIndexedDirectories:         maxDirs,
		MaxDirectChildrenPerDir:       maxPerDir,
		MaxTotalRetainedDirectEntries: maxDirect,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.AddEntry(fsmeta.Entry{Path: "/bench", Kind: fsmeta.EntryKindDirectory}); err != nil {
		t.Fatal(err)
	}
	// Populate 100,000 directories (100 top-level x 999 children + 99 extra)
	// plus 150,000 direct regular files (100,000 with realistic Links=2 hard-link
	// tracking to exercise worst-case identities map + full directory/direct caps).
	dirCount := 1
	for top := 0; top < 100 && dirCount < maxDirs; top++ {
		topPath := fmt.Sprintf("/bench/top-dir-%03d", top)
		if err := a.AddEntry(fsmeta.Entry{Path: topPath, Kind: fsmeta.EntryKindDirectory}); err != nil {
			t.Fatal(err)
		}
		dirCount++
		for sub := 0; sub < 1000 && dirCount < maxDirs; sub++ {
			subPath := fmt.Sprintf("%s/sub-dir-%04d", topPath, sub)
			if err := a.AddEntry(fsmeta.Entry{Path: subPath, Kind: fsmeta.EntryKindDirectory}); err != nil {
				t.Fatal(err)
			}
			dirCount++
		}
	}
	// Add 160,000 files (> maxDirect to trigger global cap) including 100,000
	// unique multi-link identities to measure peak pre-Seal memory.
	for i := 0; i < maxDirect+10_000; i++ {
		top := i % 100
		sub := (i / 100) % 999
		p := fmt.Sprintf("/bench/top-dir-%03d/sub-dir-%04d/asset-file-%06d.dat", top, sub, i)
		id := uniqueIdentity(1, uint64(i+1))
		if i < maxHardlink {
			id = linkedIdentity(1, uint64(i+1), 2)
		}
		if err := a.AddEntry(regular(p, int64(4096+i), 4096, id)); err != nil {
			t.Fatal(err)
		}
	}

	runtime.GC()
	var peakPreSeal runtime.MemStats
	runtime.ReadMemStats(&peakPreSeal)

	a.Seal()
	runtime.GC()
	var retainedPostSeal runtime.MemStats
	runtime.ReadMemStats(&retainedPostSeal)

	preSealDelta := uint64(0)
	if peakPreSeal.HeapAlloc > before.HeapAlloc {
		preSealDelta = peakPreSeal.HeapAlloc - before.HeapAlloc
	}
	postSealDelta := uint64(0)
	if retainedPostSeal.HeapAlloc > before.HeapAlloc {
		postSealDelta = retainedPostSeal.HeapAlloc - before.HeapAlloc
	}

	t.Logf("MEASURED MEMORY at OD-4B-1 maximums (dirs=%d, retainedDirect=%d, hardlinks=%d): pre-Seal HeapAlloc delta = %.2f MiB, post-Seal HeapAlloc delta = %.2f MiB",
		len(a.dirIndex.nodes), a.dirIndex.totalRetainedDirect, maxHardlink,
		float64(preSealDelta)/(1024*1024), float64(postSealDelta)/(1024*1024))

	if len(a.dirIndex.nodes) != maxDirs {
		t.Fatalf("indexed dirs = %d, want %d", len(a.dirIndex.nodes), maxDirs)
	}
	if a.dirIndex.totalRetainedDirect != maxDirect {
		t.Fatalf("retained direct entries = %d, want %d", a.dirIndex.totalRetainedDirect, maxDirect)
	}
	// Verify post-Seal release reclaimed the temporary hardlink identity map.
	if postSealDelta >= preSealDelta {
		t.Fatalf("expected post-Seal HeapAlloc delta (%d) < pre-Seal delta (%d)", postSealDelta, preSealDelta)
	}

	// Verify ReleaseDirectoryIndex frees the retained directory tree memory.
	a.ReleaseDirectoryIndex()
	runtime.GC()
	var postRelease runtime.MemStats
	runtime.ReadMemStats(&postRelease)
	postReleaseDelta := uint64(0)
	if postRelease.HeapAlloc > before.HeapAlloc {
		postReleaseDelta = postRelease.HeapAlloc - before.HeapAlloc
	}
	t.Logf("MEASURED MEMORY after ReleaseDirectoryIndex: HeapAlloc delta = %.2f MiB",
		float64(postReleaseDelta)/(1024*1024))
	if postReleaseDelta >= postSealDelta/2 {
		t.Fatalf("ReleaseDirectoryIndex did not substantially reclaim memory: postRelease=%d vs postSeal=%d",
			postReleaseDelta, postSealDelta)
	}
	runtime.KeepAlive(a)
}

func TestDirectoryIndexCappedAllocatedRetainsUnavailableAllocationFiles(t *testing.T) {
	// Per-dir cap 10 -> Mode 2 keeps 5 logical + 5 allocated slots.
	a := newDirIndexedAnalyzer(t, "/root", 100, 10, 1000)
	if err := a.AddEntry(fsmeta.Entry{Path: "/root", Kind: fsmeta.EntryKindDirectory}); err != nil {
		t.Fatal(err)
	}
	// All 15 files have AllocatedSizeUnavailable: true -> MetricAllocated must
	// still retain 5 entries marked AllocatedUnavailable (not 0 entries).
	for i := 0; i < 15; i++ {
		if err := a.AddEntry(fsmeta.Entry{
			Path:                     fmt.Sprintf("/root/unavail-%02d.bin", i),
			Kind:                     fsmeta.EntryKindRegular,
			Size:                     int64((i + 1) * 1000),
			AllocatedSize:            0,
			AllocatedSizeUnavailable: true,
			Identity:                 uniqueIdentity(1, uint64(i+1)),
		}); err != nil {
			t.Fatal(err)
		}
	}

	res, err := a.QueryDirectory(DirectoryQuery{Metric: MetricAllocated, Limit: 50}, scanmodel.StatusComplete)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Children) != 5 {
		t.Fatalf("capped all-unavailable allocated children = %d, want 5", len(res.Children))
	}
	for _, c := range res.Children {
		if c.AllocatedSizeState != AllocatedUnavailable {
			t.Fatalf("child %q AllocatedSizeState = %q, want unavailable", c.Name, c.AllocatedSizeState)
		}
	}
	if !res.Directory.DirectChildrenTruncated || res.Directory.OmittedDirectEntries != 10 || res.Directory.OmittedDirectAllocUnavailable != 10 {
		t.Fatalf("omitted reconciliation = %+v", res.Directory)
	}

	// Now add 2 files with known allocation: they must strictly outrank
	// unavailable-allocation entries in allocatedTop.
	if err := a.AddEntries([]fsmeta.Entry{
		regular("/root/known-big.bin", 500, 8192, uniqueIdentity(1, 100)),
		regular("/root/known-small.bin", 100, 4096, uniqueIdentity(1, 101)),
	}); err != nil {
		t.Fatal(err)
	}
	mixed, err := a.QueryDirectory(DirectoryQuery{Metric: MetricAllocated, Limit: 50}, scanmodel.StatusComplete)
	if err != nil {
		t.Fatal(err)
	}
	if len(mixed.Children) != 5 || mixed.Children[0].Name != "known-big.bin" || mixed.Children[1].Name != "known-small.bin" {
		t.Fatalf("mixed capped allocated order = %+v", mixed.Children)
	}
	for i := 2; i < 5; i++ {
		if mixed.Children[i].AllocatedSizeState != AllocatedUnavailable {
			t.Fatalf("mixed child[%d] = %+v, want unavailable", i, mixed.Children[i])
		}
	}
}
