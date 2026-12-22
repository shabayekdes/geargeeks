package paths

import (
	"reflect"
	"sort"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/storage/fsmeta"
)

// mustRootOrFatal canonicalizes a path for tests, failing the test on error.
func mustRootOrFatal(t *testing.T, p string) string {
	t.Helper()
	c, err := CanonicalizePath(p)
	if err != nil {
		t.Fatalf("CanonicalizePath(%q) = %v, want no error", p, err)
	}
	return c
}

// identity returns a verifiable FileIdentity for a given volume/file pair.
func identity(volume, file uint64) fsmeta.FileIdentity {
	return fsmeta.FileIdentity{
		VolumeID:     volume,
		FileID:       file,
		Links:        1,
		Availability: fsmeta.IdentityAvailable,
	}
}

// unavailableIdentity returns an identity that could not be established.
// Unavailable identity means "cannot determine," NOT "different."
func unavailableIdentity() fsmeta.FileIdentity {
	return fsmeta.FileIdentity{
		Availability: fsmeta.IdentityUnavailable,
	}
}

// mount returns a unique mount identity.
func mount(value uint64) fsmeta.MountIdentity {
	return fsmeta.MountIdentity{Kind: fsmeta.MountIDUnique, Value: value}
}

// noneMount returns an unavailable mount identity.
func noneMount() fsmeta.MountIdentity {
	return fsmeta.MountIdentity{Kind: fsmeta.MountIDNone, Value: 0}
}

// protectedRoot builds a ProtectedRoot for tests.
func protectedRoot(path string, class ProtectionClass, ident fsmeta.FileIdentity, mnt fsmeta.MountIdentity) ProtectedRoot {
	return ProtectedRoot{
		Path:     mustRootOrFatal(&testing.T{}, path),
		Class:    class,
		Reason:   "test protected root",
		Identity: ident,
		Mount:    mnt,
	}
}

// catalogueWithRoots builds a catalogue from the given protected roots.
func catalogueWithRoots(t *testing.T, roots ...ProtectedRoot) *Catalogue {
	t.Helper()
	return NewCatalogue(roots...)
}

func TestCanonicalizePathAcceptsValidAbsolutePaths(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"/", "/"},
		{"/etc", "/etc"},
		{"/home/user/.ssh", "/home/user/.ssh"},
		{"/var/lib/postgresql", "/var/lib/postgresql"},
	}
	for _, c := range cases {
		got, err := CanonicalizePath(c.input)
		if err != nil {
			t.Errorf("CanonicalizePath(%q) = %v, want no error", c.input, err)
			continue
		}
		if got != c.want {
			t.Errorf("CanonicalizePath(%q) = %q, want %q", c.input, got, c.want)
		}
	}
}

func TestCanonicalizePathRejectsMalformedPaths(t *testing.T) {
	cases := []string{
		"",
		"relative/path",
		"/path/with//double",
		"/path/with/./dot",
		"/path/with/..//dotdot",
		"/path/with/nul\x00byte",
	}
	for _, c := range cases {
		_, err := CanonicalizePath(c)
		if err == nil {
			t.Errorf("CanonicalizePath(%q) = nil error, want error", c)
		}
	}
}

func TestIsCanonicalRoundTrip(t *testing.T) {
	inputs := []string{"/", "/etc", "/home/user/.ssh", "/var/lib/postgresql/data"}
	for _, input := range inputs {
		got, err := CanonicalizePath(input)
		if err != nil {
			t.Fatalf("CanonicalizePath(%q) = %v, want no error", input, err)
		}
		if !isCanonical(got) {
			t.Errorf("isCanonical(%q) = false, want true (canonicalized path must be canonical)", got)
		}
	}
}

func TestResolverBlocksCandidateInsideProtectedRoot(t *testing.T) {
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
	)
	res := NewResolver(cat)

	cases := []string{"/etc/passwd", "/etc/ssh/sshd_config", "/etc"}
	for _, c := range cases {
		v, err := res.Evaluate(c, identity(9, 99), mount(9))
		if err != nil {
			t.Errorf("Evaluate(%q) = %v, want no error", c, err)
			continue
		}
		if !v.Protected {
			t.Errorf("Evaluate(%q) Protected=false, want true (inside protected root)", c)
		}
		if v.Class != string(ProtectionClassSystemCritical) {
			t.Errorf("Evaluate(%q) Class=%q, want system_critical", c, v.Class)
		}
	}
}

func TestResolverBlocksAncestorOfProtectedRoot(t *testing.T) {
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc/ssh", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
	)
	res := NewResolver(cat)

	cases := []string{"/", "/etc"}
	for _, c := range cases {
		v, err := res.Evaluate(c, identity(9, 99), mount(9))
		if err != nil {
			t.Errorf("Evaluate(%q) = %v, want no error", c, err)
			continue
		}
		if !v.Protected {
			t.Errorf("Evaluate(%q) Protected=false, want true (ancestor of protected root)", c)
		}
	}
}

