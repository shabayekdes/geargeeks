//go:build linux && amd64

package app

import "github.com/shabayekdes/geargeeks/internal/platform/linuxfs"

// NewLinuxScanApp wires the production Linux read-only metadata adapter into
// the composition root and returns separated RPC and lifecycle handles.
func NewLinuxScanApp() (*ScanService, *ScanLifecycle) {
	return NewScanAppWithSource(linuxfs.NewSource())
}
