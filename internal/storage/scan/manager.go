package scan

import (
	"sync"

	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

// Manager enforces the one-active-scan invariant across scan sessions. It
// replaces its current session only after the previous one is terminal.
type Manager struct {
	mu      sync.Mutex
	current *Coordinator
}

// NewManager creates an empty single-active-scan manager.
func NewManager() *Manager {
	return &Manager{}
}

// Start creates and starts a scan unless another scan is active or the current
// scan ID would be reused.
func (m *Manager) Start(cfg Config) (*Coordinator, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil {
		current := m.current.Snapshot()
		if !current.Status.Terminal() {
			return nil, ErrScanActive
		}
		if current.ScanID == cfg.ScanID {
			return nil, ErrScanIDInUse
		}
	}
	c, err := NewCoordinator(cfg)
	if err != nil {
		return nil, err
	}
	if _, err := c.Start(); err != nil {
		return nil, err
	}
	m.current = c
	return c, nil
}

// Snapshot returns the current scan snapshot for scanID.
func (m *Manager) Snapshot(scanID string) (scanmodel.Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil {
		return scanmodel.Snapshot{}, ErrScanNotFound
	}
	snapshot := m.current.Snapshot()
	if snapshot.ScanID != scanID {
		return scanmodel.Snapshot{}, ErrScanNotFound
	}
	return snapshot, nil
}

// Cancel requests cooperative cancellation for the current scan ID.
func (m *Manager) Cancel(scanID string) (scanmodel.Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil {
		return scanmodel.Snapshot{}, ErrScanNotFound
	}
	if m.current.Snapshot().ScanID != scanID {
		return scanmodel.Snapshot{}, ErrScanNotFound
	}
	return m.current.RequestCancel(), nil
}
