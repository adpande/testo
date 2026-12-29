package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"

	"testo/internal/browser"
	"testo/internal/config"
	"testo/internal/ollama"
	"testo/internal/testcase"
	"testo/internal/visual"
)

const systemPrompt = `You are Testo, an automated browser QA agent.
You will receive a test case description, recent action history, and the current page snapshot (URL, title, numbered interactive elements, and visible text).

Respond with STRICT JSON matching this schema and nothing else:
{
  "thought": "brief reasoning about the current state and next step",
  "action": "navigate | click | type | press | wait | assert_pass | assert_fail",
  "target_id": 1,
  "selector": "",
  "value": "",
  "reason": ""
}

Rules:
- Prefer "target_id" from the numbered Interactive Elements list over CSS "selector".
- Use "navigate" with "value" set to a full URL when you need to open a page.
- Use "click" with "target_id" to click a link or button.
- Use "type" with "target_id" and "value" to fill an input or textarea.
- Use "press" with "value" set to one of: enter, tab, escape, backspace.
- Use "wait" with "value" in milliseconds (e.g. "1000") if content is still loading.
- Only return "assert_pass" when ALL expected outcomes in the test case are confirmed by the current page snapshot. Put a concise summary in "reason".
- Return "assert_fail" if the test case cannot pass or an expected outcome is contradicted. Put the exact reason in "reason".
`

type StepLog struct {
	Step   int
	Action ollama.Action
	Error  string
}

type VisualSummary struct {
	BaselinePath    string  `json:"baseline_path"`
	ActualPath      string  `json:"actual_path"`
	DiffPath        string  `json:"diff_path,omitempty"`
	DiffRatio       float64 `json:"diff_ratio"`
	Matched         bool    `json:"matched"`
	CreatedBaseline bool    `json:"created_baseline,omitempty"`
}

type Result struct {
	TestCase       testcase.TestCase
	Passed         bool
	Reason         string
	Steps          []StepLog
	StartedAt      time.Time
	FinishedAt     time.Time
	Duration       time.Duration
	ScreenshotPath string
	Visual         *VisualSummary
}

type Runner struct {
	cfg     config.Config
	browser *browser.Controller
	ollama  *ollama.Client
}

func New(cfg config.Config, b *browser.Controller, o *ollama.Client) *Runner {
	return &Runner{
		cfg:     cfg,
		browser: b,
		ollama:  o,
	}
}

// ShouldShareSession resolves whether tc should reuse its group's shared browser session.
// Precedence: test case frontmatter `session` > group `group.yaml` `shared_session` > global `runner.shared_group_session`.
func (r *Runner) ShouldShareSession(tc testcase.TestCase) bool {
	if tc.Session != nil {
		return *tc.Session
	}
	if tc.GroupSharedSession != nil {
		return *tc.GroupSharedSession
	}
	return r.cfg.Runner.ShareGroupSession()
}

// SessionSuite manages one shared browser session per group across sequential test runs.
type SessionSuite struct {
	runner      *Runner
	activeGroup string
	sharedPage  *rod.Page
	closeShared func()
}

func (r *Runner) NewSessionSuite() *SessionSuite {
	return &SessionSuite{runner: r}
}

func (s *SessionSuite) Close() {
	if s.closeShared != nil {
		s.closeShared()
		s.closeShared = nil
		s.sharedPage = nil
		s.activeGroup = ""
	}
}

func (s *SessionSuite) Run(ctx context.Context, tc testcase.TestCase) Result {
	if !s.runner.ShouldShareSession(tc) {
		page, cleanup, err := s.runner.browser.NewIsolatedPage()
		if err != nil {
			now := time.Now()
			return Result{
				TestCase:   tc,
				Reason:     err.Error(),
				StartedAt:  now,
				FinishedAt: now,
			}
		}
		defer cleanup()
		return s.runner.RunWithPage(ctx, tc, page)
	}

	if s.sharedPage == nil || s.activeGroup != tc.Group {
		s.Close()
		page, cleanup, err := s.runner.browser.NewIsolatedPage()
		if err != nil {
			now := time.Now()
			return Result{
				TestCase:   tc,
				Reason:     err.Error(),
				StartedAt:  now,
				FinishedAt: now,
			}
		}
		s.sharedPage = page
		s.closeShared = cleanup
		s.activeGroup = tc.Group
	}

	return s.runner.RunWithPage(ctx, tc, s.sharedPage)
}

// ShouldRunParallel resolves whether tc may run concurrently with other units.
// Precedence: test case frontmatter `parallel` > group `group.yaml` `parallel` > true.
func (r *Runner) ShouldRunParallel(tc testcase.TestCase) bool {
	if tc.Parallel != nil {
		return *tc.Parallel
	}
	if tc.GroupParallel != nil {
		return *tc.GroupParallel
	}
	return true
}

