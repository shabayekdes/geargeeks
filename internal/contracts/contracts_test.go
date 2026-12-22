package contracts_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/contracts"
)

const goldenPath = "testdata/binding_proof.golden.txt"

func TestConstantsMatchApprovedContract(t *testing.T) {
	if contracts.ContractVersion != 1 {
		t.Fatalf("ContractVersion = %d, want 1", contracts.ContractVersion)
	}
	if contracts.EventNameScanProgress != "scan:progress" {
		t.Fatalf("progress event = %q", contracts.EventNameScanProgress)
	}
	if contracts.EventNameScanTerminal != "scan:terminal" {
		t.Fatalf("terminal event = %q", contracts.EventNameScanTerminal)
	}
	if contracts.MaxSafeInteger != 9007199254740991 {
		t.Fatalf("MaxSafeInteger = %d", contracts.MaxSafeInteger)
	}
}

func TestHistoryDTOFieldSetMatchesOQ04(t *testing.T) {
	got := fieldNames(reflect.TypeOf(contracts.HistoryRecord{}))
	want := []string{
		"DedupState",
		"DirectoriesScanned",
		"DurationMilliseconds",
		"ErrorCounts",
		"FilesScanned",
		"FinishedAt",
		"HardlinkAccountedSizeBytes",
		"LogicalSizeBytes",
		"ScanID",
		"StartedAt",
		"Status",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("HistoryRecord fields = %v, want %v", got, want)
	}
	for _, forbidden := range []string{
		"AnalyzedSizeBytes",
		"Categories",
		"Category",
		"CategoryID",
		"Extension",
		"FileName",
		"LargeFile",
		"Message",
		"Name",
		"Path",
		"SchemaVersion",
		"WarningCount",
	} {
		for _, field := range got {
			if strings.Contains(field, forbidden) {
				t.Fatalf("forbidden history DTO field %q contains %q", field, forbidden)
			}
		}
	}
}

func TestBindingProofHistoryContractHasNoProhibitedFields(t *testing.T) {
	proof := renderBindingProof()
	if strings.Contains(proof, "HistoryCategory") {
		t.Fatal("binding proof must not define a HistoryCategory interface")
	}
	fields := extractInterfaceFields(t, proof, "HistoryRecord")
	want := []string{
		"DedupState",
		"DirectoriesScanned",
		"DurationMilliseconds",
		"ErrorCounts",
		"FilesScanned",
		"FinishedAt",
		"HardlinkAccountedSizeBytes",
		"LogicalSizeBytes",
		"ScanID",
		"StartedAt",
		"Status",
	}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("binding proof HistoryRecord fields = %v, want %v", fields, want)
	}
	for _, forbidden := range []string{
		"AnalyzedSizeBytes",
		"Categories",
		"CategoryID",
		"Extension",
		"FileName",
		"LargeFile",
		"Message",
		"Name",
		"Path",
		"SchemaVersion",
		"WarningCount",
	} {
		for _, field := range fields {
			if strings.Contains(field, forbidden) {
				t.Fatalf("forbidden binding proof HistoryRecord field %q contains %q", field, forbidden)
			}
		}
	}
}

func fieldNames(t reflect.Type) []string {
	out := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		out = append(out, t.Field(i).Name)
	}
	sort.Strings(out)
	return out
}

func extractInterfaceFields(t *testing.T, proof, interfaceName string) []string {
	t.Helper()
	header := "export interface " + interfaceName + " {\n"
	start := strings.Index(proof, header)
	if start < 0 {
		t.Fatalf("binding proof has no %s interface", interfaceName)
	}
	rest := proof[start+len(header):]
	end := strings.Index(rest, "}\n")
	if end < 0 {
		t.Fatalf("binding proof %s interface is unterminated", interfaceName)
	}
	var fields []string
	for _, line := range strings.Split(rest[:end], "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			t.Fatalf("unexpected binding proof field line %q", line)
		}
		fields = append(fields, strings.Trim(parts[0], `"`))
	}
	sort.Strings(fields)
	return fields
}

