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

func Targets() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	out := []string{filepath.Join(home, ".claude", "skills", Name, "SKILL.md")}
	if st, err := os.Stat(filepath.Join(home, ".cursor")); err == nil && st.IsDir() {
		out = append(out, filepath.Join(home, ".cursor", "skills", Name, "SKILL.md"))
	}
	return out
}

func Install() ([]string, error) {
	targets := Targets()
	if len(targets) == 0 {
		return nil, errors.New("no home directory")
	}
	var done []string
	for _, p := range targets {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return done, err
		}
		if err := os.WriteFile(p, []byte(installedText()), 0o644); err != nil {
			return done, err
		}
		done = append(done, p)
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
