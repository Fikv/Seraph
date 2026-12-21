package agent

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestClaudeParse(t *testing.T) {
	c := Claude{}
	cases := []struct {
		line string
		want []Event
	}{
		{`{"type":"system","subtype":"init","session_id":"s1","tools":[]}`, []Event{{Kind: KindInit, SessionID: "s1"}}},
		{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/x/a.txt"}}]}}`,
			[]Event{{Kind: KindToolStart, Tool: "Read", Text: "/x/a.txt"}}},
		{`{"type":"user","message":{"content":[{"tool_use_id":"t1","type":"tool_result","content":"boom","is_error":true}]}}`,
			[]Event{{Kind: KindToolEnd, IsError: true, Text: "boom"}}},
		{`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`, []Event{{Kind: KindText, Text: "hello"}}},
		{`{"type":"result","subtype":"success","is_error":false,"result":"hello","session_id":"s1","total_cost_usd":0.5}`,
			[]Event{{Kind: KindResult, Text: "hello", SessionID: "s1", Cost: 0.5}}},
		{`{"type":"rate_limit_event"}`, nil},
	}
	for _, tc := range cases {
		assertEvents(t, tc.line, c.Parse([]byte(tc.line)), tc.want)
	}
}

func TestCursorParse(t *testing.T) {
	c := Cursor{}
	cases := []struct {
		line string
		want []Event
	}{
		{`{"type":"system","subtype":"init","session_id":"c1","model":"Auto"}`, []Event{{Kind: KindInit, SessionID: "c1"}}},
		{`{"type":"thinking","subtype":"delta","text":"hmm","session_id":"c1"}`, []Event{{Kind: KindThinking, Text: "hmm", Delta: true}}},
		{`{"type":"tool_call","subtype":"started","tool_call":{"readToolCall":{"args":{"path":"/x/a.txt"}},"toolCallId":"1"}}`,
			[]Event{{Kind: KindToolStart, Tool: "Read", Text: "/x/a.txt"}}},
		{`{"type":"tool_call","subtype":"completed","tool_call":{"readToolCall":{"args":{"path":"/x"},"result":{"success":{"content":"hi"}}}}}`,
			[]Event{{Kind: KindToolEnd, Tool: "Read"}}},
		{`{"type":"tool_call","subtype":"completed","tool_call":{"shellToolCall":{"args":{"command":"ls"},"result":{"rejected":{}}}}}`,
			[]Event{{Kind: KindToolEnd, Tool: "Shell", IsError: true, Text: "rejected: {}"}}},
		{`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"hello"}]},"session_id":"c1"}`,
			[]Event{{Kind: KindText, Text: "hello"}}},
		{`{"type":"result","subtype":"success","is_error":false,"result":"hello","session_id":"c1"}`,
			[]Event{{Kind: KindResult, Text: "hello", SessionID: "c1"}}},
	}
	for _, tc := range cases {
		assertEvents(t, tc.line, c.Parse([]byte(tc.line)), tc.want)
	}
}

func TestCursorTeamMCPPrepare(t *testing.T) {
	dir := t.TempDir()
	cleanup := prepareRun(Cursor{}, Spec{Dir: dir, Team: []string{"/bin/seraph", "team", "abc"}})
	data, err := os.ReadFile(dir + "/.cursor/mcp.json")
	if err != nil || !strings.Contains(string(data), "seraph_team") || !strings.Contains(string(data), "abc") {
		t.Fatalf("mcp.json = %s err=%v", data, err)
	}
	cleanup()
	if _, err := os.Stat(dir + "/.cursor/mcp.json"); !os.IsNotExist(err) {
		t.Fatal("temporary cursor mcp.json should be removed")
	}
}

