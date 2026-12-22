package app

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

type fakeVolumeSource struct {
	fn func(ctx context.Context) (fsmeta.MountSnapshot, error)
}

func (f fakeVolumeSource) ListMounts(ctx context.Context) (fsmeta.MountSnapshot, error) {
	return f.fn(ctx)
}

func TestVolumeServiceExportsOnlyApprovedRPCMethods(t *testing.T) {
	typ := reflect.TypeOf(&VolumeService{})
	var exported []string
	for i := 0; i < typ.NumMethod(); i++ {
		exported = append(exported, typ.Method(i).Name)
	}
	sort.Strings(exported)
	want := []string{"ListVolumes"}
	if !reflect.DeepEqual(exported, want) {
		t.Fatalf("VolumeService exported methods = %v, want %v", exported, want)
	}
}

func TestVolumeServiceListVolumesNormalAndSanitizedErrors(t *testing.T) {
	fixedNow := time.Date(2026, 12, 22, 16, 0, 0, 0, time.UTC)
	svc := NewVolumeServiceWithSource(fakeVolumeSource{
		fn: func(_ context.Context) (fsmeta.MountSnapshot, error) {
			return fsmeta.MountSnapshot{
				Entries: []fsmeta.MountObservation{
					{
						MountID:          28,
						VerifiedMount:    fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: 777},
						DeviceMajor:      259,
						DeviceMinor:      2,
						FSRoot:           "/",
						MountPoint:       "/",
						FilesystemType:   "ext4",
						SourceKind:       fsmeta.MountSourceBlock,
						SourceDeviceName: "nvme0n1p2",
						MountOptionsRO:   fsmeta.TriStateNo,
						SuperOptionsRO:   fsmeta.TriStateNo,
						Removable:        fsmeta.TriStateNo,
						Accessible:       true,
						Stats: fsmeta.FilesystemStats{
							Available:       true,
							BlockSize:       4096,
							TotalBlocks:     2000,
							FreeBlocks:      800,
							AvailBlocks:     700,
							InodesAvailable: true,
							InodesTotal:     10000,
							InodesFree:      9000,
							ReadOnlyFlag:    fsmeta.TriStateNo,
						},
					},
					{
						MountID:        29,
						MountPoint:     "/proc",
						FilesystemType: "proc",
						SourceKind:     fsmeta.MountSourcePseudo,
					},
				},
			}, nil
		},
	})
	svc.nowFn = func() time.Time { return fixedNow }

	ov, err := svc.ListVolumes()
	if err != nil {
		t.Fatalf("ListVolumes error: %v", err)
	}
	if ov.CollectedAt != "2026-12-22T16:00:00Z" {
		t.Fatalf("CollectedAt = %q, want 2026-12-22T16:00:00Z", ov.CollectedAt)
	}
	if ov.HiddenPseudoCount != 1 || len(ov.Volumes) != 1 {
		t.Fatalf("unexpected overview counts: %+v", ov)
	}
	if ov.Volumes[0].SupportStatus != "supported" || ov.Volumes[0].Capacity.ReservedBytes != 100*4096 {
		t.Fatalf("unexpected volume DTO: %+v", ov.Volumes[0])
	}

	// Raw error string must be sanitized and never leaked verbatim.
	errSvc := NewVolumeServiceWithSource(fakeVolumeSource{
		fn: func(_ context.Context) (fsmeta.MountSnapshot, error) {
			return fsmeta.MountSnapshot{}, errors.New("raw kernel detail /secret/path")
		},
	})
	_, err = errSvc.ListVolumes()
	if !errors.Is(err, ErrVolumeDiscoveryFailed) {
		t.Fatalf("err = %v, want ErrVolumeDiscoveryFailed", err)
	}

	// Unsupported capability maps cleanly.
	unsupSvc := NewVolumeServiceWithSource(fakeVolumeSource{
		fn: func(_ context.Context) (fsmeta.MountSnapshot, error) {
			return fsmeta.MountSnapshot{}, fsmeta.ErrUnsupportedCapability
		},
	})
	_, err = unsupSvc.ListVolumes()
	if !errors.Is(err, ErrVolumeDiscoveryUnsupported) {
		t.Fatalf("err = %v, want ErrVolumeDiscoveryUnsupported", err)
	}
}