func TestBindingProofIsDeterministicAndMatchesGolden(t *testing.T) {
	first := renderBindingProof()
	second := renderBindingProof()
	if first != second {
		t.Fatal("binding proof rendering is not deterministic")
	}
	if os.Getenv("UPDATE_BINDING_PROOF") == "1" {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, []byte(first), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read binding proof golden: %v", err)
	}
	if first != string(want) {
		t.Fatalf("binding proof drifted from golden fixture\ngot:\n%s\nwant:\n%s", first, want)
	}
}

func renderBindingProof() string {
	var b strings.Builder
	b.WriteString("// Deterministic Wails-v3-shaped binding proof fixture.\n")
	b.WriteString("// Rendered from internal/contracts DTOs by TestBindingProof; not a Wails CLI artifact.\n\n")
	fmt.Fprintf(&b, "export const ContractVersion = %d;\n", contracts.ContractVersion)
	fmt.Fprintf(&b, "export const EventNameScanProgress = %q;\n", contracts.EventNameScanProgress)
	fmt.Fprintf(&b, "export const EventNameScanTerminal = %q;\n\n", contracts.EventNameScanTerminal)

	types := []reflect.Type{
		reflect.TypeOf(contracts.SizeMeasures{}),
		reflect.TypeOf(contracts.ErrorClassCount{}),
		reflect.TypeOf(contracts.ScanErrorSample{}),
		reflect.TypeOf(contracts.ScanErrorSummary{}),
		reflect.TypeOf(contracts.ScanSnapshot{}),
		reflect.TypeOf(contracts.ScanProgressEvent{}),
		reflect.TypeOf(contracts.ScanTerminalEvent{}),
		reflect.TypeOf(contracts.LargestFileItem{}),
		reflect.TypeOf(contracts.LargestFilesQuery{}),
		reflect.TypeOf(contracts.LargestFilesResult{}),
		reflect.TypeOf(contracts.DirectoryQuery{}),
		reflect.TypeOf(contracts.DirectoryBreadcrumb{}),
		reflect.TypeOf(contracts.DirectorySummary{}),
		reflect.TypeOf(contracts.DirectoryChildItem{}),
		reflect.TypeOf(contracts.DirectoryResult{}),
		reflect.TypeOf(contracts.HistoryRecord{}),
		reflect.TypeOf(contracts.VolumeCapacity{}),
		reflect.TypeOf(contracts.VolumeInodes{}),
		reflect.TypeOf(contracts.VolumeInfo{}),
		reflect.TypeOf(contracts.VolumeOverview{}),
		reflect.TypeOf(contracts.ProviderInfo{}),
		reflect.TypeOf(contracts.CleanupCandidate{}),
		reflect.TypeOf(contracts.ProtectedPathVerdict{}),
		reflect.TypeOf(contracts.CleanupPreview{}),
		reflect.TypeOf(contracts.CleanupPreviewItem{}),
		reflect.TypeOf(contracts.CleanupDryRunResult{}),
		reflect.TypeOf(contracts.CleanupDryRunItemOutcome{}),
		reflect.TypeOf(contracts.ConfirmationToken{}),
		reflect.TypeOf(contracts.RevalidationResult{}),
		reflect.TypeOf(contracts.AuditIntent{}),
		reflect.TypeOf(contracts.AuditItemOutcome{}),
		reflect.TypeOf(contracts.AuditRecord{}),
	}
	for _, typ := range types {
		fmt.Fprintf(&b, "export interface %s {\n", typ.Name())
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			fmt.Fprintf(&b, "    %q: %s;\n", field.Name, tsType(field.Type))
		}
		b.WriteString("}\n\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func tsType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "number"
	case reflect.Slice:
		return tsType(t.Elem()) + "[] | null"
	case reflect.Struct:
		return t.Name()
	default:
		panic(fmt.Sprintf("unsupported binding proof type %s", t))
	}
}
