package app

import (
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/shabayekdes/geargeeks/internal/contracts"
)

// ErrAuditStoreClosed is returned when operations are attempted on a closed store.
var ErrAuditStoreClosed = errors.New("app: audit store is closed")

// ErrIntentNotFound is returned when no durable intent exists for an operation.
var ErrIntentNotFound = errors.New("app: no durable audit intent for operation")

// ErrIntentAlreadyTerminal is returned when an outcome is recorded for an
// operation that already has a terminal audit record.
var ErrIntentAlreadyTerminal = errors.New("app: audit intent already terminal")

// AuditSchemaDDL is the SQL schema for the durable audit store.
//
// Target engine: SQLite with WAL journal mode and synchronous FULL (per D-12).
// The schema is expressed here as a DDL constant so it can be reviewed,
// versioned, and applied once the SQLite driver dependency decision (pending;
// no new dependencies in Phase 5A) is approved.
//
// Design notes (D-12):
//   - audit_intents holds pre-execution intent; a row MUST be durably written
//     before any destructive operation begins.
//   - audit_records holds the append-only terminal outcome. Each record chains
//     to the previous record's hash (tamper-evident hash chain).
//   - Records contain NO file paths, filenames, credentials, tokens, or
//     confirmation secrets (P-12, D-12).
//   - Item outcomes are stored as JSON; they carry item references (not paths),
//     outcomes, and measured bytes.
//
// This DDL is not yet wired to a storage engine. The fake implementation below
// exercises the same state machine; the SQLite wiring and driver are deferred
// to Phase 5H pending the dependency decision.
const AuditSchemaDDL = `-- GearGeeks durable cleanup audit schema (SQLite WAL, synchronous FULL).
-- D-12: audit intent must be durably stored before the first mutation.
-- D-12: latest 100 operations retained; older may be pruned with hash chain checkpoint.

CREATE TABLE IF NOT EXISTS audit_intents (
    operation_id      TEXT PRIMARY KEY,
    preview_id        TEXT NOT NULL,
    started_at        TEXT NOT NULL,
    status            TEXT NOT NULL CHECK(status = 'in_progress'),
    provider_versions TEXT NOT NULL, -- JSON array
    policy_version    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_records (
    operation_id        TEXT PRIMARY KEY,
    preview_id          TEXT NOT NULL,
    started_at          TEXT NOT NULL,
    finished_at         TEXT NOT NULL,
    status              TEXT NOT NULL CHECK(status IN ('completed','partial','failed','cancelled','interrupted')),
    item_outcomes       TEXT NOT NULL, -- JSON array of AuditItemOutcome
    estimated_bytes     INTEGER NOT NULL,
    measured_bytes      INTEGER,
    recovery_disposition TEXT,
    elevation_used      INTEGER NOT NULL DEFAULT 0,
    confirmation_ref    TEXT NOT NULL, -- non-reversible operation reference, never the raw token
    policy_version      TEXT NOT NULL,
    previous_hash       TEXT,          -- hash of the previous audit record (hash chain)
    record_hash         TEXT NOT NULL  -- hash of this record (tamper-evident)
);

CREATE INDEX IF NOT EXISTS idx_audit_records_preview ON audit_records(preview_id);
CREATE INDEX IF NOT EXISTS idx_audit_records_status ON audit_records(status);
CREATE INDEX IF NOT EXISTS idx_audit_records_started ON audit_records(started_at);
`

// AuditStore is the durable append-only audit foundation. It is the single
// owner of cleanup audit intent and outcome persistence. The real SQLite
// implementation is deferred to Phase 5H; this package ships with a fake,
// in-memory implementation that exercises the identical state machine.
type AuditStore interface {
	// RecordIntent durably persists pre-execution intent before any mutation.
	// Returns ErrAuditUnavailable if the intent cannot be durably stored
	// (fail closed: no destructive operation may begin).
	RecordIntent(intent contracts.AuditIntent) error
	// RecordOutcome durably persists the terminal outcome of an operation.
	// Fails with ErrIntentNotFound if no intent exists, or
	// ErrIntentAlreadyTerminal if the operation is already terminal.
	RecordOutcome(record contracts.AuditRecord) error
	// GetIntent retrieves a previously recorded intent.
	GetIntent(operationID string) (contracts.AuditIntent, bool, error)
	// ListIntents returns all recorded, not-yet-terminal intents (orphans).
	ListIntents() ([]contracts.AuditIntent, error)
	// ListHistory returns append-only audit history, newest first.
	ListHistory() ([]contracts.AuditRecord, error)
	// IsTrusted reports whether the audit store is trustworthy. A corrupt,
	// tampered, or unavailable store returns an error (fail closed).
	IsTrusted() error
	// Close releases store resources. No further operations are permitted.
	Close() error
}

// fakeAuditStore is the in-memory audit foundation. It enforces the D-12 state
// machine: exactly one intent per operation, intent-before-outcome, single
// terminal transition, and fail-closed on untrusted state.
type fakeAuditStore struct {
	mu        sync.RWMutex
	closed    bool
	intents   map[string]contracts.AuditIntent
	completed map[string]bool         // operations with a terminal outcome (prevents replay)
	records   []contracts.AuditRecord // append-only, newest-first after sort
	byOp      map[string]*contracts.AuditRecord
	trusted   bool
	lastHash  string // hash chain head
}

