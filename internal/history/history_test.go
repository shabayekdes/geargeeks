package history

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/shabayekdes/geargeeks/internal/storage/scanmodel"
)

func validRecord() Record {
	started := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	return Record{
		ScanID:                     "scan-1",
		StartedAt:                  started,
		FinishedAt:                 started.Add(2 * time.Second),
		Duration:                   2 * time.Second,
		Status:                     scanmodel.StatusPartial,
		FilesScanned:               10,
		DirectoriesScanned:         3,
		LogicalSizeBytes:           1234,
		HardlinkAccountedSizeBytes: 900,
		DedupState:                 scanmodel.DedupCapped,
		ErrorCounts: []scanmodel.ErrorClassCount{
			{Class: scanmodel.ErrClassPermissionDenied, Count: 1},
		},
	}
}

func TestRecordValidationAcceptsAllowlistedRecord(t *testing.T) {
	if err := validRecord().Validate(); err != nil {
		t.Fatalf("valid record rejected: %v", err)
	}
	if CurrentSchemaVersion != 1 {
		t.Fatalf("CurrentSchemaVersion = %d, want 1", CurrentSchemaVersion)
	}
}

func TestRecordValidationRejectsInvalidFields(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Record)
	}{
		{"empty scan id", func(r *Record) { r.ScanID = "  " }},
		{"arbitrary scan id text", func(r *Record) { r.ScanID = "notes about this scan" }},
		{"scan id without prefix", func(r *Record) { r.ScanID = "1" }},
		{"scan id too long", func(r *Record) {
			r.ScanID = "scan-" + strings.Repeat("a", maxScanIDLength)
		}},
		{"zero started", func(r *Record) { r.StartedAt = time.Time{} }},
		{"zero finished", func(r *Record) { r.FinishedAt = time.Time{} }},
		{"non-UTC started", func(r *Record) {
			r.StartedAt = r.StartedAt.In(time.FixedZone("CET", 3600))
		}},
		{"non-UTC finished", func(r *Record) {
			r.FinishedAt = r.FinishedAt.In(time.FixedZone("CET", 3600))
		}},
		{"finished before started", func(r *Record) {
			r.FinishedAt = r.StartedAt.Add(-time.Second)
			r.Duration = -time.Second
		}},
		{"duration mismatch", func(r *Record) { r.Duration = 3 * time.Second }},
		{"negative duration", func(r *Record) { r.Duration = -1 }},
		{"non-terminal status", func(r *Record) { r.Status = scanmodel.StatusRunning }},
		{"invalid status", func(r *Record) { r.Status = scanmodel.Status("completed") }},
		{"invalid dedup state", func(r *Record) { r.DedupState = scanmodel.DedupState("unknown") }},
		{"empty dedup state", func(r *Record) { r.DedupState = "" }},
		{"invalid error class", func(r *Record) {
			r.ErrorCounts[0].Class = scanmodel.ErrorClass("raw os error")
		}},
		{"zero error count", func(r *Record) { r.ErrorCounts[0].Count = 0 }},
		{"duplicate error class", func(r *Record) {
			r.ErrorCounts = append(r.ErrorCounts, r.ErrorCounts[0])
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := validRecord()
			tc.mutate(&r)
			if err := r.Validate(); !errors.Is(err, ErrInvalidRecord) {
				t.Fatalf("Validate() error = %v, want ErrInvalidRecord", err)
			}
		})
	}
}

func TestRecordFieldAllowlistMatchesOQ04(t *testing.T) {
	gotRecord := fieldNames(reflect.TypeOf(Record{}))
	wantRecord := []string{
		"DedupState",
		"DirectoriesScanned",
		"Duration",
		"ErrorCounts",
		"FilesScanned",
		"FinishedAt",
		"HardlinkAccountedSizeBytes",
		"LogicalSizeBytes",
		"ScanID",
		"StartedAt",
		"Status",
	}
	if !reflect.DeepEqual(gotRecord, wantRecord) {
		t.Fatalf("Record fields = %v, want %v", gotRecord, wantRecord)
	}

	for _, forbidden := range []string{
		"AnalyzedSizeBytes",
		"Categories",
		"Category",
		"CategoryID",
		"CategoryStat",
		"Extension",
		"FileName",
		"LargeFile",
		"Message",
		"Name",
		"Path",
		"SchemaVersion",
		"WarningCount",
	} {
		for _, field := range gotRecord {
			if strings.Contains(field, forbidden) {
				t.Fatalf("forbidden history field %q contains %q", field, forbidden)
			}
		}
	}
	if containsField(gotRecord, "Categories") || containsField(gotRecord, "WarningCount") {
		t.Fatal("categories or warning counts must be absent from History Record")
	}
}

func TestRecordOpaqueSizeDimensionsRemainIndependent(t *testing.T) {
	for _, sizes := range [][2]PersistedSizeBytes{
		{5, 900},
		{900, 5},
		{0, 0},
	} {
		r := validRecord()
		r.LogicalSizeBytes = sizes[0]
		r.HardlinkAccountedSizeBytes = sizes[1]
		if err := r.Validate(); err != nil {
			t.Fatalf("sizes %v rejected: %v", sizes, err)
		}
	}
}

