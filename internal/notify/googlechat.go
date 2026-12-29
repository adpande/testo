package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"testo/internal/runner"
	"testo/internal/testcase"
)

type GoogleChatNotifier struct {
	webhookURL string
	httpClient *http.Client
}

type chatPayload struct {
	Text string `json:"text"`
}

func NewGoogleChat(webhookURL string, timeout time.Duration) *GoogleChatNotifier {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &GoogleChatNotifier{
		webhookURL: strings.TrimSpace(webhookURL),
		httpClient: &http.Client{Timeout: timeout},
	}
}

// NotifyFailure sends a Google Chat webhook message for a single failed test case.
func (g *GoogleChatNotifier) NotifyFailure(ctx context.Context, res runner.Result, model, browserEngine string) error {
	return g.NotifyResult(ctx, res, model, browserEngine)
}

// NotifyResult sends a Google Chat webhook message for a single test execution (pass or fail).
func (g *GoogleChatNotifier) NotifyResult(ctx context.Context, res runner.Result, model, browserEngine string) error {
	label := res.TestCase.Name
	if res.TestCase.HasOrder {
		label = fmt.Sprintf("#%d %s", res.TestCase.Order, label)
	}

	header := "*Testo Test Failed*"
	if res.Passed {
		header = "*Testo Test Passed*"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", header)
	fmt.Fprintf(&b, "• *Test:* %s\n", label)
	fmt.Fprintf(&b, "• *Group:* %s\n", testcase.GroupLabel(res.TestCase.Group))
	fmt.Fprintf(&b, "• *File:* `%s`\n", res.TestCase.FilePath)
	fmt.Fprintf(&b, "• *Duration:* %s\n", res.Duration.Round(time.Millisecond))
	if !res.StartedAt.IsZero() {
		fmt.Fprintf(&b, "• *Executed:* %s\n", res.StartedAt.Format(time.RFC3339))
	}
	fmt.Fprintf(&b, "• *Model / Browser:* %s / %s\n", model, browserEngine)
	if strings.TrimSpace(res.Reason) != "" {
		fmt.Fprintf(&b, "• *Reason:* %s", strings.TrimSpace(res.Reason))
	}
	return g.send(ctx, b.String())
}

// NotifyRunSummary sends a single Google Chat digest for a completed run.
// When sendAll is false, nothing is sent if every test passed.
func (g *GoogleChatNotifier) NotifyRunSummary(ctx context.Context, results []runner.Result, sendAll bool, model, browserEngine, reportPath string) error {
	var failed []runner.Result
	passed := 0
	for _, r := range results {
		if r.Passed {
			passed++
		} else {
			failed = append(failed, r)
		}
	}
	if len(failed) == 0 && !sendAll {
		return nil
	}
	if len(failed) > 0 {
		return g.NotifySummary(ctx, failed, len(results), model, browserEngine, reportPath)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "*Testo Run Passed: %d/%d test(s) passed*\n", passed, len(results))
	fmt.Fprintf(&b, "• *Model / Browser:* %s / %s\n", model, browserEngine)
	if strings.TrimSpace(reportPath) != "" {
		fmt.Fprintf(&b, "• *Report:* `%s`\n", reportPath)
	}
	return g.send(ctx, strings.TrimSpace(b.String()))
}

// NotifySummary sends a single Google Chat message listing all failed test cases from a run.
func (g *GoogleChatNotifier) NotifySummary(ctx context.Context, failed []runner.Result, total int, model, browserEngine, reportPath string) error {
	if len(failed) == 0 {
		return nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "*Testo Run Failed: %d/%d test(s) failed*\n", len(failed), total)
	fmt.Fprintf(&b, "• *Model / Browser:* %s / %s\n", model, browserEngine)
	if strings.TrimSpace(reportPath) != "" {
		fmt.Fprintf(&b, "• *Report:* `%s`\n", reportPath)
	}
	b.WriteString("\n*Failed Test Cases:*\n")
	for _, res := range failed {
		label := res.TestCase.Name
		if res.TestCase.HasOrder {
			label = fmt.Sprintf("#%d %s", res.TestCase.Order, label)
		}
		fmt.Fprintf(&b, "• [%s] *%s* (%s) — %s\n",
			testcase.GroupLabel(res.TestCase.Group),
			label,
			res.Duration.Round(time.Millisecond),
			strings.TrimSpace(res.Reason),
		)
	}
	return g.send(ctx, strings.TrimSpace(b.String()))
}

func (g *GoogleChatNotifier) send(ctx context.Context, text string) error {
	body, err := json.Marshal(chatPayload{Text: text})
	if err != nil {
		return fmt.Errorf("marshal Google Chat payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.webhookURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Google Chat request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("send Google Chat webhook: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("Google Chat webhook returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}