func TestCodexParse(t *testing.T) {
	c := Codex{}
	cases := []struct {
		line string
		want []Event
	}{
		{`{"type":"thread.started","thread_id":"t1"}`, []Event{{Kind: KindInit, SessionID: "t1"}}},
		{`{"type":"item.started","item":{"id":"i1","type":"command_execution","command":"ls","status":"in_progress"}}`,
			[]Event{{Kind: KindToolStart, Tool: "Shell", Text: "ls"}}},
		{`{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"ls","aggregated_output":"boom","status":"failed"}}`,
			[]Event{{Kind: KindToolEnd, Tool: "Shell", IsError: true, Text: "boom"}}},
		{`{"type":"item.completed","item":{"id":"i2","type":"agent_message","text":"hello"}}`, []Event{{Kind: KindText, Text: "hello"}}},
		{`{"type":"item.completed","item":{"id":"i3","type":"reasoning","text":"hmm"}}`, []Event{{Kind: KindThinking, Text: "hmm"}}},
		{`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":2}}`, []Event{{Kind: KindResult}}},
		{`{"type":"turn.failed","error":{"message":"usage limit reached"}}`, []Event{{Kind: KindResult, Text: "usage limit reached", IsError: true, Limited: true}}},
	}
	for _, tc := range cases {
		assertEvents(t, tc.line, c.Parse([]byte(tc.line)), tc.want)
	}
}

func TestArgsEndWithPrompt(t *testing.T) {
	for _, d := range []Driver{Claude{}, Cursor{}} {
		args := d.Args(Spec{Prompt: "-do it", Approval: ApprovalYolo, ResumeID: "r1", AddDirs: []string{"/notes"}})
		if !strings.Contains(strings.Join(args, " "), "--add-dir /notes") {
			t.Errorf("%s: missing --add-dir, got %v", d.Name(), args)
		}
		if n := len(args); n < 2 || args[n-2] != "--" || args[n-1] != "-do it" {
			t.Errorf("%s: prompt must follow --, got %v", d.Name(), args)
		}
	}
	args := Codex{}.Args(Spec{Prompt: "-do it", Approval: ApprovalYolo, Dir: "/repo", AddDirs: []string{"/notes"}, Team: []string{"seraph", "team", "abc"}})
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--add-dir /notes") || !strings.Contains(joined, "--cd /repo") {
		t.Errorf("codex: missing dir flags, got %v", args)
	}
	if !strings.Contains(joined, `mcp_servers.seraph_team.command="seraph"`) {
		t.Errorf("codex: missing team mcp, got %v", args)
	}
	if n := len(args); n < 1 || args[n-1] != "-do it" {
		t.Errorf("codex: prompt must be last, got %v", args)
	}
	resume := Codex{}.Args(Spec{Prompt: "again", ResumeID: "t1", Approval: ApprovalSafe, Model: "gpt-6.3-astra"})
	joinedResume := strings.Join(resume, " ")
	if resume[0] != "exec" || !strings.Contains(joinedResume, " resume t1 again") || resume[len(resume)-2] != "t1" || resume[len(resume)-1] != "again" {
		t.Errorf("codex resume args = %v", resume)
	}
	if !strings.Contains(joinedResume, "--sandbox workspace-write") || strings.Contains(joinedResume, "resume --sandbox") {
		t.Errorf("codex resume must set sandbox on exec before resume, got %v", resume)
	}
	ask := strings.Join(Codex{}.Args(Spec{Prompt: "why", ResumeID: "t1", Approval: ApprovalAsk, Dir: "/repo"}), " ")
	if !strings.Contains(ask, "--sandbox read-only") || !strings.Contains(ask, " resume t1 why") || strings.Contains(ask, "--trust") {
		t.Errorf("codex ask resume must stay read-only, got %s", ask)
	}
	check := strings.Join(Codex{}.Args(Spec{Prompt: "check", Approval: ApprovalCheck}), " ")
	if !strings.Contains(check, "--sandbox workspace-write") {
		t.Errorf("codex check must allow test commands, got %s", check)
	}
}

func assertEvents(t *testing.T, line string, got, want []Event) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s\n got %d events %+v, want %d", line, len(got), got, len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("%s\n event %d: got %+v, want %+v", line, i, got[i], want[i])
		}
	}
}

