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
	"internal/contracts":         {},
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
	"internal/storage/volume": {
		"internal/storage/fsmeta": true,
	},
	"internal/history": {
		"internal/storage/scanmodel": true,
	},
	"internal/app": {
		"internal/contracts":         true,
		"internal/history":           true,
		"internal/platform/linuxfs":  true,
		"internal/storage/analyzer":  true,
		"internal/storage/fsmeta":    true,
		"internal/storage/scan":      true,
		"internal/storage/scanmodel": true,
		"internal/storage/volume":    true,
		"internal/safety/paths":      true,
	},
	"internal/platform/linuxfs": {
		"internal/storage/fsmeta": true,
	},
	"internal/safety/paths": {
		"internal/contracts":      true,
		"internal/storage/fsmeta": true,
	},
}

// allowedMainImports restricts the root Wails desktop entrypoint (package main)
// strictly to composition wiring and the Wails v3 application package.
var allowedMainImports = map[string]bool{
	"context": true,
	"embed":   true,
	"log":     true,
	"time":    true,
	"github.com/wailsapp/wails/v3/pkg/application": true,
	modulePath + "/internal/app":                   true,
	modulePath + "/internal/contracts":             true,
}

// approvedGoModules is the exact Phase 3A module allowlist (Wails v3.1.0 + its
// required transitive dependencies only). Any unapproved dependency fails tests.
var approvedGoModules = map[string]bool{
	modulePath:                     true,
	"github.com/wailsapp/wails/v3": true,
	"github.com/coder/websocket":   true,
	"github.com/ebitengine/purego": true,
	"github.com/go-ole/go-ole":     true,
	"github.com/godbus/dbus/v5":    true,
	"golang.org/x/sys":             true,
	"golang.org/x/term":            true,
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
			if strings.HasPrefix(importPath, modulePath+"/internal/platform/") && relDir != "internal/app" {
				t.Errorf("%s imports platform package %q outside composition root", path, importPath)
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

	// Verify root main.go imports only the approved desktop composition surface.
	mainPath := filepath.Join(root, "main.go")
	parsedMain, err := parser.ParseFile(token.NewFileSet(), mainPath, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	for _, spec := range parsedMain.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Errorf("main.go: invalid import literal %s: %v", spec.Path.Value, err)
			continue
		}
		if !allowedMainImports[importPath] {
			t.Errorf("main.go imports unapproved package %q", importPath)
		}
	}

	// Guard against accidental checked-in persistence or cleanup packages.
	if _, err := os.Stat(filepath.Join(root, "internal", "persistence")); err == nil {
		t.Error("internal/persistence must not exist in Phase 3A")
	}
}

func TestNoSQLOrUnapprovedDependenciesInGoMod(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	content := strings.ToLower(string(data))
	for _, forbidden := range []string{"sqlite", "modernc.org/sql", "mattn"} {
		if strings.Contains(content, forbidden) {
			t.Fatalf("go.mod contains forbidden SQLite dependency hint %q:\n%s", forbidden, data)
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

	// Direct and indirect module requirements in go.mod must stay strictly inside
	// the owner-approved Phase 3A module allowlist.
	goModBytes, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(goModBytes), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "module ") || strings.HasPrefix(trimmed, "go ") || trimmed == "require (" || trimmed == ")" {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, "require ")
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		if !approvedGoModules[fields[0]] {
			t.Errorf("unapproved module requirement in go.mod: %q", fields[0])
		}
	}

	// Compiled dependency graph of the entire binary (including package main)
	// must link ONLY approved modules and ZERO SQLite packages.
	compiledModules := strings.Fields(runGo(
		"list", "-deps", "-f", "{{if and (not .Standard) .Module}}{{.Module.Path}}{{end}}", "./...",
	))
	seenMods := map[string]bool{}
	for _, mod := range compiledModules {
		if seenMods[mod] {
			continue
		}
		seenMods[mod] = true
		if !approvedGoModules[mod] {
			t.Errorf("unapproved compiled module dependency in actual build graph: %q", mod)
		}
		if strings.Contains(strings.ToLower(mod), "sqlite") {
			t.Errorf("compiled build graph links forbidden SQLite module: %q", mod)
		}
	}

	// All packages under ./internal/... must have ZERO external non-standard dependencies
	// (Wails v3 runtime is confined strictly to root package main).
	internalDeps := strings.Fields(runGo(
		"list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "./internal/...",
	))
	seenDeps := map[string]bool{}
	for _, dep := range internalDeps {
		if seenDeps[dep] {
			continue
		}
		seenDeps[dep] = true
		if dep == modulePath || strings.HasPrefix(dep, modulePath+"/internal/") {
			continue
		}
		t.Errorf("internal/... has forbidden non-standard external dependency: %q", dep)
	}

	// Verify direct import edges for every internal package.
	listing := strings.TrimSpace(runGo(
		"list", "-f", "{{.ImportPath}}|{{join .Imports \" \"}}", "./internal/...",
	))
	for _, line := range strings.Split(listing, "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		pkgPath := parts[0]
		if !strings.HasPrefix(pkgPath, modulePath+"/internal/") {
			t.Errorf("unexpected package in internal package graph: %q", pkgPath)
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
			if strings.HasPrefix(imp, modulePath+"/internal/platform/") && relPkg != "internal/app" {
				t.Errorf("%s actually imports platform package %q outside composition root", relPkg, imp)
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
