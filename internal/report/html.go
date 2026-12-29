package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"testo/internal/runner"
	"testo/internal/testcase"
)

// ReportMeta captures contextual run metadata for generated reports.
type ReportMeta struct {
	RunID         string
	Timestamp     time.Time
	Model         string
	OllamaURL     string
	BrowserEngine string
	Target        string
	GroupFilter   string
}

type RunReport struct {
	RunID           string        `json:"run_id"`
	Timestamp       string        `json:"timestamp"`
	Model           string        `json:"model"`
	OllamaURL       string        `json:"ollama_url"`
	BrowserEngine   string        `json:"browser_engine"`
	Target          string        `json:"target"`
	GroupFilter     string        `json:"group_filter,omitempty"`
	Total           int           `json:"total"`
	Passed          int           `json:"passed"`
	Failed          int           `json:"failed"`
	PassRate        float64       `json:"pass_rate"`
	TotalDurationMs int64         `json:"total_duration_ms"`
	Groups          []GroupStat   `json:"groups"`
	Results         []CaseReport  `json:"results"`
	History         []HistoryItem `json:"history,omitempty"`
}

type GroupStat struct {
	Name   string `json:"name"`
	Passed int    `json:"passed"`
	Failed int    `json:"failed"`
	Total  int    `json:"total"`
}

type StepReport struct {
	Step     int    `json:"step"`
	Action   string `json:"action"`
	TargetID int    `json:"target_id,omitempty"`
	Selector string `json:"selector,omitempty"`
	Value    string `json:"value,omitempty"`
	Thought  string `json:"thought,omitempty"`
	Error    string `json:"error,omitempty"`
}

type CaseReport struct {
	ID             string       `json:"id"`
	Group          string       `json:"group"`
	Order          int          `json:"order,omitempty"`
	HasOrder       bool         `json:"has_order,omitempty"`
	Name           string       `json:"name"`
	FilePath       string       `json:"file_path"`
	Passed         bool         `json:"passed"`
	Reason         string       `json:"reason,omitempty"`
	StartedAt      string       `json:"started_at,omitempty"`
	FinishedAt     string       `json:"finished_at,omitempty"`
	DurationMs     int64        `json:"duration_ms"`
	StepCount      int          `json:"step_count"`
	ScreenshotPath string       `json:"screenshot_path,omitempty"`
	Steps          []StepReport `json:"steps"`
}

type HistoryItem struct {
	RunID           string  `json:"run_id"`
	Timestamp       string  `json:"timestamp"`
	Model           string  `json:"model"`
	BrowserEngine   string  `json:"browser_engine"`
	GroupFilter     string  `json:"group_filter,omitempty"`
	Total           int     `json:"total"`
	Passed          int     `json:"passed"`
	Failed          int     `json:"failed"`
	PassRate        float64 `json:"pass_rate"`
	TotalDurationMs int64   `json:"total_duration_ms"`
	HTMLPath        string  `json:"html_path,omitempty"`
	JSONPath        string  `json:"json_path,omitempty"`
}

