package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"testo/internal/config"
	"testo/internal/report"
	"testo/internal/runner"
	"testo/internal/testcase"
)

func TestServerEndpoints(t *testing.T) {
	root := t.TempDir()
	tcDir := filepath.Join(root, "testcases")
	reportDir := filepath.Join(root, "reports")

	files := map[string]string{
		"1_auth/1_login.md": "Login test.",
		"2_shop/1_cart.md":  "Cart test.",
	}
	for rel, body := range files {
		full := filepath.Join(tcDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cfg := config.Default()
	cfg.TestCasesDir = tcDir
	cfg.Report.Dir = reportDir
	cfg.Ollama.URL = "http://127.0.0.1:1" // unreachable fast

	handler := New(cfg).Handler()

	// Dashboard HTML
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", rec.Code)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("Testo Server Dashboard")) {
		t.Fatalf("expected dashboard HTML title")
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("run-selected-btn")) || !bytes.Contains(rec.Body.Bytes(), []byte("select-all-checkbox")) {
		t.Fatalf("expected multi-select controls in dashboard HTML")
	}

	// Groups
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/groups", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/groups, got %d", rec.Code)
	}
	var gResp struct {
		Groups []groupDTO `json:"groups"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gResp); err != nil {
		t.Fatal(err)
	}
	if len(gResp.Groups) != 2 || gResp.Groups[0].Name != "1_auth" || gResp.Groups[1].Name != "2_shop" {
		t.Fatalf("unexpected groups: %+v", gResp.Groups)
	}

	// Test cases
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/testcases?group=1_auth", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/testcases, got %d", rec.Code)
	}
	var cResp struct {
		TestCases []testCaseDTO `json:"testcases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cResp); err != nil {
		t.Fatal(err)
	}
	if len(cResp.TestCases) != 1 || cResp.TestCases[0].ID != "1_auth/1_login" {
		t.Fatalf("unexpected testcases: %+v", cResp.TestCases)
	}

	// Status
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/status, got %d", rec.Code)
	}

	// Invalid run JSON
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/run", bytes.NewBufferString("{bad")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad JSON, got %d", rec.Code)
	}

	// Missing test case
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/run", bytes.NewBufferString(`{"id":"nope"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown test id, got %d", rec.Code)
	}

	// Batch run accepts multiple ids
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/run", bytes.NewBufferString(`{"ids":["1_auth/1_login","2_shop/1_cart"]}`)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for batch run, got %d: %s", rec.Code, rec.Body.String())
	}
	var rResp struct {
		Total int      `json:"total"`
		IDs   []string `json:"ids"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rResp); err != nil {
		t.Fatal(err)
	}
	if rResp.Total != 2 || len(rResp.IDs) != 2 {
		t.Fatalf("expected 2 selected test cases, got %+v", rResp)
	}

	// Runs archive endpoint starts empty
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/runs, got %d", rec.Code)
	}

	// Stop cleanly so background goroutine terminates promptly.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/stop", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/stop, got %d", rec.Code)
	}
}

func TestServerAuthentication(t *testing.T) {
	cfg := config.Default()
	cfg.TestCasesDir = t.TempDir()
	cfg.Ollama.URL = "http://127.0.0.1:1"
	cfg.Server.Auth = config.AuthConfig{
		Enabled:  true,
		Username: "admin",
		Password: "secret",
	}

	handler := New(cfg).Handler()

	// Unauthenticated dashboard redirects to /login.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
		t.Fatalf("expected 302 -> /login, got %d (%s)", rec.Code, rec.Header().Get("Location"))
	}

	// Unauthenticated API returns 401.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/status, got %d", rec.Code)
	}

	// Login page renders.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("Sign In")) {
		t.Fatalf("expected login page HTML, got %d", rec.Code)
	}

	// Wrong credentials rejected.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(`{"username":"admin","password":"wrong"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad password, got %d", rec.Code)
	}

	// Valid login issues session cookie.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(`{"username":"admin","password":"secret"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid login, got %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName {
		t.Fatalf("expected session cookie %q, got %+v", sessionCookieName, cookies)
	}

	// Cookie unlocks protected API.
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with session cookie, got %d", rec.Code)
	}

	// HTTP Basic Auth also unlocks API.
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.SetBasicAuth("admin", "secret")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with basic auth, got %d", rec.Code)
	}

	// Logout invalidates session.
	req = httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on logout, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", rec.Code)
	}
}

