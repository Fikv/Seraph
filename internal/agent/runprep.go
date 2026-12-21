package agent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func prepareRun(d Driver, spec Spec) func() {
	if d.Name() != "cursor" || spec.Dir == "" {
		return func() {}
	}
	if len(spec.Team) == 0 && len(spec.Permit) == 0 {
		return func() {}
	}
	path := filepath.Join(spec.Dir, ".cursor", "mcp.json")
	prev, err := os.ReadFile(path)
	existed := err == nil
	cfg := map[string]any{}
	if existed {
		_ = json.Unmarshal(prev, &cfg)
	}
	servers, _ := cfg["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	put := func(name string, cmd []string) {
		if len(cmd) == 0 {
			return
		}
		servers[name] = map[string]any{"command": cmd[0], "args": cmd[1:]}
	}
	put("seraph_permit", spec.Permit)
	put("seraph_team", spec.Team)
	cfg["mcpServers"] = servers
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return func() {}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return func() {}
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return func() {}
	}
	excludeGit(spec.Dir, ".cursor/mcp.json")
	return func() {
		if existed {
			_ = os.WriteFile(path, prev, 0o600)
			return
		}
		_ = os.Remove(path)
	}
}

func excludeGit(dir, pattern string) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--git-path", "info/exclude").CombinedOutput()
	if err != nil {
		return
	}
	p := strings.TrimSpace(string(out))
	if p == "" {
		return
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	cur, _ := os.ReadFile(p)
	if strings.Contains(string(cur), pattern) {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if len(cur) > 0 && cur[len(cur)-1] != '\n' {
		_, _ = f.Write([]byte("\n"))
	}
	_, _ = f.Write([]byte(pattern + "\n"))
}
