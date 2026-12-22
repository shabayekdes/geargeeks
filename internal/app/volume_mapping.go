package app

import (
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/volume"
)

// MapVolumeOverview maps a domain volume overview into its Wails-facing DTO
// while enforcing JavaScript MAX_SAFE_INTEGER bounds on every wire integer and
// ensuring non-nil slice output.
func MapVolumeOverview(overview volume.Overview) (contracts.VolumeOverview, error) {
	if err := checkSafe("HiddenPseudoCount", overview.HiddenPseudoCount); err != nil {
		return contracts.VolumeOverview{}, err
	}
	if err := checkSafe("HiddenSystemCount", overview.HiddenSystemCount); err != nil {
		return contracts.VolumeOverview{}, err
	}
	if err := checkSafe("HiddenNetworkCount", overview.HiddenNetworkCount); err != nil {
		return contracts.VolumeOverview{}, err
	}

	volumes := make([]contracts.VolumeInfo, 0, len(overview.Volumes))
	for _, v := range overview.Volumes {
		if err := checkVolumeSafety(v); err != nil {
			return contracts.VolumeOverview{}, err
		}
		volumes = append(volumes, contracts.VolumeInfo{
			ID:                v.ID,
			DisplayName:       v.DisplayName,
			DeviceName:        v.DeviceName,
			MountPoint:        v.MountPoint,
			FilesystemType:    v.FilesystemType,
			SupportStatus:     string(v.SupportStatus),
			SupportReason:     v.SupportReason,
			AccessMode:        string(v.AccessMode),
			Removable:         string(v.Removable),
			IsAlias:           v.IsAlias,
			PrimaryMountPoint: v.PrimaryMountPoint,
			Accessible:        v.Accessible,
			UnavailableReason: v.UnavailableReason,
			Capacity: contracts.VolumeCapacity{
				Available:      v.Capacity.Available,
				TotalBytes:     v.Capacity.TotalBytes,
				UsedBytes:      v.Capacity.UsedBytes,
				AvailableBytes: v.Capacity.AvailableBytes,
				ReservedBytes:  v.Capacity.ReservedBytes,
			},
			Inodes: contracts.VolumeInodes{
				Available: v.Inodes.Available,
				Total:     v.Inodes.Total,
				Used:      v.Inodes.Used,
				Free:      v.Inodes.Free,
			},
		})
	}

	collectedAt := ""
	if !overview.CollectedAt.IsZero() {
		collectedAt = overview.CollectedAt.UTC().Format(time.RFC3339)
	}

	return contracts.VolumeOverview{
		CollectedAt:        collectedAt,
		Volumes:            volumes,
		HiddenPseudoCount:  overview.HiddenPseudoCount,
		HiddenSystemCount:  overview.HiddenSystemCount,
		HiddenNetworkCount: overview.HiddenNetworkCount,
		Truncated:          overview.Truncated,
	}, nil
}

func checkVolumeSafety(v volume.Info) error {
	checks := []struct {
		name  string
		value uint64
	}{
		{"Capacity.TotalBytes", v.Capacity.TotalBytes},
		{"Capacity.UsedBytes", v.Capacity.UsedBytes},
		{"Capacity.AvailableBytes", v.Capacity.AvailableBytes},
		{"Capacity.ReservedBytes", v.Capacity.ReservedBytes},
		{"Inodes.Total", v.Inodes.Total},
		{"Inodes.Used", v.Inodes.Used},
		{"Inodes.Free", v.Inodes.Free},
	}
	for _, check := range checks {
		if err := checkSafe(check.name, check.value); err != nil {
			return err
		}
	}
	return nil
}
