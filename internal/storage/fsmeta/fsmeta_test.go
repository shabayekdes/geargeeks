package fsmeta

import "testing"

func TestEntryKinds(t *testing.T) {
	valid := []EntryKind{EntryKindRegular, EntryKindDirectory, EntryKindSymlink, EntryKindOther}
	for _, k := range valid {
		if !k.Valid() {
			t.Fatalf("entry kind %q should be valid", k)
		}
	}
	if EntryKind("").Valid() || EntryKind("file").Valid() {
		t.Fatal("unknown entry kinds must be rejected")
	}
}

func TestIdentityAvailability(t *testing.T) {
	for _, a := range []IdentityAvailability{IdentityAvailable, IdentityUnavailable, IdentityUnsupported} {
		if !a.Valid() {
			t.Fatalf("availability %q should be valid", a)
		}
	}
	if IdentityAvailability("").Valid() {
		t.Fatal("empty availability must be invalid")
	}
	id := FileIdentity{VolumeID: 1, FileID: 2, Links: 3, Availability: IdentityAvailable}
	if !id.HasLinkCount() {
		t.Fatal("available identity with positive link count should report a link count")
	}
	id.Links = 0
	if id.HasLinkCount() {
		t.Fatal("zero link count means unknown")
	}
	id.Availability = IdentityUnavailable
	id.Links = 2
	if id.HasLinkCount() {
		t.Fatal("unavailable identity must not expose a trustworthy link count")
	}
}

func TestMountIdentityAvailability(t *testing.T) {
	if (MountIdentity{Kind: MountIDUnique, Value: 7}).Available() != true {
		t.Fatal("unique mount ID should be available")
	}
	if (MountIdentity{Kind: MountIDBasic, Value: 8}).Available() != true {
		t.Fatal("basic mount ID should be available")
	}
	if (MountIdentity{Kind: MountIDDevice, Value: 9}).Available() != true {
		t.Fatal("device fallback should be available for compatibility metadata")
	}
	if (MountIdentity{Kind: MountIDNone, Value: 0}).Available() {
		t.Fatal("none mount identity must not be available")
	}
	if (MountIdentity{Kind: MountIDNone, Value: 1}).Valid() {
		t.Fatal("none mount identity must have no value")
	}
	if (MountIdentity{Kind: MountIDKind("unknown"), Value: 1}).Valid() {
		t.Fatal("unknown mount identity kind must be invalid")
	}
}

func TestDirNodeSharesAncestryAndReconstructsPathsOnDemand(t *testing.T) {
	idA := FileIdentity{VolumeID: 1, FileID: 10, Links: 2, Availability: IdentityAvailable}
	idB := FileIdentity{VolumeID: 1, FileID: 20, Links: 2, Availability: IdentityAvailable}
	idC1 := FileIdentity{VolumeID: 1, FileID: 31, Links: 2, Availability: IdentityAvailable}
	idC2 := FileIdentity{VolumeID: 1, FileID: 32, Links: 2, Availability: IdentityAvailable}

	a := NewChildNode(nil, "a", idA)
	b := NewChildNode(a, "b", idB)
	c1 := NewChildNode(b, "c1", idC1)
	c2 := NewChildNode(b, "c2", idC2)

	if c1.Parent != b || c2.Parent != b || c1.Parent != c2.Parent {
		t.Fatal("sibling DirNodes must share the exact same immutable Parent pointer")
	}
	if a.Depth != 1 || b.Depth != 2 || c1.Depth != 3 || c2.Depth != 3 {
		t.Fatalf("depths = %d/%d/%d/%d, want 1/2/3/3", a.Depth, b.Depth, c1.Depth, c2.Depth)
	}
	if got := c1.RelPath(); got != "a/b/c1" {
		t.Fatalf("c1.RelPath() = %q, want a/b/c1", got)
	}
	if got := c2.DisplayPath("/root"); got != "/root/a/b/c2" {
		t.Fatalf("c2.DisplayPath(/root) = %q, want /root/a/b/c2", got)
	}
	if got := c2.DisplayPath("/"); got != "/a/b/c2" {
		t.Fatalf("c2.DisplayPath(/) = %q, want /a/b/c2", got)
	}
	if (*DirNode)(nil).RelPath() != "" || (*DirNode)(nil).DisplayPath("/root") != "/root" {
		t.Fatal("nil DirNode must represent scan root")
	}
	if c1.SelfBytes() != 72+2 {
		t.Fatalf("SelfBytes = %d, want 74", c1.SelfBytes())
	}
	// Corrupted depth mismatch fails closed (returns nil).
	bad := &DirNode{Parent: a, Name: "bad", Depth: 99}
	if bad.Components() != nil {
		t.Fatal("corrupted DirNode depth must return nil Components")
	}
}