// WriteReports always saves a dedicated per-run archive under <dir>/runs/<run-id>/,
// updates the latest <dir>/report.{html,json} files, and appends every run to
// <dir>/history.json for trend visualization.
func WriteReports(dir string, meta ReportMeta, results []runner.Result, saveHistory bool, formats []string) ([]string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = "reports"
	}
	if meta.Timestamp.IsZero() {
		meta.Timestamp = time.Now()
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create report dir %q: %w", dir, err)
	}

	runID := strings.TrimSpace(meta.RunID)
	if runID == "" {
		runID = uniqueRunID(filepath.Join(dir, "runs"), meta.Timestamp)
	}
	runDir := filepath.Join(dir, "runs", runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, fmt.Errorf("create run report dir %q: %w", runDir, err)
	}

	meta.RunID = runID
	rep := buildRunReport(dir, meta, results)

	wantHTML, wantJSON := parseFormats(formats)
	htmlRel := ""
	jsonRel := ""
	if wantHTML {
		htmlRel = filepath.ToSlash(filepath.Join("runs", runID, "report.html"))
	}
	if wantJSON {
		jsonRel = filepath.ToSlash(filepath.Join("runs", runID, "report.json"))
	}

	historyPath := filepath.Join(dir, "history.json")
	history, err := loadHistory(historyPath)
	if err != nil {
		return nil, err
	}

	entry := HistoryItem{
		RunID:           runID,
		Timestamp:       rep.Timestamp,
		Model:           rep.Model,
		BrowserEngine:   rep.BrowserEngine,
		GroupFilter:     rep.GroupFilter,
		Total:           rep.Total,
		Passed:          rep.Passed,
		Failed:          rep.Failed,
		PassRate:        rep.PassRate,
		TotalDurationMs: rep.TotalDurationMs,
		HTMLPath:        htmlRel,
		JSONPath:        jsonRel,
	}

	history = append(history, entry)
	if saveHistory {
		if err := writeJSONFile(historyPath, history); err != nil {
			return nil, err
		}
	}
	rep.History = history

	var written []string

	if wantJSON {
		runJSONPath := filepath.Join(runDir, "report.json")
		if err := writeJSONFile(runJSONPath, rep); err != nil {
			return nil, err
		}
		latestJSONPath := filepath.Join(dir, "report.json")
		if err := writeJSONFile(latestJSONPath, rep); err != nil {
			return nil, err
		}
		written = append(written, runJSONPath, latestJSONPath)
	}

	if wantHTML {
		// Archived report lives two levels deeper (runs/<run-id>/), so rewrite
		// relative screenshot paths for that file while keeping root-relative ones
		// for latest <dir>/report.html.
		archiveRep := buildRunReport(runDir, meta, results)
		archiveRep.History = history
		archiveHTML, err := renderHTML(archiveRep)
		if err != nil {
			return nil, err
		}
		runHTMLPath := filepath.Join(runDir, "report.html")
		if err := os.WriteFile(runHTMLPath, archiveHTML, 0o644); err != nil {
			return nil, fmt.Errorf("write archived HTML report %q: %w", runHTMLPath, err)
		}

		htmlBytes, err := renderHTML(rep)
		if err != nil {
			return nil, err
		}
		latestHTMLPath := filepath.Join(dir, "report.html")
		if err := os.WriteFile(latestHTMLPath, htmlBytes, 0o644); err != nil {
			return nil, fmt.Errorf("write HTML report %q: %w", latestHTMLPath, err)
		}
		written = append(written, runHTMLPath, latestHTMLPath)
	}

	return written, nil
}

func uniqueRunID(runsDir string, ts time.Time) string {
	base := ts.UTC().Format("20060102-150405.000")
	candidate := base
	for n := 2; ; n++ {
		if _, err := os.Stat(filepath.Join(runsDir, candidate)); errors.Is(err, os.ErrNotExist) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, n)
	}
}

func parseFormats(formats []string) (wantHTML, wantJSON bool) {
	if len(formats) == 0 {
		return true, true
	}
	for _, f := range formats {
		switch strings.ToLower(strings.TrimSpace(f)) {
		case "html":
			wantHTML = true
		case "json":
			wantJSON = true
		}
	}
	return wantHTML, wantJSON
}

