package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"seraph/internal/agent"
	"seraph/internal/skill"
)

type resState struct {
	sel  int
	back screen
}

const resRows = 5

func (m *Model) openResilience(back screen) {
	if back == scrResilience {
		back = scrBoard
	}
	m.res = &resState{back: back}
	m.scr = scrResilience
}

func onOff(v bool) string {
	if v {
		return sMint.Render("● on")
	}
	return sFaint.Render("○ off")
}

func (m *Model) resilienceView() string {
	w := min(m.modalWidth(), 84) - 4
	r := m.mgr.Resilience()
	provider := agent.ProviderOf(r.Model)
	if r.Agent == "claude" {
		provider = "Anthropic"
	}
	if r.Agent == "codex" {
		provider = "OpenAI"
	}
	if r.Model == "" || r.Model == "auto" {
		provider = map[string]string{"claude": "Anthropic", "cursor": "Cursor", "codex": "OpenAI"}[r.Agent]
	}
	fb := agentGlyph(r.Agent) + " " + sIvory.Render(trunc(m.modelName(r.Agent, r.Model), 28)) + " " + providerBadge(provider)
	skillState := sGold.Render("not installed · enter installs it")
	if inst, cur := skill.Status(); inst && cur {
		skillState = sMint.Render("✓ installed")
	} else if inst {
		skillState = sGold.Render("outdated · enter updates it")
	}
	rows := []struct{ label, value, help string }{
		{"Fallback when a model runs out", onOff(r.Fallback), "On a usage limit the worker's task moves to the fallback model with a handoff packet: task, journal, git state, conversation."},
		{"Fallback model", fb, "Pick any model. Claude → Cursor survives an account limit; Opus → Sonnet survives a per-model weekly limit."},
		{"Handoff journal (micro-tasks)", onOff(r.Journal), "Every writing agent plans small micro-tasks and keeps HANDOFF.md (outside the repo) updated after each one."},
		{"Resume by itself after reset", onOff(r.AutoResume), "Without a usable fallback, a stopped worker continues on its own once the limit resets."},
		{"Skill seraph-handoff", skillState, "The same protocol as a skill for Claude Code, Cursor and Codex, for work outside Seraph."},
	}
	labelW := 32
	var lines []string
	for i, row := range rows {
		cursor, style := "  ", sDim
		if i == m.res.sel {
			cursor, style = sGold.Render("› "), sGoldB
		} else if m.hover == fmt.Sprintf("res:%d", i) {
			style = sLavender
		}
		label := style.Render(trunc(row.label, labelW-1))
		pad := max(labelW-lipgloss.Width(label), 1)
		line := cursor + label + strings.Repeat(" ", pad) + row.value
		lines = append(lines, m.mark(fmt.Sprintf("res:%d", i), trunc(line, w)))
	}
	help := rows[m.res.sel].help
	lines = append(lines, "", sFaint.Render(wrapText(help, w)))
	lines = append(lines, "", m.limitStatus(w))
	keys := hints(w, m.chip("enter", "⏎", "toggle / pick"), key("↑↓", "move"), m.chip("c", "c", "clear limit flags"), m.chip("esc", "esc", "back"))
	return modal("↯ LIMITS & FALLBACK", strings.Join(lines, "\n")+"\n\n"+keys, w+4)
}

func wrapText(s string, w int) string {
	if w < 10 {
		return s
	}
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && lipgloss.Width(line)+1+lipgloss.Width(word) > w {
			out = append(out, line)
			line = word
			continue
		}
		if line == "" {
			line = word
		} else {
			line += " " + word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func (m *Model) limitStatus(w int) string {
	var parts []string
	for _, a := range agent.Names() {
		if l, ok := m.mgr.LimitedUntil(a); ok {
			parts = append(parts, agentGlyph(a)+" "+sRose.Render(a+" out of usage until "+l.Until.Format("15:04")))
		}
	}
	if len(parts) == 0 {
		return sMint.Render("✓ ") + sDim.Render("no model is out of usage right now")
	}
	return trunc(strings.Join(parts, sFaint.Render("  ·  ")), w)
}

func (m *Model) limitBadge() string {
	for _, a := range agent.Names() {
		if l, ok := m.mgr.LimitedUntil(a); ok {
			return sRose.Render("↯ " + a + " until " + l.Until.Format("15:04"))
		}
	}
	return ""
}

func (m *Model) resilienceKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	r := m.mgr.Resilience()
	save := func(msg string) {
		if err := m.mgr.SetResilience(r); err != nil {
			m.setFlash(err.Error(), true)
			return
		}
		m.setFlash(msg, false)
	}
	switch k.String() {
	case "esc", "q", "F":
		m.scr = m.res.back
		m.res = nil
	case "up", "k":
		m.res.sel = max(m.res.sel-1, 0)
	case "down", "j", "tab":
		m.res.sel = min(m.res.sel+1, resRows-1)
	case "c":
		for _, a := range agent.Names() {
			m.mgr.ClearLimited(a)
		}
		m.setFlash("limit flags cleared: new workers start on their own model again", false)
	case "enter", " ":
		switch m.res.sel {
		case 0:
			r.Fallback = !r.Fallback
			save("fallback " + map[bool]string{true: "on", false: "off"}[r.Fallback])
		case 1:
			return m, m.openModelPicker(scrResilience, func(md agent.Model) {
				r := m.mgr.Resilience()
				r.Agent, r.Model = md.Agent, md.ID
				if err := m.mgr.SetResilience(r); err != nil {
					m.setFlash(err.Error(), true)
					return
				}
				m.setFlash("fallback model: "+md.Name+" ("+md.Provider+", via "+md.Agent+")", false)
			})
		case 2:
			r.Journal = !r.Journal
			save("handoff journal " + map[bool]string{true: "on", false: "off"}[r.Journal])
		case 3:
			r.AutoResume = !r.AutoResume
			save("resume after reset " + map[bool]string{true: "on", false: "off"}[r.AutoResume])
		case 4:
			paths, err := skill.Install()
			if err != nil {
				m.setFlash("skill install failed: "+err.Error(), true)
				break
			}
			m.setFlash("skill "+skill.Name+" installed: "+strings.Join(tildeAll(paths), ", "), false)
		}
	}
	return m, nil
}

func tildeAll(ps []string) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = tildeHome(p)
	}
	return out
}

func (m *Model) resilienceClick(arg string) (tea.Model, tea.Cmd) {
	if m.res == nil {
		return m, nil
	}
	var i int
	fmt.Sscanf(arg, "%d", &i)
	if i < 0 || i >= resRows {
		return m, nil
	}
	if i == m.res.sel {
		return m.resilienceKey(keyMsg("enter"))
	}
	m.res.sel = i
	return m, nil
}

func (m *Model) fallbackLine(agentName, model string, primaryAgent, primaryModel string, handoffs int, resume time.Time) string {
	var parts []string
	if primaryAgent != "" && (primaryAgent != agentName || primaryModel != model) {
		parts = append(parts, sGold.Render("↯ fallback")+sFaint.Render(" from "+primaryAgent+" · "+m.modelName(primaryAgent, primaryModel)+fmt.Sprintf(" · %d handoff(s)", handoffs)))
	}
	if !resume.IsZero() {
		parts = append(parts, sLavender.Render("⏸ resumes at "+resume.Format("15:04")))
	}
	return strings.Join(parts, sFaint.Render("  ·  "))
}
