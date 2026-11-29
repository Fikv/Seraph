package orch

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"seraph/internal/agent"
	"seraph/internal/skill"
	"seraph/internal/store"
	"seraph/internal/workspace"
)

const ResilienceSetting = "resilience"

type Resilience struct {
	Fallback   bool   `json:"fallback"`
	Agent      string `json:"agent"`
	Model      string `json:"model"`
	Journal    bool   `json:"journal"`
	AutoResume bool   `json:"auto_resume"`
}

func DefaultResilience() Resilience {
	return Resilience{Fallback: true, Agent: "cursor", Model: "auto", Journal: true, AutoResume: true}
}

func (m *Manager) Resilience() Resilience {
	r := DefaultResilience()
	if raw := m.st.Setting(ResilienceSetting); raw != "" {
		_ = json.Unmarshal([]byte(raw), &r)
	}
	if _, err := agent.Get(r.Agent); err != nil {
		r.Agent = "cursor"
	}
	return r
}

func (m *Manager) SetResilience(r Resilience) error {
	if _, err := agent.Get(r.Agent); err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return m.st.SetSetting(ResilienceSetting, string(data))
}

type LimitState struct {
	Agent  string    `json:"agent"`
	Model  string    `json:"model"`
	Until  time.Time `json:"until"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

func limitedKey(agentName string) string { return "limited:" + agentName }

func (m *Manager) LimitedUntil(agentName string) (LimitState, bool) {
	raw := m.st.Setting(limitedKey(agentName))
	if raw == "" {
		return LimitState{}, false
	}
	var l LimitState
	if json.Unmarshal([]byte(raw), &l) != nil || !time.Now().Before(l.Until) {
		return LimitState{}, false
	}
	return l, true
}

func (m *Manager) ClearLimited(agentName string) { _ = m.st.SetSetting(limitedKey(agentName), "") }

func (m *Manager) resetTime(agentName, reason string) time.Time {
	now := time.Now()
	if t := agent.ResetFromText(reason, now); !t.IsZero() {
		return t
	}
	if l, ok := m.Limits(agentName); ok && time.Since(l.Captured) < 10*time.Minute {
		var best time.Time
		for _, w := range l.Windows {
			if (w.Status == "rejected" || w.Utilization >= 1) && w.ResetsAt.After(now) && (best.IsZero() || w.ResetsAt.Before(best)) {
				best = w.ResetsAt
			}
		}
		if !best.IsZero() {
			return best
		}
	}
	return now.Add(time.Hour)
}

func (m *Manager) markLimited(s store.Session, reason string) LimitState {
	l := LimitState{Agent: s.Agent, Model: s.Model, Until: m.resetTime(s.Agent, reason), Reason: firstLine(reason), At: time.Now()}
	if data, err := json.Marshal(l); err == nil {
		_ = m.st.SetSetting(limitedKey(s.Agent), string(data))
	}
	return l
}

func clock(t time.Time) string {
	if time.Until(t) > 20*time.Hour {
		return t.Format("Mon 15:04")
	}
	return t.Format("15:04")
}

func (m *Manager) fallbackFor(s store.Session) (Resilience, bool) {
	r := m.Resilience()
	if !r.Fallback || (r.Agent == s.Agent && r.Model == s.Model) {
		return r, false
	}
	if _, limited := m.LimitedUntil(r.Agent); limited && r.Agent != s.Agent {
		return r, false
	}
	if d, err := agent.Get(r.Agent); err != nil {
		return r, false
	} else if _, err := agent.Locate(d); err != nil {
		return r, false
	}
	return r, true
}

func (m *Manager) afterLimit(s store.Session, reason string) bool {
	l := m.markLimited(s, reason)
	what := s.Agent + " · " + agent.ModelName(s.Agent, s.Model, agent.ClaudeModels())
	if r, ok := m.fallbackFor(s); ok && s.Handoffs < 3 {
		m.record(s.ID, agent.Event{Kind: agent.KindSystem, Text: fmt.Sprintf("usage limit on %s (resets %s): handing the task to the fallback %s · %s with a handoff packet", what, clock(l.Until), r.Agent, firstNonEmpty(r.Model, "default")), Time: time.Now()})
		m.handoff(s, reason, r.Agent, r.Model)
		return true
	}
	if !m.Resilience().AutoResume {
		return false
	}
	m.mu.Lock()
	cur := m.sessions[s.ID]
	if cur == nil {
		m.mu.Unlock()
		return false
	}
	cur.Status = store.StatusStopped
	cur.ResumeAt = l.Until.Add(time.Minute)
	cur.Error = "usage limit on " + what + " · resumes by itself at " + clock(cur.ResumeAt)
	cur.UpdatedAt = time.Now()
	snapshot := *cur
	m.mu.Unlock()
	_ = m.st.Save(snapshot)
	m.record(s.ID, agent.Event{Kind: agent.KindSystem, Text: snapshot.Error + " (no fallback available: set one with F)", Time: time.Now()})
	return true
}

func (m *Manager) handoff(s store.Session, reason, toAgent, toModel string) {
	packet := m.handoffPacket(s, reason)
	m.mu.Lock()
	cur := m.sessions[s.ID]
	if cur == nil {
		m.mu.Unlock()
		return
	}
	if cur.PrimaryAgent == "" {
		cur.PrimaryAgent, cur.PrimaryModel = cur.Agent, cur.Model
	}
	cur.Agent, cur.Model = toAgent, toModel
	cur.AgentSessionID = ""
	cur.Handoffs++
	cur.ResumeAt = time.Time{}
	m.mu.Unlock()
	m.start(s.ID, packet, "", false)
}

func JournalPath(id string) string {
	return filepath.Join(store.Home(), "handoff", id, "HANDOFF.md")
}

func journalWrites(a agent.Approval) bool {
	switch a {
	case agent.ApprovalReadOnly, agent.ApprovalAsk, agent.ApprovalCheck:
		return false
	}
	return true
}

func (m *Manager) withJournal(id string, spec *agent.Spec) {
	if !m.Resilience().Journal || !journalWrites(spec.Approval) {
		return
	}
	p := JournalPath(id)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	spec.AddDirs = append(spec.AddDirs, filepath.Dir(p))
	spec.SystemPrompt += "\n\n" + skill.Protocol(p)
}

const handoffIntro = `Seraph: you are taking over a task from another agent (%s), which stopped: %s.
Everything it did is in this workspace; its notes and the conversation so far are below. Continue exactly where it stopped. Do not start over and do not redo finished work.`

const handoffSteps = `## What to do now
1. Read the handoff journal (%s) and check the real state with git status and git diff. Trust the code over the notes.
2. If the journal is missing or thin, write it first from the conversation above: Goal, micro-tasks (tick the ones already done), Changes so far, Next step.
3. Add "- handoff: continued by %s after %s" under Changes.
4. Continue with the current micro-task, keep the journal updated after each one, and finish the original task.`

func (m *Manager) handoffPacket(s store.Session, reason string) string {
	prev := s.Agent + " · " + agent.ModelName(s.Agent, s.Model, agent.ClaudeModels())
	r := m.Resilience()
	next := r.Agent + " · " + firstNonEmpty(r.Model, "default")
	short := firstLine(reason)
	if len([]rune(short)) > 160 {
		short = string([]rune(short)[:159]) + "…"
	}
	var b strings.Builder
	fmt.Fprintf(&b, handoffIntro, prev, short)
	fmt.Fprintf(&b, "\n\n## Original task\n%s\n", clipText(strings.TrimSpace(s.Task), 6000))
	jp := JournalPath(s.ID)
	if data, err := os.ReadFile(jp); err == nil && strings.TrimSpace(string(data)) != "" {
		fmt.Fprintf(&b, "\n## Handoff journal (%s)\n%s\n", jp, clipText(strings.TrimSpace(string(data)), 9000))
	} else {
		fmt.Fprintf(&b, "\n## Handoff journal\n(none yet: the previous agent did not write %s)\n", jp)
	}
	if s.Dir != "" {
		if st := workspace.State(s.Dir, s.Base); st != "" {
			fmt.Fprintf(&b, "\n## Workspace now (%s)\n%s\n", s.Dir, clipText(st, 5000))
		}
	}
	if conv := m.transcript(s.ID, 9000); conv != "" {
		fmt.Fprintf(&b, "\n## Conversation so far (oldest first, clipped)\n%s\n", conv)
	}
	fmt.Fprintf(&b, "\n"+handoffSteps, jp, next, short)
	return b.String()
}

func (m *Manager) transcript(id string, budget int) string {
	evs, _ := m.Log(id)
	var items []string
	for _, ev := range evs {
		var line string
		switch ev.Kind {
		case agent.KindUser:
			if strings.HasPrefix(ev.Text, "Seraph: you are taking over") {
				line = "user: (previous handoff packet)"
			} else {
				line = "user: " + clipText(strings.TrimSpace(ev.Text), 1500)
			}
		case agent.KindText:
			line = "agent: " + clipText(strings.TrimSpace(ev.Text), 1500)
		case agent.KindToolStart:
			line = "tool: " + ev.Tool + " " + ev.Text
		case agent.KindToolEnd:
			if ev.IsError && ev.Text != "" {
				line = "tool error: " + ev.Text
			}
		case agent.KindError:
			line = "error: " + firstLine(ev.Text)
		case agent.KindSystem:
			line = "seraph: " + ev.Text
		}
		if strings.TrimSpace(line) != "" {
			items = append(items, line)
		}
	}
	total := 0
	start := len(items)
	for start > 0 {
		n := len(items[start-1]) + 1
		if total+n > budget {
			break
		}
		total += n
		start--
	}
	out := items[start:]
	if start > 0 {
		out = append([]string{fmt.Sprintf("(%d earlier entries left out)", start)}, out...)
	}
	return strings.Join(out, "\n")
}

const resumePrompt = `Seraph: the usage limit has reset. Continue the task where you stopped. Check git status and your handoff journal (%s) first, then carry on with the current micro-task.`

func (m *Manager) resumeDue() {
	m.sched.mu.Lock()
	owner := m.sched.running
	m.sched.mu.Unlock()
	if !owner || m.stopping() {
		return
	}
	now := time.Now()
	for _, s := range m.Sessions() {
		if !s.Paused() || now.Before(s.ResumeAt) || m.Active(s.ID) {
			continue
		}
		if !m.st.ClaimResume(s.ID, s.ResumeAt) {
			continue
		}
		m.mu.Lock()
		if cur := m.sessions[s.ID]; cur != nil {
			cur.ResumeAt = time.Time{}
		}
		m.mu.Unlock()
		if err := m.Followup(s.ID, fmt.Sprintf(resumePrompt, JournalPath(s.ID))); err != nil {
			m.record(s.ID, agent.Event{Kind: agent.KindError, Text: "automatic resume failed: " + err.Error(), Time: time.Now()})
		}
	}
}

func (m *Manager) spawnTarget(o *SpawnOpts) {
	l, limited := m.LimitedUntil(o.Agent)
	if !limited {
		return
	}
	r, ok := m.fallbackFor(store.Session{Agent: o.Agent, Model: o.Model})
	if !ok {
		return
	}
	o.primaryAgent, o.primaryModel = o.Agent, o.Model
	o.Agent, o.Model = r.Agent, r.Model
	o.limitNote = fmt.Sprintf("%s is out of usage until %s: started on the fallback %s · %s", l.Agent, clock(l.Until), r.Agent, firstNonEmpty(r.Model, "default"))
}

func Safely(name string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			store.CrashLog(name, fmt.Sprint(r), string(debug.Stack()))
		}
	}()
	f()
}

const MinFreeMB = 700

func lowMemory() error {
	if os.Getenv("SERAPH_NO_MEMGUARD") != "" {
		return nil
	}
	avail, total, ok := agent.MemAvailableMB()
	if !ok || avail >= MinFreeMB {
		return nil
	}
	return fmt.Errorf("low memory: only %d MB of %d MB free; wait for a worker to finish or stop dev servers and builds before starting another agent", avail, total)
}