func buildRunReport(reportDir string, meta ReportMeta, results []runner.Result) RunReport {
	rep := RunReport{
		RunID:         meta.RunID,
		Timestamp:     meta.Timestamp.Format(time.RFC3339),
		Model:         meta.Model,
		OllamaURL:     meta.OllamaURL,
		BrowserEngine: meta.BrowserEngine,
		Target:        meta.Target,
		GroupFilter:   meta.GroupFilter,
		Total:         len(results),
		Results:       make([]CaseReport, 0, len(results)),
	}

	groupMap := make(map[string]*GroupStat)

	for _, r := range results {
		durMs := r.Duration.Milliseconds()
		rep.TotalDurationMs += durMs

		gName := testcase.GroupLabel(r.TestCase.Group)
		gs, ok := groupMap[gName]
		if !ok {
			gs = &GroupStat{Name: gName}
			groupMap[gName] = gs
		}
		gs.Total++

		if r.Passed {
			rep.Passed++
			gs.Passed++
		} else {
			rep.Failed++
			gs.Failed++
		}

		steps := make([]StepReport, 0, len(r.Steps))
		for _, s := range r.Steps {
			steps = append(steps, StepReport{
				Step:     s.Step,
				Action:   s.Action.Action,
				TargetID: s.Action.TargetID,
				Selector: s.Action.Selector,
				Value:    s.Action.Value,
				Thought:  s.Action.Thought,
				Error:    s.Error,
			})
		}

		ssPath := r.ScreenshotPath
		if ssPath != "" {
			if rel, err := filepath.Rel(reportDir, ssPath); err == nil {
				ssPath = filepath.ToSlash(rel)
			}
		}

		var startedAt, finishedAt string
		if !r.StartedAt.IsZero() {
			startedAt = r.StartedAt.Format(time.RFC3339)
		}
		if !r.FinishedAt.IsZero() {
			finishedAt = r.FinishedAt.Format(time.RFC3339)
		}

		rep.Results = append(rep.Results, CaseReport{
			ID:             r.TestCase.ID,
			Group:          gName,
			Order:          r.TestCase.Order,
			HasOrder:       r.TestCase.HasOrder,
			Name:           r.TestCase.Name,
			FilePath:       r.TestCase.FilePath,
			Passed:         r.Passed,
			Reason:         r.Reason,
			StartedAt:      startedAt,
			FinishedAt:     finishedAt,
			DurationMs:     durMs,
			StepCount:      len(r.Steps),
			ScreenshotPath: ssPath,
			Steps:          steps,
		})
	}

	if rep.Total > 0 {
		rep.PassRate = math.Round((float64(rep.Passed)/float64(rep.Total))*1000) / 10
	}

	groups := make([]GroupStat, 0, len(groupMap))
	for _, gs := range groupMap {
		groups = append(groups, *gs)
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
	rep.Groups = groups

	return rep
}

func loadHistory(path string) ([]HistoryItem, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read report history %q: %w", path, err)
	}
	var items []HistoryItem
	if err := json.Unmarshal(data, &items); err != nil {
		// Ignore corrupted history file gracefully by starting fresh? Return clear error instead.
		return nil, fmt.Errorf("parse report history %q: %w", path, err)
	}
	return items, nil
}

func writeJSONFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal JSON for %q: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	return nil
}

func renderHTML(rep RunReport) ([]byte, error) {
	payload, err := json.Marshal(rep)
	if err != nil {
		return nil, fmt.Errorf("marshal report data: %w", err)
	}
	// Prevent accidental </script> termination inside embedded JSON.
	safeJSON := strings.ReplaceAll(string(payload), "</", `<\/`)
	doc := strings.Replace(htmlTemplate, "__TESTO_REPORT_JSON__", safeJSON, 1)
	return []byte(doc), nil
}