func TestRateLimitAndModels(t *testing.T) {
	line := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1795297200,"rateLimitType":"five_hour","unifiedWindows":{"seven_day":{"utilization":0.02,"resetsAt":1795597200,"status":"allowed"},"five_hour":{"utilization":0.41,"resetsAt":1795297200,"status":"allowed"}}}}`
	evs := Claude{}.Parse([]byte(line))
	if len(evs) != 1 || evs[0].Kind != KindLimits || len(evs[0].Limits) != 2 {
		t.Fatalf("events = %+v", evs)
	}
	if evs[0].Limits[0].Window != "five_hour" || evs[0].Limits[0].Utilization != 0.41 || evs[0].Limits[1].Window != "seven_day" {
		t.Fatalf("limits = %+v", evs[0].Limits)
	}
	out := "Available models\n\nauto - Auto (default)\ngpt-5.3-codex - Codex 5.3\nclaude-opus-5-5-high - Claude Opus 5.5 1M High\ngrok-4.7-low-fast - Grok 4.7  Low Fast​​\nmuse-spark-1.3 - Muse Spark 1.3\nglm-5.2 - GLM 5.2\nweird-model - Weird\n"
	if got := CodexModels(); len(got) == 0 || got[0].Agent != "codex" || got[0].Provider != "OpenAI" {
		t.Fatalf("codex models = %+v", got)
	}
	ms := ParseCursorModels(out)
	want := map[string]string{"auto": "Cursor", "gpt-5.3-codex": "OpenAI", "claude-opus-5-5-high": "Anthropic", "grok-4.7-low-fast": "xAI", "muse-spark-1.3": "Meta", "glm-5.2": "Z.ai", "weird-model": "unknown"}
	if len(ms) != len(want) || ms[0].ID != "auto" {
		t.Fatalf("models = %+v", ms)
	}
	for _, m := range ms {
		if want[m.ID] != m.Provider {
			t.Errorf("%s provider = %s, want %s", m.ID, m.Provider, want[m.ID])
		}
		if m.ID == "grok-4.7-low-fast" && m.Name != "Grok 4.7 Low Fast" {
			t.Errorf("name not cleaned: %q", m.Name)
		}
	}
	if WindowLabel("five_hour") != "5h" || WindowLabel("seven_day_opus") != "7d opus" || WindowLabel("auto") != "auto" || WindowLabel("api") != "api" || WindowLabel("included") != "plan" || WindowLabel("monthly") != "mo" {
		t.Fatal("window labels")
	}
}

func TestConfirmModeWiresPermitTool(t *testing.T) {
	args := Claude{}.Args(Spec{Prompt: "p", Approval: ApprovalConfirm, Permit: []string{"/bin/seraph", "permit", "abc"}})
	joined := strings.Join(args, " ")
	for _, want := range []string{"--permission-prompt-tool " + PermitTool, `"command":"/bin/seraph"`, `"args":["permit","abc"]`, "acceptEdits", "Bash(go test:*)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args lack %q: %s", want, joined)
		}
	}
	if args[len(args)-1] != "p" || args[len(args)-2] != "--" {
		t.Fatal("prompt must stay last")
	}
	if strings.Contains(strings.Join(Cursor{}.Args(Spec{Prompt: "p", Approval: ApprovalConfirm}), " "), "--force") {
		t.Fatal("cursor confirm must not force")
	}
}

func TestTrustedMCPTools(t *testing.T) {
	for _, a := range []Approval{ApprovalSafe, ApprovalTest, ApprovalConfirm} {
		joined := strings.Join(Claude{}.Args(Spec{Prompt: "p", Approval: a, AllowTools: []string{"mcp__penpot"}}), " ")
		if !strings.Contains(joined, "mcp__penpot") {
			t.Errorf("%s must allow trusted MCP servers: %s", a, joined)
		}
	}
	for _, a := range []Approval{ApprovalCheck, ApprovalAsk} {
		if strings.Contains(strings.Join(Claude{}.Args(Spec{Prompt: "p", Approval: a, AllowTools: []string{"mcp__penpot"}}), " "), "mcp__penpot") {
			t.Errorf("%s is read-only and must not get MCP write tools", a)
		}
	}
}

func TestTeamMCPConfig(t *testing.T) {
	args := Claude{}.Args(Spec{Prompt: "p", Approval: ApprovalReadOnly, Team: []string{"/bin/seraph", "team", "s1"}, AllowTools: []string{"mcp__seraph_team"}})
	joined := strings.Join(args, " ")
	for _, want := range []string{`"seraph_team":{"args":["team","s1"],"command":"/bin/seraph"}`, "Read,Grep,Glob,mcp__seraph_team"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args lack %q: %s", want, joined)
		}
	}
	both := strings.Join(Claude{}.Args(Spec{Prompt: "p", Approval: ApprovalConfirm, Permit: []string{"/s", "permit", "x"}, Team: []string{"/s", "team", "x"}}), " ")
	if strings.Count(both, "--mcp-config") != 1 || !strings.Contains(both, "seraph_permit") || !strings.Contains(both, "seraph_team") {
		t.Fatalf("permit and team servers share one --mcp-config: %s", both)
	}
}

func TestLimitDetection(t *testing.T) {
	for _, s := range []string{
		"You've hit your 5-hour limit · resets 6:10am (Europe/Warsaw)",
		"Claude AI usage limit reached|1795918950",
		"You're out of usage credits. Switch to another model",
		"API Error: 429 Too Many Requests",
		"You've hit your usage limit for this billing cycle",
		"RESOURCE_EXHAUSTED: quota exceeded",
	} {
		if !IsLimitText(s) {
			t.Errorf("not detected: %q", s)
		}
	}
	for _, s := range []string{"", "build failed: exit status 1", "the timeout limit for the server was fine"} {
		if IsLimitText(s) {
			t.Errorf("false positive: %q", s)
		}
	}
	warsaw, _ := time.LoadLocation("Europe/Warsaw")
	now := time.Date(2026, 11, 29, 2, 22, 0, 0, warsaw)
	got := ResetFromText("You've hit your 5-hour limit · resets 6:10am (Europe/Warsaw)", now)
	if !got.Equal(time.Date(2026, 11, 29, 6, 10, 0, 0, warsaw)) {
		t.Fatalf("reset = %v", got)
	}
	if got := ResetFromText("resets 1am", now); !got.Equal(time.Date(2026, 11, 30, 1, 0, 0, 0, warsaw)) {
		t.Fatalf("reset next day = %v", got)
	}
	if got := ResetFromText("try again in 15 minutes", now); !got.Equal(now.Add(15 * time.Minute)) {
		t.Fatalf("retry in = %v", got)
	}
	evs := Claude{}.Parse([]byte(`{"type":"result","is_error":true,"result":"You've hit your 5-hour limit · resets 6:10am"}`))
	if len(evs) != 1 || !evs[0].Limited {
		t.Fatalf("result not flagged: %+v", evs)
	}
	evs = Claude{}.Parse([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"seven_day","resetsAt":1795918950}}`))
	if len(evs) != 1 || evs[0].Limits[0].Status != "rejected" || evs[0].Limits[0].Window != "seven_day" {
		t.Fatalf("rejected window: %+v", evs)
	}
}

type oomDriver struct{}

func (oomDriver) Name() string   { return "oom" }
func (oomDriver) Binary() string { return "sh" }
func (oomDriver) Args(Spec) []string {
	return []string{"-c", `sleep 0.3; echo "{\"adj\":$(cat /proc/self/oom_score_adj),\"sid\":$(cut -d' ' -f6 /proc/self/stat),\"pid\":$$}"`}
}
func (oomDriver) Parse(line []byte) []Event { return []Event{{Kind: KindText, Text: string(line)}} }

func TestAgentProcessIsolated(t *testing.T) {
	if _, _, ok := MemAvailableMB(); !ok {
		t.Skip("no /proc")
	}
	var got string
	if err := Run(context.Background(), oomDriver{}, Spec{Dir: t.TempDir()}, func(ev Event) { got = ev.Text }); err != nil {
		t.Fatal(err)
	}
	var v struct{ Adj, Sid, Pid int }
	if err := json.Unmarshal([]byte(got), &v); err != nil {
		t.Fatalf("%q: %v", got, err)
	}
	if v.Adj != OOMScore || v.Sid != v.Pid {
		t.Fatalf("agent must be its own session leader with a high OOM score: %+v", v)
	}
}
