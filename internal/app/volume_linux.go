//go:build linux && amd64

package app

import "github.com/shabayekdes/geargeeks/internal/platform/linuxfs"

// NewLinuxVolumeService wires the production Linux read-only volume discovery
// adapter into the dedicated Wails-bound VolumeService.
func NewLinuxVolumeService() *VolumeService {
	return NewVolumeServiceWithSource(linuxfs.NewVolumeSource())
}
