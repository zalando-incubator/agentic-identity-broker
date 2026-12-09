package evidence

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestForTest_RecordsOutcomeWhenTheTestEnds(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EvidenceDirEnv, dir)
	t.Run("passing", func(t *testing.T) { ForTest(t, "configuration.precedence") })
	t.Run("skipped", func(t *testing.T) {
		ForTest(t, "deployment.chart")
		t.Skip("tool not installed")
	})
	records, err := ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, record := range records {
		got[record.Example] = record.State
		if record.Location == "" || record.Spec == "" {
			t.Errorf("incomplete record: %+v", record)
		}
	}
	if got["configuration.precedence"] != StatePassed || got["deployment.chart"] != StateSkipped {
		t.Errorf("got %v", got)
	}
}

func TestForTest_DoesNothingWithoutEvidenceDirectory(t *testing.T) {
	t.Setenv(EvidenceDirEnv, "")
	ForTest(t, "configuration.precedence")
}

func TestWrite_SkippedRecordDoesNotReplaceAnOutcome(t *testing.T) {
	dir := t.TempDir()
	record := Record{Example: "a.b.c", Spec: "scenario", Location: "x_test.go:1", State: StatePassed}
	if err := Write(dir, record); err != nil {
		t.Fatal(err)
	}
	record.State = StateSkipped
	if err := Write(dir, record); err != nil {
		t.Fatal(err)
	}
	records, err := ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].State != StatePassed {
		t.Fatalf("a later filtered-out run must not hide the outcome: %+v", records)
	}
	record.State = StateFailed
	if err := Write(dir, record); err != nil {
		t.Fatal(err)
	}
	if records, _ = ReadDir(dir); records[0].State != StateFailed {
		t.Fatalf("a later outcome must replace an earlier one: %+v", records)
	}
}

func TestForTest_RecordsTheKindOfTestFromItsLocation(t *testing.T) {
	cases := map[string]string{
		"/repo/tests/integration/config_test.go":          KindIntegration,
		"/repo/tests/integration/storage/infra/x_test.go": KindIntegration,
		"/repo/internal/config/loader_test.go":            KindUnit,
		"/repo/cmd/agentic-identity-broker/root_test.go":  KindUnit,
	}
	for file, want := range cases {
		if got := kindOf(file); got != want {
			t.Errorf("%s: got %q, want %q", file, got, want)
		}
	}
	tagged := filepath.Join(t.TempDir(), "repository_test.go")
	if err := os.WriteFile(tagged, []byte("//go:build integration\n\npackage postgres\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := kindOf(tagged); got != KindIntegration {
		t.Errorf("a file behind the integration build tag: got %q", got)
	}
	dir := t.TempDir()
	t.Setenv(EvidenceDirEnv, dir)
	t.Run("bound", func(t *testing.T) { ForTest(t, "x.y.z") })
	records, err := ReadDir(dir)
	if err != nil || len(records) != 1 {
		t.Fatalf("records: %v %v", records, err)
	}
	if records[0].Kind != KindUnit {
		t.Errorf("a test outside tests/ is a unit test, got %q", records[0].Kind)
	}
}

type recordingTB struct {
	testing.TB
	errors []string
}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func TestFact_ReturnsTheValueAndRecordsItForEachExampleOfTheTest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EvidenceDirEnv, dir)
	t.Run("bound", func(t *testing.T) {
		ForTest(t, "tokens.refresh")
		ForTest(t, "tokens.other")
		if got := Fact(t, "status", 400); got != 400 {
			t.Fatalf("Fact returned %v", got)
		}
		Fact(t, "status", 400)
		Fact(t, "error", "invalid_grant")
	})
	records, err := ReadDir(dir)
	if err != nil || len(records) != 2 {
		t.Fatalf("records: %v %v", records, err)
	}
	for _, record := range records {
		if record.State != StatePassed || record.Facts["status"] != float64(400) || record.Facts["error"] != "invalid_grant" {
			t.Errorf("record %+v", record)
		}
	}
}

func TestFact_IgnoresAnUnboundTestAndReportsConflictingValues(t *testing.T) {
	t.Setenv(EvidenceDirEnv, t.TempDir())
	unbound := &recordingTB{TB: t}
	if got := Fact(unbound, "status", 400); got != 400 || len(unbound.errors) != 0 {
		t.Errorf("unbound test: value %v, errors %v", got, unbound.errors)
	}
	t.Run("conflict", func(t *testing.T) {
		ForTest(t, "tokens.conflict")
		spy := &recordingTB{TB: t}
		Fact(spy, "status", 400)
		Fact(spy, "status", 401)
		if len(spy.errors) != 1 {
			t.Errorf("conflicting values: errors %v", spy.errors)
		}
	})
}

func TestFact_DoesNothingWithoutEvidenceDirectory(t *testing.T) {
	t.Setenv(EvidenceDirEnv, "")
	spy := &recordingTB{TB: t}
	if got := Fact(spy, "status", 400); got != 400 || len(spy.errors) != 0 {
		t.Errorf("value %v, errors %v", got, spy.errors)
	}
}

func TestFact_InASubtestBelongsToTheExamplesOfTheParentTest(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EvidenceDirEnv, dir)
	t.Run("parent", func(t *testing.T) {
		ForTest(t, "tokens.refresh")
		t.Run("case", func(t *testing.T) {
			t.Run("nested", func(t *testing.T) {
				Fact(t, "status", 400)
			})
		})
	})
	records, err := ReadDir(dir)
	if err != nil || len(records) != 1 || records[0].Facts["status"] != float64(400) {
		t.Fatalf("records: %+v %v", records, err)
	}
}
