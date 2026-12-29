package report

import (
	"fmt"
	"io"
	"sort"
	"time"

	"testo/internal/runner"
	"testo/internal/testcase"
)

func PrintResult(w io.Writer, res runner.Result, verbose bool) {
	status := "FAIL"
	if res.Passed {
		status = "PASS"
	}
	label := res.TestCase.Name
	if res.TestCase.HasOrder {
		label = fmt.Sprintf("#%d %s", res.TestCase.Order, label)
	}
	ts := ""
	if !res.StartedAt.IsZero() {
		ts = " [" + res.StartedAt.Format("15:04:05") + "]"
	}
	fmt.Fprintf(w, "[%s] %s (%s) — %s%s\n", status, label, res.TestCase.FilePath, res.Duration.Round(time.Millisecond), ts)

	if verbose {
		for _, s := range res.Steps {
			fmt.Fprintf(w, "  step %d: %s", s.Step, s.Action.Action)
			if s.Action.TargetID > 0 {
				fmt.Fprintf(w, " target_id=%d", s.Action.TargetID)
			}
			if s.Action.Selector != "" {
				fmt.Fprintf(w, " selector=%q", s.Action.Selector)
			}
			if s.Action.Value != "" {
				fmt.Fprintf(w, " value=%q", s.Action.Value)
			}
			if s.Error != "" {
				fmt.Fprintf(w, " [error: %s]", s.Error)
			}
			fmt.Fprintln(w)
			if s.Action.Thought != "" {
				fmt.Fprintf(w, "    thought: %s\n", s.Action.Thought)
			}
		}
	}

	if res.Reason != "" {
		fmt.Fprintf(w, "  reason: %s\n", res.Reason)
	}
	if res.ScreenshotPath != "" {
		fmt.Fprintf(w, "  screenshot: %s\n", res.ScreenshotPath)
	}
	if res.Visual != nil {
		if res.Visual.CreatedBaseline {
			fmt.Fprintf(w, "  visual: baseline created (%s)\n", res.Visual.BaselinePath)
		} else {
			fmt.Fprintf(w, "  visual: %.2f%% diff (matched: %v)\n", res.Visual.DiffRatio*100, res.Visual.Matched)
		}
	}
}

func PrintSummary(w io.Writer, results []runner.Result) (passed int, failed int) {
	type counts struct{ passed, failed int }
	byGroup := make(map[string]*counts)
	hasNamedGroup := false

	for _, r := range results {
		g := testcase.GroupLabel(r.TestCase.Group)
		if r.TestCase.Group != "" {
			hasNamedGroup = true
		}
		c, ok := byGroup[g]
		if !ok {
			c = &counts{}
			byGroup[g] = c
		}
		if r.Passed {
			passed++
			c.passed++
		} else {
			failed++
			c.failed++
		}
	}

	if hasNamedGroup && len(byGroup) > 0 {
		groups := make([]string, 0, len(byGroup))
		for g := range byGroup {
			groups = append(groups, g)
		}
		sort.Slice(groups, func(i, j int) bool {
			gi, gj := groups[i], groups[j]
			if gi == "(root)" {
				gi = ""
			}
			if gj == "(root)" {
				gj = ""
			}
			return testcase.CompareGroupPaths(gi, gj) < 0
		})
		fmt.Fprintln(w, "\nBy group:")
		for _, g := range groups {
			c := byGroup[g]
			fmt.Fprintf(w, "  %s: %d passed, %d failed\n", g, c.passed, c.failed)
		}
	}

	fmt.Fprintf(w, "\nSummary: %d passed, %d failed (%d total)\n", passed, failed, len(results))
	return passed, failed
}