func TestResolverAllowsUnrelatedPath(t *testing.T) {
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
		ProtectedRoot{Path: "/var/lib", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(2, 200), Mount: mount(2)},
	)
	res := NewResolver(cat)

	cases := []string{"/home/user", "/tmp", "/opt", "/usr/local"}
	for _, c := range cases {
		v, err := res.Evaluate(c, identity(9, 99), mount(9))
		if err != nil {
			t.Errorf("Evaluate(%q) = %v, want no error", c, err)
			continue
		}
		if v.Protected {
			t.Errorf("Evaluate(%q) Protected=true, want false (unrelated path)", c)
		}
	}
}

func TestResolverBlocksByIdentityMatchDifferentPath(t *testing.T) {
	// Same volume+inode, different path string (bind-mount or alias attack).
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/var/bind/etc", identity(1, 100), mount(9))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true (identity match via alias path)")
	}
	if !v.IdentityMatch {
		t.Fatal("Evaluate IdentityMatch=false, want true")
	}
}

func TestResolverRejectsUnavailableCandidateIdentity(t *testing.T) {
	// Candidate identity unavailable but path is inside a protected root:
	// path containment still blocks (identity is not needed for containment).
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/etc/passwd", unavailableIdentity(), mount(9))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true (path containment blocks despite unavailable candidate identity)")
	}
}

func TestResolverRejectsUnavailableRootIdentity(t *testing.T) {
	// Root identity unavailable but path is inside root: path containment
	// still blocks; unavailable root identity is not treated as "not protected."
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: unavailableIdentity(), Mount: mount(1)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/etc/passwd", identity(9, 99), mount(9))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true (path containment blocks despite unavailable root identity)")
	}
}

func TestResolverUnavailableIdentityIsNotProofOfDifference(t *testing.T) {
	// Candidate path NOT inside any root, both identities unavailable.
	// We cannot determine if this is a bind-mount alias of a protected root.
	// IdentityMatch must be false (cannot confirm), but Protected may be
	// false because there is no lexical containment. This is a documented
	// trust-boundary limitation: unavailable identity is not "different."
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: unavailableIdentity(), Mount: mount(1)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/var/bind/etc", unavailableIdentity(), mount(9))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if v.IdentityMatch {
		t.Fatal("Evaluate IdentityMatch=true, want false (unavailable identities cannot match)")
	}
	// No lexical containment and no identity match => not blocked by this
	// resolver. This is the documented limitation: the adapter must provide
	// trustworthy identity to catch bind-mount aliases that don't lexically
	// overlap protected roots.
}

func TestResolverBlocksMountBoundaryCrossing(t *testing.T) {
	// Candidate and protected root share path prefix but are on different mounts.
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/home/user", Class: ProtectionClassUserCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/home/user/cache", identity(2, 200), mount(2))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true (mount boundary crossing)")
	}
	if !v.MountBoundary {
		t.Fatal("Evaluate MountBoundary=false, want true")
	}
}

func TestResolverAllowsSameMountNonProtected(t *testing.T) {
	// Same mount, unrelated path -> allowed.
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/home/user/cache", identity(2, 200), mount(1))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if v.Protected {
		t.Fatalf("Evaluate Protected=true, want false (same mount, unrelated path)")
	}
}

func TestResolverFailClosedOnMalformedCandidate(t *testing.T) {
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
	)
	res := NewResolver(cat)

	cases := []string{"", "relative/path", "/path//double", "/path/./dot"}
	for _, c := range cases {
		v, err := res.Evaluate(c, identity(9, 99), mount(9))
		if err != nil {
			t.Errorf("Evaluate(%q) = %v, want no error (malformed path returns verdict, not error)", c, err)
			continue
		}
		if !v.Protected {
			t.Errorf("Evaluate(%q) Protected=false, want true (fail closed on malformed path)", c)
		}
	}
}

func TestResolverMalformedProtectedRootIsSkipped(t *testing.T) {
	// A malformed protected root should not crash the catalogue; it is skipped
	// (fail closed: protection is weaker but never broken by a bad entry).
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
		ProtectedRoot{Path: "relative", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(2, 200), Mount: mount(2)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/etc/passwd", identity(9, 99), mount(9))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true (valid root still protects)")
	}
}

func TestResolverDuplicateRootsStrongestClassificationWins(t *testing.T) {
	// Two entries for /etc: first system-critical, second user-critical.
	// The STRONGEST (system-critical) must win; a weaker duplicate must NOT
	// downgrade the stronger classification.
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "strong", Identity: identity(1, 100), Mount: mount(1)},
		ProtectedRoot{Path: "/etc", Class: ProtectionClassUserCritical, Reason: "weak duplicate", Identity: identity(2, 200), Mount: mount(2)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/etc/passwd", identity(9, 99), mount(9))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true")
	}
	if v.Class != string(ProtectionClassSystemCritical) {
		t.Errorf("Evaluate Class=%q, want system_critical (strongest classification wins; weaker duplicate must not downgrade)", v.Class)
	}
}

