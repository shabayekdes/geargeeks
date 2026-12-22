package scan

import (
	"errors"
	"sync"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

func mustStartWorker(t *testing.T, c *Coordinator, slot uint32) WorkerIncarnationID {
	t.Helper()
	inc, err := c.StartWorker(slot)
	if err != nil {
		t.Fatalf("StartWorker(%d): %v", slot, err)
	}
	return inc
}

func mustAdmit(t *testing.T, c *Coordinator, ordinal uint64, inc WorkerIncarnationID) TaskID {
	t.Helper()
	id := TaskID{ScanID: c.Snapshot().ScanID, Ordinal: ordinal}
	if err := c.AdmitTask(id, inc); err != nil {
		t.Fatalf("AdmitTask(%v, %+v): %v", id, inc, err)
	}
	return id
}

func TestTaskAdmissionAndExactlyOnceAcceptance(t *testing.T) {
	c := newTestCoordinator(t, Config{TaskCapacity: 4, WorkerSlots: 2})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	inc := mustStartWorker(t, c, 0)
	id := mustAdmit(t, c, 1, inc)

	if err := c.AdmitTask(id, inc); !errors.Is(err, ErrDuplicateTask) {
		t.Fatalf("duplicate admission error = %v, want ErrDuplicateTask", err)
	}
	result := TaskResult{TaskID: id, Incarnation: inc, Outcome: TaskOutcomeSucceeded}
	if err := c.AcceptResult(result); err != nil {
		t.Fatalf("first result: %v", err)
	}
	if state, ok := c.TaskState(id); !ok || state != TaskStateSucceeded {
		t.Fatalf("task state = %q, %v; want succeeded, true", state, ok)
	}
	if err := c.AcceptResult(result); !errors.Is(err, ErrDuplicateResult) {
		t.Fatalf("duplicate result error = %v, want ErrDuplicateResult", err)
	}
	if err := c.AdmitTask(id, inc); !errors.Is(err, ErrTaskNotRetryable) {
		t.Fatalf("re-admit succeeded task error = %v, want ErrTaskNotRetryable", err)
	}

	failedID := mustAdmit(t, c, 2, inc)
	failedResult := TaskResult{TaskID: failedID, Incarnation: inc, Outcome: TaskOutcomeFailed}
	if err := c.AcceptResult(failedResult); err != nil {
		t.Fatalf("failed result: %v", err)
	}
	if state, _ := c.TaskState(failedID); state != TaskStateFailed {
		t.Fatalf("failed task state = %q", state)
	}
	if err := c.AcceptResult(failedResult); !errors.Is(err, ErrDuplicateResult) {
		t.Fatalf("duplicate failed result error = %v, want ErrDuplicateResult", err)
	}
	if err := c.AdmitTask(failedID, inc); !errors.Is(err, ErrTaskNotRetryable) {
		t.Fatalf("re-admit failed task error = %v, want ErrTaskNotRetryable", err)
	}
}

func TestTaskResultRejections(t *testing.T) {
	c := newTestCoordinator(t, Config{TaskCapacity: 4, WorkerSlots: 2})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	inc0 := mustStartWorker(t, c, 0)
	c0 := inc0
	if _, err := c.StartWorker(0); !errors.Is(err, ErrWorkerAlreadyActive) {
		t.Fatalf("duplicate worker start error = %v, want ErrWorkerAlreadyActive", err)
	}
	if _, err := c.StartWorker(9); !errors.Is(err, ErrInvalidWorkerSlot) {
		t.Fatalf("invalid slot error = %v, want ErrInvalidWorkerSlot", err)
	}
	if err := c.StopWorker(9); !errors.Is(err, ErrInvalidWorkerSlot) {
		t.Fatalf("invalid stop slot error = %v, want ErrInvalidWorkerSlot", err)
	}
	if err := c.StopWorker(1); !errors.Is(err, ErrWorkerNotActive) {
		t.Fatalf("inactive worker stop error = %v, want ErrWorkerNotActive", err)
	}

	id := mustAdmit(t, c, 1, inc0)
	unknown := TaskID{ScanID: c.Snapshot().ScanID, Ordinal: 99}
	if err := c.AcceptResult(TaskResult{TaskID: unknown, Incarnation: inc0, Outcome: TaskOutcomeSucceeded}); !errors.Is(err, ErrUnknownTask) {
		t.Fatalf("unknown task error = %v, want ErrUnknownTask", err)
	}
	if err := c.AcceptResult(TaskResult{TaskID: id, Incarnation: inc0, Outcome: TaskOutcome("maybe")}); !errors.Is(err, ErrInvalidTaskResult) {
		t.Fatalf("invalid outcome error = %v, want ErrInvalidTaskResult", err)
	}
	mismatch := TaskID{ScanID: "other", Ordinal: 1}
	if err := c.AdmitTask(mismatch, inc0); !errors.Is(err, ErrTaskScanMismatch) {
		t.Fatalf("admit wrong scan error = %v, want ErrTaskScanMismatch", err)
	}
	if err := c.AcceptResult(TaskResult{TaskID: mismatch, Incarnation: inc0, Outcome: TaskOutcomeSucceeded}); !errors.Is(err, ErrTaskScanMismatch) {
		t.Fatalf("result wrong scan error = %v, want ErrTaskScanMismatch", err)
	}
	wrongInc := WorkerIncarnationID{Slot: 0, Generation: c0.Generation + 1}
	if err := c.AcceptResult(TaskResult{TaskID: id, Incarnation: wrongInc, Outcome: TaskOutcomeSucceeded}); !errors.Is(err, ErrStaleWorker) {
		t.Fatalf("stale incarnation error = %v, want ErrStaleWorker", err)
	}
	if err := c.AdmitTask(TaskID{ScanID: c.Snapshot().ScanID, Ordinal: 2}, wrongInc); !errors.Is(err, ErrStaleWorker) {
		t.Fatalf("admit with stale incarnation error = %v, want ErrStaleWorker", err)
	}
}

func TestWorkerIncarnationRetirementAndNoRetry(t *testing.T) {
	c := newTestCoordinator(t, Config{TaskCapacity: 4, WorkerSlots: 1})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	gen1 := mustStartWorker(t, c, 0)
	if gen1.Generation != 1 {
		t.Fatalf("first generation = %d, want 1", gen1.Generation)
	}
	id1 := mustAdmit(t, c, 1, gen1)
	if err := c.StopWorker(0); err != nil {
		t.Fatalf("StopWorker: %v", err)
	}
	if state, ok := c.TaskState(id1); !ok || state != TaskStateFailed {
		t.Fatalf("retired worker task state = %q, %v; want failed, true", state, ok)
	}
	if err := c.AdmitTask(id1, gen1); !errors.Is(err, ErrTaskNotRetryable) {
		t.Fatalf("re-admit retired task error = %v, want ErrTaskNotRetryable", err)
	}
	if err := c.AcceptResult(TaskResult{TaskID: id1, Incarnation: gen1, Outcome: TaskOutcomeSucceeded}); !errors.Is(err, ErrDuplicateResult) {
		t.Fatalf("result for failed retired task error = %v, want ErrDuplicateResult", err)
	}

	gen2 := mustStartWorker(t, c, 0)
	if gen2.Generation != 2 {
		t.Fatalf("second generation = %d, want 2", gen2.Generation)
	}
	id2 := mustAdmit(t, c, 2, gen2)
	if err := c.AcceptResult(TaskResult{TaskID: id2, Incarnation: gen1, Outcome: TaskOutcomeSucceeded}); !errors.Is(err, ErrStaleWorker) {
		t.Fatalf("old incarnation result error = %v, want ErrStaleWorker", err)
	}
	if err := c.AcceptResult(TaskResult{TaskID: id2, Incarnation: gen2, Outcome: TaskOutcomeSucceeded}); err != nil {
		t.Fatalf("current incarnation result: %v", err)
	}
}

func TestTaskCapacityBackpressure(t *testing.T) {
	c := newTestCoordinator(t, Config{TaskCapacity: 1, WorkerSlots: 1})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	inc := mustStartWorker(t, c, 0)
	id1 := mustAdmit(t, c, 1, inc)
	id2 := TaskID{ScanID: c.Snapshot().ScanID, Ordinal: 2}
	if err := c.AdmitTask(id2, inc); !errors.Is(err, ErrTaskCapacity) {
		t.Fatalf("over-capacity admission error = %v, want ErrTaskCapacity", err)
	}
	if err := c.AcceptResult(TaskResult{TaskID: id1, Incarnation: inc, Outcome: TaskOutcomeSucceeded}); err != nil {
		t.Fatal(err)
	}
	if err := c.AdmitTask(id2, inc); err != nil {
		t.Fatalf("admission after capacity released: %v", err)
	}
}

func TestCancellationStopsAdmissionButAcceptsInflightResult(t *testing.T) {
	c := newTestCoordinator(t, Config{TaskCapacity: 2, WorkerSlots: 1})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	inc := mustStartWorker(t, c, 0)
	id := mustAdmit(t, c, 1, inc)
	c.RequestCancel()
	if err := c.AdmitTask(TaskID{ScanID: c.Snapshot().ScanID, Ordinal: 2}, inc); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("admit while cancelling error = %v, want ErrNotRunning", err)
	}
	if err := c.AcceptResult(TaskResult{TaskID: id, Incarnation: inc, Outcome: TaskOutcomeSucceeded}); err != nil {
		t.Fatalf("in-flight result while cancelling: %v", err)
	}
	if _, err := c.Finalize(); err != nil {
		t.Fatal(err)
	}
	if err := c.AcceptResult(TaskResult{TaskID: id, Incarnation: inc, Outcome: TaskOutcomeSucceeded}); !errors.Is(err, ErrLateResult) {
		t.Fatalf("late result error = %v, want ErrLateResult", err)
	}
	if err := c.AcceptResult(TaskResult{TaskID: TaskID{ScanID: c.Snapshot().ScanID, Ordinal: 3}, Incarnation: inc, Outcome: TaskOutcomeSucceeded}); !errors.Is(err, ErrLateResult) {
		t.Fatalf("late unknown result error = %v, want ErrLateResult", err)
	}
	if _, err := c.StartWorker(0); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("start worker after terminal error = %v, want ErrNotRunning", err)
	}
	if err := c.AdmitTask(TaskID{ScanID: c.Snapshot().ScanID, Ordinal: 4}, inc); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("admit after terminal error = %v, want ErrNotRunning", err)
	}
}

