package orch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"seraph/internal/agent"
	"seraph/internal/store"
)

type limitedDriver struct{}

func (limitedDriver) Name() string   { return "limited" }
func (limitedDriver) Binary() string { return "sh" }
func (limitedDriver) Args(s agent.Spec) []string {
	journal := ""
	for _, d := range s.AddDirs {
		if strings.Contains(d, "handoff") {
			journal = filepath.Join(d, "HANDOFF.md")
		}
	}
	script := `if [ -f .again ]; then
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"resumed fine"}]}}'
echo '{"type":"result","is_error":false,"result":"resumed fine"}'
exit 0
fi
touch .again
echo partial > partial.txt
printf '# Goal\nship it\n## Micro-tasks\n- [x] 1. partial (files: partial.txt)\n- [ ] 2. finish ← now\n' > '` + journal + `'
echo '{"type":"system","subtype":"init","session_id":"lim-1"}'
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"working on step 1"}]}}'
echo '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour","resetsAt":0}}'
echo '{"type":"result","is_error":true,"result":"You'"'"'ve hit your 5-hour limit · resets 6:10am (Europe/Warsaw)"}'
exit 1`
	return []string{"-c", script}
}
func (limitedDriver) Parse(line []byte) []agent.Event { return agent.Claude{}.Parse(line) }

type backupDriver struct{}

func (backupDriver) Name() string   { return "backup" }
func (backupDriver) Binary() string { return "sh" }
func (backupDriver) Args(s agent.Spec) []string {
	p := s.Prompt
	check := fmt.Sprintf("handoff %v %v %v %v", strings.Contains(p, "taking over"), strings.Contains(p, "ship it"),
		strings.Contains(p, "partial.txt"), strings.Contains(p, "working on step 1"))
	script := `echo '{"type":"system","subtype":"init","session_id":"bak-1"}'
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"` + check + ` model ` + s.Model + `"}]}}'
echo '{"type":"result","is_error":false,"result":"finished"}'`
	return []string{"-c", script}
}
func (backupDriver) Parse(line []byte) []agent.Event { return agent.Claude{}.Parse(line) }

func resilienceManager(t *testing.T) (*Manager, string) {
	t.Helper()
	t.Setenv("SERAPH_HOME", t.TempDir())
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@t")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@t")
	agent.Register("limited", limitedDriver{})
	agent.Register("backup", backupDriver{})
	st, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m, gitRepo(t)
}

func lastText(m *Manager, id string) string {
	evs, _ := m.Log(id)
	out := ""
	for _, ev := range evs {
		if ev.Kind == agent.KindText {
			out = ev.Text
		}
	}
	return out
}

func TestLimitHandsOffToFallback(t *testing.T) {
	m, repo := resilienceManager(t)
	if err := m.SetResilience(Resilience{Fallback: true, Agent: "backup", Model: "b1", Journal: true, AutoResume: true}); err != nil {
		t.Fatal(err)
	}
	id, err := m.Spawn(SpawnOpts{Task: "ship it", Agent: "limited", Approval: agent.ApprovalSafe, Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "handoff done", func() bool { s, _ := m.Get(id); return s.Status == store.StatusDone })
	m.Wait()
	s, _ := m.Get(id)
	if s.Agent != "backup" || s.Model != "b1" || s.PrimaryAgent != "limited" || s.Handoffs != 1 || s.AgentSessionID != "bak-1" {
		t.Fatalf("session after handoff = %+v", s)
	}
	if got := lastText(m, id); got != "handoff true true true true model b1" {
		t.Fatalf("fallback saw: %q", got)
	}
	l, ok := m.LimitedUntil("limited")
	warsaw, _ := time.LoadLocation("Europe/Warsaw")
	if !ok || l.Until.In(warsaw).Hour() != 6 || l.Until.In(warsaw).Minute() != 10 {
		t.Fatalf("limited = %+v ok=%v", l, ok)
	}
	id2, err := m.Spawn(SpawnOpts{Task: "another", Agent: "limited", Approval: agent.ApprovalSafe, Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second done", func() bool { s, _ := m.Get(id2); return s.Status == store.StatusDone })
	m.Wait()
	if s2, _ := m.Get(id2); s2.Agent != "backup" || s2.PrimaryAgent != "limited" {
		t.Fatalf("a new worker during the limit must start on the fallback: %+v", s2)
	}
}

func TestLimitPausesAndResumes(t *testing.T) {
	m, repo := resilienceManager(t)
	if err := m.SetResilience(Resilience{Fallback: false, Agent: "backup", Journal: true, AutoResume: true}); err != nil {
		t.Fatal(err)
	}
	id, err := m.Spawn(SpawnOpts{Task: "ship it", Agent: "limited", Approval: agent.ApprovalSafe, Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "paused", func() bool { s, _ := m.Get(id); return s.Paused() && !m.Active(id) })
	m.Wait()
	s, _ := m.Get(id)
	if s.Status != store.StatusStopped || !strings.Contains(s.Error, "resumes by itself") {
		t.Fatalf("paused session = %+v", s)
	}
	if data, err := os.ReadFile(JournalPath(id)); err != nil || !strings.Contains(string(data), "← now") {
		t.Fatalf("journal = %q %v", data, err)
	}
	past := time.Now().Add(-time.Minute)
	m.mu.Lock()
	m.sessions[id].ResumeAt = past
	cp := *m.sessions[id]
	m.mu.Unlock()
	_ = m.st.Save(cp)
	m.sched.running = true
	m.resumeDue()
	waitFor(t, "resumed", func() bool { s, _ := m.Get(id); return s.Status == store.StatusDone })
	m.Wait()
	if got := lastText(m, id); got != "resumed fine" {
		t.Fatalf("resume text %q", got)
	}
	if s, _ := m.Get(id); s.Paused() || s.Agent != "limited" {
		t.Fatalf("after resume: %+v", s)
	}
}
