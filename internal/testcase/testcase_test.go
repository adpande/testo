package testcase

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseFileWithFrontmatter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "login.md")
	content := `---
name: Valid Login
url: https://example.com/login
max_steps: 7
---
1. Sign in with valid credentials.
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	tc, err := ParseFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tc.ID != "login" || tc.Name != "Valid Login" || tc.URL != "https://example.com/login" || tc.MaxSteps != 7 {
		t.Fatalf("unexpected parsed test case: %+v", tc)
	}
	if tc.Body != "1. Sign in with valid credentials." {
		t.Fatalf("unexpected body: %q", tc.Body)
	}
}

func TestParseFileWithoutFrontmatter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "smoke.md")
	if err := os.WriteFile(path, []byte("Open home page and check heading."), 0o644); err != nil {
		t.Fatal(err)
	}
	tc, err := ParseFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tc.Name != "smoke" || tc.ID != "smoke" {
		t.Fatalf("expected fallback name smoke, got %+v", tc)
	}
}

func TestLoadDirGroupsAndFilter(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"root.md":                      "Root test.",
		"auth/login.md":                "Auth login.",
		"checkout/smoke.md":            "Checkout smoke.",
		"checkout/payments/card.md":    "Card payment.",
		"checkout/payments/smoke.md":   "Payment smoke.",
		".hidden/ignored.md":           "Should be skipped.",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cases, err := LoadDir(root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cases) != 5 {
		t.Fatalf("expected 5 cases (skipping .hidden), got %d: %+v", len(cases), cases)
	}

	if cases[0].Group != "" || cases[0].ID != "root" {
		t.Fatalf("expected root group first, got %+v", cases[0])
	}

	checkout := FilterByGroup(cases, "checkout")
	if len(checkout) != 3 {
		t.Fatalf("expected 3 cases in checkout (including nested subgroup), got %d", len(checkout))
	}

	payments := FilterByGroup(cases, "./checkout/payments/")
	if len(payments) != 2 {
		t.Fatalf("expected 2 cases in checkout/payments, got %d", len(payments))
	}

	ids := map[string]bool{}
	for _, tc := range cases {
		if ids[tc.ID] {
			t.Fatalf("duplicate test case ID detected: %s", tc.ID)
		}
		ids[tc.ID] = true
	}
}

func TestNumericOrderSorting(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"1_auth/10_logout.md":     "Logout.",
		"1_auth/2_profile.md":     "Profile.",
		"1_auth/1_login.md":       "Login.",
		"1_auth/cleanup.md":       "Unordered cleanup.",
		"2_checkout/1_cart.md":    "Cart.",
		"10_reports/1_export.md":  "Export.",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cases, err := LoadDir(root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expectedIDs := []string{
		"1_auth/1_login",
		"1_auth/2_profile",
		"1_auth/10_logout",
		"1_auth/cleanup",
		"2_checkout/1_cart",
		"10_reports/1_export",
	}
	if len(cases) != len(expectedIDs) {
		t.Fatalf("expected %d cases, got %d", len(expectedIDs), len(cases))
	}
	for i, want := range expectedIDs {
		if cases[i].ID != want {
			t.Fatalf("index %d: expected %s, got %s", i, want, cases[i].ID)
		}
	}
	if !cases[0].HasOrder || cases[0].Order != 1 || cases[0].Name != "login" {
		t.Fatalf("unexpected parsed prefix metadata: %+v", cases[0])
	}
	if cases[3].HasOrder {
		t.Fatalf("expected cleanup.md to have HasOrder=false, got %+v", cases[3])
	}
}

func TestGroupSessionConfigAndFrontmatterOverride(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"1_auth/group.yaml":      "shared_session: true\n",
		"1_auth/1_login.md":      "Login.",
		"1_auth/2_invalid.md":    "---\nsession: false\n---\nInvalid login.",
		"2_isolated/group.yaml":  "shared_session: false\nparallel: false\n",
		"2_isolated/1_home.md":   "Home.",
		"2_isolated/sub/2_sub.md": "Sub inherits parent group.yaml.",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cases, err := LoadDir(root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cases) != 4 {
		t.Fatalf("expected 4 test cases, got %d", len(cases))
	}

	byID := map[string]TestCase{}
	for _, tc := range cases {
		byID[tc.ID] = tc
	}
	if byID["1_auth/1_login"].GroupSharedSession == nil || !*byID["1_auth/1_login"].GroupSharedSession {
		t.Fatalf("expected 1_auth/1_login group shared_session=true")
	}
	if byID["1_auth/2_invalid"].Session == nil || *byID["1_auth/2_invalid"].Session {
		t.Fatalf("expected 1_auth/2_invalid frontmatter session=false")
	}
	if byID["2_isolated/1_home"].GroupSharedSession == nil || *byID["2_isolated/1_home"].GroupSharedSession {
		t.Fatalf("expected 2_isolated/1_home group shared_session=false")
	}
	if byID["2_isolated/sub/2_sub"].GroupSharedSession == nil || *byID["2_isolated/sub/2_sub"].GroupSharedSession {
		t.Fatalf("expected subgroup to inherit parent group.yaml shared_session=false")
	}
	if byID["2_isolated/sub/2_sub"].GroupParallel == nil || *byID["2_isolated/sub/2_sub"].GroupParallel {
		t.Fatalf("expected subgroup to inherit parent group.yaml parallel=false")
	}
}