// NewFakeAuditStore returns an in-memory audit store for tests and for the
// non-destructive Phase 5A foundation. It is NOT crash-durable; durability
// requires the SQLite WAL implementation (Phase 5H).
func NewFakeAuditStore() *fakeAuditStore {
	return &fakeAuditStore{
		intents:   make(map[string]contracts.AuditIntent),
		completed: make(map[string]bool),
		byOp:      make(map[string]*contracts.AuditRecord),
		trusted:   true,
	}
}

// RecordIntent persists pre-execution intent. Fail closed: if the store is not
// trusted or closed, the intent is not recorded and an error is returned.
func (s *fakeAuditStore) RecordIntent(intent contracts.AuditIntent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrAuditStoreClosed
	}
	if !s.trusted {
		return contracts.ErrAuditUnavailable
	}
	if intent.Status != contracts.AuditStatusInProgress {
		return fmt.Errorf("app: intent status must be in_progress, got %q", intent.Status)
	}
	if _, exists := s.intents[intent.OperationID]; exists {
		return fmt.Errorf("app: intent already exists for operation %q", intent.OperationID)
	}
	s.intents[intent.OperationID] = intent
	return nil
}

// RecordOutcome persists a terminal outcome. It requires a prior intent and
// transitions the operation to a single terminal state.
func (s *fakeAuditStore) RecordOutcome(record contracts.AuditRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrAuditStoreClosed
	}
	if !s.trusted {
		return contracts.ErrAuditUnavailable
	}
	if !record.Status.IsTerminal() {
		return fmt.Errorf("app: outcome status must be terminal, got %q", record.Status)
	}
	if s.completed[record.OperationID] {
		return ErrIntentAlreadyTerminal
	}
	if _, ok := s.intents[record.OperationID]; !ok {
		return ErrIntentNotFound
	}
	// Hash chain: link to previous record's hash.
	record.PreviousHash = s.lastHash
	record.RecordHash = hashRecord(record, s.lastHash)
	s.lastHash = record.RecordHash

	// Copy to avoid aliasing the caller's slice.
	outcomes := make([]contracts.AuditItemOutcome, len(record.ItemOutcomes))
	copy(outcomes, record.ItemOutcomes)
	record.ItemOutcomes = outcomes

	stored := record
	s.byOp[record.OperationID] = &stored
	s.records = append(s.records, stored)
	sort.Slice(s.records, func(i, j int) bool {
		return s.records[i].StartedAt > s.records[j].StartedAt
	})
	// Intent is consumed and the operation is marked terminal to prevent replay.
	delete(s.intents, record.OperationID)
	s.completed[record.OperationID] = true
	return nil
}

// GetIntent retrieves a previously recorded intent.
func (s *fakeAuditStore) GetIntent(operationID string) (contracts.AuditIntent, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return contracts.AuditIntent{}, false, ErrAuditStoreClosed
	}
	intent, ok := s.intents[operationID]
	return intent, ok, nil
}

// ListIntents returns all recorded, not-yet-terminal intents (orphans).
func (s *fakeAuditStore) ListIntents() ([]contracts.AuditIntent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, ErrAuditStoreClosed
	}
	out := make([]contracts.AuditIntent, 0, len(s.intents))
	for _, intent := range s.intents {
		out = append(out, intent)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartedAt < out[j].StartedAt
	})
	return out, nil
}

// ListHistory returns append-only audit history, newest first.
func (s *fakeAuditStore) ListHistory() ([]contracts.AuditRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, ErrAuditStoreClosed
	}
	out := make([]contracts.AuditRecord, len(s.records))
	copy(out, s.records)
	return out, nil
}

// IsTrusted reports whether the audit store is trustworthy. Fail closed.
func (s *fakeAuditStore) IsTrusted() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrAuditStoreClosed
	}
	if !s.trusted {
		return contracts.ErrAuditUnavailable
	}
	return nil
}

// Close releases store resources.
func (s *fakeAuditStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}

// Corrupt simulates store corruption for fail-closed testing.
func (s *fakeAuditStore) Corrupt() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trusted = false
}

// RestoreTrust clears a simulated corruption.
func (s *fakeAuditStore) RestoreTrust() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trusted = true
}

func hashRecord(r contracts.AuditRecord, prevHash string) string {
	// Deterministic, non-cryptographic chain input for the fake store. The real
	// SQLite implementation (Phase 5H) uses a cryptographic hash.
	h := 0
	for _, c := range r.OperationID + r.PreviewID + r.StartedAt + r.FinishedAt +
		string(r.Status) + r.ConfirmationRef + r.PolicyVersion + prevHash {
		h = (h*31 + int(c)) & 0x7fffffff
	}
	return fmt.Sprintf("%08x", h)
}

// ReconcileOrphans marks durable intents without terminal outcomes as
// Interrupted. Per D-12, startup reconciliation reconciles orphaned In Progress
// records as Interrupted. Invoked by the application at startup.
func ReconcileOrphans(store AuditStore) error {
	intents, err := store.ListIntents()
	if err != nil {
		return err
	}
	for _, intent := range intents {
		record := contracts.AuditRecord{
			OperationID:         intent.OperationID,
			PreviewID:           intent.PreviewID,
			StartedAt:           intent.StartedAt,
			FinishedAt:          intent.StartedAt, // no completion occurred
			Status:              contracts.AuditStatusInterrupted,
			ItemOutcomes:        nil,
			EstimatedBytes:      0,
			RecoveryDisposition: "unknown",
			ElevationUsed:       false,
			ConfirmationRef:     "", // no confirmation was consumed
			PolicyVersion:       intent.PolicyVersion,
		}
		if err := store.RecordOutcome(record); err != nil &&
			!errors.Is(err, ErrIntentAlreadyTerminal) {
			return err
		}
	}
	return nil
}