// ExecutionUnit is a list of test cases that must execute sequentially
// (e.g., tests sharing a group's browser session). Distinct Parallel units can run concurrently.
type ExecutionUnit struct {
	Group    string
	Shared   bool
	Parallel bool
	Cases    []testcase.TestCase
}

// PlanExecution partitions sorted test cases into parallelizable and serial units:
//   - Tests sharing a group session stay together in one sequential unit per group.
//     If any test in that unit disables parallel execution, the whole unit runs serially.
//   - Isolated tests (session: false or group shared_session: false) each become their own unit.
func (r *Runner) PlanExecution(cases []testcase.TestCase) []ExecutionUnit {
	var units []ExecutionUnit
	groupUnitIdx := make(map[string]int)

	for _, tc := range cases {
		canParallel := r.ShouldRunParallel(tc)
		if !r.ShouldShareSession(tc) {
			units = append(units, ExecutionUnit{
				Group:    tc.Group,
				Shared:   false,
				Parallel: canParallel,
				Cases:    []testcase.TestCase{tc},
			})
			continue
		}
		if idx, ok := groupUnitIdx[tc.Group]; ok {
			units[idx].Cases = append(units[idx].Cases, tc)
			if !canParallel {
				units[idx].Parallel = false
			}
			continue
		}
		groupUnitIdx[tc.Group] = len(units)
		units = append(units, ExecutionUnit{
			Group:    tc.Group,
			Shared:   true,
			Parallel: canParallel,
			Cases:    []testcase.TestCase{tc},
		})
	}
	return units
}

// RunAll executes cases with up to concurrency parallel workers while keeping
// shared-session tests within the same group strictly sequential and honoring
// per-test/per-group `parallel: false` opt-outs (which execute exclusively with no
// other unit running at the same time). Results are returned in the original slice order.
func (r *Runner) RunAll(ctx context.Context, cases []testcase.TestCase, concurrency int, onResult func(Result)) []Result {
	if concurrency <= 1 || len(cases) <= 1 {
		suite := r.NewSessionSuite()
		defer suite.Close()
		results := make([]Result, 0, len(cases))
		for _, tc := range cases {
			if ctx.Err() != nil {
				break
			}
			res := suite.Run(ctx, tc)
			results = append(results, res)
			if onResult != nil {
				onResult(res)
			}
		}
		return results
	}

	units := r.PlanExecution(cases)
	var parallelUnits, serialUnits []ExecutionUnit
	for _, u := range units {
		if u.Parallel {
			parallelUnits = append(parallelUnits, u)
		} else {
			serialUnits = append(serialUnits, u)
		}
	}

	// Map test ID -> original index so final results keep deterministic order.
	indexByID := make(map[string]int, len(cases))
	for i, tc := range cases {
		indexByID[tc.ID] = i
	}

	ordered := make([]Result, len(cases))
	present := make([]bool, len(cases))
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)

	record := func(res Result) {
		mu.Lock()
		if idx, ok := indexByID[res.TestCase.ID]; ok {
			ordered[idx] = res
			present[idx] = true
		}
		if onResult != nil {
			onResult(res)
		}
		mu.Unlock()
	}

	if len(parallelUnits) > 0 {
		workers := concurrency
		if workers > len(parallelUnits) {
			workers = len(parallelUnits)
		}
		jobs := make(chan ExecutionUnit, len(parallelUnits))
		for _, u := range parallelUnits {
			jobs <- u
		}
		close(jobs)

		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for unit := range jobs {
					if ctx.Err() != nil {
						return
					}
					suite := r.NewSessionSuite()
					for _, tc := range unit.Cases {
						if ctx.Err() != nil {
							break
						}
						record(suite.Run(ctx, tc))
					}
					suite.Close()
				}
			}()
		}
		wg.Wait()
	}

	// Execute non-parallel units exclusively one at a time.
	for _, unit := range serialUnits {
		if ctx.Err() != nil {
			break
		}
		suite := r.NewSessionSuite()
		for _, tc := range unit.Cases {
			if ctx.Err() != nil {
				break
			}
			record(suite.Run(ctx, tc))
		}
		suite.Close()
	}

	final := make([]Result, 0, len(cases))
	for i, ok := range present {
		if ok {
			final = append(final, ordered[i])
		}
	}
	return final
}

func (r *Runner) Run(ctx context.Context, tc testcase.TestCase) (res Result) {
	page, cleanup, err := r.browser.NewIsolatedPage()
	if err != nil {
		now := time.Now()
		return Result{
			TestCase:   tc,
			Reason:     err.Error(),
			StartedAt:  now,
			FinishedAt: now,
		}
	}
	defer cleanup()
	return r.RunWithPage(ctx, tc, page)
}

