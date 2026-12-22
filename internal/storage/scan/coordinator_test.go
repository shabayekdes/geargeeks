package scan

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

type recordingSink struct {
	events []Event
	fail   func(Event) error
}

func (s *recordingSink) Emit(e Event) error {
	s.events = append(s.events, cloneEvent(e))
	if s.fail != nil {
		return s.fail(e)
	}
	return nil
}

func newTestCoordinator(t *testing.T, cfg Config) *Coordinator {
	t.Helper()
	if cfg.ScanID == "" {
		cfg.ScanID = "scan-1"
	}
	if cfg.TaskCapacity == 0 {
		cfg.TaskCapacity = 4
	}
	if cfg.WorkerSlots == 0 {
		cfg.WorkerSlots = 2
	}
	c, err := NewCoordinator(cfg)
	if err != nil {
		t.Fatalf("NewCoordinator: %v", err)
	}
	return c
}

func TestConfigValidation(t *testing.T) {
	bad := []Config{
		{TaskCapacity: 1, WorkerSlots: 1},
		{ScanID: "s", TaskCapacity: 0, WorkerSlots: 1},
		{ScanID: "s", TaskCapacity: -1, WorkerSlots: 1},
		{ScanID: "s", TaskCapacity: 1, WorkerSlots: 0},
		{ScanID: "s", TaskCapacity: 1, WorkerSlots: 1, ErrorSampleCapacity: -1},
	}
	for _, cfg := range bad {
		if _, err := NewCoordinator(cfg); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("NewCoordinator(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestIdleStartAndPhaseTransitions(t *testing.T) {
	sink := &recordingSink{}
	c := newTestCoordinator(t, Config{EventSink: sink})
	idle := c.Snapshot()
	if idle.Status != scanmodel.StatusIdle || idle.Phase != "" || idle.Sequence != 0 {
		t.Fatalf("initial snapshot = %+v, want idle with empty phase and sequence 0", idle)
	}
	if got := c.RequestCancel(); got.Status != scanmodel.StatusIdle || got.Sequence != 0 {
		t.Fatalf("cancel on idle = %+v, want unchanged idle", got)
	}
	if len(sink.events) != 0 {
		t.Fatal("idle cancel must not emit an event")
	}

	started, err := c.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if started.Status != scanmodel.StatusRunning || started.Phase != scanmodel.PhaseDiscovery || started.Sequence != 1 {
		t.Fatalf("started = %+v, want running/discovery/seq1", started)
	}
	if _, err := c.Start(); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("second Start error = %v, want ErrInvalidTransition", err)
	}
	if err := c.AdvancePhase(scanmodel.PhaseAggregation); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("skipping phase error = %v, want ErrInvalidTransition", err)
	}
	if err := c.AdvancePhase(scanmodel.PhaseFinalized); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("advance to finalized error = %v, want ErrInvalidTransition", err)
	}
	if err := c.AdvancePhase(scanmodel.PhaseAnalysis); err != nil {
		t.Fatalf("advance analysis: %v", err)
	}
	if err := c.AdvancePhase(scanmodel.PhaseDiscovery); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("backward phase error = %v, want ErrInvalidTransition", err)
	}
	if err := c.AdvancePhase(scanmodel.PhaseAggregation); err != nil {
		t.Fatalf("advance aggregation: %v", err)
	}
	if err := c.AdvancePhase(scanmodel.Phase("hashing")); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("invalid phase error = %v, want ErrInvalidPhase", err)
	}

	if len(sink.events) != 3 {
		t.Fatalf("events = %d, want 3", len(sink.events))
	}
	for i, e := range sink.events {
		if e.Kind != EventKindProgress {
			t.Fatalf("event %d kind = %q, want progress", i, e.Kind)
		}
		if e.Snapshot.Sequence != uint64(i+1) {
			t.Fatalf("event %d sequence = %d, want %d", i, e.Snapshot.Sequence, i+1)
		}
	}
}

func TestTerminalFinalizationPrecedenceAndImmutability(t *testing.T) {
	t.Run("complete", func(t *testing.T) {
		sink := &recordingSink{}
		c := newTestCoordinator(t, Config{EventSink: sink})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		snap, err := c.Finalize()
		if err != nil {
			t.Fatal(err)
		}
		if snap.Status != scanmodel.StatusComplete || snap.Phase != scanmodel.PhaseFinalized {
			t.Fatalf("final snapshot = %+v, want complete/finalized", snap)
		}
		if len(sink.events) != 2 || sink.events[1].Kind != EventKindTerminal {
			t.Fatalf("events = %+v, want progress then terminal", sink.events)
		}
		if sink.events[1].Snapshot.Status != scanmodel.StatusComplete {
			t.Fatalf("terminal event status = %q", sink.events[1].Snapshot.Status)
		}
		if _, err := c.Finalize(); !errors.Is(err, ErrAlreadyTerminal) {
			t.Fatalf("second finalize error = %v, want ErrAlreadyTerminal", err)
		}
		if got := c.RequestCancel(); got.Status != scanmodel.StatusComplete || got.Sequence != snap.Sequence {
			t.Fatalf("cancel after terminal changed snapshot: %+v", got)
		}
		if len(sink.events) != 2 {
			t.Fatalf("terminal cancel emitted event: %+v", sink.events)
		}
		if err := c.AdvancePhase(scanmodel.PhaseAnalysis); !errors.Is(err, ErrInvalidTransition) {
			t.Fatalf("advance after terminal error = %v", err)
		}
	})

	t.Run("recoverable error makes partial", func(t *testing.T) {
		c := newTestCoordinator(t, Config{})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if err := c.RecordError(scanmodel.ErrorSample{
			Class: scanmodel.ErrClassPermissionDenied,
			Op:    scanmodel.OpOpenDir,
			Path:  "/secret",
		}); err != nil {
			t.Fatal(err)
		}
		snap, err := c.Finalize()
		if err != nil {
			t.Fatal(err)
		}
		if snap.Status != scanmodel.StatusPartial {
			t.Fatalf("status = %q, want partial", snap.Status)
		}
	})

	t.Run("dedup degradation makes partial", func(t *testing.T) {
		c := newTestCoordinator(t, Config{})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if err := c.UpdateAggregate(scanmodel.Aggregate{
			Files:      2,
			DedupState: scanmodel.DedupCapped,
		}); err != nil {
			t.Fatal(err)
		}
		snap, err := c.Finalize()
		if err != nil {
			t.Fatal(err)
		}
		if snap.Status != scanmodel.StatusPartial || snap.Aggregate.DedupState != scanmodel.DedupCapped {
			t.Fatalf("snapshot = %+v, want partial capped", snap)
		}
	})

	t.Run("cancel takes precedence over partial", func(t *testing.T) {
		c := newTestCoordinator(t, Config{})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if err := c.RecordError(scanmodel.ErrorSample{Class: scanmodel.ErrClassIO, Op: scanmodel.OpReadDir}); err != nil {
			t.Fatal(err)
		}
		c.RequestCancel()
		snap, err := c.Finalize()
		if err != nil {
			t.Fatal(err)
		}
		if snap.Status != scanmodel.StatusCancelled {
			t.Fatalf("status = %q, want cancelled", snap.Status)
		}
	})

	t.Run("fail takes precedence over cancelling", func(t *testing.T) {
		c := newTestCoordinator(t, Config{})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		c.RequestCancel()
		snap, err := c.Fail()
		if err != nil {
			t.Fatal(err)
		}
		if snap.Status != scanmodel.StatusFailed || snap.Phase != scanmodel.PhaseFinalized {
			t.Fatalf("status = %q phase = %q, want failed/finalized", snap.Status, snap.Phase)
		}
	})
}

