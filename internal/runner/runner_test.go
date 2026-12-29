package runner

import (
	"testing"

	"testo/internal/config"
	"testo/internal/testcase"
)

func TestShouldShareSessionPrecedence(t *testing.T) {
	tr := true
	fa := false

	cfgDefault := config.Default()
	r := New(cfgDefault, nil, nil)

	// Global default is true.
	if !r.ShouldShareSession(testcase.TestCase{Name: "a"}) {
		t.Fatalf("expected default true")
	}
	// Group disables, test inherits -> false.
	if r.ShouldShareSession(testcase.TestCase{Name: "b", GroupSharedSession: &fa}) {
		t.Fatalf("expected group false")
	}
	// Group disables, test explicitly enables -> true.
	if !r.ShouldShareSession(testcase.TestCase{Name: "c", GroupSharedSession: &fa, Session: &tr}) {
		t.Fatalf("expected test override true")
	}
	// Group enables, test explicitly disables -> false.
	if r.ShouldShareSession(testcase.TestCase{Name: "d", GroupSharedSession: &tr, Session: &fa}) {
		t.Fatalf("expected test override false")
	}

	// Global false.
	cfgOff := config.Default()
	cfgOff.Runner.SharedGroupSession = &fa
	rOff := New(cfgOff, nil, nil)
	if rOff.ShouldShareSession(testcase.TestCase{Name: "e"}) {
		t.Fatalf("expected global false")
	}
	if !rOff.ShouldShareSession(testcase.TestCase{Name: "f", GroupSharedSession: &tr}) {
		t.Fatalf("expected group override true")
	}
}

func TestPlanExecutionGroupsAndIsolation(t *testing.T) {
	fa := false
	cfg := config.Default()
	r := New(cfg, nil, nil)

	cases := []testcase.TestCase{
		{ID: "1_auth/1_login", Group: "1_auth", Name: "login"},
		{ID: "1_auth/2_profile", Group: "1_auth", Name: "profile"},
		{ID: "1_auth/3_invalid", Group: "1_auth", Name: "invalid", Session: &fa, Parallel: &fa},
		{ID: "2_shop/1_cart", Group: "2_shop", Name: "cart"},
		{ID: "3_pub/1_home", Group: "3_pub", Name: "home", GroupSharedSession: &fa},
		{ID: "3_pub/2_docs", Group: "3_pub", Name: "docs", GroupSharedSession: &fa},
	}

	units := r.PlanExecution(cases)
	// Expected units:
	// 0: 1_auth shared [login, profile] (parallel: true)
	// 1: 1_auth/3_invalid isolated (parallel: false)
	// 2: 2_shop shared [cart] (parallel: true)
	// 3: 3_pub/1_home isolated (parallel: true)
	// 4: 3_pub/2_docs isolated (parallel: true)
	if len(units) != 5 {
		t.Fatalf("expected 5 execution units, got %d: %+v", len(units), units)
	}
	if !units[0].Shared || !units[0].Parallel || len(units[0].Cases) != 2 || units[0].Cases[0].ID != "1_auth/1_login" || units[0].Cases[1].ID != "1_auth/2_profile" {
		t.Fatalf("unexpected shared unit for 1_auth: %+v", units[0])
	}
	if units[1].Shared || units[1].Parallel || units[1].Cases[0].ID != "1_auth/3_invalid" {
		t.Fatalf("expected isolated serial unit for 1_auth/3_invalid, got %+v", units[1])
	}
	if !units[2].Shared || !units[2].Parallel || len(units[2].Cases) != 1 || units[2].Cases[0].ID != "2_shop/1_cart" {
		t.Fatalf("unexpected shared unit for 2_shop: %+v", units[2])
	}
	if units[3].Shared || !units[3].Parallel || units[4].Shared || !units[4].Parallel {
		t.Fatalf("expected 3_pub tests to run as parallel isolated units")
	}

	// If one test in a shared group disables parallel, the entire group unit becomes serial.
	casesSerialGroup := []testcase.TestCase{
		{ID: "4_billing/1_open", Group: "4_billing", Name: "open"},
		{ID: "4_billing/2_pay", Group: "4_billing", Name: "pay", Parallel: &fa},
	}
	serialUnits := r.PlanExecution(casesSerialGroup)
	if len(serialUnits) != 1 || serialUnits[0].Parallel {
		t.Fatalf("expected shared group unit to become serial when a member sets parallel=false: %+v", serialUnits)
	}
}

func TestResolveURLAndTemplateVars(t *testing.T) {
	cfg := config.Default()
	cfg.Runner.BaseURL = "https://staging.example.com/"
	t.Setenv("TESTO_QA_EMAIL", "qa@staging.example.com")

	r := New(cfg, nil, nil)

	if got := r.resolveURL("/login"); got != "https://staging.example.com/login" {
		t.Fatalf("expected joined relative URL, got %q", got)
	}
	if got := r.resolveURL("{{base_url}}/dashboard"); got != "https://staging.example.com/dashboard" {
		t.Fatalf("expected expanded base_url, got %q", got)
	}
	body := r.applyTemplateVars("Login as {{env.TESTO_QA_EMAIL}} at {{base_url}}/login")
	want := "Login as qa@staging.example.com at https://staging.example.com/login"
	if body != want {
		t.Fatalf("expected %q, got %q", want, body)
	}
}