func TestVolumeServiceListVolumesRejectsUnsafeIntegers(t *testing.T) {
	svc := NewVolumeServiceWithSource(fakeVolumeSource{
		fn: func(_ context.Context) (fsmeta.MountSnapshot, error) {
			return fsmeta.MountSnapshot{
				Entries: []fsmeta.MountObservation{
					{
						MountID:        1,
						DeviceMajor:    8,
						DeviceMinor:    1,
						FSRoot:         "/",
						MountPoint:     "/mnt/huge",
						FilesystemType: "ext4",
						SourceKind:     fsmeta.MountSourceBlock,
						Accessible:     true,
						Stats: fsmeta.FilesystemStats{
							Available:   true,
							BlockSize:   1,
							TotalBlocks: contracts.MaxSafeInteger + 1,
							FreeBlocks:  0,
							AvailBlocks: 0,
						},
					},
				},
			}, nil
		},
	})

	_, err := svc.ListVolumes()
	if !errors.Is(err, ErrUnsafeInteger) {
		t.Fatalf("err = %v, want ErrUnsafeInteger", err)
	}
}

func TestVolumeServiceListVolumesTimeout(t *testing.T) {
	svc := NewVolumeServiceWithSource(fakeVolumeSource{
		fn: func(ctx context.Context) (fsmeta.MountSnapshot, error) {
			<-ctx.Done()
			return fsmeta.MountSnapshot{}, ctx.Err()
		},
	})
	svc.timeout = 20 * time.Millisecond

	_, err := svc.ListVolumes()
	if !errors.Is(err, ErrVolumeDiscoveryTimedOut) {
		t.Fatalf("err = %v, want ErrVolumeDiscoveryTimedOut", err)
	}
}

func TestLinuxVolumeServiceRealDiscoveryAndDecoupledScanValidation(t *testing.T) {
	volSvc := NewLinuxVolumeService()
	ov, err := volSvc.ListVolumes()
	if err != nil {
		t.Fatalf("real ListVolumes failed: %v", err)
	}
	if ov.CollectedAt == "" {
		t.Fatal("CollectedAt must be populated")
	}
	if ov.Volumes == nil {
		t.Fatal("Volumes slice must be non-nil")
	}
	foundRoot := false
	for _, v := range ov.Volumes {
		if v.MountPoint == "/" {
			foundRoot = true
			if !v.Accessible || !v.Capacity.Available || v.Capacity.TotalBytes == 0 {
				t.Fatalf("root volume stats invalid: %+v", v)
			}
		}
	}
	if !foundRoot {
		t.Fatalf("expected root volume '/' in live overview: %+v", ov.Volumes)
	}

	// Verify discovery and scan startup remain strictly decoupled:
	// passing a disappeared/non-existent mount path to StartScan still fails
	// closed via linuxfs.OpenRoot without leaking resources.
	scanSvc, lifecycle := NewLinuxScanApp()
	emitter := newRecordingEmitter()
	lifecycle.SetEventEmitter(emitter)

	vanishedPath := filepath.Join(t.TempDir(), "vanished-mount")
	initial, err := scanSvc.StartScan(vanishedPath)
	if err != nil {
		t.Fatalf("StartScan unexpected immediate error: %v", err)
	}
	term := emitter.waitTerminal(t)
	if term.Snapshot.ScanID != initial.ScanID || term.Snapshot.Status != string(scanmodel.StatusFailed) {
		t.Fatalf("expected failed terminal status for vanished mount, got %+v", term.Snapshot)
	}
	if err := lifecycle.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown error: %v", err)
	}
}
