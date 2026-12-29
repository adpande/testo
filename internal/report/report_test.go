package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"testo/internal/ollama"
	"testo/internal/runner"
	"testo/internal/testcase"
)

func TestWriteReportsAndHistory(t *testing.T) {
	dir := t.TempDir()
	results := []runner.Result{
		{
			TestCase: testcase.TestCase{
				ID:       "1_auth/1_login",
				Group:    "1_auth",
				Order:    1,
				HasOrder: true,
				FilePath: "testcases/1_auth/1_login.md",
				Name:     "Valid Login </script>",
			},
			Passed:     true,
			Reason:     "Welcome heading visible",
			StartedAt:  time.Date(2026, 12, 29, 14, 30, 0, 0, time.UTC),
			FinishedAt: time.Date(2026, 12, 29, 14, 30, 1, 200000000, time.UTC),
			Duration:   1200 * time.Millisecond,
			Steps: []runner.StepLog{
				{
					Step: 1,
					Action: ollama.Action{
						Action:  "assert_pass",
						Thought: "Heading matches",
						Reason:  "Welcome heading visible",
					},
				},
			},
		},
		{
			TestCase: testcase.TestCase{
				ID:       "2_checkout/1_cart",
				Group:    "2_checkout",
				Order:    1,
				HasOrder: true,
				FilePath: "testcases/2_checkout/1_cart.md",
				Name:     "Cart Total",
			},
			Passed:   false,
			Reason:   "Total mismatch",
			Duration: 2400 * time.Millisecond,
		},
	}

	meta := ReportMeta{
		Timestamp:     time.Date(2026, 12, 29, 14, 30, 0, 0, time.UTC),
		Model:         "gemma4",
		OllamaURL:     "http://localhost:11434",
		BrowserEngine: "lightpanda",
		Target:        "testcases",
	}

	written, err := WriteReports(dir, meta, results, true, []string{"html", "json"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(written) != 4 {
		t.Fatalf("expected 4 written files (archived + latest html/json), got %v", written)
	}

	htmlBytes, err := os.ReadFile(filepath.Join(dir, "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	if !strings.Contains(html, "donut-chart") || !strings.Contains(html, "trend-chart") {
		t.Fatalf("expected HTML report to include SVG chart containers")
	}
	if strings.Contains(html, "Valid Login </script>") {
		t.Fatalf("expected </script> inside embedded JSON to be escaped")
	}
	if !strings.Contains(html, `"started_at":"2026-12-29T14:30:00Z"`) {
		t.Fatalf("expected per-test started_at timestamp in report HTML")
	}

	// Second run with the exact same timestamp should still get its own unique archive.
	if _, err := WriteReports(dir, meta, results[:1], true, []string{"html", "json"}); err != nil {
		t.Fatalf("second run failed: %v", err)
	}
	histBytes, err := os.ReadFile(filepath.Join(dir, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	var hist []HistoryItem
	if err := json.Unmarshal(histBytes, &hist); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if len(hist) != 2 {
		t.Fatalf("expected 2 history entries, got %d", len(hist))
	}
	if hist[0].RunID == "" || hist[1].RunID == "" || hist[0].RunID == hist[1].RunID {
		t.Fatalf("expected distinct non-empty run IDs, got %q and %q", hist[0].RunID, hist[1].RunID)
	}
	for _, h := range hist {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(h.HTMLPath))); err != nil {
			t.Fatalf("expected archived HTML report %q to exist: %v", h.HTMLPath, err)
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(h.JSONPath))); err != nil {
			t.Fatalf("expected archived JSON report %q to exist: %v", h.JSONPath, err)
		}
	}
	if hist[1].PassRate != 100 {
		t.Fatalf("expected second run pass rate 100, got %v", hist[1].PassRate)
	}
}
