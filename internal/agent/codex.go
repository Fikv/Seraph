package agent

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type Codex struct{}

func (Codex) Name() string   { return "codex" }
func (Codex) Binary() string { return "codex" }

func (Codex) Args(s Spec) []string {
	prompt := s.Prompt
	if s.SystemPrompt != "" {
		prompt = s.SystemPrompt + "\n\n---\n\n" + prompt
	}
	var args []string
	if s.ResumeID != "" {
		args = []string{"exec", "resume", "--json", "--skip-git-repo-check", "--trust"}
	} else {
		args = []string{"exec", "--json", "--skip-git-repo-check", "--trust"}
		if s.Dir != "" {
			args = append(args, "--cd", s.Dir)
		}
	}
	if s.Model != "" {
		args = append(args, "--model", s.Model)
	}
	for _, d := range s.AddDirs {
		if s.ResumeID == "" {
			args = append(args, "--add-dir", d)
		}
	}
	if s.ResumeID != "" && len(s.AddDirs) > 0 {
		args = append(args, "-c", "sandbox_workspace_write.writable_roots="+tomlStringList(append([]string{s.Dir}, s.AddDirs...)))
	}
	switch s.Approval {
	case ApprovalYolo:
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	case ApprovalReadOnly, ApprovalAsk, ApprovalCheck:
		if s.ResumeID == "" {
			args = append(args, "--sandbox", "read-only")
		}
	default:
		if s.ResumeID == "" {
			args = append(args, "--sandbox", "workspace-write")
		}
	}
	args = append(args, codexMCP(s)...)
	if s.ResumeID != "" {
		return append(args, s.ResumeID, prompt)
	}
	return append(args, prompt)
}

func tomlStringList(xs []string) string {
	var parts []string
	seen := map[string]bool{}
	for _, x := range xs {
		if x == "" || seen[x] {
			continue
		}
		seen[x] = true
		parts = append(parts, strconv.Quote(x))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func codexMCP(s Spec) []string {
	var args []string
	add := func(name string, cmd []string) {
		if len(cmd) == 0 {
			return
		}
		args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.command=%s", name, strconv.Quote(cmd[0])))
		var quoted []string
		for _, a := range cmd[1:] {
			quoted = append(quoted, strconv.Quote(a))
		}
		args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.args=[%s]", name, strings.Join(quoted, ",")))
	}
	add("seraph_permit", s.Permit)
	add("seraph_team", s.Team)
	return args
}

type codexLine struct {
	Type     string          `json:"type"`
	ThreadID string          `json:"thread_id"`
	Message  string          `json:"message"`
	Item     json.RawMessage `json:"item"`
	Error    struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
	} `json:"usage"`
}

type codexItem struct {
	ID               string `json:"id"`
	Type             string `json:"type"`
	Text             string `json:"text"`
	Command          string `json:"command"`
	AggregatedOutput string `json:"aggregated_output"`
	Status           string `json:"status"`
	Server           string `json:"server"`
	Tool             string `json:"tool"`
	Query            string `json:"query"`
	Message          string `json:"message"`
	Changes          []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"changes"`
	Arguments map[string]any `json:"arguments"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (Codex) Parse(line []byte) []Event {
	var l codexLine
	if json.Unmarshal(line, &l) != nil {
		return nil
	}
	switch l.Type {
	case "thread.started":
		if l.ThreadID != "" {
			return []Event{{Kind: KindInit, SessionID: l.ThreadID}}
		}
	case "item.started":
		it := parseCodexItem(l.Item)
		if ev, ok := codexToolStart(it); ok {
			return []Event{ev}
		}
	case "item.completed":
		it := parseCodexItem(l.Item)
		switch it.Type {
		case "agent_message":
			if it.Text != "" {
				return []Event{{Kind: KindText, Text: it.Text}}
			}
		case "reasoning":
			if it.Text != "" {
				return []Event{{Kind: KindThinking, Text: it.Text}}
			}
		case "error":
			msg := firstNonEmpty(it.Message, it.Text)
			if msg != "" {
				return []Event{{Kind: KindError, Text: msg, IsError: true}}
			}
		default:
			if ev, ok := codexToolEnd(it); ok {
				return []Event{ev}
			}
		}
	case "turn.completed":
		return []Event{{Kind: KindResult}}
	case "turn.failed":
		msg := firstNonEmpty(l.Error.Message, l.Message, "codex turn failed")
		return []Event{{Kind: KindResult, Text: msg, IsError: true, Limited: IsLimitText(msg)}}
	case "error":
		msg := firstNonEmpty(l.Message, l.Error.Message)
		if msg == "" {
			return nil
		}
		return []Event{{Kind: KindError, Text: msg, IsError: true, Limited: IsLimitText(msg)}}
	}
	return nil
}

func parseCodexItem(raw json.RawMessage) codexItem {
	var it codexItem
	_ = json.Unmarshal(raw, &it)
	return it
}

func codexToolStart(it codexItem) (Event, bool) {
	switch it.Type {
	case "command_execution":
		return Event{Kind: KindToolStart, Tool: "Shell", Text: oneLine(it.Command, 120)}, true
	case "file_change":
		return Event{Kind: KindToolStart, Tool: "Edit", Text: codexChangeText(it)}, true
	case "mcp_tool_call":
		name := it.Tool
		if it.Server != "" {
			name = it.Server + " · " + it.Tool
		}
		return Event{Kind: KindToolStart, Tool: name, Text: summarize(it.Arguments)}, true
	case "web_search":
		return Event{Kind: KindToolStart, Tool: "WebSearch", Text: oneLine(it.Query, 120)}, true
	case "tool_call":
		return Event{Kind: KindToolStart, Tool: firstNonEmpty(it.Tool, "Tool")}, true
	}
	return Event{}, false
}

func codexToolEnd(it codexItem) (Event, bool) {
	switch it.Type {
	case "command_execution":
		ev := Event{Kind: KindToolEnd, Tool: "Shell"}
		if it.Status == "failed" || it.Status == "declined" {
			ev.IsError = true
			ev.Text = oneLine(firstNonEmpty(it.AggregatedOutput, it.Status), 160)
		}
		return ev, true
	case "file_change":
		ev := Event{Kind: KindToolEnd, Tool: "Edit", Text: codexChangeText(it)}
		if it.Status == "failed" {
			ev.IsError = true
		}
		return ev, true
	case "mcp_tool_call":
		name := it.Tool
		if it.Server != "" {
			name = it.Server + " · " + it.Tool
		}
		ev := Event{Kind: KindToolEnd, Tool: name}
		if it.Status == "failed" || it.Error != nil {
			ev.IsError = true
			if it.Error != nil {
				ev.Text = oneLine(it.Error.Message, 160)
			}
		}
		return ev, true
	case "web_search":
		return Event{Kind: KindToolEnd, Tool: "WebSearch"}, true
	case "tool_call":
		return Event{Kind: KindToolEnd, Tool: firstNonEmpty(it.Tool, "Tool")}, true
	}
	return Event{}, false
}

func codexChangeText(it codexItem) string {
	var paths []string
	for _, c := range it.Changes {
		if c.Path != "" {
			paths = append(paths, c.Path)
		}
	}
	return oneLine(strings.Join(paths, ", "), 120)
}
