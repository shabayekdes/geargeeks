package app

import (
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/shabayekdes/geargeeks/internal/contracts"
)

func mustIntent(t *testing.T, operationID, previewID string) contracts.AuditIntent {
	t.Helper()
	return contracts.AuditIntent{
		OperationID:      operationID,
		PreviewID:        previewID,
		StartedAt:        time.Now().UTC().Format(time.RFC3339),
		Status:           contracts.AuditStatusInProgress,
		ProviderVersions: []string{"npm-cache/1.0.0"},
		PolicyVersion:    "policy-v1",
	}
}

func mustRecord(t *testing.T, operationID string, status contracts.AuditStatus) contracts.AuditRecord {
	t.Helper()
	return contracts.AuditRecord{
		OperationID:         operationID,
		PreviewID:           "preview-" + operationID,
		StartedAt:           time.Now().UTC().Format(time.RFC3339),
		FinishedAt:          time.Now().UTC().Format(time.RFC3339),
		Status:              status,
		ItemOutcomes:        nil,
		EstimatedBytes:      1024,
		MeasuredBytes:       512,
		RecoveryDisposition: "trash",
		ElevationUsed:       false,
		ConfirmationRef:     "ref-" + operationID,
		PolicyVersion:       "policy-v1",
	}
}

func TestFakeAuditStoreRecordIntentSucceeds(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	intent := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent); err != nil {
		t.Fatalf("RecordIntent = %v, want nil", err)
	}
	got, ok, err := store.GetIntent("op-1")
	if err != nil {
		t.Fatalf("GetIntent = %v, want nil", err)
	}
	if !ok {
		t.Fatal("GetIntent = false, want true")
	}
	if got.OperationID != "op-1" || got.PreviewID != "preview-1" {
		t.Fatalf("GetIntent = %+v, want operation op-1", got)
	}
}

func TestFakeAuditStoreRecordIntentFailClosedWhenUntrusted(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	store.Corrupt()
	intent := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent); err != contracts.ErrAuditUnavailable {
		t.Fatalf("RecordIntent = %v, want ErrAuditUnavailable", err)
	}
	// No intent may be recorded while untrusted.
	if _, _, err := store.GetIntent("op-1"); !errors.Is(err, ErrIntentNotFound) && err != nil {
		t.Fatalf("GetIntent = %v, want ErrIntentNotFound", err)
	}
	_, ok, _ := store.GetIntent("op-1")
	if ok {
		t.Fatal("GetIntent = true, want false (fail closed)")
	}
}

func TestFakeAuditStoreRecordIntentFailsWhenClosed(t *testing.T) {
	store := NewFakeAuditStore()
	if err := store.Close(); err != nil {
		t.Fatalf("Close = %v, want nil", err)
	}
	intent := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent); err != ErrAuditStoreClosed {
		t.Fatalf("RecordIntent = %v, want ErrAuditStoreClosed", err)
	}
}

func TestFakeAuditStoreRecordIntentRejectsNonInProgress(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	intent := mustIntent(t, "op-1", "preview-1")
	intent.Status = contracts.AuditStatusCompleted
	if err := store.RecordIntent(intent); err == nil {
		t.Fatal("RecordIntent = nil, want error (status must be in_progress)")
	}
}

func TestFakeAuditStoreRecordIntentRejectsDuplicate(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	intent := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent); err != nil {
		t.Fatalf("first RecordIntent = %v, want nil", err)
	}
	if err := store.RecordIntent(intent); err == nil {
		t.Fatal("second RecordIntent = nil, want error (duplicate)")
	}
}

func TestFakeAuditStoreRecordOutcomeRequiresIntent(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	record := mustRecord(t, "op-missing", contracts.AuditStatusCompleted)
	if err := store.RecordOutcome(record); err != ErrIntentNotFound {
		t.Fatalf("RecordOutcome = %v, want ErrIntentNotFound", err)
	}
}