func TestCancelIdempotentAndRejectsNewPhaseOrAdmission(t *testing.T) {
	sink := &recordingSink{}
	c := newTestCoordinator(t, Config{EventSink: sink})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	first := c.RequestCancel()
	if first.Status != scanmodel.StatusCancelling || first.Phase != scanmodel.PhaseDiscovery {
		t.Fatalf("cancel snapshot = %+v, want cancelling/discovery", first)
	}
	seq := first.Sequence
	second := c.RequestCancel()
	if second.Status != scanmodel.StatusCancelling || second.Sequence != seq {
		t.Fatalf("second cancel changed state: %+v", second)
	}
	if err := c.AdvancePhase(scanmodel.PhaseAnalysis); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("phase advance while cancelling error = %v, want ErrInvalidTransition", err)
	}
	if err := c.AcceptResult(TaskResult{}); !errors.Is(err, ErrTaskScanMismatch) {
		t.Fatalf("empty result error = %v, want ErrTaskScanMismatch", err)
	}
	if len(sink.events) != 2 {
		t.Fatalf("events = %d, want start progress and cancel progress", len(sink.events))
	}
	terminal, err := c.Finalize()
	if err != nil {
		t.Fatal(err)
	}
	if terminal.Status != scanmodel.StatusCancelled {
		t.Fatalf("terminal status = %q, want cancelled", terminal.Status)
	}
}

func TestErrorRecordingCountsSamplesAndBounds(t *testing.T) {
	sink := &recordingSink{}
	c := newTestCoordinator(t, Config{ErrorSampleCapacity: 1, EventSink: sink})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if err := c.RecordError(scanmodel.ErrorSample{Class: "wrong", Op: scanmodel.OpOpenDir}); !errors.Is(err, ErrInvalidErrorClass) {
		t.Fatalf("invalid class error = %v, want ErrInvalidErrorClass", err)
	}
	if err := c.RecordError(scanmodel.ErrorSample{Class: scanmodel.ErrClassIO, Op: "wrong"}); !errors.Is(err, ErrInvalidErrorOp) {
		t.Fatalf("invalid op error = %v, want ErrInvalidErrorOp", err)
	}
	samples := []scanmodel.ErrorSample{
		{Class: scanmodel.ErrClassPermissionDenied, Op: scanmodel.OpOpenDir, Path: "/one", Message: "permission denied"},
		{Class: scanmodel.ErrClassIO, Op: scanmodel.OpReadDir, Path: "/two", Message: "I/O error"},
		{Class: scanmodel.ErrClassPermissionDenied, Op: scanmodel.OpStatEntry, Path: "/three", Message: "permission denied"},
	}
	for _, s := range samples {
		if err := c.RecordError(s); err != nil {
			t.Fatal(err)
		}
	}
	snap := c.Snapshot()
	if snap.Errors.Total != 3 {
		t.Fatalf("error total = %d, want 3", snap.Errors.Total)
	}
	wantCounts := []scanmodel.ErrorClassCount{
		{Class: scanmodel.ErrClassPermissionDenied, Count: 2},
		{Class: scanmodel.ErrClassIO, Count: 1},
	}
	if !reflect.DeepEqual(snap.Errors.ByClass, wantCounts) {
		t.Fatalf("error counts = %+v, want %+v", snap.Errors.ByClass, wantCounts)
	}
	if len(snap.Errors.Samples) != 1 || snap.Errors.Samples[0].Path != "/one" {
		t.Fatalf("samples = %+v, want first sample only", snap.Errors.Samples)
	}
	if snap.Errors.SamplesDropped != 2 {
		t.Fatalf("samples dropped = %d, want 2", snap.Errors.SamplesDropped)
	}

	// Snapshot slices must be defensive copies.
	snap.Errors.ByClass[0].Count = 999
	snap.Errors.Samples[0].Path = "/mutated"
	again := c.Snapshot()
	if again.Errors.ByClass[0].Count != 2 || again.Errors.Samples[0].Path != "/one" {
		t.Fatalf("snapshot mutation leaked: %+v", again.Errors)
	}
}

func TestUpdateAggregateValidatesDedupState(t *testing.T) {
	c := newTestCoordinator(t, Config{})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateAggregate(scanmodel.Aggregate{DedupState: "wrong"}); !errors.Is(err, ErrInvalidDedupState) {
		t.Fatalf("invalid dedup state error = %v, want ErrInvalidDedupState", err)
	}
	want := scanmodel.Aggregate{
		Files:       10,
		Directories: 2,
		Sizes: scanmodel.SizeMeasures{
			LogicalBytes:               100,
			AllocatedBytes:             200,
			DeduplicatedLogicalBytes:   80,
			DeduplicatedAllocatedBytes: 160,
		},
		DedupState: scanmodel.DedupExact,
	}
	if err := c.UpdateAggregate(want); err != nil {
		t.Fatal(err)
	}
	if got := c.Snapshot().Aggregate; !reflect.DeepEqual(got, want) {
		t.Fatalf("aggregate = %+v, want %+v", got, want)
	}
}

func TestTerminalDeliveryFailureRetriesSameEventOnce(t *testing.T) {
	failCount := 1
	sink := &recordingSink{
		fail: func(e Event) error {
			if e.Kind == EventKindTerminal && failCount > 0 {
				failCount--
				return errors.New("sink unavailable")
			}
			return nil
		},
	}
	c := newTestCoordinator(t, Config{EventSink: sink})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	snap, err := c.Finalize()
	if err == nil {
		t.Fatal("first terminal emission failure should be returned")
	}
	if snap.Status != scanmodel.StatusComplete || snap.Phase != scanmodel.PhaseFinalized {
		t.Fatalf("terminal snapshot must still commit: %+v", snap)
	}
	if err := c.FlushTerminal(); err != nil {
		t.Fatalf("FlushTerminal: %v", err)
	}
	if err := c.FlushTerminal(); err != nil {
		t.Fatalf("second FlushTerminal: %v", err)
	}
	if len(sink.events) != 3 {
		t.Fatalf("emitted attempts = %d, want start + failed terminal + retried terminal", len(sink.events))
	}
	firstTerminal := sink.events[1]
	retryTerminal := sink.events[2]
	if firstTerminal.Snapshot.Sequence != retryTerminal.Snapshot.Sequence || !reflect.DeepEqual(firstTerminal.Snapshot, retryTerminal.Snapshot) {
		t.Fatalf("retry must preserve exact terminal event: %+v vs %+v", firstTerminal, retryTerminal)
	}
}

