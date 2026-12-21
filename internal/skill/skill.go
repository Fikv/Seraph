package skill

import (
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const Name = "seraph-handoff"

//go:embed handoff/SKILL.md
var handoffSkill string

func Raw() string { return handoffSkill }

func Protocol(journal string) string {
	body := handoffSkill
	if strings.HasPrefix(body, "---") {
		if i := strings.Index(body[3:], "\n---"); i >= 0 {
			body = body[3+i+4:]
		}
	}
	return strings.TrimSpace(strings.ReplaceAll(body, "{{JOURNAL}}", journal))
}

func installedText() string {
	return strings.ReplaceAll(handoffSkill, "{{JOURNAL}}", ".seraph/HANDOFF.md (outside the repo when the user's tooling provides one; otherwise add it to .git/info/exclude)")
}

func codexHome() string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

func Targets() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	out := []string{filepath.Join(home, ".claude", "skills", Name, "SKILL.md")}
	if st, err := os.Stat(filepath.Join(home, ".cursor")); err == nil && st.IsDir() {
		out = append(out, filepath.Join(home, ".cursor", "skills", Name, "SKILL.md"))
	}
	if st, err := os.Stat(codexHome()); err == nil && st.IsDir() {
		out = append(out, filepath.Join(codexHome(), "skills", Name, "SKILL.md"))
	}
	return out
}

func Install() ([]string, error) {
	if _, err := SyncFromClaude(); err != nil {
		return nil, err
	}
	targets := Targets()
	if len(targets) == 0 {
		return nil, errors.New("no home directory")
	}
	var done []string
	for _, p := range targets {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return done, err
		}
		want := []byte(installedText())
		if prev, err := os.ReadFile(p); err == nil && string(prev) == string(want) {
			done = append(done, p)
			continue
		}
		if err := os.WriteFile(p, want, 0o644); err != nil {
			return done, err
		}
		done = append(done, p)
	}
	if err := writeConventions(); err != nil {
		return done, err
	}
	return done, nil
}

func Status() (installed, current bool) {
	targets := Targets()
	if len(targets) == 0 {
		return false, false
	}
	data, err := os.ReadFile(targets[0])
	if err != nil {
		return false, false
	}
	return true, string(data) == installedText()
}

func SkillDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	var out []string
	for _, dir := range []string{
		filepath.Join(home, ".claude", "skills"),
		filepath.Join(home, ".cursor", "skills"),
		filepath.Join(codexHome(), "skills"),
		filepath.Join(home, ".cursor", "rules"),
	} {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			out = append(out, dir)
		}
	}
	return out
}

func ConventionPrompt() string {
	var b strings.Builder
	b.WriteString("Follow the same conventions Claude Code uses for this user. Read the relevant SKILL.md files before acting, including commit naming, project rules and design skills.")
	if dirs := SkillDirs(); len(dirs) > 0 {
		b.WriteString(" Skill and rule folders: ")
		b.WriteString(strings.Join(dirs, ", "))
		b.WriteString(".")
	}
	b.WriteString(" Read AGENTS.md, CLAUDE.md and .cursor/rules in the workspace when they exist.")
	b.WriteString(" If you ever write a commit message, use Conventional Commits (feat:, fix:, chore:, refactor:, docs:) that match git log.")
	b.WriteString(" Do not run git add, git commit or git push unless Seraph's prompt for this turn says otherwise.")
	return b.String()
}

func SyncFromClaude() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	src := filepath.Join(home, ".claude", "skills")
	entries, err := os.ReadDir(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var destRoots []string
	if st, err := os.Stat(filepath.Join(home, ".cursor")); err == nil && st.IsDir() {
		destRoots = append(destRoots, filepath.Join(home, ".cursor", "skills"))
	}
	if st, err := os.Stat(codexHome()); err == nil && st.IsDir() {
		destRoots = append(destRoots, filepath.Join(codexHome(), "skills"))
	}
	var done []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || name == "synced" || name == Name {
			continue
		}
		from := filepath.Join(src, name)
		if _, err := os.Stat(filepath.Join(from, "SKILL.md")); err != nil {
			continue
		}
		for _, root := range destRoots {
			to := filepath.Join(root, name)
			if err := copyDir(from, to); err != nil {
				return done, err
			}
			done = append(done, to)
		}
	}
	return done, nil
}

func writeConventions() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	text := ConventionPrompt() + "\n"
	if st, err := os.Stat(filepath.Join(home, ".cursor")); err == nil && st.IsDir() {
		p := filepath.Join(home, ".cursor", "rules", "seraph-conventions.mdc")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		body := "---\ndescription: Seraph conventions copied from Claude Code skills and rules\nalwaysApply: true\n---\n\n" + text
		if prev, err := os.ReadFile(p); err != nil || string(prev) != body {
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				return err
			}
		}
	}
	if st, err := os.Stat(codexHome()); err == nil && st.IsDir() {
		p := filepath.Join(codexHome(), "AGENTS.md")
		prev, _ := os.ReadFile(p)
		block := "<!-- seraph-conventions -->\n" + text + "<!-- /seraph-conventions -->\n"
		next := string(prev)
		if i := strings.Index(next, "<!-- seraph-conventions -->"); i >= 0 {
			j := strings.Index(next, "<!-- /seraph-conventions -->")
			if j > i {
				next = next[:i] + block + next[j+len("<!-- /seraph-conventions -->"):]
			} else {
				next = next[:i] + block
			}
		} else {
			if next != "" && !strings.HasSuffix(next, "\n") {
				next += "\n"
			}
			next += "\n" + block
		}
		want := strings.TrimLeft(next, "\n")
		if string(prev) != want {
			if err := os.WriteFile(p, []byte(want), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyDir(from, to string) error {
	return filepath.Walk(from, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if info.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if prev, err := os.ReadFile(dst); err == nil && string(prev) == string(src) {
			return nil
		}
		return os.WriteFile(dst, src, info.Mode())
	})
}
