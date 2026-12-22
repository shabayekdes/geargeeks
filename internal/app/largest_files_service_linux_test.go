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

func TestLargestFilesServiceRealLinuxFSNoRewalkAndNoContentReads(t *testing.T) {
	root := t.TempDir()

	// Regular file with real allocated blocks.
	densePath := filepath.Join(root, "dense.bin")
	if err := os.WriteFile(densePath, bytes.Repeat([]byte("A"), 128*1024), 0o600); err != nil {
		t.Fatalf("write dense: %v", err)
	}

	// Hard-linked pair: both paths must remain visible in largest-file results
	// while exactly one path is marked CountedInTotals.
	linkA := filepath.Join(root, "link-a.bin")
	linkB := filepath.Join(root, "link-b.bin")
	if err := os.WriteFile(linkA, bytes.Repeat([]byte("L"), 64*1024), 0o600); err != nil {
		t.Fatalf("write link-a: %v", err)
	}
	if err := os.Link(linkA, linkB); err != nil {
		t.Fatalf("link-b: %v", err)
	}

	// Sparse file: large logical size (4 MiB) with zero data blocks written.
	sparsePath := filepath.Join(root, "sparse.bin")
	sf, err := os.OpenFile(sparsePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatalf("create sparse: %v", err)
	}
	if err := sf.Truncate(4 * 1024 * 1024); err != nil {
		_ = sf.Close()
		t.Fatalf("truncate sparse: %v", err)
	}
	if err := sf.Close(); err != nil {
		t.Fatalf("close sparse: %v", err)
	}

	// Mode-000 regular file: statx metadata works without read permission on the
	// file itself, whereas any content read (open O_RDONLY) fails with EACCES
	// for non-root users.
	unreadablePath := filepath.Join(root, "no-read-perms.bin")
	if err := os.WriteFile(unreadablePath, bytes.Repeat([]byte("U"), 32*1024), 0o600); err != nil {
		t.Fatalf("write unreadable: %v", err)
	}
	if err := os.Chmod(unreadablePath, 0o000); err != nil {
		t.Fatalf("chmod 000: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadablePath, 0o600) })

	svc, lc := NewLinuxScanApp()
	emitter := newRecordingEmitter()
	lc.SetEventEmitter(emitter)
	querySvc := NewLargestFilesService(svc)

	term := runCompletedScan(t, svc, emitter, root)
	if term.Snapshot.Status != string(scanmodel.StatusComplete) {
		t.Fatalf("real linuxfs terminal status = %q (errors=%+v), want complete", term.Snapshot.Status, term.Snapshot.Errors)
	}
	if term.Snapshot.Files != 5 {
		t.Fatalf("scanned files = %d, want 5", term.Snapshot.Files)
	}

	// Remove the scanned tree completely before querying to prove
	// QueryLargestFiles never re-walks or touches the filesystem.
	_ = os.Chmod(unreadablePath, 0o600)
	if err := os.RemoveAll(root); err != nil {
		t.Fatalf("remove scanned root: %v", err)
	}

	logical, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{
		Metric: "logical",
		Limit:  10,
	})
	if err != nil {
		t.Fatalf("logical query after tree deletion: %v", err)
	}
	if logical.Status != "complete" || logical.Partial || len(logical.Files) != 5 {
		t.Fatalf("logical result = status:%q partial:%v len:%d", logical.Status, logical.Partial, len(logical.Files))
	}
	if logical.Files[0].Path != sparsePath || logical.Files[0].LogicalSizeBytes != 4*1024*1024 {
		t.Fatalf("logical top = %+v, want sparse file first", logical.Files[0])
	}
	if logical.Files[1].Path != densePath {
		t.Fatalf("logical second = %+v, want dense file", logical.Files[1])
	}

	var linkedCount, linkedCounted int
	foundUnreadable := false
	for _, f := range logical.Files {
		if f.Path == unreadablePath {
			foundUnreadable = true
			if f.LogicalSizeBytes != 32*1024 {
				t.Fatalf("unreadable file size = %d, want 32768", f.LogicalSizeBytes)
			}
		}
		if f.Path == linkA || f.Path == linkB {
			linkedCount++
			if !f.Linked || f.LinkCount != 2 {
				t.Fatalf("hard-link metadata = %+v", f)
			}
			if f.CountedInTotals {
				linkedCounted++
			}
		}
	}
	if !foundUnreadable {
		t.Fatal("mode-000 regular file missing from largest-files metadata query")
	}
	if linkedCount != 2 || linkedCounted != 1 {
		t.Fatalf("hard-link entries = %d, counted = %d, want 2 and 1", linkedCount, linkedCounted)
	}

	allocated, err := querySvc.QueryLargestFiles(term.Snapshot.ScanID, contracts.LargestFilesQuery{
		Metric: "allocated",
		Limit:  10,
	})
	if err != nil {
		t.Fatalf("allocated query after tree deletion: %v", err)
	}
	if len(allocated.Files) != 5 {
		t.Fatalf("allocated files len = %d, want 5", len(allocated.Files))
	}
	// Dense file has allocated disk blocks while sparse file has 0 allocated blocks.
	if allocated.Files[0].Path != densePath || allocated.Files[0].AllocatedSizeBytes < 128*1024 {
		t.Fatalf("allocated top = %+v, want dense file first", allocated.Files[0])
	}
	if allocated.Files[len(allocated.Files)-1].Path != sparsePath || allocated.Files[len(allocated.Files)-1].AllocatedSizeBytes != 0 {
		t.Fatalf("allocated last = %+v, want sparse file with 0 allocated bytes", allocated.Files[len(allocated.Files)-1])
	}
}
