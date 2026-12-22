//go:build linux && amd64

package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

func TestDirectoryInsightsServiceRealLinuxFSNoRewalkUnreadableAndHardlinks(t *testing.T) {
	root := t.TempDir()

	dirA := filepath.Join(root, "alpha")
	dirB := filepath.Join(root, "beta")
	lockedDir := filepath.Join(root, "locked")
	for _, d := range []string{dirA, dirB, lockedDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	// Cross-directory hard link: alpha/shared.bin < beta/shared.bin.
	linkA := filepath.Join(dirA, "shared.bin")
	linkB := filepath.Join(dirB, "shared.bin")
	if err := os.WriteFile(linkA, bytes.Repeat([]byte("H"), 64*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(linkA, linkB); err != nil {
		t.Fatal(err)
	}

	// Sparse file in dirB (4 MiB logical, 0 allocated).
	sparsePath := filepath.Join(dirB, "sparse.bin")
	sf, err := os.OpenFile(sparsePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := sf.Truncate(4 * 1024 * 1024); err != nil {
		_ = sf.Close()
		t.Fatal(err)
	}
	if err := sf.Close(); err != nil {
		t.Fatal(err)
	}

	// Mode-000 regular file inside dirA (proves zero file-content reads).
	noReadFile := filepath.Join(dirA, "noread.bin")
	if err := os.WriteFile(noReadFile, bytes.Repeat([]byte("R"), 16*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(noReadFile, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(noReadFile, 0o600) })

	// Symlink inside dirA (must not be followed or counted in size).
	if err := os.Symlink(dirB, filepath.Join(dirA, "to-beta")); err != nil {
		t.Fatal(err)
	}

	// Unreadable subdirectory (mode 000): must be SizeKnown=false, AccessState=unreadable.
	if err := os.WriteFile(filepath.Join(lockedDir, "hidden.bin"), bytes.Repeat([]byte("X"), 32*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lockedDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockedDir, 0o700) })

	svc, lc := NewLinuxScanApp()
	emitter := newRecordingEmitter()
	lc.SetEventEmitter(emitter)
	dirSvc := NewDirectoryInsightsService(svc)

	term := runCompletedScan(t, svc, emitter, root)
	if term.Snapshot.Status != string(scanmodel.StatusPartial) {
		t.Fatalf("real linuxfs status = %q, want partial (locked dir)", term.Snapshot.Status)
	}

	// Remove the entire scanned tree before issuing ANY directory query to prove
	// QueryDirectory never re-walks or touches the filesystem.
	_ = os.Chmod(lockedDir, 0o700)
	_ = os.Chmod(noReadFile, 0o600)
	if err := os.RemoveAll(root); err != nil {
		t.Fatalf("RemoveAll(%q): %v", root, err)
	}

	rootRes, err := dirSvc.QueryDirectory(term.Snapshot.ScanID, contracts.DirectoryQuery{
		Metric: "logical",
		Limit:  50,
	})
	if err != nil {
		t.Fatalf("QueryDirectory root after deletion: %v", err)
	}
	if rootRes.Status != "partial" || !rootRes.Partial ||
		rootRes.Directory.Completeness != "lower_bound" ||
		rootRes.Directory.InaccessibleDirectoryCount != 1 ||
		rootRes.Directory.SubtreeErrorCount != 1 {
		t.Fatalf("root summary = %+v", rootRes.Directory)
	}
	if rootRes.Directory.Sizes != term.Snapshot.Sizes {
		t.Fatalf("root sizes %+v != scan snapshot sizes %+v", rootRes.Directory.Sizes, term.Snapshot.Sizes)
	}

	// Navigate to unreadable lockedDir: SizeKnown must be false, never 0 B complete.
	lockedRes, err := dirSvc.QueryDirectory(term.Snapshot.ScanID, contracts.DirectoryQuery{
		Path:   lockedDir,
		Metric: "logical",
		Limit:  50,
	})
	if err != nil {
		t.Fatalf("QueryDirectory lockedDir: %v", err)
	}
	if lockedRes.Directory.AccessState != "unreadable" ||
		lockedRes.Directory.SizeKnown ||
		lockedRes.Directory.Completeness != "unreadable" ||
		lockedRes.Directory.ParentPath != root {
		t.Fatalf("lockedDir summary = %+v", lockedRes.Directory)
	}

	// Navigate to alpha and beta: verify deterministic lexicographic hard-link
	// credit (alpha owns shared.bin, beta has shared.bin as duplicate).
	alphaRes, err := dirSvc.QueryDirectory(term.Snapshot.ScanID, contracts.DirectoryQuery{
		Path:   dirA,
		Metric: "allocated",
		Limit:  50,
	})
	if err != nil {
		t.Fatal(err)
	}
	betaRes, err := dirSvc.QueryDirectory(term.Snapshot.ScanID, contracts.DirectoryQuery{
		Path:   dirB,
		Metric: "allocated",
		Limit:  50,
	})
	if err != nil {
		t.Fatal(err)
	}

	if alphaRes.Directory.Sizes.DeduplicatedLogicalBytes != (64+16)*1024 {
		t.Fatalf("alpha dedup logical = %d, want %d", alphaRes.Directory.Sizes.DeduplicatedLogicalBytes, (64+16)*1024)
	}
	if betaRes.Directory.Sizes.DeduplicatedLogicalBytes != 4*1024*1024 {
		t.Fatalf("beta dedup logical = %d, want 4 MiB (sparse only)", betaRes.Directory.Sizes.DeduplicatedLogicalBytes)
	}
	if betaRes.Directory.Sizes.DeduplicatedAllocatedBytes != 0 {
		t.Fatalf("beta dedup allocated = %d, want 0 (sparse=0, shared attributed to alpha)", betaRes.Directory.Sizes.DeduplicatedAllocatedBytes)
	}
	if alphaRes.Directory.Sizes.DeduplicatedAllocatedBytes+betaRes.Directory.Sizes.DeduplicatedAllocatedBytes !=
		term.Snapshot.Sizes.DeduplicatedAllocatedBytes {
		t.Fatalf("dir allocated sum %d != scan dedup allocated %d",
			alphaRes.Directory.Sizes.DeduplicatedAllocatedBytes+betaRes.Directory.Sizes.DeduplicatedAllocatedBytes,
			term.Snapshot.Sizes.DeduplicatedAllocatedBytes)
	}
}