// RunWithPage executes tc on the caller-provided page without closing it.
func (r *Runner) RunWithPage(ctx context.Context, tc testcase.TestCase, page *rod.Page) (res Result) {
	tc.URL = r.resolveURL(tc.URL)
	tc.Body = r.applyTemplateVars(tc.Body)

	start := time.Now()
	res = Result{
		TestCase:  tc,
		StartedAt: start,
	}

	defer func() {
		res.FinishedAt = time.Now()
		res.Duration = res.FinishedAt.Sub(start)
	}()

	startURL := tc.URL
	if startURL == "" {
		startURL = r.cfg.Runner.BaseURL
	}
	if startURL != "" {
		if err := r.browser.Navigate(page, startURL); err != nil {
			res.Reason = err.Error()
			r.captureFailureScreenshot(page, tc, &res)
			return res
		}
	}

	maxSteps := tc.MaxSteps
	if maxSteps <= 0 {
		maxSteps = r.cfg.Runner.MaxSteps
	}

	waitAfter := time.Duration(r.cfg.Runner.WaitAfterActionMs) * time.Millisecond
	var history []string

	for step := 1; step <= maxSteps; step++ {
		if err := ctx.Err(); err != nil {
			res.Reason = fmt.Sprintf("cancelled: %v", err)
			return res
		}

		snap, err := r.browser.Snapshot(page)
		if err != nil {
			res.Reason = err.Error()
			r.captureFailureScreenshot(page, tc, &res)
			return res
		}

		userPrompt := buildStepPrompt(tc, step, maxSteps, history, snap)
		act, _, err := r.ollama.NextAction(ctx, []ollama.Message{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		})
		if err != nil {
			res.Reason = err.Error()
			r.captureFailureScreenshot(page, tc, &res)
			return res
		}

		logEntry := StepLog{Step: step, Action: act}

		switch act.Action {
		case "assert_pass":
			res.Steps = append(res.Steps, logEntry)
			res.Passed = true
			res.Reason = fallback(act.Reason, "All expected outcomes verified.")
			r.runVisualCheck(page, tc, &res)
			return res
		case "assert_fail":
			res.Steps = append(res.Steps, logEntry)
			res.Passed = false
			res.Reason = fallback(act.Reason, "LLM reported test failure.")
			r.captureFailureScreenshot(page, tc, &res)
			return res
		case "navigate":
			err = r.browser.Navigate(page, act.Value)
		case "click":
			err = r.browser.Click(page, act.TargetID, act.Selector)
		case "type":
			err = r.browser.Type(page, act.TargetID, act.Selector, act.Value)
		case "press":
			err = r.browser.Press(page, act.Value)
		case "wait":
			d := waitAfter
			if act.Value != "" {
				var ms int
				if _, scanErr := fmt.Sscanf(act.Value, "%d", &ms); scanErr == nil && ms > 0 {
					d = time.Duration(ms) * time.Millisecond
				}
			}
			time.Sleep(d)
		default:
			err = fmt.Errorf("unknown action %q", act.Action)
		}

		if err != nil {
			logEntry.Error = err.Error()
			history = append(history, fmt.Sprintf("Step %d: %s -> ERROR: %s", step, formatAction(act), err.Error()))
		} else {
			history = append(history, fmt.Sprintf("Step %d: %s -> OK", step, formatAction(act)))
		}
		res.Steps = append(res.Steps, logEntry)

		if waitAfter > 0 && act.Action != "wait" {
			time.Sleep(waitAfter)
		}
	}

	res.Passed = false
	res.Reason = fmt.Sprintf("exceeded max_steps (%d) without reaching assert_pass or assert_fail", maxSteps)
	r.captureFailureScreenshot(page, tc, &res)
	return res
}

func (r *Runner) shouldRunVisual(tc testcase.TestCase) bool {
	if tc.Visual != nil {
		return *tc.Visual
	}
	return r.cfg.Visual.Enabled
}

