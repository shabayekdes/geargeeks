package scanmodel

import "testing"

func TestStatusVocabularyAndTerminality(t *testing.T) {
	nonTerminal := []Status{StatusIdle, StatusRunning, StatusCancelling}
	for _, s := range nonTerminal {
		if !s.Valid() {
			t.Fatalf("status %q should be valid", s)
		}
		if s.Terminal() {
			t.Fatalf("status %q should be non-terminal", s)
		}
	}
	terminal := []Status{StatusComplete, StatusPartial, StatusCancelled, StatusFailed}
	for _, s := range terminal {
		if !s.Valid() {
			t.Fatalf("status %q should be valid", s)
		}
		if !s.Terminal() {
			t.Fatalf("status %q should be terminal", s)
		}
	}
	if Status("completed").Valid() {
		t.Fatal("legacy completed status must not be valid")
	}
	if Status("").Valid() {
		t.Fatal("empty status must not be valid")
	}
}

func TestPhaseVocabulary(t *testing.T) {
	for _, p := range []Phase{PhaseDiscovery, PhaseAnalysis, PhaseAggregation, PhaseFinalized} {
		if !p.Valid() {
			t.Fatalf("phase %q should be valid", p)
		}
	}
	for _, p := range []Phase{"", "hashing", "complete"} {
		if p.Valid() {
			t.Fatalf("phase %q must not be valid", p)
		}
	}
}

func TestDedupStates(t *testing.T) {
	for _, d := range []DedupState{DedupExact, DedupCapped, DedupUnsupported, DedupUnavailable} {
		if !d.Valid() {
			t.Fatalf("dedup state %q should be valid", d)
		}
	}
	if DedupExact.DegradesAccounting() {
		t.Fatal("exact dedup must not degrade accounting")
	}
	for _, d := range []DedupState{DedupCapped, DedupUnsupported, DedupUnavailable} {
		if !d.DegradesAccounting() {
			t.Fatalf("dedup state %q should degrade accounting", d)
		}
	}
	if !DedupCapped.Approximate() {
		t.Fatal("capped dedup must be marked approximate")
	}
	if DedupExact.Approximate() {
		t.Fatal("exact dedup must not be approximate")
	}
	if DedupState("").Valid() {
		t.Fatal("empty dedup state must not be valid")
	}
}

func TestErrorClassesAndOperations(t *testing.T) {
	classes := []ErrorClass{
		ErrClassInvalidRequest,
		ErrClassPermissionDenied,
		ErrClassNotFound,
		ErrClassIO,
		ErrClassUnsupported,
		ErrClassResourceLimit,
		ErrClassInternal,
	}
	for _, c := range classes {
		if !c.Valid() {
			t.Fatalf("error class %q should be valid", c)
		}
	}
	if ErrorClass("PermissionDenied").Valid() || ErrorClass("").Valid() {
		t.Fatal("unknown error classes must be rejected")
	}
	ops := []ErrorOp{
		OpValidateRoot,
		OpOpenDir,
		OpReadDir,
		OpStatEntry,
		OpVolumeInfo,
		OpFinalize,
	}
	for _, op := range ops {
		if !op.Valid() {
			t.Fatalf("error op %q should be valid", op)
		}
	}
	if ErrorOp("statx").Valid() || ErrorOp("").Valid() {
		t.Fatal("unknown error operations must be rejected")
	}
}