func TestWorkerOperationsRequireRunningScan(t *testing.T) {
	c := newTestCoordinator(t, Config{TaskCapacity: 1, WorkerSlots: 1})
	if _, err := c.StartWorker(0); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("idle StartWorker error = %v, want ErrNotRunning", err)
	}
	if err := c.StopWorker(0); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("idle StopWorker error = %v, want ErrNotRunning", err)
	}
}

func TestConcurrentResultAcceptanceIsExactlyOnce(t *testing.T) {
	c := newTestCoordinator(t, Config{TaskCapacity: 2, WorkerSlots: 1})
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	inc := mustStartWorker(t, c, 0)
	id := mustAdmit(t, c, 1, inc)
	result := TaskResult{TaskID: id, Incarnation: inc, Outcome: TaskOutcomeSucceeded}

	const workers = 32
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- c.AcceptResult(result)
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	duplicates := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, ErrDuplicateResult):
			duplicates++
		default:
			t.Fatalf("unexpected concurrent result error: %v", err)
		}
	}
	if accepted != 1 || duplicates != workers-1 {
		t.Fatalf("accepted=%d duplicates=%d, want 1 and %d", accepted, duplicates, workers-1)
	}
}

func TestManagerCancelDelegatesToCurrentScan(t *testing.T) {
	m := NewManager()
	if _, err := m.Start(Config{ScanID: "scan-1", TaskCapacity: 1, WorkerSlots: 1}); err != nil {
		t.Fatal(err)
	}
	snap, err := m.Cancel("scan-1")
	if err != nil {
		t.Fatalf("Manager.Cancel: %v", err)
	}
	if snap.Status != scanmodel.StatusCancelling {
		t.Fatalf("cancel status = %q, want cancelling", snap.Status)
	}
}