func TestFakeAuditStoreRecordOutcomeSucceeds(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	intent := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent); err != nil {
		t.Fatalf("RecordIntent = %v, want nil", err)
	}
	record := mustRecord(t, "op-1", contracts.AuditStatusCompleted)
	if err := store.RecordOutcome(record); err != nil {
		t.Fatalf("RecordOutcome = %v, want nil", err)
	}
	// Intent consumed; GetIntent now reports not found.
	if _, ok, _ := store.GetIntent("op-1"); ok {
		t.Fatal("GetIntent = true, want false (intent consumed by terminal outcome)")
	}
	// History contains the record.
	history, err := store.ListHistory()
	if err != nil {
		t.Fatalf("ListHistory = %v, want nil", err)
	}
	if len(history) != 1 || history[0].OperationID != "op-1" {
		t.Fatalf("ListHistory = %+v, want one record op-1", history)
	}
	if history[0].Status != contracts.AuditStatusCompleted {
		t.Fatalf("status = %q, want completed", history[0].Status)
	}
}

func TestFakeAuditStoreRecordOutcomeRejectsNonTerminal(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	intent := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent); err != nil {
		t.Fatalf("RecordIntent = %v, want nil", err)
	}
	record := mustRecord(t, "op-1", contracts.AuditStatusInProgress)
	if err := store.RecordOutcome(record); err == nil {
		t.Fatal("RecordOutcome = nil, want error (status must be terminal)")
	}
}

func TestFakeAuditStoreRecordOutcomeRejectsAlreadyTerminal(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	intent := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent); err != nil {
		t.Fatalf("RecordIntent = %v, want nil", err)
	}
	record := mustRecord(t, "op-1", contracts.AuditStatusCompleted)
	if err := store.RecordOutcome(record); err != nil {
		t.Fatalf("first RecordOutcome = %v, want nil", err)
	}
	record2 := mustRecord(t, "op-1", contracts.AuditStatusFailed)
	if err := store.RecordOutcome(record2); err != ErrIntentAlreadyTerminal {
		t.Fatalf("second RecordOutcome = %v, want ErrIntentAlreadyTerminal", err)
	}
}

func TestFakeAuditStoreRecordOutcomeFailClosedWhenUntrusted(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	intent := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent); err != nil {
		t.Fatalf("RecordIntent = %v, want nil", err)
	}
	store.Corrupt()
	record := mustRecord(t, "op-1", contracts.AuditStatusCompleted)
	if err := store.RecordOutcome(record); err != contracts.ErrAuditUnavailable {
		t.Fatalf("RecordOutcome = %v, want ErrAuditUnavailable", err)
	}
}

func TestFakeAuditStoreIsTrustedFailClosed(t *testing.T) {
	store := NewFakeAuditStore()
	if err := store.IsTrusted(); err != nil {
		t.Fatalf("IsTrusted = %v, want nil (trusted)", err)
	}
	store.Corrupt()
	if err := store.IsTrusted(); err != contracts.ErrAuditUnavailable {
		t.Fatalf("IsTrusted = %v, want ErrAuditUnavailable (corrupt)", err)
	}
	store.Close()
	if err := store.IsTrusted(); err != ErrAuditStoreClosed {
		t.Fatalf("IsTrusted = %v, want ErrAuditStoreClosed (closed)", err)
	}
}

func TestFakeAuditStoreListIntentsOrphans(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	i1 := mustIntent(t, "op-1", "preview-1")
	i2 := mustIntent(t, "op-2", "preview-2")
	if err := store.RecordIntent(i1); err != nil {
		t.Fatalf("RecordIntent op-1 = %v, want nil", err)
	}
	if err := store.RecordIntent(i2); err != nil {
		t.Fatalf("RecordIntent op-2 = %v, want nil", err)
	}
	// op-1 gets a terminal outcome; op-2 remains an orphan.
	rec1 := mustRecord(t, "op-1", contracts.AuditStatusCompleted)
	if err := store.RecordOutcome(rec1); err != nil {
		t.Fatalf("RecordOutcome op-1 = %v, want nil", err)
	}
	intents, err := store.ListIntents()
	if err != nil {
		t.Fatalf("ListIntents = %v, want nil", err)
	}
	if len(intents) != 1 || intents[0].OperationID != "op-2" {
		t.Fatalf("ListIntents = %+v, want single orphan op-2", intents)
	}
}

