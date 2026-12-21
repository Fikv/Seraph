package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseUsagePayloads(t *testing.T) {
	claude, err := parseClaudeUsage([]byte(`{"five_hour":{"utilization":62.5,"resets_at":"2026-12-21T18:00:00Z"},"seven_day":{"utilization":31,"resets_at":"2026-12-23T09:00:00Z"},"seven_day_opus":null}`))
	if err != nil || len(claude) != 2 || claude[0].Window != "five_hour" || claude[0].Utilization != 0.625 || claude[1].Utilization != 0.31 {
		t.Fatalf("claude = %+v err=%v", claude, err)
	}
	text, err := parseClaudeUsageText("Current session: 100% used\nCurrent week (all models): 31% used")
	if err != nil || len(text) != 2 || text[0].Utilization != 1 || text[1].Utilization != 0.31 {
		t.Fatalf("claude text = %+v err=%v", text, err)
	}
	cursor, err := parseCursorPeriod([]byte(`{"billingCycleEnd":"1800471114000","planUsage":{"autoPercentUsed":23.59,"apiPercentUsed":0,"totalPercentUsed":12.8}}`))
	if err != nil || len(cursor) != 2 || cursor[0].Window != "auto" || cursor[0].Utilization < 0.23 || cursor[0].ResetsAt.IsZero() {
		t.Fatalf("cursor = %+v err=%v", cursor, err)
	}
	codex, err := parseCodexUsage([]byte(`{"rate_limit":{"primary_window":{"used_percent":9,"limit_window_seconds":18000,"reset_at":1797887920},"secondary_window":{"used_percent":24,"limit_window_seconds":604800,"reset_at":1798474720}}}`))
	if err != nil || len(codex) != 2 || codex[0].Window != "five_hour" || codex[1].Window != "seven_day" || codex[0].Utilization != 0.09 {
		t.Fatalf("codex = %+v err=%v", codex, err)
	}
	weekly, err := parseCodexUsage([]byte(`{"rate_limit":{"primary_window":{"used_percent":40,"limit_window_seconds":604800,"reset_at":1798474720},"secondary_window":null}}`))
	if err != nil || len(weekly) != 1 || weekly[0].Window != "seven_day" {
		t.Fatalf("codex weekly = %+v err=%v", weekly, err)
	}
}

func TestFetchLimitsFromLocalAuth(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))

	claudeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer claude-token" {
			http.Error(w, "no", 401)
			return
		}
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":10,"resets_at":"2026-12-21T18:00:00Z"},"seven_day":{"utilization":20,"resets_at":"2026-12-23T09:00:00Z"}}`))
	}))
	defer claudeSrv.Close()
	cursorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "https://cursor.com" || r.Header.Get("Cookie") == "" {
			http.Error(w, "no", 403)
			return
		}
		_, _ = w.Write([]byte(`{"billingCycleEnd":"1800471114000","planUsage":{"autoPercentUsed":40,"apiPercentUsed":5}}`))
	}))
	defer cursorSrv.Close()
	codexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer codex-token" || r.Header.Get("ChatGPT-Account-Id") != "acct" {
			http.Error(w, "no", 401)
			return
		}
		_, _ = w.Write([]byte(`{"rate_limit":{"primary_window":{"used_percent":7,"limit_window_seconds":18000,"reset_at":1797887920},"secondary_window":{"used_percent":11,"limit_window_seconds":604800,"reset_at":1798474720}}}`))
	}))
	defer codexSrv.Close()

	oldClaude, oldCursor, oldCodex := claudeUsageURL, cursorPeriodURL, codexUsageURL
	claudeUsageURL, cursorPeriodURL, codexUsageURL = claudeSrv.URL, cursorSrv.URL, codexSrv.URL
	defer func() { claudeUsageURL, cursorPeriodURL, codexUsageURL = oldClaude, oldCursor, oldCodex }()

	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"claude-token"}}`), 0o600)
	_ = os.MkdirAll(filepath.Join(home, ".config", "cursor"), 0o755)
	payload, _ := json.Marshal(map[string]string{"sub": "user_1"})
	jwt := "x." + base64.RawURLEncoding.EncodeToString(payload) + ".y"
	_ = os.WriteFile(filepath.Join(home, ".config", "cursor", "auth.json"), []byte(`{"accessToken":"`+jwt+`"}`), 0o600)
	_ = os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte(`{"tokens":{"access_token":"codex-token","account_id":"acct"}}`), 0o600)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, name := range []string{"claude", "cursor", "codex"} {
		got, err := FetchLimits(ctx, name)
		if err != nil || got.Agent != name || len(got.Windows) == 0 {
			t.Fatalf("%s limits = %+v err=%v", name, got, err)
		}
	}
}
