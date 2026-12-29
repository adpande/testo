package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"testo/internal/runner"
	"testo/internal/testcase"
)

func TestGoogleChatNotifyFailureAndSummary(t *testing.T) {
	var received []chatPayload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("unexpected Content-Type: %s", r.Header.Get("Content-Type"))
		}
		var p chatPayload
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		received = append(received, p)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n := NewGoogleChat(srv.URL, 5*time.Second)
	res := runner.Result{
		TestCase: testcase.TestCase{
			ID:       "1_auth/1_login",
			Group:    "1_auth",
			Order:    1,
			HasOrder: true,
			FilePath: "testcases/1_auth/1_login.md",
			Name:     "login",
		},
		Passed:    false,
		Reason:    "Missing welcome heading",
		StartedAt: time.Date(2026, 12, 29, 14, 49, 0, 0, time.UTC),
		Duration:  1500 * time.Millisecond,
	}

	if err := n.NotifyFailure(context.Background(), res, "gemma4", "lightpanda"); err != nil {
		t.Fatalf("NotifyFailure failed: %v", err)
	}
	if err := n.NotifySummary(context.Background(), []runner.Result{res}, 3, "gemma4", "lightpanda", "reports/runs/1/report.html"); err != nil {
		t.Fatalf("NotifySummary failed: %v", err)
	}

	if len(received) != 2 {
		t.Fatalf("expected 2 webhook calls, got %d", len(received))
	}
	if !strings.Contains(received[0].Text, "#1 login") || !strings.Contains(received[0].Text, "Missing welcome heading") {
		t.Fatalf("unexpected failure message: %q", received[0].Text)
	}
	if !strings.Contains(received[1].Text, "1/3 test(s) failed") || !strings.Contains(received[1].Text, "reports/runs/1/report.html") {
		t.Fatalf("unexpected summary message: %q", received[1].Text)
	}

	passRes := res
	passRes.Passed = true
	passRes.Reason = "All good"
	if err := n.NotifyResult(context.Background(), passRes, "gemma4", "lightpanda"); err != nil {
		t.Fatalf("NotifyResult pass failed: %v", err)
	}
	if !strings.Contains(received[2].Text, "*Testo Test Passed*") {
		t.Fatalf("expected passed header, got %q", received[2].Text)
	}
	if err := n.NotifyRunSummary(context.Background(), []runner.Result{passRes}, true, "gemma4", "lightpanda", "reports/report.html"); err != nil {
		t.Fatalf("NotifyRunSummary sendAll failed: %v", err)
	}
	if !strings.Contains(received[3].Text, "1/1 test(s) passed") {
		t.Fatalf("unexpected passed summary: %q", received[3].Text)
	}
	if err := n.NotifyRunSummary(context.Background(), []runner.Result{passRes}, false, "gemma4", "lightpanda", "reports/report.html"); err != nil {
		t.Fatalf("NotifyRunSummary failure-only failed: %v", err)
	}
	if len(received) != 4 {
		t.Fatalf("expected no notification when sendAll=false and all passed, got %d", len(received))
	}
}

func TestGoogleChatWebhookHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad token", http.StatusUnauthorized)
	}))
	defer srv.Close()

	n := NewGoogleChat(srv.URL, 5*time.Second)
	err := n.NotifyFailure(context.Background(), runner.Result{
		TestCase: testcase.TestCase{Name: "smoke"},
		Reason:   "boom",
	}, "gemma4", "lightpanda")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected HTTP 401 error, got %v", err)
	}
}