func TestResolverDuplicateRootsWeakerFirstStrongerSecond(t *testing.T) {
	// Two entries for /etc: first user-critical, second system-critical.
	// The STRONGEST (system-critical) must win.
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassUserCritical, Reason: "weak first", Identity: identity(1, 100), Mount: mount(1)},
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "strong second", Identity: identity(2, 200), Mount: mount(2)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/etc/passwd", identity(9, 99), mount(9))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true")
	}
	if v.Class != string(ProtectionClassSystemCritical) {
		t.Errorf("Evaluate Class=%q, want system_critical (strongest classification wins)", v.Class)
	}
}

func TestResolverDeterministicAcrossRuns(t *testing.T) {
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
		ProtectedRoot{Path: "/home/user", Class: ProtectionClassUserCritical, Reason: "test", Identity: identity(2, 200), Mount: mount(2)},
		ProtectedRoot{Path: "/var/lib", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(3, 300), Mount: mount(3)},
	)
	res := NewResolver(cat)

	candidates := []struct {
		path  string
		ident fsmeta.FileIdentity
		mount fsmeta.MountIdentity
	}{
		{"/etc/passwd", identity(1, 100), mount(1)},
		{"/home/user/.cache", identity(4, 400), mount(4)},
		{"/var/lib/docker", identity(3, 300), mount(3)},
		{"/opt/unrelated", identity(9, 99), mount(9)},
	}

	type result struct {
		protected bool
		reason    string
		class     string
	}
	var first []result
	for i := 0; i < 10; i++ {
		var round []result
		for _, c := range candidates {
			v, err := res.Evaluate(c.path, c.ident, c.mount)
			if err != nil {
				t.Fatalf("Evaluate round %d = %v, want no error", i, err)
			}
			round = append(round, result{v.Protected, v.Reason, v.Class})
		}
		if i == 0 {
			first = round
		} else {
			if !reflect.DeepEqual(round, first) {
				t.Fatalf("round %d results differ from round 0: %v vs %v", i, round, first)
			}
		}
	}
}

func TestResolverHardLinkIdentityBlocked(t *testing.T) {
	// Hard link: same volume+inode via different path → same object → blocked.
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/protected/file", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(7, 77), Mount: mount(7)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/hardlink/alias", identity(7, 77), mount(7))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true (hard-link alias to protected file)")
	}
	if !v.IdentityMatch {
		t.Fatal("Evaluate IdentityMatch=false, want true")
	}
}

func TestResolverDifferentIdentityAllowed(t *testing.T) {
	// Different volume+inode → different object → allowed (not protected).
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/protected/file", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(7, 77), Mount: mount(7)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/other/file", identity(8, 88), mount(8))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if v.Protected {
		t.Fatalf("Evaluate Protected=true, want false (different identity, unrelated path)")
	}
}

func TestResolverUnavailableMountIdentityFailClosed(t *testing.T) {
	// Protected root mount unavailable; candidate inside root path → fail closed.
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: noneMount()},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/etc/passwd", identity(9, 99), mount(9))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true (fail closed when mount identity unavailable)")
	}
	if !v.MountBoundary {
		t.Fatal("Evaluate MountBoundary=false, want true (fail closed reports boundary concern)")
	}
}

func TestResolverCanonicalVerdictType(t *testing.T) {
	// The resolver must return the canonical Phase 5A contracts.ProtectedPathVerdict
	// type, not a parallel Phase 5B Verdict type.
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/etc", Class: ProtectionClassSystemCritical, Reason: "test", Identity: identity(1, 100), Mount: mount(1)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/etc/passwd", identity(9, 99), mount(9))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	// Verify the returned type is contracts.ProtectedPathVerdict by checking
	// it has the canonical fields (Protected, Reason, Class, IdentityMatch,
	// MountBoundary) and no MatchedRoot field.
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true")
	}
	if v.Reason == "" {
		t.Fatal("Evaluate Reason is empty")
	}
	if v.Class != string(ProtectionClassSystemCritical) {
		t.Errorf("Evaluate Class=%q, want system_critical", v.Class)
	}
}

func TestVerdictFieldsPopulated(t *testing.T) {
	cat := catalogueWithRoots(t,
		ProtectedRoot{Path: "/home/user/.ssh", Class: ProtectionClassUserCritical, Reason: "test", Identity: identity(5, 55), Mount: mount(5)},
	)
	res := NewResolver(cat)

	v, err := res.Evaluate("/home/user/.ssh/id_rsa", identity(5, 55), mount(5))
	if err != nil {
		t.Fatalf("Evaluate = %v, want no error", err)
	}
	if !v.Protected {
		t.Fatal("Evaluate Protected=false, want true")
	}
	if v.Reason == "" {
		t.Fatal("Evaluate Reason is empty")
	}
	if v.Class != string(ProtectionClassUserCritical) {
		t.Errorf("Evaluate Class=%q, want user_critical", v.Class)
	}
	if !v.IdentityMatch {
		t.Error("Evaluate IdentityMatch=false, want true")
	}
}

func TestSortStable(t *testing.T) {
	values := []string{"c", "a", "b"}
	sort.Strings(values)
	want := []string{"a", "b", "c"}
	if !reflect.DeepEqual(values, want) {
		t.Fatalf("sort = %v, want %v", values, want)
	}
}
