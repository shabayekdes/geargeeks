//go:build linux && amd64

package linuxfs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/storage/analyzer"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scan"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

type childOutcome int

const (
	childPass childOutcome = iota
	childSkip
	childFail
)

// evaluateMountChildResult strictly validates a mount-namespace child process
// output so an exit-0 child skip or malformed output is never misreported as
// PASS.
func evaluateMountChildResult(testName, mode string, out []byte, err error) (childOutcome, string) {
	outStr := string(out)
	if err != nil {
		if strings.Contains(outStr, "unshare:") &&
			(strings.Contains(outStr, "Operation not permitted") ||
				strings.Contains(outStr, "Permission denied") ||
				strings.Contains(outStr, "not found")) {
			return childSkip, "PRIVILEGED_MOUNT_TEST_SKIPPED (" + mode + "): " + err.Error() +
				"\nOutput:\n" + outStr +
				"\nReproduce with: sudo unshare -m go test -v -count=1 -run ^" + testName + "$ ./internal/platform/linuxfs"
		}
		return childFail, "mount-namespace child test (" + mode + ") failed: " + err.Error() + "\n" + outStr
	}

	if strings.Contains(outStr, "--- SKIP:") {
		return childSkip, "PRIVILEGED_MOUNT_TEST_SKIPPED (" + mode + "): child skipped\nOutput:\n" + outStr +
			"\nReproduce with: sudo unshare -m go test -v -count=1 -run ^" + testName + "$ ./internal/platform/linuxfs"
	}
	if strings.Contains(outStr, "--- FAIL:") || !strings.Contains(outStr, "--- PASS: "+testName) {
		return childFail, "mount-namespace child test (" + mode + ") missing expected '--- PASS: " + testName + "' marker\nOutput:\n" + outStr
	}
	return childPass, ""
}

func TestMountNamespaceChildResultEvaluation(t *testing.T) {
	t.Run("real child PASS", func(t *testing.T) {
		out := []byte("=== RUN   TestNestedMountBoundaryRealMount\n--- PASS: TestNestedMountBoundaryRealMount (0.00s)\nPASS\n")
		got, msg := evaluateMountChildResult("TestNestedMountBoundaryRealMount", modeNested, out, nil)
		if got != childPass || msg != "" {
			t.Fatalf("got (%v, %q), want (childPass, \"\")", got, msg)
		}
	})

	t.Run("child SKIP exiting 0 must NOT be treated as PASS", func(t *testing.T) {
		out := []byte("=== RUN   TestNestedMountBoundaryRealMount\n--- SKIP: TestNestedMountBoundaryRealMount (0.00s)\nPASS\n")
		got, msg := evaluateMountChildResult("TestNestedMountBoundaryRealMount", modeNested, out, nil)
		if got != childSkip || !strings.Contains(msg, "PRIVILEGED_MOUNT_TEST_SKIPPED") {
			t.Fatalf("got (%v, %q), want childSkip with PRIVILEGED_MOUNT_TEST_SKIPPED", got, msg)
		}
	})

	t.Run("child failure", func(t *testing.T) {
		out := []byte("=== RUN   TestNestedMountBoundaryRealMount\n--- FAIL: TestNestedMountBoundaryRealMount (0.00s)\nFAIL\n")
		got, _ := evaluateMountChildResult("TestNestedMountBoundaryRealMount", modeNested, out, errors.New("exit status 1"))
		if got != childFail {
			t.Fatalf("got %v, want childFail", got)
		}
	})

	t.Run("child startup failure: unshare EPERM skips explicitly", func(t *testing.T) {
		out := []byte("unshare: unshare failed: Operation not permitted\n")
		got, msg := evaluateMountChildResult("TestNestedMountBoundaryRealMount", modeNested, out, errors.New("exit status 1"))
		if got != childSkip || !strings.Contains(msg, "sudo unshare -m") {
			t.Fatalf("got (%v, %q), want childSkip with sudo command", got, msg)
		}
	})

	t.Run("child startup failure: unexpected crash fails", func(t *testing.T) {
		out := []byte("exec format error\n")
		got, _ := evaluateMountChildResult("TestNestedMountBoundaryRealMount", modeNested, out, errors.New("exit status 126"))
		if got != childFail {
			t.Fatalf("got %v, want childFail", got)
		}
	})

	t.Run("missing or malformed output on exit 0 fails", func(t *testing.T) {
		for _, out := range []string{"", "PASS\n", "testing: warning: no tests to run\nPASS\n", "--- PASS: OtherTest (0.00s)\nPASS\n"} {
			got, _ := evaluateMountChildResult("TestNestedMountBoundaryRealMount", modeNested, []byte(out), nil)
			if got != childFail {
				t.Errorf("output %q -> %v, want childFail", out, got)
			}
		}
	})
}

