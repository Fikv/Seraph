package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	claudeUsageURL   = "https://api.anthropic.com/api/oauth/usage"
	cursorPeriodURL  = "https://cursor.com/api/dashboard/get-current-period-usage"
	cursorSummaryURL = "https://cursor.com/api/usage-summary"
	codexUsageURL    = "https://chatgpt.com/backend-api/wham/usage"
	usageClient      = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
)

func FetchLimits(ctx context.Context, agentName string) (Limits, error) {
	var (
		ls  []Limit
		err error
	)
	switch agentName {
	case "claude":
		ls, err = fetchClaudeLimits(ctx)
	case "cursor":
		ls, err = fetchCursorLimits(ctx)
	case "codex":
		ls, err = fetchCodexLimits(ctx)
	default:
		return Limits{}, fmt.Errorf("unknown agent %q", agentName)
	}
	if err != nil {
		return Limits{}, err
	}
	if len(ls) == 0 {
		return Limits{}, fmt.Errorf("%s: no usage windows", agentName)
	}
	SortLimits(ls)
	return Limits{Agent: agentName, Windows: ls, Captured: time.Now()}, nil
}

func fetchClaudeLimits(ctx context.Context) ([]Limit, error) {
	tok, err := claudeAccessToken()
	if err == nil && tok != "" {
		ls, apiErr := claudeUsageAPI(ctx, tok)
		if apiErr == nil {
			return ls, nil
		}
		err = apiErr
	}
	ls, cliErr := claudeUsageCLI(ctx)
	if cliErr == nil {
		return ls, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, cliErr
}

func claudeAccessToken() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude", ".credentials.json"))
	if err != nil {
		return "", err
	}
	var cred struct {
		ClaudeAiOauth struct {
			AccessToken string `json:"accessToken"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(data, &cred) != nil || cred.ClaudeAiOauth.AccessToken == "" {
		return "", fmt.Errorf("claude credentials missing")
	}
	return cred.ClaudeAiOauth.AccessToken, nil
}

func claudeUsageAPI(ctx context.Context, tok string) ([]Limit, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, claudeUsageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("User-Agent", "claude-code/2.1.337")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	body, err := usageDo(req)
	if err != nil {
		return nil, err
	}
	return parseClaudeUsage(body)
}

func parseClaudeUsage(body []byte) ([]Limit, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	var out []Limit
	add := func(window string, blob json.RawMessage) {
		if len(blob) == 0 || string(blob) == "null" {
			return
		}
		var w struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    string   `json:"resets_at"`
		}
		if json.Unmarshal(blob, &w) != nil || w.Utilization == nil {
			return
		}
		out = append(out, Limit{Window: window, Utilization: pct100(*w.Utilization), ResetsAt: parseReset(w.ResetsAt)})
	}
	add("five_hour", raw["five_hour"])
	add("seven_day", raw["seven_day"])
	for k, v := range raw {
		if strings.HasPrefix(k, "seven_day_") || strings.HasPrefix(k, "five_hour_") {
			add(k, v)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("claude usage: no windows")
	}
	return out, nil
}

var (
	claudeSessionRe = regexp.MustCompile(`(?i)current session:\s*([0-9.]+)\s*%`)
	claudeWeekRe    = regexp.MustCompile(`(?i)current week[^:]*:\s*([0-9.]+)\s*%`)
)

func claudeUsageCLI(ctx context.Context) ([]Limit, error) {
	bin, err := Locate(Claude{})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "-p", "/usage", "--output-format", "json")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var wrap struct {
		Result string `json:"result"`
	}
	text := string(out)
	if json.Unmarshal(out, &wrap) == nil && wrap.Result != "" {
		text = wrap.Result
	}
	return parseClaudeUsageText(text)
}

func parseClaudeUsageText(text string) ([]Limit, error) {
	var out []Limit
	if m := claudeSessionRe.FindStringSubmatch(text); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			out = append(out, Limit{Window: "five_hour", Utilization: pct100(v)})
		}
	}
	if m := claudeWeekRe.FindStringSubmatch(text); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			out = append(out, Limit{Window: "seven_day", Utilization: pct100(v)})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("claude usage text: no windows")
	}
	return out, nil
}

func fetchCursorLimits(ctx context.Context) ([]Limit, error) {
	tok, err := cursorAccessToken()
	if err != nil {
		return nil, err
	}
	sub := jwtClaim(tok, "sub")
	if sub == "" {
		return nil, fmt.Errorf("cursor token has no sub")
	}
	cookie := "WorkosCursorSessionToken=" + sub + "::" + tok
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cursorPeriodURL, strings.NewReader("{}"))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Origin", "https://cursor.com")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	body, err := usageDo(req)
	if err == nil {
		if ls, perr := parseCursorPeriod(body); perr == nil {
			return ls, nil
		}
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, cursorSummaryURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Accept", "application/json")
	body, err = usageDo(req)
	if err != nil {
		return nil, err
	}
	return parseCursorSummary(body)
}

func cursorAccessToken() (string, error) {
	var paths []string
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		paths = append(paths, filepath.Join(xdg, "cursor", "auth.json"))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	paths = append(paths, filepath.Join(home, ".config", "cursor", "auth.json"), filepath.Join(home, ".cursor", "auth.json"))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cred struct {
			AccessToken string `json:"accessToken"`
		}
		if json.Unmarshal(data, &cred) == nil && cred.AccessToken != "" {
			return cred.AccessToken, nil
		}
	}
	return "", fmt.Errorf("cursor credentials missing")
}

func parseCursorPeriod(body []byte) ([]Limit, error) {
	var d struct {
		BillingCycleEnd any `json:"billingCycleEnd"`
		PlanUsage       struct {
			AutoPercentUsed  *float64 `json:"autoPercentUsed"`
			APIPercentUsed   *float64 `json:"apiPercentUsed"`
			TotalPercentUsed *float64 `json:"totalPercentUsed"`
		} `json:"planUsage"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, err
	}
	reset := parseAnyReset(d.BillingCycleEnd)
	var out []Limit
	if d.PlanUsage.AutoPercentUsed != nil {
		out = append(out, Limit{Window: "auto", Utilization: pct100(*d.PlanUsage.AutoPercentUsed), ResetsAt: reset})
	}
	if d.PlanUsage.APIPercentUsed != nil {
		out = append(out, Limit{Window: "api", Utilization: pct100(*d.PlanUsage.APIPercentUsed), ResetsAt: reset})
	}
	if len(out) == 0 && d.PlanUsage.TotalPercentUsed != nil {
		out = append(out, Limit{Window: "included", Utilization: pct100(*d.PlanUsage.TotalPercentUsed), ResetsAt: reset})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("cursor period: no windows")
	}
	return out, nil
}

func parseCursorSummary(body []byte) ([]Limit, error) {
	var d struct {
		BillingCycleEnd any  `json:"billingCycleEnd"`
		IsUnlimited     bool `json:"isUnlimited"`
		IndividualUsage struct {
			Plan struct {
				AutoPercentUsed  *float64 `json:"autoPercentUsed"`
				APIPercentUsed   *float64 `json:"apiPercentUsed"`
				TotalPercentUsed *float64 `json:"totalPercentUsed"`
			} `json:"plan"`
		} `json:"individualUsage"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, err
	}
	if d.IsUnlimited {
		return []Limit{{Window: "included", Utilization: 0}}, nil
	}
	return parseCursorPeriod(mustJSON(map[string]any{
		"billingCycleEnd": d.BillingCycleEnd,
		"planUsage":       d.IndividualUsage.Plan,
	}))
}

func fetchCodexLimits(ctx context.Context) ([]Limit, error) {
	tok, account, err := codexAuth()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, codexUsageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if account != "" {
		req.Header.Set("ChatGPT-Account-Id", account)
	}
	req.Header.Set("User-Agent", "codex-cli")
	req.Header.Set("Accept", "application/json")
	body, err := usageDo(req)
	if err != nil {
		return nil, err
	}
	return parseCodexUsage(body)
}

func codexAuth() (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	dir := os.Getenv("CODEX_HOME")
	if dir == "" {
		dir = filepath.Join(home, ".codex")
	}
	data, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		return "", "", err
	}
	var cred struct {
		AccessToken string `json:"access_token"`
		Tokens      struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		} `json:"tokens"`
	}
	if json.Unmarshal(data, &cred) != nil {
		return "", "", fmt.Errorf("codex credentials unreadable")
	}
	tok := firstNonEmpty(cred.Tokens.AccessToken, cred.AccessToken)
	if tok == "" {
		return "", "", fmt.Errorf("codex credentials missing")
	}
	return tok, cred.Tokens.AccountID, nil
}

func parseCodexUsage(body []byte) ([]Limit, error) {
	var d struct {
		RateLimit struct {
			Primary   *codexWindow `json:"primary_window"`
			Secondary *codexWindow `json:"secondary_window"`
		} `json:"rate_limit"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, err
	}
	var out []Limit
	for _, w := range []*codexWindow{d.RateLimit.Primary, d.RateLimit.Secondary} {
		if w == nil || w.UsedPercent == nil {
			continue
		}
		out = append(out, Limit{Window: codexWindowName(w.LimitWindowSeconds), Utilization: pct100(*w.UsedPercent), ResetsAt: unixTime(w.ResetAt)})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("codex usage: no windows")
	}
	return out, nil
}

type codexWindow struct {
	UsedPercent        *float64 `json:"used_percent"`
	LimitWindowSeconds int64    `json:"limit_window_seconds"`
	ResetAt            int64    `json:"reset_at"`
}

func codexWindowName(sec int64) string {
	switch sec {
	case 18000:
		return "five_hour"
	case 604800:
		return "seven_day"
	case 2592000, 2678400:
		return "monthly"
	}
	if sec > 0 && sec%(24*3600) == 0 {
		return fmt.Sprintf("%dd", sec/(24*3600))
	}
	if sec > 0 && sec%3600 == 0 {
		return fmt.Sprintf("%dh", sec/3600)
	}
	return "window"
}

func usageDo(req *http.Request) ([]byte, error) {
	res, err := usageClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("%s: HTTP %d", req.URL.Host, res.StatusCode)
	}
	return body, nil
}

func jwtClaim(tok, key string) string {
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		raw, err = base64.URLEncoding.DecodeString(parts[1] + strings.Repeat("=", (4-len(parts[1])%4)%4))
		if err != nil {
			return ""
		}
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	s, _ := claims[key].(string)
	return s
}

func pct100(v float64) float64 {
	v = v / 100
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func parseReset(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}

func parseAnyReset(v any) time.Time {
	switch x := v.(type) {
	case string:
		if t := parseReset(x); !t.IsZero() {
			return t
		}
		if n, err := strconv.ParseInt(x, 10, 64); err == nil {
			return epochTime(n)
		}
	case float64:
		return epochTime(int64(x))
	case json.Number:
		n, _ := x.Int64()
		return epochTime(n)
	}
	return time.Time{}
}

func epochTime(n int64) time.Time {
	if n <= 0 {
		return time.Time{}
	}
	if n > 1e12 {
		return time.UnixMilli(n)
	}
	return time.Unix(n, 0)
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