func TestManagerSingleActiveScan(t *testing.T) {
	m := NewManager()
	if _, err := m.Snapshot("none"); !errors.Is(err, ErrScanNotFound) {
		t.Fatalf("snapshot unknown error = %v, want ErrScanNotFound", err)
	}
	c1, err := m.Start(Config{ScanID: "scan-1", TaskCapacity: 1, WorkerSlots: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(Config{ScanID: "scan-2", TaskCapacity: 1, WorkerSlots: 1}); !errors.Is(err, ErrScanActive) {
		t.Fatalf("concurrent start error = %v, want ErrScanActive", err)
	}
	if _, err := m.Cancel("other"); !errors.Is(err, ErrScanNotFound) {
		t.Fatalf("cancel unknown error = %v, want ErrScanNotFound", err)
	}
	if got, err := m.Snapshot("scan-1"); err != nil || got.ScanID != "scan-1" {
		t.Fatalf("snapshot active = %+v, %v", got, err)
	}
	if _, err := c1.Finalize(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(Config{ScanID: "scan-1", TaskCapacity: 1, WorkerSlots: 1}); !errors.Is(err, ErrScanIDInUse) {
		t.Fatalf("reused id error = %v, want ErrScanIDInUse", err)
	}
	c2, err := m.Start(Config{ScanID: "scan-2", TaskCapacity: 1, WorkerSlots: 1})
	if err != nil {
		t.Fatalf("start after terminal: %v", err)
	}
	if _, err := m.Snapshot("scan-1"); !errors.Is(err, ErrScanNotFound) {
		t.Fatalf("old id lookup error = %v, want ErrScanNotFound", err)
	}
	// Old coordinator operations cannot alter the new active session.
	_ = c1.RequestCancel()
	_ = c2
	if got, _ := m.Snapshot("scan-2"); got.Status != scanmodel.StatusRunning {
		t.Fatalf("new scan affected by old coordinator: %+v", got)
	}
}

func driveToTerminal(t *testing.T, c *Coordinator, status scanmodel.Status) {
	t.Helper()
	switch status {
	case scanmodel.StatusComplete:
		if _, err := c.Finalize(); err != nil {
			t.Fatalf("Finalize: %v", err)
		}
	case scanmodel.StatusPartial:
		if err := c.RecordError(scanmodel.ErrorSample{
			Class: scanmodel.ErrClassIO,
			Op:    scanmodel.OpReadDir,
		}); err != nil {
			t.Fatalf("RecordError: %v", err)
		}
		if _, err := c.Finalize(); err != nil {
			t.Fatalf("Finalize: %v", err)
		}
	case scanmodel.StatusCancelled:
		c.RequestCancel()
		if _, err := c.Finalize(); err != nil {
			t.Fatalf("Finalize: %v", err)
		}
	case scanmodel.StatusFailed:
		if _, err := c.Fail(); err != nil {
			t.Fatalf("Fail: %v", err)
		}
	default:
		t.Fatalf("unsupported terminal status %q", status)
	}
}

func TestLateResultsRejectedAfterAllTerminalStates(t *testing.T) {
	for _, status := range []scanmodel.Status{
		scanmodel.StatusComplete,
		scanmodel.StatusPartial,
		scanmodel.StatusCancelled,
		scanmodel.StatusFailed,
	} {
		t.Run(string(status), func(t *testing.T) {
			c := newTestCoordinator(t, Config{TaskCapacity: 2, WorkerSlots: 1})
			if _, err := c.Start(); err != nil {
				t.Fatal(err)
			}
			inc := mustStartWorker(t, c, 0)
			id := mustAdmit(t, c, 1, inc)
			driveToTerminal(t, c, status)
			if got := c.Snapshot().Status; got != status {
				t.Fatalf("terminal status = %q, want %q", got, status)
			}
			err := c.AcceptResult(TaskResult{
				TaskID:      id,
				Incarnation: inc,
				Outcome:     TaskOutcomeSucceeded,
			})
			if !errors.Is(err, ErrLateResult) {
				t.Fatalf("late result error = %v, want ErrLateResult", err)
			}
		})
	}
}

func TestTerminalStateRejectsMutationsAndEmitsNothing(t *testing.T) {
	for _, status := range []scanmodel.Status{
		scanmodel.StatusComplete,
		scanmodel.StatusPartial,
		scanmodel.StatusCancelled,
		scanmodel.StatusFailed,
	} {
		t.Run(string(status), func(t *testing.T) {
			sink := &recordingSink{}
			c := newTestCoordinator(t, Config{TaskCapacity: 2, WorkerSlots: 1, EventSink: sink})
			if _, err := c.Start(); err != nil {
				t.Fatal(err)
			}
			inc := mustStartWorker(t, c, 0)
			_ = mustAdmit(t, c, 1, inc)
			driveToTerminal(t, c, status)

			before := c.Snapshot()
			eventsBefore := len(sink.events)

			if err := c.UpdateAggregate(scanmodel.Aggregate{
				Files:      99,
				DedupState: scanmodel.DedupExact,
			}); !errors.Is(err, ErrAlreadyTerminal) {
				t.Fatalf("UpdateAggregate error = %v, want ErrAlreadyTerminal", err)
			}
			if err := c.RecordError(scanmodel.ErrorSample{
				Class: scanmodel.ErrClassIO,
				Op:    scanmodel.OpReadDir,
			}); !errors.Is(err, ErrAlreadyTerminal) {
				t.Fatalf("RecordError error = %v, want ErrAlreadyTerminal", err)
			}
			if _, err := c.StartWorker(0); !errors.Is(err, ErrNotRunning) {
				t.Fatalf("StartWorker error = %v, want ErrNotRunning", err)
			}
			if err := c.StopWorker(0); !errors.Is(err, ErrNotRunning) {
				t.Fatalf("StopWorker error = %v, want ErrNotRunning", err)
			}
			if err := c.AdmitTask(TaskID{ScanID: c.Snapshot().ScanID, Ordinal: 2}, inc); !errors.Is(err, ErrNotRunning) {
				t.Fatalf("AdmitTask error = %v, want ErrNotRunning", err)
			}
			if got := c.Snapshot(); !reflect.DeepEqual(got, before) {
				t.Fatalf("terminal snapshot mutated: before %+v after %+v", before, got)
			}
			if len(sink.events) != eventsBefore {
				t.Fatalf("terminal mutations emitted events: before %d after %d", eventsBefore, len(sink.events))
			}
		})
	}
}

func TestFailTerminalDeliveryFailureRetriesSameEvent(t *testing.T) {
	remaining := 1
	sink := &recordingSink{
		fail: func(e Event) error {
			if e.Kind == EventKindTerminal && remaining > 0 {
				remaining--
				return errors.New("sink unavailable")
			}
			return nil
		},
	}
	c := newTestCoordinator(t, Config{EventSink: sink})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	snap, err := c.Fail()
	if err == nil {
		t.Fatal("first failed terminal emission should be returned")
	}
	if snap.Status != scanmodel.StatusFailed || snap.Phase != scanmodel.PhaseFinalized {
		t.Fatalf("failed snapshot must commit: %+v", snap)
	}
	if err := c.FlushTerminal(); err != nil {
		t.Fatalf("FlushTerminal: %v", err)
	}
	if err := c.FlushTerminal(); err != nil {
		t.Fatalf("second FlushTerminal: %v", err)
	}
	if len(sink.events) != 3 {
		t.Fatalf("emitted attempts = %d, want start + failed terminal + retry", len(sink.events))
	}
	if !reflect.DeepEqual(sink.events[1], sink.events[2]) {
		t.Fatalf("retry must preserve exact terminal event: %+v vs %+v", sink.events[1], sink.events[2])
	}
	if sink.events[1].Kind != EventKindTerminal || sink.events[1].Snapshot.Status != scanmodel.StatusFailed {
		t.Fatalf("terminal attempt = %+v", sink.events[1])
	}
}

func TestFlushTerminalEdgeCases(t *testing.T) {
	t.Run("flush before terminal is a no-op", func(t *testing.T) {
		sink := &recordingSink{}
		c := newTestCoordinator(t, Config{EventSink: sink})
		if err := c.FlushTerminal(); err != nil {
			t.Fatalf("FlushTerminal: %v", err)
		}
		if len(sink.events) != 0 {
			t.Fatalf("flush before terminal emitted events: %+v", sink.events)
		}
	})

	t.Run("repeated failures then success then permanent no-op", func(t *testing.T) {
		remaining := 2
		sink := &recordingSink{
			fail: func(e Event) error {
				if e.Kind == EventKindTerminal && remaining > 0 {
					remaining--
					return errors.New("sink unavailable")
				}
				return nil
			},
		}
		c := newTestCoordinator(t, Config{EventSink: sink})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Finalize(); err == nil {
			t.Fatal("first terminal emission failure should be returned")
		}
		if err := c.FlushTerminal(); err == nil {
			t.Fatal("second terminal emission failure should be returned")
		}
		if err := c.FlushTerminal(); err != nil {
			t.Fatalf("third terminal emission: %v", err)
		}
		if err := c.FlushTerminal(); err != nil {
			t.Fatalf("flush after successful delivery: %v", err)
		}
		if err := c.FlushTerminal(); err != nil {
			t.Fatalf("second flush after successful delivery: %v", err)
		}
		if len(sink.events) != 4 {
			t.Fatalf("emitted attempts = %d, want start + three terminal attempts", len(sink.events))
		}
		for i := 1; i < 4; i++ {
			if sink.events[i].Kind != EventKindTerminal {
				t.Fatalf("event %d kind = %q, want terminal", i, sink.events[i].Kind)
			}
			if !reflect.DeepEqual(sink.events[1].Snapshot, sink.events[i].Snapshot) {
				t.Fatalf("terminal attempt %d mutated: %+v vs %+v", i, sink.events[1].Snapshot, sink.events[i].Snapshot)
			}
		}
	})

	t.Run("flush after immediate successful delivery is a no-op", func(t *testing.T) {
		sink := &recordingSink{}
		c := newTestCoordinator(t, Config{EventSink: sink})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Finalize(); err != nil {
			t.Fatal(err)
		}
		if len(sink.events) != 2 {
			t.Fatalf("events = %d, want start + terminal", len(sink.events))
		}
		if err := c.FlushTerminal(); err != nil {
			t.Fatalf("FlushTerminal: %v", err)
		}
		if len(sink.events) != 2 {
			t.Fatalf("flush after immediate delivery emitted duplicate event: %+v", sink.events)
		}
	})
}

type mutatingSink struct {
	events               []Event
	failTerminalAttempts int
}

func (s *mutatingSink) Emit(e Event) error {
	s.events = append(s.events, cloneEvent(e))
	for i := range e.Snapshot.Errors.ByClass {
		e.Snapshot.Errors.ByClass[i].Count = 999
	}
	for i := range e.Snapshot.Errors.Samples {
		e.Snapshot.Errors.Samples[i].Path = "/mutated"
	}
	if e.Kind == EventKindTerminal && s.failTerminalAttempts > 0 {
		s.failTerminalAttempts--
		return errors.New("terminal unavailable")
	}
	return nil
}

func TestEventSinkMutationCannotModifyStoredOrRetriedSnapshots(t *testing.T) {
	sink := &mutatingSink{failTerminalAttempts: 1}
	c := newTestCoordinator(t, Config{ErrorSampleCapacity: 1, EventSink: sink})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if err := c.RecordError(scanmodel.ErrorSample{
		Class:   scanmodel.ErrClassPermissionDenied,
		Op:      scanmodel.OpOpenDir,
		Path:    "/original",
		Message: "permission denied",
	}); err != nil {
		t.Fatal(err)
	}
	assertOriginal := func(stage string) {
		t.Helper()
		snap := c.Snapshot()
		if len(snap.Errors.ByClass) != 1 || snap.Errors.ByClass[0].Count != 1 {
			t.Fatalf("%s: by-class count mutated: %+v", stage, snap.Errors.ByClass)
		}
		if len(snap.Errors.Samples) != 1 || snap.Errors.Samples[0].Path != "/original" {
			t.Fatalf("%s: sample path mutated: %+v", stage, snap.Errors.Samples)
		}
	}
	assertOriginal("after progress event")

	if _, err := c.Finalize(); err == nil {
		t.Fatal("terminal emission failure should be returned")
	}
	assertOriginal("after failed terminal event")

	if err := c.FlushTerminal(); err != nil {
		t.Fatalf("FlushTerminal: %v", err)
	}
	assertOriginal("after retried terminal event")

	if len(sink.events) != 4 {
		t.Fatalf("events = %d, want start + error + failed terminal + retry", len(sink.events))
	}
	for i := 2; i < 4; i++ {
		snap := sink.events[i].Snapshot
		if sink.events[i].Kind != EventKindTerminal {
			t.Fatalf("event %d kind = %q, want terminal", i, sink.events[i].Kind)
		}
		if len(snap.Errors.ByClass) != 1 || snap.Errors.ByClass[0].Count != 1 {
			t.Fatalf("event %d by-class mutated: %+v", i, snap.Errors.ByClass)
		}
		if len(snap.Errors.Samples) != 1 || snap.Errors.Samples[0].Path != "/original" {
			t.Fatalf("event %d sample mutated: %+v", i, snap.Errors.Samples)
		}
	}
	if !reflect.DeepEqual(sink.events[2], sink.events[3]) {
		t.Fatalf("retry event changed: %+v vs %+v", sink.events[2], sink.events[3])
	}
}

func TestSequenceMonotonicAcrossTransitionsAndTerminal(t *testing.T) {
	sink := &recordingSink{}
	c := newTestCoordinator(t, Config{EventSink: sink})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if err := c.AdvancePhase(scanmodel.PhaseAnalysis); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateAggregate(scanmodel.Aggregate{
		Files:      3,
		DedupState: scanmodel.DedupExact,
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.RecordError(scanmodel.ErrorSample{
		Class: scanmodel.ErrClassIO,
		Op:    scanmodel.OpReadDir,
	}); err != nil {
		t.Fatal(err)
	}
	c.RequestCancel()
	if _, err := c.Fail(); err != nil {
		t.Fatal(err)
	}
	if len(sink.events) != 6 {
		t.Fatalf("events = %d, want 6 monotonic transitions", len(sink.events))
	}
	for i, event := range sink.events {
		wantSeq := uint64(i + 1)
		if event.Snapshot.Sequence != wantSeq {
			t.Fatalf("event %d sequence = %d, want %d", i, event.Snapshot.Sequence, wantSeq)
		}
		wantKind := EventKindProgress
		if i == len(sink.events)-1 {
			wantKind = EventKindTerminal
		}
		if event.Kind != wantKind {
			t.Fatalf("event %d kind = %q, want %q", i, event.Kind, wantKind)
		}
	}
	final := sink.events[len(sink.events)-1].Snapshot
	if final.Status != scanmodel.StatusFailed || final.Phase != scanmodel.PhaseFinalized {
		t.Fatalf("terminal snapshot = %+v, want failed/finalized", final)
	}
	if got := c.Snapshot(); got.Sequence != 6 {
		t.Fatalf("snapshot sequence = %d, want 6", got.Sequence)
	}
}

func setCoordinatorSequence(c *Coordinator, sequence uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snapshot.Sequence = sequence
}

func TestSequenceOverflowFailsSafely(t *testing.T) {
	t.Run("start rejects reserved max progress and forced max sequences", func(t *testing.T) {
		for _, seq := range []uint64{maxProgressSequence, math.MaxUint64} {
			sink := &recordingSink{}
			c := newTestCoordinator(t, Config{EventSink: sink})
			setCoordinatorSequence(c, seq)
			before := c.Snapshot()
			if _, err := c.Start(); !errors.Is(err, ErrSequenceOverflow) {
				t.Fatalf("Start at seq %d error = %v, want ErrSequenceOverflow", seq, err)
			}
			if got := c.Snapshot(); !reflect.DeepEqual(got, before) {
				t.Fatalf("snapshot changed on Start overflow at seq %d: before %+v after %+v", seq, before, got)
			}
			if len(sink.events) != 0 {
				t.Fatalf("Start overflow at seq %d emitted events: %+v", seq, sink.events)
			}
		}
	})

	t.Run("reserved terminal sequence protects MaxUint64 from progress and allows cancel + terminal", func(t *testing.T) {
		sink := &recordingSink{}
		c := newTestCoordinator(t, Config{TaskCapacity: 4, WorkerSlots: 2, EventSink: sink})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		inc := mustStartWorker(t, c, 0)
		taskID := mustAdmit(t, c, 1, inc)

		var hookCalls atomic.Int32
		c.setCancelHook(func() { hookCalls.Add(1) })
		setCoordinatorSequence(c, maxProgressSequence)
		before := c.Snapshot()
		eventsBefore := len(sink.events)

		// Progress events must not consume the reserved math.MaxUint64 terminal sequence.
		if err := c.AdvancePhase(scanmodel.PhaseAnalysis); !errors.Is(err, ErrSequenceOverflow) {
			t.Fatalf("AdvancePhase error = %v, want ErrSequenceOverflow", err)
		}
		if err := c.UpdateAggregate(scanmodel.Aggregate{DedupState: scanmodel.DedupExact}); !errors.Is(err, ErrSequenceOverflow) {
			t.Fatalf("UpdateAggregate error = %v, want ErrSequenceOverflow", err)
		}
		if err := c.RecordError(scanmodel.ErrorSample{
			Class: scanmodel.ErrClassIO,
			Op:    scanmodel.OpReadDir,
		}); !errors.Is(err, ErrSequenceOverflow) {
			t.Fatalf("RecordError error = %v, want ErrSequenceOverflow", err)
		}
		if got := c.Snapshot(); !reflect.DeepEqual(got, before) {
			t.Fatalf("progress overflow mutated snapshot: before %+v after %+v", before, got)
		}
		if len(sink.events) != eventsBefore {
			t.Fatalf("progress overflow emitted events: before %d after %d", eventsBefore, len(sink.events))
		}

		// RequestCancel must still transition to cancelling and invoke the cancel hook without emitting a progress event.
		firstCancel := c.RequestCancel()
		if firstCancel.Status != scanmodel.StatusCancelling || firstCancel.Sequence != maxProgressSequence {
			t.Fatalf("first RequestCancel = %+v, want cancelling at seq %d", firstCancel, maxProgressSequence)
		}
		if hookCalls.Load() != 1 {
			t.Fatalf("cancel hook calls = %d, want 1", hookCalls.Load())
		}
		if len(sink.events) != eventsBefore {
			t.Fatalf("cancel at max progress emitted event: before %d after %d", eventsBefore, len(sink.events))
		}

		// Repeated RequestCancel must remain safe and idempotent.
		secondCancel := c.RequestCancel()
		if !reflect.DeepEqual(secondCancel, firstCancel) {
			t.Fatalf("second RequestCancel changed snapshot: %+v vs %+v", secondCancel, firstCancel)
		}
		if hookCalls.Load() != 1 {
			t.Fatalf("repeated RequestCancel re-invoked hook: calls = %d, want 1", hookCalls.Load())
		}
		if len(sink.events) != eventsBefore {
			t.Fatalf("repeated RequestCancel emitted event: %+v", sink.events)
		}

		// Finalize must claim the reserved math.MaxUint64 sequence, retire workers, and emit the single terminal event.
		finalSnap, err := c.Finalize()
		if err != nil {
			t.Fatalf("Finalize at reserved terminal sequence failed: %v", err)
		}
		if finalSnap.Status != scanmodel.StatusCancelled || finalSnap.Phase != scanmodel.PhaseFinalized || finalSnap.Sequence != math.MaxUint64 {
			t.Fatalf("final snapshot = %+v, want cancelled/finalized/MaxUint64", finalSnap)
		}
		if state, ok := c.TaskState(taskID); !ok || state != TaskStateFailed {
			t.Fatalf("leased task state after Finalize = %q, %v; want failed, true", state, ok)
		}
		if len(sink.events) != eventsBefore+1 {
			t.Fatalf("events = %d, want %d", len(sink.events), eventsBefore+1)
		}
		term := sink.events[len(sink.events)-1]
		if term.Kind != EventKindTerminal || term.Snapshot.Sequence != math.MaxUint64 || term.Snapshot.Status != scanmodel.StatusCancelled {
			t.Fatalf("terminal event = %+v, want terminal cancelled at MaxUint64", term)
		}

		// Terminal state must be immutable and finalization strictly once.
		if _, err := c.Finalize(); !errors.Is(err, ErrAlreadyTerminal) {
			t.Fatalf("second Finalize error = %v, want ErrAlreadyTerminal", err)
		}
		if _, err := c.Fail(); !errors.Is(err, ErrAlreadyTerminal) {
			t.Fatalf("Fail after Finalize error = %v, want ErrAlreadyTerminal", err)
		}
		if after := c.RequestCancel(); !reflect.DeepEqual(after, finalSnap) {
			t.Fatalf("RequestCancel after terminal changed snapshot: %+v vs %+v", after, finalSnap)
		}
		if hookCalls.Load() != 1 {
			t.Fatalf("cancel hook calls after terminal = %d, want 1", hookCalls.Load())
		}
		if len(sink.events) != eventsBefore+1 {
			t.Fatalf("post-terminal calls emitted extra events: %+v", sink.events)
		}
	})

	t.Run("forced MaxUint64 cancels with hook and finalizes internally without duplicate sequence", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			useFail    bool
			wantStatus scanmodel.Status
		}{
			{name: "cancel_and_finalize", useFail: false, wantStatus: scanmodel.StatusCancelled},
			{name: "cancel_and_fail", useFail: true, wantStatus: scanmodel.StatusFailed},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sink := &recordingSink{}
				c := newTestCoordinator(t, Config{TaskCapacity: 4, WorkerSlots: 2, EventSink: sink})
				if _, err := c.Start(); err != nil {
					t.Fatal(err)
				}
				inc := mustStartWorker(t, c, 0)
				taskID := mustAdmit(t, c, 1, inc)

				var hookCalls atomic.Int32
				c.setCancelHook(func() { hookCalls.Add(1) })
				setCoordinatorSequence(c, math.MaxUint64)
				before := c.Snapshot()
				eventsBefore := len(sink.events)

				if err := c.AdvancePhase(scanmodel.PhaseAnalysis); !errors.Is(err, ErrSequenceOverflow) {
					t.Fatalf("AdvancePhase error = %v, want ErrSequenceOverflow", err)
				}
				if err := c.UpdateAggregate(scanmodel.Aggregate{DedupState: scanmodel.DedupExact}); !errors.Is(err, ErrSequenceOverflow) {
					t.Fatalf("UpdateAggregate error = %v, want ErrSequenceOverflow", err)
				}
				if err := c.RecordError(scanmodel.ErrorSample{
					Class: scanmodel.ErrClassIO,
					Op:    scanmodel.OpReadDir,
				}); !errors.Is(err, ErrSequenceOverflow) {
					t.Fatalf("RecordError error = %v, want ErrSequenceOverflow", err)
				}
				if got := c.Snapshot(); !reflect.DeepEqual(got, before) {
					t.Fatalf("progress overflow mutated snapshot: before %+v after %+v", before, got)
				}

				// RequestCancel must transition to cancelling and invoke the hook even at math.MaxUint64.
				firstCancel := c.RequestCancel()
				if firstCancel.Status != scanmodel.StatusCancelling || firstCancel.Sequence != math.MaxUint64 {
					t.Fatalf("RequestCancel at MaxUint64 = %+v, want cancelling at MaxUint64", firstCancel)
				}
				if hookCalls.Load() != 1 {
					t.Fatalf("cancel hook calls = %d, want 1", hookCalls.Load())
				}
				secondCancel := c.RequestCancel()
				if !reflect.DeepEqual(secondCancel, firstCancel) {
					t.Fatalf("repeated RequestCancel changed snapshot: %+v vs %+v", secondCancel, firstCancel)
				}
				if hookCalls.Load() != 1 {
					t.Fatalf("repeated RequestCancel re-invoked hook: calls = %d, want 1", hookCalls.Load())
				}

				// Finalization must clean up workers, commit internal terminal state without wrapping or duplicating sequence, and return ErrSequenceOverflow.
				var (
					finalSnap scanmodel.Snapshot
					err       error
				)
				if tc.useFail {
					finalSnap, err = c.Fail()
				} else {
					finalSnap, err = c.Finalize()
				}
				if !errors.Is(err, ErrSequenceOverflow) {
					t.Fatalf("terminal error = %v, want ErrSequenceOverflow", err)
				}
				if finalSnap.Status != tc.wantStatus || finalSnap.Phase != scanmodel.PhaseFinalized || finalSnap.Sequence != math.MaxUint64 {
					t.Fatalf("final snapshot = %+v, want %q/finalized/MaxUint64", finalSnap, tc.wantStatus)
				}
				if state, ok := c.TaskState(taskID); !ok || state != TaskStateFailed {
					t.Fatalf("leased task state after overflow terminal = %q, %v; want failed, true", state, ok)
				}
				if _, err := c.StartWorker(0); !errors.Is(err, ErrNotRunning) {
					t.Fatalf("StartWorker after overflow terminal = %v, want ErrNotRunning", err)
				}

				// No duplicate-sequence progress or terminal event may be emitted, and FlushTerminal must be a no-op.
				if len(sink.events) != eventsBefore {
					t.Fatalf("overflow emitted duplicate-sequence events: before %d after %d (%+v)", eventsBefore, len(sink.events), sink.events)
				}
				if err := c.FlushTerminal(); err != nil {
					t.Fatalf("FlushTerminal: %v", err)
				}
				if len(sink.events) != eventsBefore {
					t.Fatalf("FlushTerminal emitted duplicate-sequence event: %+v", sink.events)
				}

				// Subsequent finalization or mutation attempts must see immutable terminal state.
				if _, err := c.Finalize(); !errors.Is(err, ErrAlreadyTerminal) {
					t.Fatalf("second Finalize error = %v, want ErrAlreadyTerminal", err)
				}
				if _, err := c.Fail(); !errors.Is(err, ErrAlreadyTerminal) {
					t.Fatalf("second Fail error = %v, want ErrAlreadyTerminal", err)
				}
				if got := c.RequestCancel(); !reflect.DeepEqual(got, finalSnap) {
					t.Fatalf("RequestCancel after terminal mutated snapshot: %+v vs %+v", got, finalSnap)
				}
				if got := c.Snapshot(); !reflect.DeepEqual(got, finalSnap) {
					t.Fatalf("terminal snapshot mutated: %+v vs %+v", got, finalSnap)
				}
				if hookCalls.Load() != 1 {
					t.Fatalf("hook calls after terminal = %d, want 1", hookCalls.Load())
				}
			})
		}
	})
}

func TestCancelAtSequenceLimitStopsActiveRunAndFinalizes(t *testing.T) {
	assertStrictEventOrder := func(t *testing.T, events []Event) {
		t.Helper()
		var prev uint64
		for i, ev := range events {
			if ev.Snapshot.Sequence == 0 || ev.Snapshot.Sequence <= prev {
				t.Fatalf("event %d sequence %d is not strictly greater than previous %d (events=%+v)",
					i, ev.Snapshot.Sequence, prev, events)
			}
			prev = ev.Snapshot.Sequence
		}
	}

	t.Run("reserved terminal sequence stops scan and emits single MaxUint64 terminal event", func(t *testing.T) {
		sink := &recordingSink{}
		m := NewManager()
		c, err := m.Start(Config{
			ScanID:              "scan-seq-reserved",
			TaskCapacity:        4,
			WorkerSlots:         2,
			ErrorSampleCapacity: 4,
			EventSink:           sink,
		})
		if err != nil {
			t.Fatal(err)
		}

		workerEntered := make(chan struct{})
		workerSawCancel := make(chan struct{})
		var enteredOnce sync.Once

		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			enteredOnce.Do(func() { close(workerEntered) })
			<-ctx.Done()
			close(workerSawCancel)
			return fsmeta.SkipCounts{}, ctx.Err()
		}

		done := make(chan struct{})
		var (
			res    RunResult
			runErr error
		)
		go func() {
			defer close(done)
			res, runErr = Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			})
		}()

		select {
		case <-workerEntered:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for worker to enter ReadDir")
		}

		// Simulate progress sequence reaching the reserved maximum before cancelling.
		setCoordinatorSequence(c, maxProgressSequence)

		var cancelWG sync.WaitGroup
		for i := 0; i < 8; i++ {
			cancelWG.Add(1)
			go func() {
				defer cancelWG.Done()
				_, _ = m.Cancel("scan-seq-reserved")
			}()
		}
		cancelWG.Wait()

		select {
		case <-workerSawCancel:
		case <-time.After(3 * time.Second):
			t.Fatal("worker did not observe cancellation hook at maxProgressSequence")
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("scan.Run did not stop after RequestCancel at maxProgressSequence")
		}

		if runErr != nil {
			t.Fatalf("scan.Run error = %v, want nil", runErr)
		}
		if res.Snapshot.Status != scanmodel.StatusCancelled || res.Snapshot.Phase != scanmodel.PhaseFinalized || res.Snapshot.Sequence != math.MaxUint64 {
			t.Fatalf("snapshot = %+v, want cancelled/finalized/MaxUint64", res.Snapshot)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked resources: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
		if !src.anchor.closed.Load() {
			t.Fatal("anchor handle not closed")
		}
		for i, w := range src.workers {
			if !w.closed.Load() {
				t.Fatalf("worker %d handle not closed", i)
			}
		}

		assertStrictEventOrder(t, sink.events)
		if len(sink.events) != 3 {
			t.Fatalf("events = %d (%+v), want start + analysis + single terminal at MaxUint64", len(sink.events), sink.events)
		}
		last := sink.events[len(sink.events)-1]
		if last.Kind != EventKindTerminal || last.Snapshot.Sequence != math.MaxUint64 || last.Snapshot.Status != scanmodel.StatusCancelled {
			t.Fatalf("terminal event = %+v, want terminal cancelled at MaxUint64", last)
		}

		// Manager must accept a subsequent scan because the cancelled scan finalized cleanly.
		nextCoord, err := m.Start(Config{ScanID: "scan-seq-reserved-next", TaskCapacity: 2, WorkerSlots: 1})
		if err != nil {
			t.Fatalf("Manager.Start after reserved-sequence cancellation failed: %v", err)
		}
		if _, err := nextCoord.Finalize(); err != nil {
			t.Fatalf("nextCoord.Finalize: %v", err)
		}
	})

	t.Run("forced MaxUint64 stops scan, finalizes internally, returns ErrSequenceOverflow, emits no duplicate", func(t *testing.T) {
		sink := &recordingSink{}
		m := NewManager()
		c, err := m.Start(Config{
			ScanID:              "scan-seq-max",
			TaskCapacity:        4,
			WorkerSlots:         2,
			ErrorSampleCapacity: 4,
			EventSink:           sink,
		})
		if err != nil {
			t.Fatal(err)
		}

		workerEntered := make(chan struct{})
		workerSawCancel := make(chan struct{})
		var enteredOnce sync.Once

		src := &fakeSource{}
		src.readDirFn = func(ctx context.Context, root *fakeHandle, task fsmeta.DirTask, batchSize int, sink fsmeta.DirSink) (fsmeta.SkipCounts, error) {
			enteredOnce.Do(func() { close(workerEntered) })
			<-ctx.Done()
			close(workerSawCancel)
			return fsmeta.SkipCounts{}, ctx.Err()
		}

		done := make(chan struct{})
		var (
			res    RunResult
			runErr error
		)
		go func() {
			defer close(done)
			res, runErr = Run(context.Background(), RunConfig[*fakeHandle, *fakeHandle]{
				Coordinator: c,
				Source:      src,
				Request:     fsmeta.RootRequest{Path: "/r"},
				BatchSize:   4,
			})
		}()

		select {
		case <-workerEntered:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for worker to enter ReadDir")
		}

		// Force the coordinator sequence to math.MaxUint64 before cancelling.
		setCoordinatorSequence(c, math.MaxUint64)

		var cancelWG sync.WaitGroup
		for i := 0; i < 8; i++ {
			cancelWG.Add(1)
			go func() {
				defer cancelWG.Done()
				_, _ = m.Cancel("scan-seq-max")
			}()
		}
		cancelWG.Wait()

		select {
		case <-workerSawCancel:
		case <-time.After(3 * time.Second):
			t.Fatal("worker did not observe cancellation hook at forced math.MaxUint64")
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("scan.Run did not stop after RequestCancel at forced math.MaxUint64")
		}

		if !errors.Is(runErr, ErrSequenceOverflow) {
			t.Fatalf("scan.Run error = %v, want ErrSequenceOverflow", runErr)
		}
		if res.Snapshot.Status != scanmodel.StatusCancelled || res.Snapshot.Phase != scanmodel.PhaseFinalized || res.Snapshot.Sequence != math.MaxUint64 {
			t.Fatalf("snapshot = %+v, want cancelled/finalized/MaxUint64", res.Snapshot)
		}
		if res.FinalRetainedMetadataBytes != 0 || res.FinalLiveAncestryNodes != 0 || res.FinalTransientMemoryBytes != 0 {
			t.Fatalf("leaked resources: meta=%d nodes=%d transient=%d",
				res.FinalRetainedMetadataBytes, res.FinalLiveAncestryNodes, res.FinalTransientMemoryBytes)
		}
		if !src.anchor.closed.Load() {
			t.Fatal("anchor handle not closed")
		}
		for i, w := range src.workers {
			if !w.closed.Load() {
				t.Fatalf("worker %d handle not closed", i)
			}
		}

		// Only the pre-overflow start + analysis progress events should exist; no duplicate/invalid sequence emitted.
		assertStrictEventOrder(t, sink.events)
		if len(sink.events) != 2 {
			t.Fatalf("events = %d (%+v), want only start + analysis before forced MaxUint64", len(sink.events), sink.events)
		}
		if _, err := c.Finalize(); !errors.Is(err, ErrAlreadyTerminal) {
			t.Fatalf("post-run Finalize error = %v, want ErrAlreadyTerminal", err)
		}
		if err := c.FlushTerminal(); err != nil {
			t.Fatalf("FlushTerminal: %v", err)
		}
		if len(sink.events) != 2 {
			t.Fatalf("FlushTerminal emitted event after overflow: %+v", sink.events)
		}

		// Manager must not remain wedged after forced-MaxUint64 cancellation.
		nextCoord, err := m.Start(Config{ScanID: "scan-seq-max-next", TaskCapacity: 2, WorkerSlots: 1})
		if err != nil {
			t.Fatalf("Manager.Start after forced-MaxUint64 cancellation failed: %v", err)
		}
		if _, err := nextCoord.Finalize(); err != nil {
			t.Fatalf("nextCoord.Finalize: %v", err)
		}
	})
}