// TestMountBoundariesSimulated verifies mount-boundary skipping (including
// same-device mount ID differences and automount triggers) deterministically
// without requiring mount privileges.
func TestMountBoundariesSimulated(t *testing.T) {
	t.Run("different mount ID with identical st_dev is skipped", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "keep.txt"), "keep", 0o644)
		writeTestFile(t, filepath.Join(root, "bind_dir", "hidden.txt"), "hidden", 0o644)
		writeTestFile(t, filepath.Join(root, "bind_file.txt"), "bound-file", 0o644)

		ops := &hookOps{
			base: rawOps{},
			statxFn: func(dirfd int, p string, flags int, mask uint32) (statxRecord, error) {
				rec, err := rawOps{}.statx(dirfd, p, flags, mask)
				if err != nil {
					return rec, err
				}
				if p == "bind_dir" || p == "bind_file.txt" {
					rec.MountID += 99
				}
				return rec, nil
			},
		}
		res := runProductionScan(t, &Source{ops: ops}, root, 8)
		if res.err != nil {
			t.Fatalf("scan.Run error: %v", res.err)
		}
		if res.skipped.MountBoundaries != 2 {
			t.Fatalf("Skipped.MountBoundaries = %d, want 2", res.skipped.MountBoundaries)
		}
		byRel := entryByRelativePath(t, root, res.entries)
		if _, ok := byRel["keep.txt"]; !ok {
			t.Fatalf("keep.txt missing: %v", byRel)
		}
		for _, forbidden := range []string{"bind_dir", "bind_dir/hidden.txt", "bind_file.txt"} {
			if _, leaked := byRel[forbidden]; leaked {
				t.Fatalf("mount-boundary entry %q leaked into results", forbidden)
			}
		}
		assertNoFDsUnder(t, root)
	})

	t.Run("automount trigger attribute is skipped without opening", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "keep.txt"), "keep", 0o644)
		writeTestFile(t, filepath.Join(root, "auto_dir", "secret.txt"), "secret", 0o644)

		ops := &hookOps{
			base: rawOps{},
			statxFn: func(dirfd int, p string, flags int, mask uint32) (statxRecord, error) {
				rec, err := rawOps{}.statx(dirfd, p, flags, mask)
				if err != nil {
					return rec, err
				}
				if p == "auto_dir" {
					rec.AttributesMask |= statxAttrAutomount
					rec.Attributes |= statxAttrAutomount
				}
				return rec, nil
			},
			openat2Fn: func(dirfd int, p string, how openHow) (int, error) {
				if p == "auto_dir" {
					t.Fatal("openat2 must not be called on an automount trigger")
				}
				return rawOps{}.openat2(dirfd, p, how)
			},
		}
		res := runProductionScan(t, &Source{ops: ops}, root, 8)
		if res.err != nil {
			t.Fatalf("scan.Run error: %v", res.err)
		}
		if res.skipped.MountBoundaries != 1 {
			t.Fatalf("Skipped.MountBoundaries = %d, want 1", res.skipped.MountBoundaries)
		}
		byRel := entryByRelativePath(t, root, res.entries)
		if _, leaked := byRel["auto_dir"]; leaked {
			t.Fatal("automount trigger leaked into entries")
		}
		assertNoFDsUnder(t, root)
	})
}

// TestNestedMountBoundaryRealMount mounts a real nested tmpfs inside the scan
// root and verifies statx mount identity + openat2 prevent crossing into it.
func TestNestedMountBoundaryRealMount(t *testing.T) {
	if os.Getenv(privChildEnv) == modeNested {
		runRealNestedMountCheck(t)
		return
	}
	runInMountNamespace(t, "TestNestedMountBoundaryRealMount", modeNested)
}

// TestSameDeviceBindMountBoundaryRealMount creates real same-device bind mounts
// (both directory and file) inside the scan root, proves st_dev is identical
// while statx mount ID differs, and verifies neither is traversed or emitted.
func TestSameDeviceBindMountBoundaryRealMount(t *testing.T) {
	if os.Getenv(privChildEnv) == modeBind {
		runRealBindMountCheck(t)
		return
	}
	runInMountNamespace(t, "TestSameDeviceBindMountBoundaryRealMount", modeBind)
}

