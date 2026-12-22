package app

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/shabayekdes/geargeeks"

var allowedInternalImports = map[string]map[string]bool{
	"internal/storage/fsmeta":    {},
	"internal/storage/scanmodel": {},
	"internal/storage/analyzer": {
		"internal/storage/fsmeta":    true,
		"internal/storage/scanmodel": true,
	},
	"internal/storage/scan": {
		"internal/storage/fsmeta":    true,
		"internal/storage/scanmodel": true,
	},
	"internal/history": {
		"internal/storage/scanmodel": true,
	},
	"internal/contracts": {},
	"internal/app": {
		"internal/contracts":         true,
		"internal/history":           true,
		"internal/storage/analyzer":  true,
		"internal/storage/scan":      true,
		"internal/storage/scanmodel": true,
	},
	"internal/platform/linuxfs": {
		"internal/storage/fsmeta": true,
	},
}

// platformSyscallPackages lists the only packages allowed to import stdlib
// syscall for read-only metadata primitives. Domain, history, contracts, and
// app packages remain strictly forbidden from importing syscall or os.
var platformSyscallPackages = map[string]bool{
	"internal/platform/linuxfs": true,
}

var forbiddenExact = map[string]bool{
	"database/sql": true,
	"os/exec":      true,
	"os":           true,
	"syscall":      true,
	"net":          true,
	"net/http":     true,
}

var forbiddenPrefixes = []string{
	"github.com/wailsapp/",
	"golang.org/x/sys/",
	"github.com/shabayekdes/geargeeks/internal/platform/",
	"github.com/shabayekdes/geargeeks/internal/persistence/",
}

func TestProductionImportBoundaries(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	internalDir := filepath.Join(root, "internal")
	seenPackages := map[string]bool{}
	err = filepath.WalkDir(internalDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			name := strings.ToLower(entry.Name())
			for _, banned := range []string{"cleanup", "delete", "trash", "quarantine"} {
				if strings.Contains(name, banned) {
					t.Errorf("forbidden package directory %s", path)
				}
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}
		relDir, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		relDir = filepath.ToSlash(relDir)
		allowed, known := allowedInternalImports[relDir]
		if !known {
			t.Errorf("unexpected production package directory %q (file %s)", relDir, path)
			return nil
		}
		seenPackages[relDir] = true

		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("parse %s: %v", path, err)
			return nil
		}
		for _, spec := range parsed.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Errorf("%s: invalid import literal %s: %v", path, spec.Path.Value, err)
				continue
			}
			if forbiddenExact[importPath] && !(importPath == "syscall" && platformSyscallPackages[relDir]) {
				t.Errorf("%s imports forbidden package %q", path, importPath)
			}
			for _, prefix := range forbiddenPrefixes {
				if strings.HasPrefix(importPath, prefix) {
					t.Errorf("%s imports forbidden package %q", path, importPath)
				}
			}
			lower := strings.ToLower(importPath)
			if strings.Contains(lower, "sqlite") {
				t.Errorf("%s imports forbidden SQLite package %q", path, importPath)
			}
			if strings.HasPrefix(importPath, modulePath+"/internal/") {
				internalTarget := strings.TrimPrefix(importPath, modulePath+"/")
				if !allowed[internalTarget] {
					t.Errorf("%s: import edge %q -> %q is not allowed", path, relDir, internalTarget)
				}
			}
			if strings.HasPrefix(importPath, modulePath+"/") && !strings.HasPrefix(importPath, modulePath+"/internal/") {
				t.Errorf("%s imports non-internal project package %q (no public SDK in P0)", path, importPath)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for pkg := range allowedInternalImports {
		if !seenPackages[pkg] {
			t.Errorf("expected production package %q was not found", pkg)
		}
	}

	// Guard against accidental checked-in generated UI/platform artifacts.
	if _, err := os.Stat(filepath.Join(root, "internal", "persistence")); err == nil {
		t.Error("internal/persistence must not exist in Phase 1")
	}
}

func TestNoWailsOrSQLImportsInModule(t *testing.T) {
	// This test intentionally uses the static parse above as the authority; it
	// exists as a focused assertion that the module has no direct dependency on
	// Wails or a SQLite driver in go.mod.
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	content := strings.ToLower(string(data))
	for _, forbidden := range []string{"wails", "sqlite", "modernc.org/sql", "mattn"} {
		if strings.Contains(content, forbidden) {
			t.Fatalf("go.mod contains forbidden dependency hint %q:\n%s", forbidden, data)
		}
	}
}

func TestActualGoDependencyGraphHasNoExternalOrForbiddenPackages(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	runGo := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}

	moduleList := strings.Fields(runGo("list", "-m", "-f", "{{.Path}}", "all"))
	for _, module := range moduleList {
		if module != modulePath {
			t.Errorf("unexpected module dependency in actual module graph: %q", module)
		}
	}

	nonStandardDeps := strings.Fields(runGo(
		"list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "./...",
	))
	seenDeps := map[string]bool{}
	for _, dep := range nonStandardDeps {
		if seenDeps[dep] {
			continue
		}
		seenDeps[dep] = true
		if dep == modulePath || strings.HasPrefix(dep, modulePath+"/internal/") {
			continue
		}
		t.Errorf("non-standard dependency outside internal packages: %q", dep)
	}

	listing := strings.TrimSpace(runGo(
		"list", "-f", "{{.ImportPath}}|{{join .Imports \" \"}}", "./...",
	))
	for _, line := range strings.Split(listing, "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		pkgPath := parts[0]
		if !strings.HasPrefix(pkgPath, modulePath+"/internal/") {
			t.Errorf("unexpected package in actual package graph: %q", pkgPath)
			continue
		}
		relPkg := strings.TrimPrefix(pkgPath, modulePath+"/")
		allowed, known := allowedInternalImports[relPkg]
		if !known {
			t.Errorf("unexpected production package in actual package graph: %q", relPkg)
			continue
		}
		if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
			continue
		}
		for _, imp := range strings.Fields(parts[1]) {
			if forbiddenExact[imp] && !(imp == "syscall" && platformSyscallPackages[relPkg]) {
				t.Errorf("%s actually imports forbidden package %q", relPkg, imp)
			}
			for _, prefix := range forbiddenPrefixes {
				if strings.HasPrefix(imp, prefix) {
					t.Errorf("%s actually imports forbidden package %q", relPkg, imp)
				}
			}
			if strings.Contains(strings.ToLower(imp), "sqlite") {
				t.Errorf("%s actually imports SQLite package %q", relPkg, imp)
			}
			if strings.HasPrefix(imp, modulePath+"/internal/") {
				target := strings.TrimPrefix(imp, modulePath+"/")
				if !allowed[target] {
					t.Errorf("%s: actual import edge %q -> %q is not allowed", relPkg, relPkg, target)
				}
			}
			if strings.HasPrefix(imp, modulePath+"/") && !strings.HasPrefix(imp, modulePath+"/internal/") {
				t.Errorf("%s actually imports non-internal project package %q", relPkg, imp)
			}
		}
	}
}
