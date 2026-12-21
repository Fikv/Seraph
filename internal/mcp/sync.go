package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func cursorConfigPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cursor", "mcp.json")
}

func claudeConfigPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude.json")
}

func Apply(ctx context.Context, s Server) error {
	var errs []error
	if s.Claude {
		errs = append(errs, claudeAdd(ctx, s))
	} else {
		errs = append(errs, claudeRemove(ctx, s.Name))
	}
	if s.Cursor {
		errs = append(errs, cursorSet(s.Name, s.CursorJSON()))
	} else {
		errs = append(errs, cursorSet(s.Name, nil))
	}
	if s.Codex {
		errs = append(errs, codexSet(ctx, s))
	} else {
		errs = append(errs, codexRemove(ctx, s.Name))
	}
	return errors.Join(errs...)
}

func Remove(ctx context.Context, name string) error {
	return errors.Join(claudeRemove(ctx, name), cursorSet(name, nil), codexRemove(context.Background(), name))
}

func claudeAdd(ctx context.Context, s Server) error {
	_ = claudeRemove(ctx, s.Name)
	spec, err := json.Marshal(s.ClaudeJSON())
	if err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, "claude", "mcp", "add-json", "-s", "user", s.Name, string(spec)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("claude mcp add-json: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func claudeRemove(ctx context.Context, name string) error {
	if !claudeHas(name) {
		return nil
	}
	out, err := exec.CommandContext(ctx, "claude", "mcp", "remove", "-s", "user", name).CombinedOutput()
	if err != nil {
		return fmt.Errorf("claude mcp remove: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func claudeServers() map[string]json.RawMessage {
	data, err := os.ReadFile(claudeConfigPath())
	if err != nil {
		return nil
	}
	var d struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	_ = json.Unmarshal(data, &d)
	return d.MCPServers
}

func claudeHas(name string) bool {
	_, ok := claudeServers()[name]
	return ok
}

func readCursor() (map[string]any, error) {
	data, err := os.ReadFile(cursorConfigPath())
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{"mcpServers": map[string]any{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var d map[string]any
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("%s: %w", cursorConfigPath(), err)
	}
	if _, ok := d["mcpServers"].(map[string]any); !ok {
		d["mcpServers"] = map[string]any{}
	}
	return d, nil
}

func cursorSet(name string, spec map[string]any) error {
	d, err := readCursor()
	if err != nil {
		return err
	}
	servers := d["mcpServers"].(map[string]any)
	if spec == nil {
		if _, ok := servers[name]; !ok {
			return nil
		}
		delete(servers, name)
	} else {
		servers[name] = spec
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	p := cursorConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".seraph.tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

type External struct {
	Name    string
	Targets []string
	Scope   string
	Dir     string
	Server  Server
}

func (e External) Has(target string) bool {
	for _, t := range e.Targets {
		if t == target {
			return true
		}
	}
	return false
}

func (e External) Where() string {
	var parts []string
	for _, t := range e.Targets {
		switch {
		case t == "claude" && e.Scope == "local":
			parts = append(parts, "Claude Code (local to "+e.Dir+")")
		case t == "claude":
			parts = append(parts, "Claude Code (user scope)")
		case t == "cursor":
			parts = append(parts, "Cursor (~/.cursor/mcp.json)")
		case t == "codex":
			parts = append(parts, "Codex (~/.codex/config.toml)")
		}
	}
	return strings.Join(parts, " + ")
}

func (e External) ReachesWorkers() bool {
	return e.Scope != "local"
}

func ParseSpec(name string, raw json.RawMessage) (Server, bool) {
	var d struct {
		Type    string            `json:"type"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	if json.Unmarshal(raw, &d) != nil {
		return Server{}, false
	}
	s := Server{Name: name, Command: d.Command, Args: d.Args, Env: d.Env, URL: d.URL, Headers: d.Headers}
	switch {
	case d.Type == TransportSSE:
		s.Transport = TransportSSE
	case d.URL != "" || d.Type == "http" || d.Type == "streamable-http":
		s.Transport = TransportHTTP
	case d.Command != "":
		s.Transport = TransportStdio
	default:
		return Server{}, false
	}
	for k := range d.Env {
		s.Secrets = append(s.Secrets, k)
	}
	sort.Strings(s.Secrets)
	return s, true
}

func claudeLocalServers() map[string]map[string]json.RawMessage {
	data, err := os.ReadFile(claudeConfigPath())
	if err != nil {
		return nil
	}
	var d struct {
		Projects map[string]struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		} `json:"projects"`
	}
	_ = json.Unmarshal(data, &d)
	out := map[string]map[string]json.RawMessage{}
	for dir, p := range d.Projects {
		if len(p.MCPServers) > 0 {
			out[dir] = p.MCPServers
		}
	}
	return out
}

func Externals(c *Config) []External {
	byName := map[string]*External{}
	var order []string
	add := func(name, target string, raw json.RawMessage) {
		if _, ours := c.Get(name); ours {
			return
		}
		srv, ok := ParseSpec(name, raw)
		if !ok {
			return
		}
		if e, seen := byName[name]; seen {
			e.Targets = append(e.Targets, target)
			return
		}
		byName[name] = &External{Name: name, Targets: []string{target}, Scope: "user", Server: srv}
		order = append(order, name)
	}
	for name, raw := range claudeServers() {
		add(name, "claude", raw)
	}
	if d, err := readCursor(); err == nil {
		for name, v := range d["mcpServers"].(map[string]any) {
			raw, _ := json.Marshal(v)
			add(name, "cursor", raw)
		}
	}
	for name, raw := range codexServers() {
		add(name, "codex", raw)
	}
	var out []External
	for _, n := range order {
		out = append(out, *byName[n])
	}
	for dir, servers := range claudeLocalServers() {
		for name, raw := range servers {
			if _, ours := c.Get(name); ours {
				continue
			}
			if srv, ok := ParseSpec(name, raw); ok {
				out = append(out, External{Name: name, Targets: []string{"claude"}, Scope: "local", Dir: dir, Server: srv})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Scope == "local") != (out[j].Scope == "local") {
			return out[j].Scope == "local"
		}
		return out[i].Name+out[i].Dir < out[j].Name+out[j].Dir
	})
	return out
}

func Import(c *Config, e External) Server {
	s := e.Server
	s.Name = c.UniqueName(e.Name)
	s.Claude = e.Has("claude") && e.Scope != "local"
	s.Cursor = e.Has("cursor")
	s.Codex = e.Has("codex")
	s.Source = "imported from " + e.Where()
	for k := range s.Headers {
		s.Secrets = append(s.Secrets, k)
	}
	c.Put(s)
	return s
}

var secretParam = regexp.MustCompile(`(?i)(token|key|secret|auth|pass|sig|session|credential)`)

func MaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	changed := false
	if u.User != nil {
		u.User = url.User("MASKED")
		changed = true
	}
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			if secretParam.MatchString(k) {
				q.Set(k, "MASKED")
				changed = true
			}
		}
		u.RawQuery = q.Encode()
	}
	if !changed {
		return raw
	}
	return strings.ReplaceAll(u.String(), "MASKED", "••••")
}

func Check(ctx context.Context, s *Server) {
	tools, err := Probe(ctx, *s)
	s.CheckedAt = timeNow()
	switch {
	case errors.Is(err, ErrAuth):
		s.Status, s.Error, s.Tools = StatusAuth, "needs login: run `claude mcp login "+s.Name+"`, `cursor-agent mcp login "+s.Name+"` or `codex mcp login "+s.Name+"`", nil
	case err != nil:
		s.Status, s.Error, s.Tools = StatusError, err.Error(), nil
	default:
		s.Status, s.Error, s.Tools = StatusOK, "", tools
	}
}

func codexHome() string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

func codexConfigPath() string {
	return filepath.Join(codexHome(), "config.toml")
}

func codexBin() string {
	if p, err := exec.LookPath("codex"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{
		filepath.Join(codexHome(), "packages", "standalone", "current", "bin"),
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, "bin"),
	} {
		p := filepath.Join(dir, "codex")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return "codex"
}

func codexSet(ctx context.Context, s Server) error {
	_ = codexRemove(ctx, s.Name)
	args := []string{"mcp", "add", s.Name}
	if s.Transport == TransportStdio {
		keys := make([]string, 0, len(s.Env))
		for k := range s.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			args = append(args, "--env", k+"="+s.Env[k])
		}
		args = append(args, "--", s.Command)
		args = append(args, s.Args...)
	} else {
		args = append(args, "--url", s.URL)
	}
	out, err := exec.CommandContext(ctx, codexBin(), args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("codex mcp add: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if len(s.Headers) > 0 {
		return codexWriteHeaders(s.Name, s.Headers)
	}
	return nil
}

func codexRemove(ctx context.Context, name string) error {
	if _, ok := codexServers()[name]; !ok {
		return nil
	}
	out, err := exec.CommandContext(ctx, codexBin(), "mcp", "remove", name).CombinedOutput()
	if err != nil {
		return fmt.Errorf("codex mcp remove: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func codexServers() map[string]json.RawMessage {
	data, err := os.ReadFile(codexConfigPath())
	if err != nil {
		return nil
	}
	out := map[string]json.RawMessage{}
	var name, section string
	fields := map[string]string{}
	headers := map[string]string{}
	env := map[string]string{}
	flush := func() {
		if name == "" {
			return
		}
		spec := map[string]any{}
		if u := unquoteTOML(fields["url"]); u != "" {
			spec["url"] = u
		}
		if c := unquoteTOML(fields["command"]); c != "" {
			spec["command"] = c
		}
		if a := fields["args"]; a != "" {
			spec["args"] = parseTOMLStringList(a)
		}
		if len(headers) > 0 {
			spec["headers"] = headers
		}
		if len(env) > 0 {
			spec["env"] = env
		}
		raw, _ := json.Marshal(spec)
		out[name] = raw
		name, section = "", ""
		fields = map[string]string{}
		headers = map[string]string{}
		env = map[string]string{}
	}
	for _, line := range strings.Split(string(data), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]") {
			table := strings.TrimSuffix(strings.TrimPrefix(trim, "["), "]")
			if rest, ok := strings.CutPrefix(table, "mcp_servers."); ok {
				base, sub, nested := strings.Cut(rest, ".")
				base = strings.Trim(base, `"'`)
				if nested && (sub == "http_headers" || sub == "headers") {
					if name != "" && name != base {
						flush()
					}
					name = base
					section = "headers"
					continue
				}
				if nested && sub == "env" {
					if name != "" && name != base {
						flush()
					}
					name = base
					section = "env"
					continue
				}
				if nested {
					if name != "" && name != base {
						flush()
					}
					name = base
					section = sub
					continue
				}
				flush()
				name = base
				section = ""
				continue
			}
			flush()
			continue
		}
		if name == "" || !strings.Contains(trim, "=") {
			continue
		}
		k, v, _ := strings.Cut(trim, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if section == "headers" {
			headers[strings.Trim(k, `"'`)] = unquoteTOML(v)
			continue
		}
		if section == "env" {
			env[strings.Trim(k, `"'`)] = unquoteTOML(v)
			continue
		}
		if section == "" {
			fields[k] = v
		}
	}
	flush()
	return out
}

func unquoteTOML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseTOMLStringList(s string) []string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = unquoteTOML(strings.TrimSpace(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func codexWriteHeaders(name string, headers map[string]string) error {
	p := codexConfigPath()
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	text := stripCodexTable(string(data), "mcp_servers."+name+".http_headers")
	var b strings.Builder
	b.WriteString(strings.TrimRight(text, "\n"))
	b.WriteString("\n\n[mcp_servers.")
	b.WriteString(name)
	b.WriteString(".http_headers]\n")
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "%s = %q\n", k, headers[k])
	}
	return os.WriteFile(p, []byte(b.String()), 0o600)
}

func stripCodexTable(text, table string) string {
	head := "[" + table + "]"
	var out []string
	skip := false
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "[") {
			skip = trim == head
		}
		if skip {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

var timeNow = time.Now