func TestFakeAuditStoreListHistoryNewestFirst(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	base := time.Now().UTC()
	intent1 := mustIntent(t, "op-1", "preview-1")
	intent1.StartedAt = base.Add(-2 * time.Minute).Format(time.RFC3339)
	intent2 := mustIntent(t, "op-2", "preview-2")
	intent2.StartedAt = base.Add(-1 * time.Minute).Format(time.RFC3339)
	for _, intent := range []contracts.AuditIntent{intent1, intent2} {
		if err := store.RecordIntent(intent); err != nil {
			t.Fatalf("RecordIntent = %v, want nil", err)
		}
	}
	rec1 := mustRecord(t, "op-1", contracts.AuditStatusCompleted)
	rec1.StartedAt = intent1.StartedAt
	rec1.FinishedAt = base.Add(-2 * time.Minute).Format(time.RFC3339)
	rec2 := mustRecord(t, "op-2", contracts.AuditStatusPartial)
	rec2.StartedAt = intent2.StartedAt
	rec2.FinishedAt = base.Add(-1 * time.Minute).Format(time.RFC3339)
	if err := store.RecordOutcome(rec1); err != nil {
		t.Fatalf("RecordOutcome op-1 = %v, want nil", err)
	}
	if err := store.RecordOutcome(rec2); err != nil {
		t.Fatalf("RecordOutcome op-2 = %v, want nil", err)
	}
	history, err := store.ListHistory()
	if err != nil {
		t.Fatalf("ListHistory = %v, want nil", err)
	}
	if len(history) != 2 {
		t.Fatalf("ListHistory = %d records, want 2", len(history))
	}
	if history[0].OperationID != "op-2" || history[1].OperationID != "op-1" {
		t.Fatalf("ListHistory order = %+v, want newest-first (op-2 then op-1)", history)
	}
}

func TestFakeAuditStoreHashChainLinksRecords(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	for i := 1; i <= 3; i++ {
		intent := mustIntent(t, "op-"+string(rune('0'+i)), "preview-"+string(rune('0'+i)))
		if err := store.RecordIntent(intent); err != nil {
			t.Fatalf("RecordIntent op-%d = %v, want nil", i, err)
		}
		rec := mustRecord(t, "op-"+string(rune('0'+i)), contracts.AuditStatusCompleted)
		if err := store.RecordOutcome(rec); err != nil {
			t.Fatalf("RecordOutcome op-%d = %v, want nil", i, err)
		}
	}
	history, err := store.ListHistory()
	if err != nil {
		t.Fatalf("ListHistory = %v, want nil", err)
	}
	// Newest first: op-3, op-2, op-1. Each record's PreviousHash should link to
	// the previously-written record's RecordHash.
	writtenOrder := []string{"op-1", "op-2", "op-3"}
	var prevHash string
	for i, op := range writtenOrder {
		var rec contracts.AuditRecord
		for _, h := range history {
			if h.OperationID == op {
				rec = h
				break
			}
		}
		if rec.RecordHash == "" {
			t.Fatalf("record %s has empty RecordHash", op)
		}
		if i == 0 {
			if rec.PreviousHash != "" {
				t.Fatalf("first record PreviousHash = %q, want empty", rec.PreviousHash)
			}
		} else {
			if rec.PreviousHash != prevHash {
				t.Fatalf("record %s PreviousHash = %q, want %q (hash chain broken)", op, rec.PreviousHash, prevHash)
			}
		}
		prevHash = rec.RecordHash
	}
}