func TestConcurrentManagerStartPreservesSingleActiveScan(t *testing.T) {
	m := NewManager()
	const starters = 32
	type startResult struct {
		scanID string
		c      *Coordinator
		err    error
	}
	results := make(chan startResult, starters)
	var wg sync.WaitGroup
	for i := 0; i < starters; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			scanID := fmt.Sprintf("scan-%d", i)
			c, err := m.Start(Config{ScanID: scanID, TaskCapacity: 1, WorkerSlots: 1})
			results <- startResult{scanID: scanID, c: c, err: err}
		}(i)
	}
	wg.Wait()
	close(results)

	var winner startResult
	successes := 0
	activeErrors := 0
	for result := range results {
		switch {
		case result.err == nil:
			successes++
			winner = result
		case errors.Is(result.err, ErrScanActive):
			activeErrors++
		default:
			t.Fatalf("unexpected Start error for %s: %v", result.scanID, result.err)
		}
	}
	if successes != 1 || activeErrors != starters-1 {
		t.Fatalf("successes=%d activeErrors=%d, want 1 and %d", successes, activeErrors, starters-1)
	}
	if winner.c == nil {
		t.Fatal("winning Start returned nil coordinator")
	}
	snap, err := m.Snapshot(winner.scanID)
	if err != nil {
		t.Fatalf("Snapshot winner: %v", err)
	}
	if snap.ScanID != winner.scanID || snap.Status != scanmodel.StatusRunning {
		t.Fatalf("active snapshot = %+v, want running winner %s", snap, winner.scanID)
	}
}

