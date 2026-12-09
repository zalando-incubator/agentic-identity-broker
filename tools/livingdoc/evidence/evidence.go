// Package evidence defines the records that acceptance suites write for
// living-documentation examples and that the livingdoc checker reads.
package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

const (
	StatePassed  = "passed"
	StateFailed  = "failed"
	StateSkipped = "skipped"
)

// The kind of test behind a record.
const (
	KindE2E         = "e2e"
	KindIntegration = "integration"
	KindUnit        = "unit"
)

// Exchange is one HTTP request and its response as observed by the test client.
type Exchange struct {
	Method         string      `json:"method"`
	Target         string      `json:"target"`
	RequestHeader  http.Header `json:"request_header,omitempty"`
	RequestBody    string      `json:"request_body,omitempty"`
	Status         int         `json:"status"`
	ResponseHeader http.Header `json:"response_header,omitempty"`
	ResponseBody   string      `json:"response_body,omitempty"`
}

// Record is the outcome of one acceptance scenario bound to an example.
type Record struct {
	Example   string     `json:"example"`
	Spec      string     `json:"spec"`
	Location  string     `json:"location"`
	State     string     `json:"state"`
	Kind      string     `json:"kind,omitempty"`
	Exchanges []Exchange `json:"exchanges,omitempty"`
	// Facts are named values that the test asserted and that pages can state.
	Facts map[string]any `json:"facts,omitempty"`
}

// Write stores the record in dir under a name derived from its example and scenario.
// A skipped record never replaces an existing one, so a suite can run in several
// filtered passes into the same directory.
func Write(dir string, record Record) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create evidence directory: %w", err)
	}
	encoded, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return fmt.Errorf("encode evidence for %q: %w", record.Example, err)
	}
	sum := sha256.Sum256([]byte(record.Example + "\x00" + record.Spec + "\x00" + record.Location))
	path := filepath.Join(dir, hex.EncodeToString(sum[:8])+".json")
	if record.State == StateSkipped {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
	}
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		return fmt.Errorf("write evidence for %q: %w", record.Example, err)
	}
	return nil
}

// ReadDir loads every record in dir, ordered by example and scenario.
func ReadDir(dir string) ([]Record, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, fmt.Errorf("list evidence: %w", err)
	}
	records := make([]Record, 0, len(paths))
	for _, path := range paths {
		raw, err := os.ReadFile(path) // #nosec G304 -- operator-supplied evidence directory
		if err != nil {
			return nil, fmt.Errorf("read evidence: %w", err)
		}
		var record Record
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, fmt.Errorf("decode evidence %s: %w", path, err)
		}
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Example != records[j].Example {
			return records[i].Example < records[j].Example
		}
		return records[i].Spec < records[j].Spec
	})
	return records, nil
}

// EvidenceDirEnv names the directory that receives evidence. Recording is off when it is unset.
const EvidenceDirEnv = "LIVING_DOCS_EVIDENCE_DIR"

// ForTest marks a Go test as the evidence for the example that pages cite as id.
// It records the outcome when the test ends.
func ForTest(t testing.TB, id string) {
	t.Helper()
	dir := os.Getenv(EvidenceDirEnv)
	if dir == "" {
		return
	}
	_, file, line, _ := runtime.Caller(1)
	kind := kindOf(file)
	if cwd, err := os.Getwd(); err == nil {
		if relative, err := filepath.Rel(cwd, file); err == nil {
			file = relative
		}
	}
	facts := factsOf(t.Name())
	t.Cleanup(func() {
		recorded.mu.Lock()
		delete(recorded.byTest, t.Name())
		recorded.mu.Unlock()
		state := StatePassed
		switch {
		case t.Failed():
			state = StateFailed
		case t.Skipped():
			state = StateSkipped
		}
		record := Record{Example: id, Spec: t.Name(), Location: fmt.Sprintf("%s:%d", filepath.ToSlash(file), line), State: state, Kind: kind, Facts: facts.Snapshot()}
		if err := Write(dir, record); err != nil {
			t.Errorf("living documentation evidence not written: %v", err)
		}
	})
}

// Fact records value under name for the examples that ForTest bound to the test or to a parent test,
// and returns value. In a test that binds no example it only returns value, so
// that a table test can bind one of its cases. Pass the result straight to the assertion that checks it,
// so that a page can only state a value that the test asserts:
//
//	require.Equal(t, http.StatusBadRequest, evidence.Fact(t, "status", response.Code))
func Fact[T any](t testing.TB, name string, value T) T {
	t.Helper()
	if os.Getenv(EvidenceDirEnv) == "" {
		return value
	}
	facts := boundFacts(t.Name())
	if facts == nil {
		return value
	}
	if err := facts.Add(name, value); err != nil {
		t.Errorf("evidence.Fact: %v", err)
	}
	return value
}

var recorded = struct {
	mu     sync.Mutex
	byTest map[string]*Facts
}{byTest: map[string]*Facts{}}

func boundFacts(test string) *Facts {
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	for {
		if facts, bound := recorded.byTest[test]; bound {
			return facts
		}
		parent := strings.LastIndex(test, "/")
		if parent < 0 {
			return nil
		}
		test = test[:parent]
	}
}

func factsOf(test string) *Facts {
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	if recorded.byTest[test] == nil {
		recorded.byTest[test] = &Facts{}
	}
	return recorded.byTest[test]
}

// Facts collects the facts of one test in their JSON form.
type Facts struct {
	mu     sync.Mutex
	values map[string]any
	seen   map[string]string
}

// Add stores value under name. A name keeps one value per test: a second,
// different value is an error, because a page could not tell which one it states.
func (f *Facts) Add(name string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("fact %q is not JSON: %w", name, err)
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return fmt.Errorf("fact %q is not JSON: %w", name, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if previous, ok := f.seen[name]; ok {
		if previous != string(encoded) {
			return fmt.Errorf("fact %q has two values in one test: %s and %s", name, previous, encoded)
		}
		return nil
	}
	if f.values == nil {
		f.values, f.seen = map[string]any{}, map[string]string{}
	}
	f.values[name], f.seen[name] = decoded, string(encoded)
	return nil
}

// Snapshot returns the facts recorded so far, or nil when there are none.
func (f *Facts) Snapshot() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.values) == 0 {
		return nil
	}
	values := make(map[string]any, len(f.values))
	for name, value := range f.values {
		values[name] = value
	}
	return values
}

// kindOf classifies a plain Go test: a test under tests/, or in a file that
// builds only with the integration tag, is an integration test. Any other
// test is a unit test.
func kindOf(file string) string {
	if strings.Contains(filepath.ToSlash(file), "/tests/") {
		return KindIntegration
	}
	if source, err := os.ReadFile(file); err == nil { // #nosec G304 -- the caller's own test file
		head, _, _ := strings.Cut(string(source), "\npackage ")
		for _, line := range strings.Split(head, "\n") {
			if strings.HasPrefix(line, "//go:build") && strings.Contains(line, "integration") {
				return KindIntegration
			}
		}
	}
	return KindUnit
}