func (r *Runner) runVisualCheck(page *rod.Page, tc testcase.TestCase, res *Result) {
	if !r.shouldRunVisual(tc) || page == nil {
		return
	}
	if r.browser.IsLayoutless() {
		if tc.Visual != nil && *tc.Visual {
			res.Reason += " (visual diff skipped: layoutless browser engine)"
		}
		return
	}
	rel := filepath.FromSlash(tc.ID)
	baselinePath := filepath.Join(r.cfg.Visual.BaselineDir, rel+".png")
	actualPath := filepath.Join(r.cfg.Visual.DiffDir, rel+".actual.png")
	diffPath := filepath.Join(r.cfg.Visual.DiffDir, rel+".diff.png")

	if err := r.browser.Screenshot(page, actualPath); err != nil {
		res.Passed = false
		res.Reason = fmt.Sprintf("%s; visual screenshot failed: %v", res.Reason, err)
		return
	}

	threshold := r.cfg.Visual.Threshold
	if tc.VisualThreshold != nil {
		threshold = *tc.VisualThreshold
	}

	diffRes, err := visual.CompareOrUpdate(baselinePath, actualPath, diffPath, threshold, r.cfg.Visual.UpdateBaselines)
	if err != nil {
		res.Passed = false
		res.Reason = fmt.Sprintf("%s; visual diff error: %v", res.Reason, err)
		return
	}

	res.Visual = &VisualSummary{
		BaselinePath:    diffRes.BaselinePath,
		ActualPath:      diffRes.ActualPath,
		DiffPath:        diffRes.DiffPath,
		DiffRatio:       diffRes.DiffRatio,
		Matched:         diffRes.Matched,
		CreatedBaseline: diffRes.CreatedBaseline,
	}
	if diffRes.CreatedBaseline {
		res.Reason += " (visual baseline saved)"
		return
	}
	if !diffRes.Matched {
		res.Passed = false
		res.ScreenshotPath = diffRes.DiffPath
		if diffRes.DimensionChange {
			res.Reason = fmt.Sprintf("%s; visual diff failed: screenshot dimensions changed (diff: %s)", res.Reason, diffRes.DiffPath)
		} else {
			res.Reason = fmt.Sprintf("%s; visual diff failed: %.2f%% pixels changed (threshold %.2f%%, diff: %s)", res.Reason, diffRes.DiffRatio*100, threshold*100, diffRes.DiffPath)
		}
	}
}

func (r *Runner) resolveURL(rawURL string) string {
	u := strings.TrimSpace(r.applyTemplateVars(rawURL))
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "/") && strings.TrimSpace(r.cfg.Runner.BaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(r.cfg.Runner.BaseURL), "/") + u
	}
	return u
}

var envTemplateRe = regexp.MustCompile(`\{\{env\.([A-Za-z_][A-Za-z0-9_]*)\}\}`)

func (r *Runner) applyTemplateVars(s string) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	out := strings.ReplaceAll(s, "{{base_url}}", strings.TrimRight(strings.TrimSpace(r.cfg.Runner.BaseURL), "/"))
	out = envTemplateRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := envTemplateRe.FindStringSubmatch(m)
		if len(sub) == 2 {
			if val, ok := os.LookupEnv(sub[1]); ok {
				return val
			}
		}
		return m
	})
	return out
}

func (r *Runner) captureFailureScreenshot(page *rod.Page, tc testcase.TestCase, res *Result) {
	if r.cfg.Browser.ScreenshotDir == "" || page == nil || r.browser.IsLayoutless() {
		return
	}
	path := screenshotFilePath(r.cfg.Browser.ScreenshotDir, tc)
	if err := r.browser.Screenshot(page, path); err == nil {
		res.ScreenshotPath = path
	}
}

func buildStepPrompt(tc testcase.TestCase, step, maxSteps int, history []string, snap browser.Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Test Case: %s\n", tc.Name)
	fmt.Fprintf(&b, "Step: %d of %d\n\n", step, maxSteps)
	b.WriteString("Instructions:\n")
	b.WriteString(tc.Body)
	b.WriteString("\n\n")

	if len(history) > 0 {
		b.WriteString("Previous Actions:\n")
		for _, h := range history {
			b.WriteString("- ")
			b.WriteString(h)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	b.WriteString("Current Page Snapshot:\n")
	b.WriteString(snap.FormatPrompt())
	return b.String()
}

func formatAction(a ollama.Action) string {
	switch a.Action {
	case "navigate":
		return fmt.Sprintf("navigate(%q)", a.Value)
	case "click":
		if a.TargetID > 0 {
			return fmt.Sprintf("click(target_id=%d)", a.TargetID)
		}
		return fmt.Sprintf("click(%q)", a.Selector)
	case "type":
		if a.TargetID > 0 {
			return fmt.Sprintf("type(target_id=%d, %q)", a.TargetID, a.Value)
		}
		return fmt.Sprintf("type(%q, %q)", a.Selector, a.Value)
	case "press":
		return fmt.Sprintf("press(%q)", a.Value)
	case "wait":
		return fmt.Sprintf("wait(%s)", a.Value)
	default:
		return a.Action
	}
}

func fallback(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return strings.TrimSpace(s)
}

func screenshotFilePath(dir string, tc testcase.TestCase) string {
	return filepath.Join(dir, filepath.FromSlash(tc.ID)+".png")
}