func TestErrorSampleCapacityZeroAndCounterOverflow(t *testing.T) {
	t.Run("capacity zero drops all samples", func(t *testing.T) {
		c := newTestCoordinator(t, Config{ErrorSampleCapacity: 0})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		for _, sample := range []scanmodel.ErrorSample{
			{Class: scanmodel.ErrClassPermissionDenied, Op: scanmodel.OpOpenDir, Path: "/one"},
			{Class: scanmodel.ErrClassIO, Op: scanmodel.OpReadDir, Path: "/two"},
		} {
			if err := c.RecordError(sample); err != nil {
				t.Fatal(err)
			}
		}
		snap := c.Snapshot()
		if snap.Errors.Total != 2 || len(snap.Errors.Samples) != 0 || snap.Errors.SamplesDropped != 2 {
			t.Fatalf("capacity-zero errors = %+v, want total 2, no samples, dropped 2", snap.Errors)
		}
		if len(snap.Errors.ByClass) != 2 {
			t.Fatalf("by-class counts = %+v, want 2 classes", snap.Errors.ByClass)
		}
	})

	t.Run("total counter overflow is transactional", func(t *testing.T) {
		sink := &recordingSink{}
		c := newTestCoordinator(t, Config{ErrorSampleCapacity: 1, EventSink: sink})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if err := c.RecordError(scanmodel.ErrorSample{Class: scanmodel.ErrClassIO, Op: scanmodel.OpReadDir}); err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		c.snapshot.Errors.Total = math.MaxUint64
		c.mu.Unlock()
		before := c.Snapshot()
		eventsBefore := len(sink.events)
		if err := c.RecordError(scanmodel.ErrorSample{Class: scanmodel.ErrClassIO, Op: scanmodel.OpReadDir}); !errors.Is(err, ErrCounterOverflow) {
			t.Fatalf("RecordError error = %v, want ErrCounterOverflow", err)
		}
		if got := c.Snapshot(); !reflect.DeepEqual(got, before) {
			t.Fatalf("overflow mutated snapshot: before %+v after %+v", before, got)
		}
		if len(sink.events) != eventsBefore {
			t.Fatalf("overflow emitted event: %+v", sink.events)
		}
	})

	t.Run("class counter overflow is transactional", func(t *testing.T) {
		c := newTestCoordinator(t, Config{ErrorSampleCapacity: 1})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if err := c.RecordError(scanmodel.ErrorSample{Class: scanmodel.ErrClassIO, Op: scanmodel.OpReadDir}); err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		c.errorCounts[scanmodel.ErrClassIO] = math.MaxUint64
		c.mu.Unlock()
		before := c.Snapshot()
		if err := c.RecordError(scanmodel.ErrorSample{Class: scanmodel.ErrClassIO, Op: scanmodel.OpReadDir}); !errors.Is(err, ErrCounterOverflow) {
			t.Fatalf("RecordError error = %v, want ErrCounterOverflow", err)
		}
		if got := c.Snapshot(); !reflect.DeepEqual(got, before) {
			t.Fatalf("class overflow mutated snapshot: before %+v after %+v", before, got)
		}
		c.mu.Lock()
		gotClass := c.errorCounts[scanmodel.ErrClassIO]
		c.mu.Unlock()
		if gotClass != math.MaxUint64 {
			t.Fatalf("class counter = %d, want MaxUint64 unchanged", gotClass)
		}
	})

	t.Run("samples-dropped counter overflow is transactional", func(t *testing.T) {
		c := newTestCoordinator(t, Config{ErrorSampleCapacity: 0})
		if _, err := c.Start(); err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		c.snapshot.Errors.SamplesDropped = math.MaxUint64
		c.mu.Unlock()
		before := c.Snapshot()
		if err := c.RecordError(scanmodel.ErrorSample{Class: scanmodel.ErrClassIO, Op: scanmodel.OpReadDir}); !errors.Is(err, ErrCounterOverflow) {
			t.Fatalf("RecordError error = %v, want ErrCounterOverflow", err)
		}
		if got := c.Snapshot(); !reflect.DeepEqual(got, before) {
			t.Fatalf("samples-dropped overflow mutated snapshot: before %+v after %+v", before, got)
		}
	})
}

func cloneEvent(e Event) Event {
	return Event{Kind: e.Kind, Snapshot: cloneSnapshot(e.Snapshot)}
}