func TestTestCaseHistoryEndpoint(t *testing.T) {
	root := t.TempDir()
	reportDir := filepath.Join(root, "reports")

	tc := testcase.TestCase{
		ID:       "1_auth/1_login",
		Group:    "1_auth",
		Order:    1,
		HasOrder: true,
		FilePath: "testcases/1_auth/1_login.md",
		Name:     "login",
	}

	// Run 1: failed
	t1 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	_, err := report.WriteReports(reportDir, report.ReportMeta{
		Timestamp:     t1,
		Model:         "gemma4",
		BrowserEngine: "lightpanda",
		Target:        "testcases",
	}, []runner.Result{{
		TestCase:   tc,
		Passed:     false,
		Reason:     "Invalid password banner missing",
		StartedAt:  t1,
		FinishedAt: t1.Add(2 * time.Second),
		Duration:   2 * time.Second,
	}}, true, []string{"html", "json"})
	if err != nil {
		t.Fatal(err)
	}

	// Run 2: passed
	t2 := t1.Add(5 * time.Minute)
	_, err = report.WriteReports(reportDir, report.ReportMeta{
		Timestamp:     t2,
		Model:         "gemma4",
		BrowserEngine: "lightpanda",
		Target:        "testcases",
	}, []runner.Result{{
		TestCase:   tc,
		Passed:     true,
		Reason:     "Dashboard visible",
		StartedAt:  t2,
		FinishedAt: t2.Add(1 * time.Second),
		Duration:   1 * time.Second,
	}}, true, []string{"html", "json"})
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.TestCasesDir = filepath.Join(root, "testcases")
	cfg.Report.Dir = reportDir
	handler := New(cfg).Handler()

	// Missing id -> 400
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/testcase-history", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing id, got %d", rec.Code)
	}

	// Valid id -> returns newest-first with pass/fail summary
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/testcase-history?id=1_auth/1_login", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Total  int                `json:"total"`
		Passed int                `json:"passed"`
		Failed int                `json:"failed"`
		Runs   []testCaseRunEntry `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Total != 2 || resp.Passed != 1 || resp.Failed != 1 {
		t.Fatalf("unexpected counts: %+v", resp)
	}
	if !resp.Runs[0].Passed || resp.Runs[1].Passed {
		t.Fatalf("expected newest run (PASS) first and older run (FAIL) second, got %+v", resp.Runs)
	}
	if resp.Runs[0].HTMLPath == "" {
		t.Fatalf("expected html_path link on history entry")
	}
}

func TestScheduleEndpoints(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default()
	cfg.TestCasesDir = filepath.Join(root, "testcases")
	cfg.Report.Dir = filepath.Join(root, "reports")
	handler := New(cfg).Handler()

	// Create schedule.
	rec := httptest.NewRecorder()
	body := `{"name":"Morning Smoke","schedule":"0 9 * * 1-5","group":"1_auth","ids":["1_auth/1_login"]}`
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/schedules", bytes.NewBufferString(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating schedule, got %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// Invalid cron rejected.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/schedules", bytes.NewBufferString(`{"name":"Bad","schedule":"nope"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid cron, got %d", rec.Code)
	}

	// List returns the created job.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/schedules", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("Morning Smoke")) {
		t.Fatalf("expected created schedule in list: %d %s", rec.Code, rec.Body.String())
	}

	// Toggle off and delete.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/schedules/toggle", bytes.NewBufferString(`{"id":"`+created.ID+`","enabled":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on toggle, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/schedules/delete", bytes.NewBufferString(`{"id":"`+created.ID+`"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on delete, got %d", rec.Code)
	}
}
