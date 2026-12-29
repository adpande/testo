package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"testo/internal/browser"
	"testo/internal/config"
	"testo/internal/gitsync"
	"testo/internal/notify"
	"testo/internal/ollama"
	"testo/internal/report"
	"testo/internal/runner"
	"testo/internal/scheduler"
	"testo/internal/testcase"
)

type Server struct {
	cfg   config.Config
	sched *scheduler.Store

	mu          sync.Mutex
	casesDir    string
	running     bool
	currentTest string
	startedAt   time.Time
	finishedAt  time.Time
	total       int
	completed   int
	activeGroup string
	lastError   string
	lastResults []report.CaseReport
	lastReports []string
	cancel      context.CancelFunc
	sessions    map[string]time.Time
}

type runRequest struct {
	Group string   `json:"group"`
	ID    string   `json:"id"`
	IDs   []string `json:"ids"`
}

type testCaseDTO struct {
	ID       string `json:"id"`
	Group    string `json:"group"`
	Order    int    `json:"order,omitempty"`
	HasOrder bool   `json:"has_order,omitempty"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	MaxSteps int    `json:"max_steps,omitempty"`
	FilePath string `json:"file_path"`
	Body     string `json:"body"`
}

type groupDTO struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func New(cfg config.Config) *Server {
	casesDir := cfg.TestCasesDir
	if cfg.Git.IsEnabled() {
		casesDir = gitsync.ResolvedTestCasesDir(cfg.Git, cfg.TestCasesDir)
	}
	schedPath := filepath.Join(cfg.Report.Dir, "schedules.json")
	store, _ := scheduler.NewStore(schedPath)
	return &Server{cfg: cfg, casesDir: casesDir, sched: store}
}

// Handler returns the HTTP handler for the Testo web UI and REST API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/login", s.handleLoginPage)
	mux.HandleFunc("/api/login", s.handleLogin)
	mux.HandleFunc("/api/logout", s.handleLogout)

	mux.HandleFunc("/", s.requireAuth(s.handleIndex, false))
	mux.HandleFunc("/api/status", s.requireAuth(s.handleStatus, true))
	mux.HandleFunc("/api/testcases", s.requireAuth(s.handleTestCases, true))
	mux.HandleFunc("/api/groups", s.requireAuth(s.handleGroups, true))
	mux.HandleFunc("/api/run", s.requireAuth(s.handleRun, true))
	mux.HandleFunc("/api/stop", s.requireAuth(s.handleStop, true))
	mux.HandleFunc("/api/report", s.requireAuth(s.handleReport, true))
	mux.HandleFunc("/api/runs", s.requireAuth(s.handleRuns, true))
	mux.HandleFunc("/api/testcase-history", s.requireAuth(s.handleTestCaseHistory, true))
	mux.HandleFunc("/api/sync", s.requireAuth(s.handleSync, true))
	mux.HandleFunc("/api/schedules", s.requireAuth(s.handleSchedules, true))
	mux.HandleFunc("/api/schedules/toggle", s.requireAuth(s.handleScheduleToggle, true))
	mux.HandleFunc("/api/schedules/delete", s.requireAuth(s.handleScheduleDelete, true))
	mux.HandleFunc("/api/schedules/run", s.requireAuth(s.handleScheduleRunNow, true))

	if dir := strings.TrimSpace(s.cfg.Report.Dir); dir != "" {
		mux.Handle("/reports/", s.requireAuthHandler(http.StripPrefix("/reports/", http.FileServer(http.Dir(dir)))))
	}
	if ssDir := strings.TrimSpace(s.cfg.Browser.ScreenshotDir); ssDir != "" {
		mux.Handle("/screenshots/", s.requireAuthHandler(http.StripPrefix("/screenshots/", http.FileServer(http.Dir(ssDir)))))
	}

	return mux
}

// ListenAndServe starts the HTTP server until ctx is cancelled or an error occurs.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	if s.sched != nil {
		go scheduler.Start(ctx, s.sched, func(job scheduler.Job) string {
			_, _, err := s.startRun(job.Group, job.IDs)
			if err != nil {
				return "skipped: " + err.Error()
			}
			return "started"
		})
	}

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		s.stopActiveRun()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutdownCtx)
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(dashboardHTML))
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.mu.Lock()
	state := map[string]any{
		"running":      s.running,
		"current_test": s.currentTest,
		"active_group": s.activeGroup,
		"total":        s.total,
		"completed":    s.completed,
		"last_error":   s.lastError,
		"last_results": s.lastResults,
		"last_reports": s.lastReports,
	}
	if !s.startedAt.IsZero() {
		state["started_at"] = s.startedAt.Format(time.RFC3339)
	}
	if !s.finishedAt.IsZero() {
		state["finished_at"] = s.finishedAt.Format(time.RFC3339)
	}
	s.mu.Unlock()

	ollamaOK := false
	client := ollama.NewClient(s.cfg.Ollama.URL, s.cfg.Ollama.Model, 2*time.Second, s.cfg.Ollama.Temperature)
	checkCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if _, err := client.Check(checkCtx); err == nil {
		ollamaOK = true
	}

	s.mu.Lock()
	activeCasesDir := s.casesDir
	s.mu.Unlock()
	if activeCasesDir == "" {
		activeCasesDir = s.cfg.TestCasesDir
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": map[string]any{
			"ollama_url":          s.cfg.Ollama.URL,
			"model":               s.cfg.Ollama.Model,
			"browser_engine":      s.cfg.Browser.NormalizedEngine(),
			"layoutless":          s.cfg.Browser.IsLayoutless(),
			"headless":            s.cfg.Browser.Headless,
			"testcases_dir":       activeCasesDir,
			"report_dir":          s.cfg.Report.Dir,
			"google_chat_enabled": s.cfg.Notifications.GoogleChat.IsEnabled(),
			"git_enabled":         s.cfg.Git.IsEnabled(),
			"git_repo_url":        s.cfg.Git.RepoURL,
			"concurrency":         s.cfg.Runner.Concurrency,
		},
		"ollama_reachable": ollamaOK,
		"auth_enabled":     s.authEnabled(),
		"run":              state,
	})
}

func (s *Server) loadCases(groupFilter string, idFilters []string) ([]testcase.TestCase, error) {
	s.mu.Lock()
	dir := s.casesDir
	s.mu.Unlock()
	if dir == "" {
		dir = s.cfg.TestCasesDir
	}
	cases, err := testcase.Load(dir)
	if err != nil {
		return nil, err
	}
	if groupFilter != "" {
		cases = testcase.FilterByGroup(cases, groupFilter)
	}
	if len(idFilters) > 0 {
		wanted := make(map[string]struct{}, len(idFilters))
		for _, id := range idFilters {
			if trimmed := strings.TrimSpace(id); trimmed != "" {
				wanted[trimmed] = struct{}{}
			}
		}
		var matched []testcase.TestCase
		for _, tc := range cases {
			if _, ok := wanted[tc.ID]; ok {
				matched = append(matched, tc)
			}
		}
		cases = matched
	}
	return cases, nil
}

func (s *Server) handleTestCases(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	group := r.URL.Query().Get("group")
	cases, err := s.loadCases(group, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	dtos := make([]testCaseDTO, 0, len(cases))
	for _, tc := range cases {
		url := tc.URL
		if url == "" {
			url = s.cfg.Runner.BaseURL
		}
		dtos = append(dtos, testCaseDTO{
			ID:       tc.ID,
			Group:    testcase.GroupLabel(tc.Group),
			Order:    tc.Order,
			HasOrder: tc.HasOrder,
			Name:     tc.Name,
			URL:      url,
			MaxSteps: tc.MaxSteps,
			FilePath: tc.FilePath,
			Body:     tc.Body,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"testcases": dtos})
}

func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	cases, err := s.loadCases("", nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	counts := make(map[string]int)
	for _, tc := range cases {
		counts[testcase.GroupLabel(tc.Group)]++
	}

	groups := make([]groupDTO, 0, len(counts))
	for name, count := range counts {
		groups = append(groups, groupDTO{Name: name, Count: count})
	}
	sort.Slice(groups, func(i, j int) bool {
		gi, gj := groups[i].Name, groups[j].Name
		if gi == "(root)" {
			gi = ""
		}
		if gj == "(root)" {
			gj = ""
		}
		return testcase.CompareGroupPaths(gi, gj) < 0
	})
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups})
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req runRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid JSON body: %v", err)})
			return
		}
	}

	groupFilter := strings.TrimSpace(req.Group)
	if groupFilter == "(root)" {
		groupFilter = ""
	}

	var idFilters []string
	if strings.TrimSpace(req.ID) != "" {
		idFilters = append(idFilters, strings.TrimSpace(req.ID))
	}
	for _, id := range req.IDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			idFilters = append(idFilters, trimmed)
		}
	}

	total, code, err := s.startRun(groupFilter, idFilters)
	if err != nil {
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": "started",
		"total":  total,
		"group":  req.Group,
		"id":     req.ID,
		"ids":    idFilters,
	})
}

func (s *Server) startRun(groupFilter string, idFilters []string) (int, int, error) {
	if groupFilter == "(root)" {
		groupFilter = ""
	}
	cases, err := s.loadCases(groupFilter, idFilters)
	if err != nil {
		return 0, http.StatusInternalServerError, err
	}
	if len(cases) == 0 {
		return 0, http.StatusNotFound, fmt.Errorf("no matching test cases found")
	}

	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return 0, http.StatusConflict, fmt.Errorf("a test run is already in progress")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.running = true
	s.startedAt = time.Now()
	s.finishedAt = time.Time{}
	s.total = len(cases)
	s.completed = 0
	s.currentTest = ""
	s.activeGroup = groupFilter
	s.lastError = ""
	s.lastResults = nil
	s.lastReports = nil
	s.cancel = cancel
	s.mu.Unlock()

	go s.executeRun(ctx, cases, groupFilter)
	return len(cases), http.StatusAccepted, nil
}

type createScheduleRequest struct {
	Name     string   `json:"name"`
	Schedule string   `json:"schedule"`
	Group    string   `json:"group"`
	IDs      []string `json:"ids"`
}

func (s *Server) handleSchedules(w http.ResponseWriter, r *http.Request) {
	if s.sched == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "scheduler not initialized"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"schedules": s.sched.List()})
	case http.MethodPost:
		var req createScheduleRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}
		job, err := s.sched.Add(req.Name, req.Schedule, req.Group, req.IDs)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, job)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleScheduleToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	job, err := s.sched.Toggle(req.ID, req.Enabled)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "schedule not found"})
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleScheduleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if err := s.sched.Delete(req.ID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "schedule not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleScheduleRunNow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	job, ok := s.sched.Get(req.ID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "schedule not found"})
		return
	}
	total, code, err := s.startRun(job.Group, job.IDs)
	if err != nil {
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	s.sched.MarkStatus(job.ID, "started", time.Now())
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "started", "total": total})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	stopped := s.stopActiveRun()
	writeJSON(w, http.StatusOK, map[string]any{"stopped": stopped})
}

func (s *Server) stopActiveRun() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running || s.cancel == nil {
		return false
	}
	s.cancel()
	return true
}

func (s *Server) executeRun(ctx context.Context, cases []testcase.TestCase, groupFilter string) {
	defer func() {
		s.mu.Lock()
		s.running = false
		s.currentTest = ""
		s.finishedAt = time.Now()
		s.cancel = nil
		s.mu.Unlock()
	}()

	ollamaClient := ollama.NewClient(
		s.cfg.Ollama.URL,
		s.cfg.Ollama.Model,
		time.Duration(s.cfg.Ollama.TimeoutSeconds)*time.Second,
		s.cfg.Ollama.Temperature,
	)

	if _, err := ollamaClient.Check(ctx); err != nil {
		s.setRunError(err.Error())
		return
	}

	ctrl, err := browser.New(s.cfg.Browser)
	if err != nil {
		s.setRunError(err.Error())
		return
	}
	defer ctrl.Close()

	run := runner.New(s.cfg, ctrl, ollamaClient)
	var notifier *notify.GoogleChatNotifier
	if s.cfg.Notifications.GoogleChat.IsEnabled() {
		notifier = notify.NewGoogleChat(
			s.cfg.Notifications.GoogleChat.WebhookURL,
			time.Duration(s.cfg.Notifications.GoogleChat.TimeoutSeconds)*time.Second,
		)
	}

	results := run.RunAll(ctx, cases, s.cfg.Runner.Concurrency, func(res runner.Result) {
		caseRep := toCaseReport(res, s.cfg.Report.Dir, s.cfg.Browser.ScreenshotDir)
		s.mu.Lock()
		s.currentTest = res.TestCase.Name
		s.completed++
		s.lastResults = append(s.lastResults, caseRep)
		s.mu.Unlock()

		if notifier != nil && s.cfg.Notifications.GoogleChat.NormalizedMode() == "per_test" {
			if !res.Passed || s.cfg.Notifications.GoogleChat.NormalizedOn() == "all" {
				if err := notifier.NotifyResult(ctx, res, s.cfg.Ollama.Model, ctrl.Engine()); err != nil {
					s.setRunError(fmt.Sprintf("Google Chat alert failed: %v", err))
				}
			}
		}
	})
	if ctx.Err() != nil {
		s.setRunError("run cancelled")
	}

	if len(results) > 0 {
		meta := report.ReportMeta{
			Timestamp:     time.Now(),
			Model:         s.cfg.Ollama.Model,
			OllamaURL:     s.cfg.Ollama.URL,
			BrowserEngine: ctrl.Engine(),
			Target:        s.cfg.TestCasesDir,
			GroupFilter:   groupFilter,
		}
		written, err := report.WriteReports(s.cfg.Report.Dir, meta, results, true, s.cfg.Report.Formats)
		s.mu.Lock()
		if err != nil {
			s.lastError = fmt.Sprintf("failed to write reports: %v", err)
		} else {
			s.lastReports = written
		}
		s.mu.Unlock()

		if notifier != nil && s.cfg.Notifications.GoogleChat.NormalizedMode() == "summary" && len(results) > 0 {
			repPath := ""
			for _, p := range written {
				if strings.HasSuffix(p, "report.html") {
					repPath = p
					break
				}
			}
			sendAll := s.cfg.Notifications.GoogleChat.NormalizedOn() == "all"
			if nErr := notifier.NotifyRunSummary(ctx, results, sendAll, s.cfg.Ollama.Model, ctrl.Engine(), repPath); nErr != nil {
				s.setRunError(fmt.Sprintf("Google Chat summary alert failed: %v", nErr))
			}
		}
	}
}

func (s *Server) setRunError(msg string) {
	s.mu.Lock()
	s.lastError = msg
	s.mu.Unlock()
}

func toCaseReport(r runner.Result, reportDir, screenshotDir string) report.CaseReport {
	steps := make([]report.StepReport, 0, len(r.Steps))
	for _, st := range r.Steps {
		steps = append(steps, report.StepReport{
			Step:     st.Step,
			Action:   st.Action.Action,
			TargetID: st.Action.TargetID,
			Selector: st.Action.Selector,
			Value:    st.Action.Value,
			Thought:  st.Action.Thought,
			Error:    st.Error,
		})
	}
	ss := r.ScreenshotPath
	if ss != "" {
		if reportDir != "" {
			if rel, err := filepath.Rel(reportDir, ss); err == nil && !strings.HasPrefix(rel, "..") {
				ss = "/reports/" + filepath.ToSlash(rel)
			} else if screenshotDir != "" {
				if rel, err := filepath.Rel(screenshotDir, ss); err == nil && !strings.HasPrefix(rel, "..") {
					ss = "/screenshots/" + filepath.ToSlash(rel)
				}
			}
		} else if screenshotDir != "" {
			if rel, err := filepath.Rel(screenshotDir, ss); err == nil && !strings.HasPrefix(rel, "..") {
				ss = "/screenshots/" + filepath.ToSlash(rel)
			}
		}
	}
	var startedAt, finishedAt string
	if !r.StartedAt.IsZero() {
		startedAt = r.StartedAt.Format(time.RFC3339)
	}
	if !r.FinishedAt.IsZero() {
		finishedAt = r.FinishedAt.Format(time.RFC3339)
	}
	return report.CaseReport{
		ID:             r.TestCase.ID,
		Group:          testcase.GroupLabel(r.TestCase.Group),
		Order:          r.TestCase.Order,
		HasOrder:       r.TestCase.HasOrder,
		Name:           r.TestCase.Name,
		FilePath:       r.TestCase.FilePath,
		Passed:         r.Passed,
		Reason:         r.Reason,
		StartedAt:      startedAt,
		FinishedAt:     finishedAt,
		DurationMs:     r.Duration.Milliseconds(),
		StepCount:      len(r.Steps),
		ScreenshotPath: ss,
		Steps:          steps,
	}
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	historyPath := filepath.Join(s.cfg.Report.Dir, "history.json")
	data, err := os.ReadFile(historyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusOK, map[string]any{"runs": []report.HistoryItem{}})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var items []report.HistoryItem
	if err := json.Unmarshal(data, &items); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// Return newest runs first.
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": items})
}

type testCaseRunEntry struct {
	RunID         string              `json:"run_id"`
	RunTimestamp  string              `json:"run_timestamp"`
	Model         string              `json:"model"`
	BrowserEngine string              `json:"browser_engine"`
	HTMLPath      string              `json:"html_path,omitempty"`
	JSONPath      string              `json:"json_path,omitempty"`
	Passed        bool                `json:"passed"`
	Reason        string              `json:"reason,omitempty"`
	StartedAt     string              `json:"started_at,omitempty"`
	FinishedAt    string              `json:"finished_at,omitempty"`
	DurationMs    int64               `json:"duration_ms"`
	StepCount     int                 `json:"step_count"`
	ScreenshotURL string              `json:"screenshot_url,omitempty"`
	Steps         []report.StepReport `json:"steps,omitempty"`
}

func (s *Server) handleTestCaseHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing id query parameter"})
		return
	}

	historyPath := filepath.Join(s.cfg.Report.Dir, "history.json")
	data, err := os.ReadFile(historyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusOK, map[string]any{
				"id":     id,
				"total":  0,
				"passed": 0,
				"failed": 0,
				"runs":   []testCaseRunEntry{},
			})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	var history []report.HistoryItem
	if err := json.Unmarshal(data, &history); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	entries := make([]testCaseRunEntry, 0)
	passed, failed := 0, 0

	// Walk newest-first so the most recent runs appear at the top.
	for i := len(history) - 1; i >= 0; i-- {
		h := history[i]
		if h.JSONPath == "" {
			continue
		}
		runJSONPath := filepath.Join(s.cfg.Report.Dir, filepath.FromSlash(h.JSONPath))
		raw, err := os.ReadFile(runJSONPath)
		if err != nil {
			continue
		}
		var rep report.RunReport
		if err := json.Unmarshal(raw, &rep); err != nil {
			continue
		}
		for _, cr := range rep.Results {
			if cr.ID != id {
				continue
			}
			if cr.Passed {
				passed++
			} else {
				failed++
			}
			ssURL := ""
			if cr.ScreenshotPath != "" {
				ssURL = "/reports/" + cr.ScreenshotPath
			}
			entries = append(entries, testCaseRunEntry{
				RunID:         h.RunID,
				RunTimestamp:  h.Timestamp,
				Model:         h.Model,
				BrowserEngine: h.BrowserEngine,
				HTMLPath:      h.HTMLPath,
				JSONPath:      h.JSONPath,
				Passed:        cr.Passed,
				Reason:        cr.Reason,
				StartedAt:     cr.StartedAt,
				FinishedAt:    cr.FinishedAt,
				DurationMs:    cr.DurationMs,
				StepCount:     cr.StepCount,
				ScreenshotURL: ssURL,
				Steps:         cr.Steps,
			})
			break
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":     id,
		"total":  passed + failed,
		"passed": passed,
		"failed": failed,
		"runs":   entries,
	})
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.cfg.Git.IsEnabled() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "git.repo_url is not configured"})
		return
	}
	resolved, err := gitsync.Sync(r.Context(), s.cfg.Git, s.cfg.TestCasesDir)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.mu.Lock()
	s.casesDir = resolved
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "testcases_dir": resolved})
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if strings.TrimSpace(s.cfg.Report.Dir) == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "reporting is disabled"})
		return
	}
	reportPath := filepath.Join(s.cfg.Report.Dir, "report.json")
	data, err := os.ReadFile(reportPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no report generated yet"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

const dashboardHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Testo Server Dashboard</title>
  <style>
    :root {
      --bg: #0f172a;
      --surface: #1e293b;
      --surface-2: #0b1220;
      --border: #334155;
      --text: #f1f5f9;
      --muted: #94a3b8;
      --pass: #22c55e;
      --pass-soft: rgba(34, 197, 94, 0.14);
      --fail: #ef4444;
      --fail-soft: rgba(239, 68, 68, 0.14);
      --accent: #38bdf8;
      --accent-soft: rgba(56, 189, 248, 0.14);
    }
    * { box-sizing: border-box; }
    body {
      margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      background: var(--bg); color: var(--text); line-height: 1.5;
    }
    .container { max-width: 1220px; margin: 0 auto; padding: 22px 20px 60px; }
    header {
      display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center;
      gap: 14px; border-bottom: 1px solid var(--border); padding-bottom: 16px; margin-bottom: 18px;
    }
    h1 { margin: 0; font-size: 1.55rem; }
    .meta { display: flex; flex-wrap: wrap; gap: 10px; font-size: 0.82rem; color: var(--muted); margin-top: 6px; }
    .pill {
      display: inline-flex; align-items: center; gap: 6px;
      background: var(--surface); border: 1px solid var(--border); border-radius: 999px;
      padding: 3px 10px; color: var(--text); font-size: 0.78rem;
    }
    .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--muted); }
    .dot.ok { background: var(--pass); }
    .dot.err { background: var(--fail); }
    .actions { display: flex; gap: 10px; flex-wrap: wrap; }
    button, .link-btn {
      background: var(--surface); color: var(--text); border: 1px solid var(--border);
      border-radius: 8px; padding: 8px 14px; font-size: 0.86rem; cursor: pointer; text-decoration: none;
    }
    button.primary { background: var(--accent); color: #082f49; border-color: var(--accent); font-weight: 600; }
    button.danger { background: var(--fail-soft); color: var(--fail); border-color: var(--fail); }
    button:disabled { opacity: 0.5; cursor: not-allowed; }
    .tabs { display: flex; gap: 8px; margin-bottom: 18px; }
    .tab.active { border-color: var(--accent); color: var(--accent); background: var(--accent-soft); }
    .card {
      background: var(--surface); border: 1px solid var(--border); border-radius: 12px;
      padding: 16px 18px; margin-bottom: 16px;
    }
    .progress-bar { height: 10px; background: var(--surface-2); border-radius: 999px; overflow: hidden; margin-top: 8px; }
    .progress-fill { height: 100%; background: var(--accent); transition: width 0.3s; }
    .layout { display: grid; grid-template-columns: 240px 1fr; gap: 16px; }
    @media (max-width: 820px) { .layout { grid-template-columns: 1fr; } }
    .group-list { display: flex; flex-direction: column; gap: 6px; }
    .group-btn {
      display: flex; justify-content: space-between; align-items: center; text-align: left;
      width: 100%; background: var(--surface-2);
    }
    .group-btn.active { border-color: var(--accent); color: var(--accent); }
    .search {
      width: 100%; background: var(--surface-2); color: var(--text); border: 1px solid var(--border);
      border-radius: 8px; padding: 8px 12px; font-size: 0.88rem; margin-bottom: 12px;
    }
    .case-item {
      background: var(--surface-2); border: 1px solid var(--border); border-radius: 10px;
      margin-bottom: 10px; overflow: hidden;
    }
    .case-head {
      display: flex; flex-wrap: wrap; align-items: center; gap: 10px; padding: 12px 14px;
    }
    .select-bar {
      display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between;
      gap: 10px; padding: 8px 12px; margin-bottom: 12px;
      background: var(--surface-2); border: 1px solid var(--border); border-radius: 8px;
      font-size: 0.84rem;
    }
    .checkbox-label {
      display: inline-flex; align-items: center; gap: 8px; cursor: pointer; user-select: none;
    }
    input[type="checkbox"] {
      width: 16px; height: 16px; accent-color: var(--accent); cursor: pointer;
    }
    .case-name { font-weight: 600; flex: 1; min-width: 160px; cursor: pointer; }
    .case-name:hover { color: var(--accent); }
    .history-panel { margin-top: 14px; padding-top: 12px; border-top: 1px solid var(--border); }
    .history-summary { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-bottom: 10px; }
    .case-body { border-top: 1px solid var(--border); padding: 12px 14px; font-size: 0.85rem; }
    pre.md {
      margin: 8px 0 0; padding: 10px; background: var(--bg); border: 1px solid var(--border);
      border-radius: 8px; white-space: pre-wrap; color: #cbd5e1; font-size: 0.82rem;
    }
    .badge {
      font-size: 0.72rem; font-weight: 700; padding: 2px 8px; border-radius: 999px;
      text-transform: uppercase;
    }
    .badge.pass { background: var(--pass-soft); color: var(--pass); }
    .badge.fail { background: var(--fail-soft); color: var(--fail); }
    .charts-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(300px, 1fr)); gap: 16px; }
    .steps { width: 100%; border-collapse: collapse; font-size: 0.82rem; margin-top: 8px; }
    .steps th, .steps td { text-align: left; padding: 6px 8px; border-bottom: 1px solid var(--border); vertical-align: top; }
    .steps th { color: var(--muted); }
    .err { color: var(--fail); }
    .muted { color: var(--muted); font-size: 0.85rem; }
    .hidden { display: none; }
    .kpis { display: grid; grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: 12px; margin-bottom: 16px; }
    .kpi-label { font-size: 0.72rem; text-transform: uppercase; color: var(--muted); }
    .kpi-val { font-size: 1.5rem; font-weight: 700; margin-top: 2px; }
  </style>
</head>
<body>
  <div class="container">
    <header>
      <div>
        <h1>Testo</h1>
        <div class="meta" id="meta-pills"></div>
      </div>
      <div class="actions">
        <button class="primary" id="run-all-btn">Run All Tests</button>
        <button class="hidden" id="sync-git-btn">Sync Git</button>
        <button class="danger hidden" id="stop-btn">Stop Run</button>
        <a class="link-btn" id="open-report-link" href="/reports/report.html" target="_blank">Full HTML Report</a>
        <button class="hidden" id="logout-btn">Logout</button>
      </div>
    </header>

    <div class="card hidden" id="run-banner">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap">
        <span id="run-status-text">Idle</span>
        <span class="muted" id="run-progress-text"></span>
      </div>
      <div class="progress-bar"><div class="progress-fill" id="progress-fill" style="width:0%"></div></div>
      <div class="err" id="run-error" style="margin-top:8px"></div>
    </div>

    <div class="tabs">
      <button class="tab active" data-tab="cases">Test Cases</button>
      <button class="tab" data-tab="results">Run Results</button>
      <button class="tab" data-tab="reports">Reports & Graphs</button>
      <button class="tab" data-tab="schedules">Schedules</button>
    </div>

    <section id="tab-cases">
      <div class="layout">
        <div class="card">
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px">
            <b>Groups</b>
            <button id="refresh-btn" style="padding:4px 8px;font-size:0.76rem">Refresh</button>
          </div>
          <div class="group-list" id="group-list"></div>
        </div>
        <div class="card">
          <div style="display:flex;gap:10px;align-items:center;margin-bottom:12px;flex-wrap:wrap">
            <input class="search" id="search-input" style="margin:0;flex:1" placeholder="Search test cases..." />
            <button id="run-group-btn" class="hidden">Run Group</button>
          </div>
          <div class="select-bar">
            <label class="checkbox-label">
              <input type="checkbox" id="select-all-checkbox" />
              <span>Select all visible</span>
            </label>
            <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap">
              <span class="muted" id="selected-count">0 selected</span>
              <button id="clear-selected-btn" class="hidden" style="padding:4px 10px;font-size:0.78rem">Clear</button>
              <button id="run-selected-btn" class="primary" disabled style="padding:5px 12px;font-size:0.8rem">Run Selected</button>
            </div>
          </div>
          <div id="case-list"></div>
        </div>
      </div>
    </section>

    <section id="tab-results" class="hidden">
      <div class="card" id="results-container"><div class="muted">No test run results yet.</div></div>
    </section>

    <section id="tab-reports" class="hidden">
      <div id="report-kpis" class="kpis"></div>
      <div class="charts-grid">
        <div class="card"><b>Pass / Fail Ratio</b><div id="donut-chart"></div></div>
        <div class="card"><b>Results by Group</b><div id="group-chart"></div></div>
        <div class="card"><b>Run History Trend</b><div id="trend-chart"></div></div>
      </div>
      <div class="card" style="margin-top:16px">
        <b>Saved Run Reports</b>
        <div id="runs-table" style="margin-top:10px"><div class="muted">No saved runs yet.</div></div>
      </div>
    </section>

    <section id="tab-schedules" class="hidden">
      <div class="card">
        <b style="display:block;margin-bottom:12px">Create Scheduled Run</b>
        <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:10px;margin-bottom:12px">
          <input class="search" id="sched-name" style="margin:0" placeholder="Schedule name (e.g. Daily Smoke)" />
          <select id="sched-preset" class="search" style="margin:0">
            <option value="@every 15m">Every 15 minutes (@every 15m)</option>
            <option value="@every 30m">Every 30 minutes (@every 30m)</option>
            <option value="@hourly">Hourly (@hourly)</option>
            <option value="0 9 * * *" selected>Daily at 9:00 AM (0 9 * * *)</option>
            <option value="0 9 * * 1-5">Weekdays at 9:00 AM (0 9 * * 1-5)</option>
            <option value="@weekly">Weekly (@weekly)</option>
            <option value="custom">Custom cron / @every...</option>
          </select>
          <input class="search hidden" id="sched-custom" style="margin:0" placeholder="e.g. */10 * * * * or @every 45m" />
          <select id="sched-scope" class="search" style="margin:0">
            <option value="all">All test cases</option>
            <option value="group">Specific group</option>
            <option value="selected">Pick test cases</option>
          </select>
          <select id="sched-group" class="search hidden" style="margin:0"></select>
        </div>
        <div id="sched-cases-wrap" class="hidden" style="margin-bottom:12px">
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px">
            <span class="muted" id="sched-cases-count">0 test case(s) selected</span>
            <button id="sched-use-checked-btn" style="padding:3px 10px;font-size:0.76rem">Use checked from Test Cases</button>
          </div>
          <div id="sched-cases-list" style="max-height:200px;overflow:auto;border:1px solid var(--border);border-radius:8px;padding:8px;background:var(--surface-2)"></div>
        </div>
        <button class="primary" id="sched-add-btn">Save Schedule</button>
        <span class="err" id="sched-error" style="margin-left:10px"></span>
      </div>
      <div class="card">
        <b>Active Schedules</b>
        <div id="schedules-table" style="margin-top:10px"><div class="muted">No schedules configured yet.</div></div>
      </div>
    </section>
  </div>

  <script>
    const esc = (s) => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
    const fmtSec = (ms) => ((ms || 0) / 1000).toFixed((ms || 0) < 1000 ? 2 : 1) + 's';
    const SVG_NS = 'http://www.w3.org/2000/svg';
    const svgEl = (tag, attrs = {}, parent = null) => {
      const node = document.createElementNS(SVG_NS, tag);
      for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, String(v));
      if (parent) parent.appendChild(node);
      return node;
    };

    let selectedGroup = '';
    let allCases = [];
    let selectedIDs = new Set();
    let expandedIDs = new Set();
    let historyCache = {};
    let isRunning = false;
    let latestResultsByID = {};
    let wasRunning = false;

    document.querySelectorAll('.tab').forEach(btn => {
      btn.addEventListener('click', () => {
        document.querySelectorAll('.tab').forEach(b => b.classList.remove('active'));
        btn.classList.add('active');
        const tab = btn.dataset.tab;
        ['cases', 'results', 'reports', 'schedules'].forEach(t => {
          document.getElementById('tab-' + t).classList.toggle('hidden', t !== tab);
        });
        if (tab === 'reports') loadReport();
        if (tab === 'schedules') loadSchedules();
      });
    });

    async function loadGroupsAndCases() {
      const [gRes, cRes] = await Promise.all([fetch('/api/groups'), fetch('/api/testcases')]);
      const gData = await gRes.json();
      const cData = await cRes.json();
      allCases = cData.testcases || [];
      const validIDs = new Set(allCases.map(tc => tc.id));
      for (const id of Array.from(selectedIDs)) {
        if (!validIDs.has(id)) selectedIDs.delete(id);
      }
      const groups = gData.groups || [];
      const total = allCases.length;
      const groupList = document.getElementById('group-list');
      let html = '<button class="group-btn ' + (selectedGroup === '' ? 'active' : '') + '" data-group=""><span>All Groups</span><span class="muted">' + total + '</span></button>';
      for (const g of groups) {
        html += '<button class="group-btn ' + (selectedGroup === g.name ? 'active' : '') + '" data-group="' + esc(g.name) + '"><span>' + esc(g.name) + '</span><span class="muted">' + g.count + '</span></button>';
      }
      groupList.innerHTML = html;
      groupList.querySelectorAll('.group-btn').forEach(btn => {
        btn.addEventListener('click', () => {
          selectedGroup = btn.dataset.group;
          document.getElementById('run-group-btn').classList.toggle('hidden', !selectedGroup);
          document.getElementById('run-group-btn').textContent = 'Run Group: ' + selectedGroup;
          loadGroupsAndCases();
        });
      });
      renderCases();
    }

    function getFilteredCases() {
      const q = document.getElementById('search-input').value.trim().toLowerCase();
      return allCases.filter(tc => {
        if (selectedGroup) {
          if (selectedGroup === '(root)') { if (tc.group !== '(root)') return false; }
          else if (tc.group !== selectedGroup && !tc.group.startsWith(selectedGroup + '/')) return false;
        }
        if (q && !(tc.name + ' ' + tc.group + ' ' + tc.file_path + ' ' + tc.body).toLowerCase().includes(q)) return false;
        return true;
      });
    }

    function updateSelectionUI(visibleItems) {
      const items = visibleItems || getFilteredCases();
      const count = selectedIDs.size;
      document.getElementById('selected-count').textContent = count + ' selected';
      document.getElementById('clear-selected-btn').classList.toggle('hidden', count === 0);
      const runSelBtn = document.getElementById('run-selected-btn');
      runSelBtn.disabled = count === 0 || isRunning;
      runSelBtn.textContent = count > 0 ? 'Run Selected (' + count + ')' : 'Run Selected';

      const selectAll = document.getElementById('select-all-checkbox');
      if (!items.length) {
        selectAll.checked = false;
        selectAll.indeterminate = false;
        selectAll.disabled = true;
      } else {
        selectAll.disabled = false;
        const selectedVisible = items.filter(tc => selectedIDs.has(tc.id)).length;
        selectAll.checked = selectedVisible === items.length;
        selectAll.indeterminate = selectedVisible > 0 && selectedVisible < items.length;
      }
    }

    function renderHistoryHTML(data) {
      if (!data) return '<div class="muted">Loading run history...</div>';
      const runs = data.runs || [];
      if (!runs.length) return '<div class="muted">This test case has not been run yet.</div>';
      const summary = '<div class="history-summary">' +
        '<b>Previous Runs</b>' +
        '<span class="pill">Total: ' + data.total + '</span>' +
        '<span class="badge pass">Passed: ' + data.passed + '</span>' +
        '<span class="badge fail">Failed: ' + data.failed + '</span>' +
      '</div>';
      const rows = runs.map(r => {
        const ts = r.started_at || r.run_timestamp;
        const when = ts ? new Date(ts).toLocaleString() : '—';
        const link = r.html_path
          ? '<a class="link-btn" style="padding:2px 8px;font-size:0.74rem" href="/reports/' + esc(r.html_path) + '" target="_blank">Report</a>'
          : '';
        const ssLink = r.screenshot_url
          ? ' <a class="link-btn" style="padding:2px 8px;font-size:0.74rem" href="' + esc(r.screenshot_url) + '" target="_blank">Screenshot</a>'
          : '';
        return '<tr>' +
          '<td><span class="badge ' + (r.passed ? 'pass' : 'fail') + '">' + (r.passed ? 'PASS' : 'FAIL') + '</span></td>' +
          '<td>' + esc(when) + '</td>' +
          '<td>' + fmtSec(r.duration_ms) + '</td>' +
          '<td>' + esc(r.model) + ' / ' + esc(r.browser_engine) + '</td>' +
          '<td>' + esc(r.reason || '—') + '</td>' +
          '<td>' + link + ssLink + '</td>' +
        '</tr>';
      }).join('');
      return summary + '<table class="steps"><thead><tr><th>Status</th><th>Executed</th><th>Duration</th><th>Model / Browser</th><th>Reason</th><th>Report</th></tr></thead><tbody>' + rows + '</tbody></table>';
    }

    async function loadCaseHistory(id, force) {
      if (!force && historyCache[id]) return historyCache[id];
      const res = await fetch('/api/testcase-history?id=' + encodeURIComponent(id));
      if (res.status === 401) { window.location.href = '/login'; return null; }
      if (!res.ok) return { total: 0, passed: 0, failed: 0, runs: [] };
      const data = await res.json();
      historyCache[id] = data;
      const panel = document.querySelector('[data-history-panel="' + CSS.escape(id) + '"]');
      if (panel) panel.innerHTML = renderHistoryHTML(data);
      return data;
    }

    function renderCases() {
      const items = getFilteredCases();
      const container = document.getElementById('case-list');
      if (!items.length) {
        container.innerHTML = '<div class="muted">No matching test cases.</div>';
        updateSelectionUI(items);
        return;
      }
      container.innerHTML = items.map(tc => {
        const res = latestResultsByID[tc.id];
        const badge = res ? '<span class="badge ' + (res.passed ? 'pass' : 'fail') + '">' + (res.passed ? 'PASS' : 'FAIL') + '</span>' : '';
        const label = (tc.has_order ? '#' + tc.order + ' ' : '') + tc.name;
        const checked = selectedIDs.has(tc.id) ? ' checked' : '';
        const isOpen = expandedIDs.has(tc.id);
        const openAttr = isOpen ? ' open' : '';
        const histHTML = isOpen ? renderHistoryHTML(historyCache[tc.id]) : '';
        return '<div class="case-item">' +
          '<div class="case-head">' +
            '<input type="checkbox" data-select-id="' + esc(tc.id) + '" aria-label="Select ' + esc(label) + '"' + checked + ' />' +
            badge +
            '<span class="case-name" data-toggle-id="' + esc(tc.id) + '" title="Click to view instructions and past runs">' + esc(label) + '</span>' +
            '<span class="pill">' + esc(tc.group) + '</span>' +
            '<button data-run-id="' + esc(tc.id) + '" style="padding:4px 10px;font-size:0.78rem">Run</button>' +
          '</div>' +
          '<details data-details-id="' + esc(tc.id) + '"' + openAttr + '>' +
            '<summary class="muted" style="cursor:pointer;padding:0 14px 10px;font-size:0.8rem">' + esc(tc.file_path) + (tc.url ? ' · ' + esc(tc.url) : '') + ' · Click for history</summary>' +
            '<div class="case-body">' +
              '<pre class="md">' + esc(tc.body) + '</pre>' +
              '<div class="history-panel" data-history-panel="' + esc(tc.id) + '">' + histHTML + '</div>' +
            '</div>' +
          '</details>' +
        '</div>';
      }).join('');
      container.querySelectorAll('[data-select-id]').forEach(cb => {
        cb.addEventListener('change', () => {
          const id = cb.dataset.selectId;
          if (cb.checked) selectedIDs.add(id);
          else selectedIDs.delete(id);
          updateSelectionUI(items);
        });
      });
      container.querySelectorAll('[data-toggle-id]').forEach(el => {
        el.addEventListener('click', () => {
          const id = el.dataset.toggleId;
          const details = container.querySelector('[data-details-id="' + CSS.escape(id) + '"]');
          if (details) details.open = !details.open;
        });
      });
      container.querySelectorAll('[data-details-id]').forEach(details => {
        details.addEventListener('toggle', () => {
          const id = details.dataset.detailsId;
          if (details.open) {
            expandedIDs.add(id);
            loadCaseHistory(id, false);
          } else {
            expandedIDs.delete(id);
          }
        });
      });
      container.querySelectorAll('[data-run-id]').forEach(btn => {
        btn.addEventListener('click', () => triggerRun({ id: btn.dataset.runId }));
      });
      updateSelectionUI(items);
    }

    function renderResults(results, runMeta) {
      const box = document.getElementById('results-container');
      if (!results || !results.length) {
        box.innerHTML = '<div class="muted">No test run results yet.</div>';
        return;
      }
      const headerParts = [];
      if (runMeta && runMeta.started_at) headerParts.push('<span><b>Started:</b> ' + esc(new Date(runMeta.started_at).toLocaleString()) + '</span>');
      if (runMeta && runMeta.finished_at) headerParts.push('<span><b>Finished:</b> ' + esc(new Date(runMeta.finished_at).toLocaleString()) + '</span>');
      const headerHTML = headerParts.length
        ? '<div class="meta" style="margin-top:0;margin-bottom:14px;padding-bottom:10px;border-bottom:1px solid var(--border)">' + headerParts.join('') + '</div>'
        : '';
      box.innerHTML = headerHTML + results.map(r => {
        const label = (r.has_order ? '#' + r.order + ' ' : '') + r.name;
        const tsPill = r.started_at ? '<span class="pill">' + esc(new Date(r.started_at).toLocaleString()) + '</span>' : '';
        const tsLine = r.started_at
          ? '<div><b>Executed:</b> ' + esc(new Date(r.started_at).toLocaleString()) + (r.finished_at ? ' → ' + esc(new Date(r.finished_at).toLocaleTimeString()) : '') + '</div>'
          : '';
        const steps = (r.steps || []).map(s =>
          '<tr><td>' + s.step + '</td><td><b>' + esc(s.action) + '</b></td><td>' +
          (s.value ? esc(s.value) : '') +
          (s.thought ? '<div class="muted">' + esc(s.thought) + '</div>' : '') +
          (s.error ? '<div class="err">Error: ' + esc(s.error) + '</div>' : '') +
          '</td></tr>'
        ).join('');
        const ssHTML = r.screenshot_path
          ? '<div style="margin-top:10px"><a href="' + esc(r.screenshot_path) + '" target="_blank"><img src="' + esc(r.screenshot_path) + '" alt="Failure screenshot" style="max-width:100%;border:1px solid var(--border);border-radius:8px" /></a></div>'
          : '';
        return '<div class="case-item">' +
          '<div class="case-head">' +
            '<span class="badge ' + (r.passed ? 'pass' : 'fail') + '">' + (r.passed ? 'PASS' : 'FAIL') + '</span>' +
            '<span class="case-name">' + esc(label) + '</span>' +
            '<span class="pill">' + esc(r.group) + '</span>' +
            '<span class="pill">' + fmtSec(r.duration_ms) + '</span>' +
            tsPill +
          '</div>' +
          '<div class="case-body">' +
            tsLine +
            '<div><b>Reason:</b> ' + esc(r.reason || '—') + '</div>' +
            (steps ? '<table class="steps"><thead><tr><th>#</th><th>Action</th><th>Details</th></tr></thead><tbody>' + steps + '</tbody></table>' : '') +
            ssHTML +
          '</div>' +
        '</div>';
      }).join('');
    }

    async function triggerRun(payload) {
      const res = await fetch('/api/run', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload || {})
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        alert(data.error || 'Failed to start run');
        return;
      }
      await loadStatus();
    }

    async function loadStatus() {
      const res = await fetch('/api/status');
      if (res.status === 401) { window.location.href = '/login'; return; }
      const data = await res.json();
      const cfg = data.config;
      document.getElementById('logout-btn').classList.toggle('hidden', !data.auth_enabled);
      document.getElementById('sync-git-btn').classList.toggle('hidden', !cfg.git_enabled);
      document.getElementById('meta-pills').innerHTML =
        '<span class="pill"><i class="dot ' + (data.ollama_reachable ? 'ok' : 'err') + '"></i>Ollama: ' + esc(cfg.model) + '</span>' +
        '<span class="pill">Browser: ' + esc(cfg.browser_engine) + '</span>' +
        '<span class="pill">Dir: ' + esc(cfg.testcases_dir) + '</span>' +
        (cfg.concurrency > 1 ? '<span class="pill">Workers: ' + cfg.concurrency + '</span>' : '') +
        (cfg.google_chat_enabled ? '<span class="pill"><i class="dot ok"></i>Google Chat Alerts</span>' : '');
      document.getElementById('open-report-link').classList.toggle('hidden', !cfg.report_dir);

      const run = data.run;
      isRunning = !!run.running;
      const runBtn = document.getElementById('run-all-btn');
      const stopBtn = document.getElementById('stop-btn');
      const banner = document.getElementById('run-banner');
      runBtn.disabled = isRunning;
      document.getElementById('run-group-btn').disabled = isRunning;
      stopBtn.classList.toggle('hidden', !isRunning);
      banner.classList.toggle('hidden', !isRunning && !run.last_error && !(run.last_results && run.last_results.length));
      updateSelectionUI();

      if (run.running) {
        const pct = run.total ? Math.round((run.completed / run.total) * 100) : 0;
        const startedTxt = run.started_at ? ' · Started ' + new Date(run.started_at).toLocaleTimeString() : '';
        document.getElementById('run-status-text').textContent = 'Running: ' + (run.current_test || 'initializing...') + startedTxt;
        document.getElementById('run-progress-text').textContent = run.completed + ' / ' + run.total + ' (' + pct + '%)';
        document.getElementById('progress-fill').style.width = pct + '%';
      } else {
        const doneAt = run.finished_at || run.started_at;
        const doneTxt = doneAt ? ' (' + new Date(doneAt).toLocaleString() + ')' : '';
        document.getElementById('run-status-text').textContent = (run.last_error ? 'Last run ended with error' : 'Last run completed') + doneTxt;
        document.getElementById('run-progress-text').textContent = run.total ? (run.completed + ' / ' + run.total) : '';
        document.getElementById('progress-fill').style.width = run.total ? '100%' : '0%';
      }
      document.getElementById('run-error').textContent = run.last_error || '';

      if (run.last_results && run.last_results.length) {
        latestResultsByID = {};
        run.last_results.forEach(r => { latestResultsByID[r.id] = r; });
        renderResults(run.last_results, run);
        renderCases();
      }
      if (wasRunning && !run.running) {
        historyCache = {};
        for (const id of expandedIDs) {
          loadCaseHistory(id, true);
        }
        loadReport();
      }
      wasRunning = run.running;
    }

    async function loadReport() {
      const res = await fetch('/api/report');
      if (!res.ok) {
        document.getElementById('report-kpis').innerHTML = '<div class="card muted">No report generated yet. Run tests to view graphs.</div>';
        return;
      }
      const data = await res.json();
      document.getElementById('report-kpis').innerHTML = [
        ['Total', data.total], ['Passed', data.passed], ['Failed', data.failed],
        ['Pass Rate', data.pass_rate.toFixed(1) + '%'], ['Duration', fmtSec(data.total_duration_ms)]
      ].map(([k, v]) => '<div class="card"><div class="kpi-label">' + esc(k) + '</div><div class="kpi-val">' + esc(v) + '</div></div>').join('');

      // Donut
      const dWrap = document.getElementById('donut-chart'); dWrap.innerHTML = '';
      const dSvg = svgEl('svg', { viewBox: '0 0 220 170', width: '100%', height: 170 }, dWrap);
      const r = 56, cx = 85, cy = 85, circ = 2 * Math.PI * r;
      svgEl('circle', { cx, cy, r, fill: 'none', stroke: '#334155', 'stroke-width': 18 }, dSvg);
      if (data.total > 0) {
        const pl = (data.passed / data.total) * circ;
        const fl = (data.failed / data.total) * circ;
        if (pl > 0) svgEl('circle', { cx, cy, r, fill: 'none', stroke: '#22c55e', 'stroke-width': 18, 'stroke-dasharray': pl + ' ' + circ, transform: 'rotate(-90 ' + cx + ' ' + cy + ')' }, dSvg);
        if (fl > 0) svgEl('circle', { cx, cy, r, fill: 'none', stroke: '#ef4444', 'stroke-width': 18, 'stroke-dasharray': fl + ' ' + circ, 'stroke-dashoffset': -pl, transform: 'rotate(-90 ' + cx + ' ' + cy + ')' }, dSvg);
      }
      svgEl('text', { x: cx, y: cy + 6, 'text-anchor': 'middle', fill: '#f1f5f9', 'font-size': 18, 'font-weight': 700 }, dSvg).textContent = data.pass_rate.toFixed(0) + '%';
      svgEl('text', { x: 160, y: 78, fill: '#22c55e', 'font-size': 12 }, dSvg).textContent = 'Pass: ' + data.passed;
      svgEl('text', { x: 160, y: 100, fill: '#ef4444', 'font-size': 12 }, dSvg).textContent = 'Fail: ' + data.failed;

      // Group chart
      const gWrap = document.getElementById('group-chart'); gWrap.innerHTML = '';
      const groups = data.groups || [];
      if (!groups.length) { gWrap.innerHTML = '<div class="muted">No groups</div>'; }
      else {
        const maxT = Math.max(1, ...groups.map(g => g.total));
        const h = Math.max(110, groups.length * 32 + 20);
        const gSvg = svgEl('svg', { viewBox: '0 0 340 ' + h, width: '100%', height: Math.min(h, 240) }, gWrap);
        groups.forEach((g, i) => {
          const y = 12 + i * 32;
          svgEl('text', { x: 100, y: y + 15, 'text-anchor': 'end', fill: '#cbd5e1', 'font-size': 11 }, gSvg).textContent = g.name.length > 14 ? g.name.slice(0, 13) + '…' : g.name;
          const pw = (g.passed / maxT) * 180, fw = (g.failed / maxT) * 180;
          svgEl('rect', { x: 108, y: y + 3, width: 180, height: 16, rx: 3, fill: '#0b1220' }, gSvg);
          if (pw > 0) svgEl('rect', { x: 108, y: y + 3, width: pw, height: 16, rx: 3, fill: '#22c55e' }, gSvg);
          if (fw > 0) svgEl('rect', { x: 108 + pw, y: y + 3, width: fw, height: 16, rx: 3, fill: '#ef4444' }, gSvg);
          svgEl('text', { x: 296, y: y + 15, fill: '#94a3b8', 'font-size': 10 }, gSvg).textContent = g.passed + '/' + g.total;
        });
      }

      // History trend
      const tWrap = document.getElementById('trend-chart'); tWrap.innerHTML = '';
      const hist = data.history || [];
      if (!hist.length) { tWrap.innerHTML = '<div class="muted">No history</div>'; }
      else {
        const tSvg = svgEl('svg', { viewBox: '0 0 340 170', width: '100%', height: 170 }, tWrap);
        const padL = 34, padR = 12, padT = 16, padB = 24, pw = 340 - padL - padR, ph = 170 - padT - padB;
        [0, 50, 100].forEach(p => {
          const y = padT + ph - (p / 100) * ph;
          svgEl('line', { x1: padL, y1: y, x2: 340 - padR, y2: y, stroke: '#334155', 'stroke-dasharray': p ? '3 3' : '' }, tSvg);
          svgEl('text', { x: padL - 5, y: y + 4, 'text-anchor': 'end', fill: '#94a3b8', 'font-size': 9 }, tSvg).textContent = p + '%';
        });
        const pts = hist.map((item, i) => ({
          x: hist.length === 1 ? padL + pw / 2 : padL + (i / (hist.length - 1)) * pw,
          y: padT + ph - (item.pass_rate / 100) * ph,
          item
        }));
        if (pts.length > 1) {
          svgEl('polyline', { fill: 'none', stroke: '#38bdf8', 'stroke-width': 2, points: pts.map(p => p.x + ',' + p.y).join(' ') }, tSvg);
        }
        pts.forEach(p => {
          svgEl('circle', { cx: p.x, cy: p.y, r: 3.5, fill: p.item.failed > 0 ? '#ef4444' : '#22c55e' }, tSvg);
        });
      }

      // Past runs archive table
      const runsBox = document.getElementById('runs-table');
      const rRes = await fetch('/api/runs');
      if (rRes.ok) {
        const rData = await rRes.json();
        const runs = rData.runs || [];
        if (!runs.length) {
          runsBox.innerHTML = '<div class="muted">No saved runs yet.</div>';
        } else {
          runsBox.innerHTML = '<table class="steps"><thead><tr><th>Run</th><th>Model</th><th>Browser</th><th>Result</th><th>Pass Rate</th><th>Duration</th><th>Reports</th></tr></thead><tbody>' +
            runs.map(item => {
              const links = [];
              if (item.html_path) links.push('<a class="link-btn" style="padding:3px 8px;font-size:0.75rem" href="/reports/' + esc(item.html_path) + '" target="_blank">HTML</a>');
              if (item.json_path) links.push('<a class="link-btn" style="padding:3px 8px;font-size:0.75rem" href="/reports/' + esc(item.json_path) + '" target="_blank">JSON</a>');
              return '<tr><td>' + esc(new Date(item.timestamp).toLocaleString()) + '</td>' +
                '<td>' + esc(item.model) + '</td>' +
                '<td>' + esc(item.browser_engine) + '</td>' +
                '<td>' + item.passed + '/' + item.total + (item.failed ? ' <span class="err">(' + item.failed + ' fail)</span>' : '') + '</td>' +
                '<td>' + item.pass_rate.toFixed(1) + '%</td>' +
                '<td>' + fmtSec(item.total_duration_ms) + '</td>' +
                '<td style="display:flex;gap:6px">' + links.join('') + '</td></tr>';
            }).join('') + '</tbody></table>';
        }
      }
    }

    document.getElementById('run-all-btn').addEventListener('click', () => triggerRun({}));
    document.getElementById('run-group-btn').addEventListener('click', () => triggerRun({ group: selectedGroup }));
    document.getElementById('run-selected-btn').addEventListener('click', () => {
      if (selectedIDs.size > 0) triggerRun({ ids: Array.from(selectedIDs) });
    });
    document.getElementById('clear-selected-btn').addEventListener('click', () => {
      selectedIDs.clear();
      renderCases();
    });
    document.getElementById('select-all-checkbox').addEventListener('change', (e) => {
      const items = getFilteredCases();
      if (e.target.checked) items.forEach(tc => selectedIDs.add(tc.id));
      else items.forEach(tc => selectedIDs.delete(tc.id));
      renderCases();
    });
    document.getElementById('stop-btn').addEventListener('click', () => fetch('/api/stop', { method: 'POST' }));
    document.getElementById('sync-git-btn').addEventListener('click', async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      btn.textContent = 'Syncing...';
      try {
        const res = await fetch('/api/sync', { method: 'POST' });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) { alert(data.error || 'Git sync failed'); return; }
        await loadGroupsAndCases();
      } finally {
        btn.disabled = false;
        btn.textContent = 'Sync Git';
      }
    });
    document.getElementById('logout-btn').addEventListener('click', async () => {
      await fetch('/api/logout', { method: 'POST' });
      window.location.href = '/login';
    });
    document.getElementById('refresh-btn').addEventListener('click', loadGroupsAndCases);
    document.getElementById('search-input').addEventListener('input', renderCases);

    // Scheduler UI
    let schedSelectedIDs = new Set();
    const schedPreset = document.getElementById('sched-preset');
    const schedCustom = document.getElementById('sched-custom');
    const schedScope = document.getElementById('sched-scope');
    const schedGroup = document.getElementById('sched-group');
    const schedCasesWrap = document.getElementById('sched-cases-wrap');

    schedPreset.addEventListener('change', () => {
      schedCustom.classList.toggle('hidden', schedPreset.value !== 'custom');
    });
    schedScope.addEventListener('change', () => {
      schedGroup.classList.toggle('hidden', schedScope.value !== 'group');
      schedCasesWrap.classList.toggle('hidden', schedScope.value !== 'selected');
      renderScheduleSelectors();
    });
    document.getElementById('sched-use-checked-btn').addEventListener('click', () => {
      schedSelectedIDs = new Set(selectedIDs);
      renderScheduleSelectors();
    });

    function renderScheduleSelectors() {
      const gSet = Array.from(new Set(allCases.map(tc => tc.group)));
      schedGroup.innerHTML = gSet.map(g => '<option value="' + esc(g) + '">' + esc(g) + '</option>').join('');
      const box = document.getElementById('sched-cases-list');
      box.innerHTML = allCases.map(tc => {
        const label = (tc.has_order ? '#' + tc.order + ' ' : '') + tc.name + ' (' + tc.group + ')';
        const checked = schedSelectedIDs.has(tc.id) ? ' checked' : '';
        return '<label class="checkbox-label" style="display:flex;padding:4px 2px"><input type="checkbox" data-sched-id="' + esc(tc.id) + '"' + checked + ' /><span>' + esc(label) + '</span></label>';
      }).join('') || '<div class="muted">No test cases available.</div>';
      document.getElementById('sched-cases-count').textContent = schedSelectedIDs.size + ' test case(s) selected';
      box.querySelectorAll('[data-sched-id]').forEach(cb => {
        cb.addEventListener('change', () => {
          if (cb.checked) schedSelectedIDs.add(cb.dataset.schedId);
          else schedSelectedIDs.delete(cb.dataset.schedId);
          document.getElementById('sched-cases-count').textContent = schedSelectedIDs.size + ' test case(s) selected';
        });
      });
    }

    async function loadSchedules() {
      renderScheduleSelectors();
      const res = await fetch('/api/schedules');
      if (res.status === 401) { window.location.href = '/login'; return; }
      const data = await res.json();
      const jobs = data.schedules || [];
      const box = document.getElementById('schedules-table');
      if (!jobs.length) {
        box.innerHTML = '<div class="muted">No schedules configured yet.</div>';
        return;
      }
      box.innerHTML = '<table class="steps"><thead><tr><th>Name</th><th>Schedule</th><th>Target</th><th>Next Run</th><th>Last Run</th><th>Actions</th></tr></thead><tbody>' +
        jobs.map(j => {
          const target = (j.ids && j.ids.length) ? j.ids.length + ' test case(s)' : (j.group ? 'Group: ' + j.group : 'All tests');
          const next = j.enabled && j.next_run_at ? new Date(j.next_run_at).toLocaleString() : 'Paused';
          const last = j.last_run_at ? new Date(j.last_run_at).toLocaleString() + (j.last_status ? ' (' + j.last_status + ')' : '') : 'Never';
          return '<tr>' +
            '<td><b>' + esc(j.name) + '</b></td>' +
            '<td><code>' + esc(j.schedule) + '</code></td>' +
            '<td>' + esc(target) + '</td>' +
            '<td>' + esc(next) + '</td>' +
            '<td>' + esc(last) + '</td>' +
            '<td style="display:flex;gap:6px;flex-wrap:wrap">' +
              '<button data-sched-run="' + esc(j.id) + '" style="padding:3px 8px;font-size:0.75rem">Run Now</button>' +
              '<button data-sched-toggle="' + esc(j.id) + '" data-sched-enabled="' + (!j.enabled) + '" style="padding:3px 8px;font-size:0.75rem">' + (j.enabled ? 'Pause' : 'Resume') + '</button>' +
              '<button class="danger" data-sched-del="' + esc(j.id) + '" style="padding:3px 8px;font-size:0.75rem">Delete</button>' +
            '</td></tr>';
        }).join('') + '</tbody></table>';
      box.querySelectorAll('[data-sched-run]').forEach(btn => {
        btn.addEventListener('click', async () => {
          const r = await fetch('/api/schedules/run', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ id: btn.dataset.schedRun }) });
          if (!r.ok) { const d = await r.json().catch(()=>({})); alert(d.error || 'Failed to start'); return; }
          await loadStatus();
          await loadSchedules();
        });
      });
      box.querySelectorAll('[data-sched-toggle]').forEach(btn => {
        btn.addEventListener('click', async () => {
          await fetch('/api/schedules/toggle', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ id: btn.dataset.schedToggle, enabled: btn.dataset.schedEnabled === 'true' }) });
          await loadSchedules();
        });
      });
      box.querySelectorAll('[data-sched-del]').forEach(btn => {
        btn.addEventListener('click', async () => {
          await fetch('/api/schedules/delete', { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify({ id: btn.dataset.schedDel }) });
          await loadSchedules();
        });
      });
    }

    document.getElementById('sched-add-btn').addEventListener('click', async () => {
      const errEl = document.getElementById('sched-error');
      errEl.textContent = '';
      const expr = schedPreset.value === 'custom' ? schedCustom.value.trim() : schedPreset.value;
      const payload = {
        name: document.getElementById('sched-name').value.trim(),
        schedule: expr,
        group: schedScope.value === 'group' ? schedGroup.value : '',
        ids: schedScope.value === 'selected' ? Array.from(schedSelectedIDs) : []
      };
      if (schedScope.value === 'selected' && !payload.ids.length) {
        errEl.textContent = 'Select at least one test case.';
        return;
      }
      const res = await fetch('/api/schedules', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        errEl.textContent = data.error || 'Failed to save schedule';
        return;
      }
      document.getElementById('sched-name').value = '';
      await loadSchedules();
    });

    loadGroupsAndCases();
    loadStatus();
    setInterval(loadStatus, 2000);
  </script>
</body>
</html>
`