const htmlTemplate = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Testo Test Report</title>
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
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      background: var(--bg);
      color: var(--text);
      line-height: 1.5;
    }
    .container { max-width: 1200px; margin: 0 auto; padding: 28px 20px 60px; }
    header {
      display: flex; flex-wrap: wrap; justify-content: space-between; align-items: flex-end;
      gap: 16px; margin-bottom: 24px; border-bottom: 1px solid var(--border); padding-bottom: 18px;
    }
    h1 { margin: 0; font-size: 1.7rem; letter-spacing: -0.02em; }
    .meta { color: var(--muted); font-size: 0.9rem; display: flex; flex-wrap: wrap; gap: 14px; }
    .meta span b { color: var(--text); font-weight: 600; }
    .kpis {
      display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr));
      gap: 14px; margin-bottom: 22px;
    }
    .card {
      background: var(--surface); border: 1px solid var(--border); border-radius: 12px;
      padding: 16px 18px;
    }
    .kpi-label { font-size: 0.78rem; text-transform: uppercase; letter-spacing: 0.06em; color: var(--muted); }
    .kpi-val { font-size: 1.85rem; font-weight: 700; margin-top: 4px; }
    .kpi-val.pass { color: var(--pass); }
    .kpi-val.fail { color: var(--fail); }
    .charts-grid {
      display: grid; grid-template-columns: repeat(auto-fit, minmax(340px, 1fr));
      gap: 16px; margin-bottom: 24px;
    }
    .chart-card h2 {
      margin: 0 0 12px; font-size: 0.95rem; font-weight: 600; color: var(--text);
      display: flex; justify-content: space-between; align-items: center;
    }
    .chart-card h2 small { color: var(--muted); font-weight: 400; font-size: 0.8rem; }
    .chart-wrap { width: 100%; overflow-x: auto; }
    .legend { display: flex; gap: 14px; font-size: 0.8rem; color: var(--muted); margin-top: 8px; }
    .dot { display: inline-block; width: 10px; height: 10px; border-radius: 50%; margin-right: 5px; vertical-align: middle; }
    .controls {
      display: flex; flex-wrap: wrap; gap: 10px; align-items: center; margin-bottom: 14px;
    }
    .controls input, .controls select, .btn {
      background: var(--surface); color: var(--text); border: 1px solid var(--border);
      border-radius: 8px; padding: 8px 12px; font-size: 0.88rem;
    }
    .controls input { flex: 1; min-width: 200px; }
    .btn { cursor: pointer; }
    .btn.active { border-color: var(--accent); color: var(--accent); }
    .case-list { display: flex; flex-direction: column; gap: 10px; }
    details.case-item {
      background: var(--surface); border: 1px solid var(--border); border-radius: 10px;
      overflow: hidden;
    }
    details.case-item summary {
      list-style: none; cursor: pointer; padding: 14px 16px;
      display: flex; flex-wrap: wrap; align-items: center; gap: 10px;
    }
    details.case-item summary::-webkit-details-marker { display: none; }
    .badge {
      font-size: 0.72rem; font-weight: 700; padding: 3px 8px; border-radius: 999px;
      text-transform: uppercase; letter-spacing: 0.04em;
    }
    .badge.pass { background: var(--pass-soft); color: var(--pass); }
    .badge.fail { background: var(--fail-soft); color: var(--fail); }
    .case-title { font-weight: 600; flex: 1; min-width: 180px; }
    .pill {
      font-size: 0.75rem; color: var(--muted); background: var(--surface-2);
      border: 1px solid var(--border); border-radius: 6px; padding: 2px 8px;
    }
    .case-body { border-top: 1px solid var(--border); padding: 14px 16px; background: var(--surface-2); }
    .reason { margin: 0 0 12px; font-size: 0.92rem; }
    .steps { width: 100%; border-collapse: collapse; font-size: 0.84rem; }
    .steps th, .steps td {
      text-align: left; padding: 8px 10px; border-bottom: 1px solid var(--border); vertical-align: top;
    }
    .steps th { color: var(--muted); font-weight: 600; }
    .step-err { color: var(--fail); }
    .thought { color: var(--muted); font-size: 0.8rem; margin-top: 3px; }
    .screenshot { margin-top: 12px; }
    .screenshot img { max-width: 100%; border: 1px solid var(--border); border-radius: 8px; }
    .empty { color: var(--muted); font-size: 0.9rem; padding: 18px 0; text-align: center; }
    svg text { font-family: inherit; }
  </style>