func runInMountNamespace(t *testing.T, testName, mode string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	var cmd *exec.Cmd
	if os.Geteuid() == 0 {
		cmd = exec.Command("unshare", "-m", exe, "-test.run=^"+testName+"$", "-test.v", "-test.count=1")
	} else {
		cmd = exec.Command("unshare", "-U", "-r", "-m", exe, "-test.run=^"+testName+"$", "-test.v", "-test.count=1")
	}
	cmd.Env = append(os.Environ(), privChildEnv+"="+mode)
	out, err := cmd.CombinedOutput()
	outcome, msg := evaluateMountChildResult(testName, mode, out, err)
	switch outcome {
	case childPass:
		return
	case childSkip:
		t.Skip(msg)
	default:
		t.Fatal(msg)
	}
}

func runRealNestedMountCheck(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	nested := filepath.Join(root, "nested_tmpfs")
	writeTestFile(t, filepath.Join(root, "inside.txt"), "inside", 0o644)
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := syscall.Mount("tmpfs", nested, "tmpfs", 0, "size=1M"); err != nil {
		t.Fatalf("mount tmpfs on %s: %v", nested, err)
	}
	defer func() {
		_ = syscall.Unmount(nested, syscall.MNT_DETACH)
	}()
	writeTestFile(t, filepath.Join(nested, "nested_secret.txt"), "must-not-cross", 0o644)

	rootStat, err := (rawOps{}).statx(atFDCWD, root, atSymlinkNofollow|atNoAutomount, statxRequestMask)
	if err != nil {
		t.Fatal(err)
	}
	nestedStat, err := (rawOps{}).statx(atFDCWD, nested, atSymlinkNofollow|atNoAutomount, statxRequestMask)
	if err != nil {
		t.Fatal(err)
	}
	rootMount, err := mountIdentityFromStatx(rootStat)
	if err != nil {
		t.Fatal(err)
	}
	nestedMount, err := mountIdentityFromStatx(nestedStat)
	if err != nil {
		t.Fatal(err)
	}
	if rootMount == nestedMount {
		t.Fatalf("expected distinct statx mount IDs, both were %+v", rootMount)
	}

	coord, err := scan.NewCoordinator(scan.Config{
		ScanID:              "scan-nested-mount",
		TaskCapacity:        8,
		WorkerSlots:         2,
		ErrorSampleCapacity: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	agg, err := analyzer.New(analyzer.Config{HardlinkCapacity: 64, TopFileCapacity: 10})
	if err != nil {
		t.Fatal(err)
	}
	var runEntries []fsmeta.Entry
	runRes, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
		Coordinator: coord,
		Source:      NewSource(),
		Request:     fsmeta.RootRequest{Path: root},
		BatchSize:   8,
		Aggregator:  agg,
		OnEntries: func(b []fsmeta.Entry) error {
			runEntries = append(runEntries, b...)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("scan.Run: %v", err)
	}
	if runRes.Snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", runRes.Snapshot.Status)
	}
	if runRes.Skipped.MountBoundaries != 1 {
		t.Fatalf("Skipped.MountBoundaries = %d, want 1", runRes.Skipped.MountBoundaries)
	}
	if runRes.Snapshot.Aggregate.Files != 1 || runRes.Snapshot.Aggregate.Directories != 1 {
		t.Fatalf("aggregate = %+v, want files=1 dirs=1", runRes.Snapshot.Aggregate)
	}
	runByRel := entryByRelativePath(t, root, runEntries)
	if _, ok := runByRel["inside.txt"]; !ok {
		t.Fatalf("inside.txt missing: %v", runByRel)
	}
	for _, forbidden := range []string{"nested_tmpfs", "nested_tmpfs/nested_secret.txt"} {
		if _, leaked := runByRel[forbidden]; leaked {
			t.Fatalf("nested mount entry %q leaked into scan.Run", forbidden)
		}
	}
	assertNoFDsUnder(t, root)
}

func runRealBindMountCheck(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "same_dev")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount("tmpfs", workspace, "tmpfs", 0, "size=2M"); err != nil {
		t.Fatalf("mount base tmpfs: %v", err)
	}
	defer func() {
		_ = syscall.Unmount(workspace, syscall.MNT_DETACH)
	}()

	root := filepath.Join(workspace, "root")
	outside := filepath.Join(workspace, "outside_src")
	outsideFile := filepath.Join(workspace, "outside_file.txt")
	bindDir := filepath.Join(root, "bind_dir")
	bindFile := filepath.Join(root, "bind_file.txt")

	writeTestFile(t, filepath.Join(root, "inside.txt"), "inside", 0o644)
	writeTestFile(t, filepath.Join(outside, "bind_secret.txt"), "bind-secret", 0o644)
	writeTestFile(t, outsideFile, "bound-file-secret", 0o644)
	if err := os.MkdirAll(bindDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, bindFile, "placeholder", 0o644)

	if err := syscall.Mount(outside, bindDir, "", syscall.MS_BIND, ""); err != nil {
		t.Fatalf("bind mount dir: %v", err)
	}
	defer func() {
		_ = syscall.Unmount(bindDir, syscall.MNT_DETACH)
	}()
	if err := syscall.Mount(outsideFile, bindFile, "", syscall.MS_BIND, ""); err != nil {
		t.Fatalf("bind mount file: %v", err)
	}
	defer func() {
		_ = syscall.Unmount(bindFile, syscall.MNT_DETACH)
	}()

	rootStat, err := (rawOps{}).statx(atFDCWD, root, atSymlinkNofollow|atNoAutomount, statxRequestMask)
	if err != nil {
		t.Fatal(err)
	}
	bindDirStat, err := (rawOps{}).statx(atFDCWD, bindDir, atSymlinkNofollow|atNoAutomount, statxRequestMask)
	if err != nil {
		t.Fatal(err)
	}
	bindFileStat, err := (rawOps{}).statx(atFDCWD, bindFile, atSymlinkNofollow|atNoAutomount, statxRequestMask)
	if err != nil {
		t.Fatal(err)
	}
	rootDev := mkdev(rootStat.DevMajor, rootStat.DevMinor)
	bindDirDev := mkdev(bindDirStat.DevMajor, bindDirStat.DevMinor)
	bindFileDev := mkdev(bindFileStat.DevMajor, bindFileStat.DevMinor)
	if rootDev != bindDirDev || rootDev != bindFileDev {
		t.Fatalf("expected same st_dev for bind mounts: root=%d bindDir=%d bindFile=%d", rootDev, bindDirDev, bindFileDev)
	}

	rootMount, err := mountIdentityFromStatx(rootStat)
	if err != nil {
		t.Fatal(err)
	}
	bindDirMount, err := mountIdentityFromStatx(bindDirStat)
	if err != nil {
		t.Fatal(err)
	}
	bindFileMount, err := mountIdentityFromStatx(bindFileStat)
	if err != nil {
		t.Fatal(err)
	}
	if rootMount == bindDirMount {
		t.Fatalf("same-device bind dir must have different statx mount ID: both %+v", rootMount)
	}
	if rootMount == bindFileMount {
		t.Fatalf("same-device bind file must have different statx mount ID: both %+v", rootMount)
	}

	coord, err := scan.NewCoordinator(scan.Config{
		ScanID:              "scan-bind-mount",
		TaskCapacity:        8,
		WorkerSlots:         2,
		ErrorSampleCapacity: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	agg, err := analyzer.New(analyzer.Config{HardlinkCapacity: 64, TopFileCapacity: 10})
	if err != nil {
		t.Fatal(err)
	}
	var runEntries []fsmeta.Entry
	runRes, err := scan.Run(context.Background(), scan.RunConfig[*RootAnchor, *WorkerRoot]{
		Coordinator: coord,
		Source:      NewSource(),
		Request:     fsmeta.RootRequest{Path: root},
		BatchSize:   8,
		Aggregator:  agg,
		OnEntries: func(b []fsmeta.Entry) error {
			runEntries = append(runEntries, b...)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("scan.Run: %v", err)
	}
	if runRes.Snapshot.Status != scanmodel.StatusComplete {
		t.Fatalf("status = %q, want complete", runRes.Snapshot.Status)
	}
	if runRes.Skipped.MountBoundaries != 2 {
		t.Fatalf("Skipped.MountBoundaries = %d, want 2", runRes.Skipped.MountBoundaries)
	}
	if runRes.Snapshot.Aggregate.Files != 1 || runRes.Snapshot.Aggregate.Directories != 1 {
		t.Fatalf("aggregate = %+v, want files=1 dirs=1", runRes.Snapshot.Aggregate)
	}
	runByRel := entryByRelativePath(t, root, runEntries)
	for _, forbidden := range []string{"bind_dir", "bind_dir/bind_secret.txt", "bind_file.txt"} {
		if _, leaked := runByRel[forbidden]; leaked {
			t.Fatalf("same-device bind mount entry %q leaked into scan.Run", forbidden)
		}
	}
	assertNoFDsUnder(t, root)
}