func TestRecordValidationRejectsForbiddenSentinelsInEveryStringField(t *testing.T) {
	sentinels := map[string]string{
		"path":            "/home/alice/photos/secret.jpg",
		"filename":        "quarterly-report.pdf",
		"directory_name":  "private-folder",
		"extension":       ".tar.gz",
		"large_file_name": "archive-2026.mkv",
		"raw_os_error":    "open /secret/file: permission denied",
	}
	for sentinelName, sentinel := range sentinels {
		t.Run(sentinelName, func(t *testing.T) {
			carriers := []struct {
				name  string
				apply func(*Record, string)
			}{
				{"scan_id", func(r *Record, value string) { r.ScanID = value }},
				{"status", func(r *Record, value string) { r.Status = scanmodel.Status(value) }},
				{"dedup_state", func(r *Record, value string) { r.DedupState = scanmodel.DedupState(value) }},
				{"error_class", func(r *Record, value string) {
					r.ErrorCounts[0].Class = scanmodel.ErrorClass(value)
				}},
			}
			for _, carrier := range carriers {
				t.Run(carrier.name, func(t *testing.T) {
					r := validRecord()
					carrier.apply(&r, sentinel)
					err := r.Validate()
					if !errors.Is(err, ErrInvalidRecord) {
						t.Fatalf("Validate() error = %v, want ErrInvalidRecord", err)
					}
					if err != nil && strings.Contains(err.Error(), sentinel) {
						t.Fatalf("validation error echoed sentinel %q: %v", sentinel, err)
					}
				})
			}
		})
	}
}

func TestRecordValidationAcceptsOnlyApprovedErrorClasses(t *testing.T) {
	approved := []scanmodel.ErrorClass{
		scanmodel.ErrClassInvalidRequest,
		scanmodel.ErrClassPermissionDenied,
		scanmodel.ErrClassNotFound,
		scanmodel.ErrClassIO,
		scanmodel.ErrClassUnsupported,
		scanmodel.ErrClassResourceLimit,
		scanmodel.ErrClassInternal,
	}
	for _, class := range approved {
		r := validRecord()
		r.ErrorCounts = []scanmodel.ErrorClassCount{{Class: class, Count: 1}}
		if err := r.Validate(); err != nil {
			t.Fatalf("approved error class %q rejected: %v", class, err)
		}
	}
	r := validRecord()
	r.ErrorCounts = []scanmodel.ErrorClassCount{{
		Class: scanmodel.ErrorClass("open /secret/file: permission denied"),
		Count: 1,
	}}
	if err := r.Validate(); !errors.Is(err, ErrInvalidRecord) {
		t.Fatalf("unknown error class error = %v, want ErrInvalidRecord", err)
	}
}

func TestListQueryValidation(t *testing.T) {
	status := scanmodel.StatusComplete
	valid := ListQuery{Limit: 10, Status: &status}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid query rejected: %v", err)
	}
	started := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	valid = ListQuery{Limit: 5, StartedAfter: started, StartedBefore: started.Add(time.Hour)}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid time range rejected: %v", err)
	}

	bad := []ListQuery{
		{Limit: 0},
		{Limit: -1},
		{Limit: 1, Status: ptrStatus(scanmodel.StatusRunning)},
		{Limit: 1, Status: ptrStatus(scanmodel.Status("completed"))},
		{Limit: 1, StartedAfter: started.In(time.FixedZone("CET", 3600))},
		{Limit: 1, StartedBefore: started.In(time.FixedZone("CET", 3600))},
		{Limit: 1, StartedAfter: started, StartedBefore: started.Add(-time.Second)},
	}
	for _, q := range bad {
		if err := q.Validate(); !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("Validate(%+v) error = %v, want ErrInvalidQuery", q, err)
		}
	}
}

func TestPortsAreImplementableWithoutStorageOrSQLImports(t *testing.T) {
	writerType := reflect.TypeOf((*Writer)(nil)).Elem()
	if writerType.NumMethod() != 1 || writerType.Method(0).Name != "SaveTerminal" {
		t.Fatalf("Writer methods = %v, want exactly SaveTerminal", writerType)
	}
	f := &fakeHistory{records: map[string]Record{}}
	var writer Writer = f
	var reader Reader = f
	rec := validRecord()
	if err := writer.SaveTerminal(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	got, ok, err := reader.Get(context.Background(), "scan-1")
	if err != nil || !ok || got.ScanID != rec.ScanID {
		t.Fatalf("Get = %+v, %v, %v", got, ok, err)
	}
	list, err := reader.List(context.Background(), ListQuery{Limit: 10})
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v", list, err)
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

func containsField(fields []string, want string) bool {
	for _, field := range fields {
		if field == want {
			return true
		}
	}
	return false
}

func ptrStatus(s scanmodel.Status) *scanmodel.Status { return &s }

type fakeHistory struct {
	records map[string]Record
}

func (f *fakeHistory) SaveTerminal(_ context.Context, rec Record) error {
	if err := rec.Validate(); err != nil {
		return err
	}
	f.records[rec.ScanID] = rec
	return nil
}

func (f *fakeHistory) Get(_ context.Context, scanID string) (Record, bool, error) {
	rec, ok := f.records[scanID]
	return rec, ok, nil
}

func (f *fakeHistory) List(_ context.Context, query ListQuery) ([]Record, error) {
	if err := query.Validate(); err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(f.records))
	for _, rec := range f.records {
		out = append(out, rec)
	}
	if len(out) > query.Limit {
		out = out[:query.Limit]
	}
	return out, nil
}
