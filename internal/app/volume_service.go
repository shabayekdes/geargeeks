package app

import (
	"context"
	"errors"
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/volume"
)

const defaultVolumeDiscoveryTimeout = 5 * time.Second

var (
	// ErrVolumeDiscoveryFailed is the sanitized RPC error returned when
	// read-only volume enumeration fails unexpectedly.
	ErrVolumeDiscoveryFailed = errors.New("app: unable to discover storage volumes")

	// ErrVolumeDiscoveryTimedOut indicates bounded volume discovery exceeded
	// its internal timeout.
	ErrVolumeDiscoveryTimedOut = errors.New("app: volume discovery timed out")

	// ErrVolumeDiscoveryUnsupported indicates required Linux mount safety
	// primitives were unavailable.
	ErrVolumeDiscoveryUnsupported = errors.New("app: volume discovery requires supported Linux mount-identity primitives")
)

// VolumeService exposes ONLY the read-only desktop volume-discovery RPC
// method. It is stateless, independent of ScanService and ScanLifecycle, and
// never exposes lifecycle or mutation APIs.
type VolumeService struct {
	source  volume.Source
	timeout time.Duration
	nowFn   func() time.Time
}

// NewVolumeServiceWithSource constructs a VolumeService backed by src.
func NewVolumeServiceWithSource(src volume.Source) *VolumeService {
	if src == nil {
		panic("app: nil volume source")
	}
	return &VolumeService{
		source:  src,
		timeout: defaultVolumeDiscoveryTimeout,
		nowFn:   time.Now,
	}
}

// ListVolumes performs an on-demand, bounded, read-only volume discovery pass
// and returns the authoritative point-in-time Storage Overview DTO.
func (v *VolumeService) ListVolumes() (contracts.VolumeOverview, error) {
	timeout := v.timeout
	if timeout <= 0 {
		timeout = defaultVolumeDiscoveryTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	overview, err := volume.Discover(ctx, v.source, v.nowFn)
	if err != nil {
		return contracts.VolumeOverview{}, sanitizeVolumeError(err)
	}
	dto, err := MapVolumeOverview(overview)
	if err != nil {
		return contracts.VolumeOverview{}, err
	}
	return dto, nil
}

func sanitizeVolumeError(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return ErrVolumeDiscoveryTimedOut
	case errors.Is(err, fsmeta.ErrUnsupportedCapability):
		return ErrVolumeDiscoveryUnsupported
	default:
		return ErrVolumeDiscoveryFailed
	}
}