func TestReconcileOrphansMarksInterrupted(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	// op-1: intent + outcome (not an orphan).
	intent1 := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent1); err != nil {
		t.Fatalf("RecordIntent op-1 = %v, want nil", err)
	}
	if err := store.RecordOutcome(mustRecord(t, "op-1", contracts.AuditStatusCompleted)); err != nil {
		t.Fatalf("RecordOutcome op-1 = %v, want nil", err)
	}
	// op-2: intent only (orphan).
	intent2 := mustIntent(t, "op-2", "preview-2")
	if err := store.RecordIntent(intent2); err != nil {
		t.Fatalf("RecordIntent op-2 = %v, want nil", err)
	}
	if err := ReconcileOrphans(store); err != nil {
		t.Fatalf("ReconcileOrphans = %v, want nil", err)
	}
	// op-2 should now have an Interrupted terminal record.
	history, err := store.ListHistory()
	if err != nil {
		t.Fatalf("ListHistory = %v, want nil", err)
	}
	var op2 *contracts.AuditRecord
	for i := range history {
		if history[i].OperationID == "op-2" {
			r := history[i]
			op2 = &r
		}
	}
	if op2 == nil {
		t.Fatal("no Interrupted record for orphan op-2")
	}
	if op2.Status != contracts.AuditStatusInterrupted {
		t.Fatalf("op-2 status = %q, want interrupted", op2.Status)
	}
	// op-1 completed record unaffected.
	var op1 *contracts.AuditRecord
	for i := range history {
		if history[i].OperationID == "op-1" {
			r := history[i]
			op1 = &r
		}
	}
	if op1.Status != contracts.AuditStatusCompleted {
		t.Fatalf("op-1 status = %q, want completed", op1.Status)
	}
}

func TestReconcileOrphansIdempotent(t *testing.T) {
	store := NewFakeAuditStore()
	defer store.Close()
	intent := mustIntent(t, "op-1", "preview-1")
	if err := store.RecordIntent(intent); err != nil {
		t.Fatalf("RecordIntent = %v, want nil", err)
	}
	if err := ReconcileOrphans(store); err != nil {
		t.Fatalf("first ReconcileOrphans = %v, want nil", err)
	}
	if err := ReconcileOrphans(store); err != nil {
		t.Fatalf("second ReconcileOrphans = %v, want nil (idempotent)", err)
	}
	history, err := store.ListHistory()
	if err != nil {
		t.Fatalf("ListHistory = %v, want nil", err)
	}
	var interrupted int
	for i := range history {
		if history[i].Status == contracts.AuditStatusInterrupted {
			interrupted++
		}
	}
	if interrupted != 1 {
		t.Fatalf("interrupted records = %d, want 1 (idempotent)", interrupted)
	}
}

func TestAuditStatusTerminal(t *testing.T) {
	cases := []struct {
		status contracts.AuditStatus
		want   bool
	}{
		{contracts.AuditStatusInProgress, false},
		{contracts.AuditStatusCompleted, true},
		{contracts.AuditStatusPartial, true},
		{contracts.AuditStatusFailed, true},
		{contracts.AuditStatusCancelled, true},
		{contracts.AuditStatusInterrupted, true},
	}
	for _, c := range cases {
		if got := c.status.IsTerminal(); got != c.want {
			t.Fatalf("%s.IsTerminal() = %v, want %v", c.status, got, c.want)
		}
	}
}

func TestCleanupTierIsExecutable(t *testing.T) {
	if !contracts.Tier1KnownSafeCache.IsExecutable() {
		t.Fatal("Tier1 should be executable")
	}
	if !contracts.Tier2ReviewRequired.IsExecutable() {
		t.Fatal("Tier2 should be executable")
	}
	if contracts.Tier3Protected.IsExecutable() {
		t.Fatal("Tier3 should not be executable")
	}
	if contracts.UnknownClassification.IsExecutable() {
		t.Fatal("Unknown should not be executable")
	}
}

func TestSortStable(t *testing.T) {
	// Sanity: sort.Slice used in fake store is deterministic.
	intents := []contracts.AuditIntent{
		{StartedAt: "b"},
		{StartedAt: "a"},
		{StartedAt: "c"},
	}
	sort.Slice(intents, func(i, j int) bool {
		return intents[i].StartedAt < intents[j].StartedAt
	})
	want := []string{"a", "b", "c"}
	for i := range intents {
		if intents[i].StartedAt != want[i] {
			t.Fatalf("sort = %v, want %v", intents, want)
		}
	}
}
