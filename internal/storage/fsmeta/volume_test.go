package fsmeta

import "testing"

func TestVolumeEnumsValidation(t *testing.T) {
	for _, m := range []AccessMode{AccessModeReadWrite, AccessModeReadOnly, AccessModeUnknown} {
		if !m.Valid() {
			t.Errorf("AccessMode(%q).Valid() = false, want true", m)
		}
	}
	if AccessMode("invalid").Valid() {
		t.Error("invalid AccessMode reported valid")
	}

	for _, ts := range []TriState{TriStateYes, TriStateNo, TriStateUnknown} {
		if !ts.Valid() {
			t.Errorf("TriState(%q).Valid() = false, want true", ts)
		}
	}
	if TriState("maybe").Valid() {
		t.Error("invalid TriState reported valid")
	}

	for _, k := range []MountSourceKind{
		MountSourceBlock,
		MountSourceLoop,
		MountSourceNetwork,
		MountSourcePseudo,
		MountSourceOther,
	} {
		if !k.Valid() {
			t.Errorf("MountSourceKind(%q).Valid() = false, want true", k)
		}
	}
	if MountSourceKind("remote").Valid() {
		t.Error("invalid MountSourceKind reported valid")
	}
}