</head>
<body>
  <div class="container">
    <header>
      <div>
        <h1>Testo Test Report</h1>
        <div class="meta" id="meta"></div>
      </div>
      <div class="meta" id="timestamp"></div>
    </header>

    <section class="kpis" id="kpis"></section>

    <section class="charts-grid">
      <div class="card chart-card">
        <h2>Pass / Fail Ratio <small id="ratio-sub"></small></h2>
        <div class="chart-wrap" id="donut-chart"></div>
      </div>
      <div class="card chart-card">
        <h2>Results by Group <small>Pass vs Fail</small></h2>
        <div class="chart-wrap" id="group-chart"></div>
        <div class="legend">
          <span><i class="dot" style="background:var(--pass)"></i>Passed</span>
          <span><i class="dot" style="background:var(--fail)"></i>Failed</span>
        </div>
      </div>
      <div class="card chart-card">
        <h2>Duration by Test Case <small>seconds</small></h2>
        <div class="chart-wrap" id="duration-chart"></div>
      </div>
      <div class="card chart-card">
        <h2>Run History Trend <small id="trend-sub"></small></h2>
        <div class="chart-wrap" id="trend-chart"></div>
      </div>
    </section>

    <section class="card">
      <div class="controls">
        <button class="btn active" data-filter="all">All</button>
        <button class="btn" data-filter="pass">Passed</button>
        <button class="btn" data-filter="fail">Failed</button>
        <select id="group-filter"><option value="">All Groups</option></select>
        <input id="search" type="search" placeholder="Search test cases or reasons..." />
      </div>
      <div class="case-list" id="case-list"></div>
    </section>
  </div>

  <script id="report-data" type="application/json">__TESTO_REPORT_JSON__</script>
  <script>
    const DATA = JSON.parse(document.getElementById('report-data').textContent);
    const esc = (s) => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
    const fmtSec = (ms) => (ms / 1000).toFixed(ms < 1000 ? 2 : 1) + 's';
    const SVG_NS = 'http://www.w3.org/2000/svg';
    const el = (tag, attrs = {}, parent = null) => {
      const node = document.createElementNS(SVG_NS, tag);
      for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, String(v));
      if (parent) parent.appendChild(node);
      return node;
    };

    // Header meta
    const metaParts = [
      ['Browser', DATA.browser_engine],
      ['Model', DATA.model],
      ['Target', DATA.target]
    ];
    if (DATA.group_filter) metaParts.push(['Group Filter', DATA.group_filter]);
    document.getElementById('meta').innerHTML = metaParts.map(([k, v]) => '<span>' + esc(k) + ': <b>' + esc(v) + '</b></span>').join('');
    document.getElementById('timestamp').textContent = new Date(DATA.timestamp).toLocaleString();

    // KPIs
    const kpis = [
      ['Total Tests', DATA.total, ''],
      ['Passed', DATA.passed, 'pass'],
      ['Failed', DATA.failed, DATA.failed > 0 ? 'fail' : ''],
      ['Pass Rate', DATA.pass_rate.toFixed(1) + '%', DATA.failed > 0 ? '' : 'pass'],
      ['Total Duration', fmtSec(DATA.total_duration_ms), '']
    ];
    document.getElementById('kpis').innerHTML = kpis.map(([label, val, cls]) =>
      '<div class="card"><div class="kpi-label">' + esc(label) + '</div><div class="kpi-val ' + cls + '">' + esc(val) + '</div></div>'
    ).join('');

    // Donut chart
    (function renderDonut() {
      const wrap = document.getElementById('donut-chart');
      document.getElementById('ratio-sub').textContent = DATA.passed + ' / ' + DATA.total;
      const svg = el('svg', { viewBox: '0 0 260 190', width: '100%', height: '190' }, wrap);
      const cx = 95, cy = 95, r = 64, circ = 2 * Math.PI * r;
      el('circle', { cx, cy, r, fill: 'none', stroke: '#334155', 'stroke-width': 20 }, svg);
      if (DATA.total > 0) {
        const passLen = (DATA.passed / DATA.total) * circ;
        const failLen = (DATA.failed / DATA.total) * circ;
        if (DATA.passed > 0) {
          el('circle', {
            cx, cy, r, fill: 'none', stroke: '#22c55e', 'stroke-width': 20,
            'stroke-dasharray': passLen + ' ' + circ,
            transform: 'rotate(-90 ' + cx + ' ' + cy + ')'
          }, svg);
        }
        if (DATA.failed > 0) {
          el('circle', {
            cx, cy, r, fill: 'none', stroke: '#ef4444', 'stroke-width': 20,
            'stroke-dasharray': failLen + ' ' + circ,
            'stroke-dashoffset': -passLen,
            transform: 'rotate(-90 ' + cx + ' ' + cy + ')'
          }, svg);
        }
      }
      const pct = el('text', { x: cx, y: cy + 6, 'text-anchor': 'middle', fill: '#f1f5f9', 'font-size': 22, 'font-weight': 700 }, svg);
      pct.textContent = DATA.pass_rate.toFixed(0) + '%';
      const sub = el('text', { x: cx, y: cy + 24, 'text-anchor': 'middle', fill: '#94a3b8', 'font-size': 10 }, svg);
      sub.textContent = 'PASS RATE';
      // Side labels
      el('rect', { x: 182, y: 72, width: 10, height: 10, rx: 3, fill: '#22c55e' }, svg);
      el('text', { x: 198, y: 81, fill: '#f1f5f9', 'font-size': 12 }, svg).textContent = 'Pass: ' + DATA.passed;
      el('rect', { x: 182, y: 98, width: 10, height: 10, rx: 3, fill: '#ef4444' }, svg);
      el('text', { x: 198, y: 107, fill: '#f1f5f9', 'font-size': 12 }, svg).textContent = 'Fail: ' + DATA.failed;
    })();

    // Group stacked bar chart
    (function renderGroups() {
      const wrap = document.getElementById('group-chart');
      const groups = DATA.groups || [];
      if (!groups.length) { wrap.innerHTML = '<div class="empty">No groups</div>'; return; }
      const rowH = 34, labelW = 130, barW = 240, pad = 16;
      const h = Math.max(120, groups.length * rowH + pad * 2);
      const maxTotal = Math.max(1, ...groups.map(g => g.total));
      const svg = el('svg', { viewBox: '0 0 ' + (labelW + barW + 60) + ' ' + h, width: '100%', height: Math.min(h, 280) }, wrap);
      groups.forEach((g, i) => {
        const y = pad + i * rowH;
        const label = g.name.length > 18 ? g.name.slice(0, 17) + '…' : g.name;
        el('text', { x: labelW - 10, y: y + 17, 'text-anchor': 'end', fill: '#cbd5e1', 'font-size': 12 }, svg).textContent = label;
        el('rect', { x: labelW, y: y + 4, width: barW, height: 18, rx: 4, fill: '#0b1220' }, svg);
        const pw = (g.passed / maxTotal) * barW;
        const fw = (g.failed / maxTotal) * barW;
        if (pw > 0) el('rect', { x: labelW, y: y + 4, width: pw, height: 18, rx: fw > 0 ? 0 : 4, fill: '#22c55e' }, svg);
        if (fw > 0) el('rect', { x: labelW + pw, y: y + 4, width: fw, height: 18, rx: 4, fill: '#ef4444' }, svg);
        el('text', { x: labelW + barW + 8, y: y + 17, fill: '#94a3b8', 'font-size': 11 }, svg).textContent = g.passed + '/' + g.total;
      });
    })();

    // Duration bar chart
    (function renderDurations() {
      const wrap = document.getElementById('duration-chart');
      const items = DATA.results || [];
      if (!items.length) { wrap.innerHTML = '<div class="empty">No results</div>'; return; }
      const shown = items.slice(0, 12);
      const w = 440, h = 190, padL = 36, padB = 34, padT = 14, padR = 14;
      const plotW = w - padL - padR, plotH = h - padT - padB;
      const maxMs = Math.max(500, ...shown.map(r => r.duration_ms));
      const bw = Math.max(10, Math.min(36, plotW / shown.length - 8));
      const gap = (plotW - bw * shown.length) / (shown.length + 1);
      const svg = el('svg', { viewBox: '0 0 ' + w + ' ' + h, width: '100%', height: '190' }, wrap);
      for (let t = 0; t <= 2; t++) {
        const y = padT + plotH - (plotH * t / 2);
        el('line', { x1: padL, y1: y, x2: w - padR, y2: y, stroke: '#334155', 'stroke-dasharray': t === 0 ? '' : '3 3' }, svg);
        el('text', { x: padL - 6, y: y + 4, 'text-anchor': 'end', fill: '#94a3b8', 'font-size': 10 }, svg).textContent = ((maxMs * t / 2) / 1000).toFixed(1);
      }
      shown.forEach((r, i) => {
        const bh = Math.max(2, (r.duration_ms / maxMs) * plotH);
        const x = padL + gap + i * (bw + gap);
        const y = padT + plotH - bh;
        const rect = el('rect', { x, y, width: bw, height: bh, rx: 3, fill: r.passed ? '#22c55e' : '#ef4444' }, svg);
        const title = el('title', {}, rect);
        title.textContent = r.name + ' (' + fmtSec(r.duration_ms) + ')';
        const lbl = r.has_order ? '#' + r.order : (r.name.length > 6 ? r.name.slice(0, 5) + '…' : r.name);
        el('text', { x: x + bw / 2, y: h - 14, 'text-anchor': 'middle', fill: '#94a3b8', 'font-size': 10 }, svg).textContent = lbl;
      });
    })();

    // Trend line chart
    (function renderTrend() {
      const wrap = document.getElementById('trend-chart');
      const hist = DATA.history || [];
      document.getElementById('trend-sub').textContent = hist.length + ' run(s)';
      if (!hist.length) { wrap.innerHTML = '<div class="empty">No history yet</div>'; return; }
      const w = 440, h = 190, padL = 38, padB = 30, padT = 16, padR = 16;
      const plotW = w - padL - padR, plotH = h - padT - padB;
      const svg = el('svg', { viewBox: '0 0 ' + w + ' ' + h, width: '100%', height: '190' }, wrap);
      [0, 50, 100].forEach(pct => {
        const y = padT + plotH - (pct / 100) * plotH;
        el('line', { x1: padL, y1: y, x2: w - padR, y2: y, stroke: '#334155', 'stroke-dasharray': pct === 0 ? '' : '3 3' }, svg);
        el('text', { x: padL - 6, y: y + 4, 'text-anchor': 'end', fill: '#94a3b8', 'font-size': 10 }, svg).textContent = pct + '%';
      });
      const pts = hist.map((item, i) => {
        const x = hist.length === 1 ? padL + plotW / 2 : padL + (i / (hist.length - 1)) * plotW;
        const y = padT + plotH - (item.pass_rate / 100) * plotH;
        return { x, y, item };
      });
      if (pts.length > 1) {
        el('polyline', {
          fill: 'none', stroke: '#38bdf8', 'stroke-width': 2.5,
          points: pts.map(p => p.x + ',' + p.y).join(' ')
        }, svg);
      }
      pts.forEach((p, i) => {
        const c = el('circle', { cx: p.x, cy: p.y, r: 4, fill: p.item.failed > 0 ? '#ef4444' : '#22c55e', stroke: '#0f172a', 'stroke-width': 1.5 }, svg);
        el('title', {}, c).textContent = new Date(p.item.timestamp).toLocaleString() + ': ' + p.item.passed + '/' + p.item.total + ' (' + p.item.pass_rate.toFixed(1) + '%)';
        if (pts.length <= 10 || i === 0 || i === pts.length - 1 || i % Math.ceil(pts.length / 6) === 0) {
          el('text', { x: p.x, y: h - 10, 'text-anchor': 'middle', fill: '#94a3b8', 'font-size': 10 }, svg).textContent = '#' + (i + 1);
        }
      });
    })();

    // Filters & Test Case List
    const groupSelect = document.getElementById('group-filter');
    (DATA.groups || []).forEach(g => {
      const opt = document.createElement('option');
      opt.value = g.name;
      opt.textContent = g.name + ' (' + g.total + ')';
      groupSelect.appendChild(opt);
    });

    let statusFilter = 'all';
    document.querySelectorAll('.btn[data-filter]').forEach(btn => {
      btn.addEventListener('click', () => {
        document.querySelectorAll('.btn[data-filter]').forEach(b => b.classList.remove('active'));
        btn.classList.add('active');
        statusFilter = btn.dataset.filter;
        renderList();
      });
    });
    groupSelect.addEventListener('change', renderList);
    document.getElementById('search').addEventListener('input', renderList);

    function renderList() {
      const g = groupSelect.value;
      const q = document.getElementById('search').value.trim().toLowerCase();
      const list = (DATA.results || []).filter(r => {
        if (statusFilter === 'pass' && !r.passed) return false;
        if (statusFilter === 'fail' && r.passed) return false;
        if (g && r.group !== g) return false;
        if (q) {
          const hay = (r.name + ' ' + r.group + ' ' + r.file_path + ' ' + (r.reason || '')).toLowerCase();
          if (!hay.includes(q)) return false;
        }
        return true;
      });
      const container = document.getElementById('case-list');
      if (!list.length) {
        container.innerHTML = '<div class="empty">No matching test cases.</div>';
        return;
      }
      container.innerHTML = list.map(r => {
        const label = (r.has_order ? '#' + r.order + ' ' : '') + r.name;
        const stepsHTML = (r.steps || []).length
          ? '<table class="steps"><thead><tr><th>#</th><th>Action</th><th>Details</th></tr></thead><tbody>' +
            r.steps.map(s => {
              const details = [];
              if (s.target_id > 0) details.push('target_id=' + s.target_id);
              if (s.selector) details.push('selector=' + esc(s.selector));
              if (s.value) details.push('value=' + esc(s.value));
              return '<tr><td>' + s.step + '</td><td><b>' + esc(s.action) + '</b></td><td>' +
                (details.length ? details.join(', ') : '—') +
                (s.error ? '<div class="step-err">Error: ' + esc(s.error) + '</div>' : '') +
                (s.thought ? '<div class="thought">' + esc(s.thought) + '</div>' : '') +
                '</td></tr>';
            }).join('') + '</tbody></table>'
          : '<div class="empty">No steps recorded.</div>';
        const ssHTML = r.screenshot_path
          ? '<div class="screenshot"><a href="' + esc(r.screenshot_path) + '" target="_blank"><img src="' + esc(r.screenshot_path) + '" alt="Failure screenshot" /></a></div>'
          : '';
        const timePill = r.started_at ? '<span class="pill">' + esc(new Date(r.started_at).toLocaleString()) + '</span>' : '';
        const timeMeta = r.started_at
          ? '<br/><b>Executed:</b> ' + esc(new Date(r.started_at).toLocaleString()) + (r.finished_at ? ' → ' + esc(new Date(r.finished_at).toLocaleTimeString()) : '')
          : '';
        return '<details class="case-item">' +
          '<summary>' +
            '<span class="badge ' + (r.passed ? 'pass' : 'fail') + '">' + (r.passed ? 'PASS' : 'FAIL') + '</span>' +
            '<span class="case-title">' + esc(label) + '</span>' +
            '<span class="pill">' + esc(r.group) + '</span>' +
            '<span class="pill">' + r.step_count + ' step(s)</span>' +
            '<span class="pill">' + fmtSec(r.duration_ms) + '</span>' +
            timePill +
          '</summary>' +
          '<div class="case-body">' +
            '<p class="reason"><b>File:</b> ' + esc(r.file_path) + timeMeta + '<br/><b>Result:</b> ' + esc(r.reason || '—') + '</p>' +
            stepsHTML + ssHTML +
          '</div></details>';
      }).join('');
    }
    renderList();
  </script>
</body>
</html>
`
