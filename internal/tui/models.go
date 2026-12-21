package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"seraph/internal/agent"
	t "seraph/internal/theme"
)

const (
	DefaultAgentSetting = "default_agent"
	DefaultModelSetting = "default_model"
	cursorModelsKey     = "models:cursor"
)

type catalogMsg struct {
	models []agent.Model
	err    error
}

type modelPicker struct {
	filter textinput.Model
	view   []int
	sel    int
	back   screen
	agent  string
	model  string
	onPick func(agent.Model)
}

var providerColors = map[string]t.RGB{
	"Anthropic":   t.Gold,
	"OpenAI":      t.Mint,
	"Google":      t.Cyan,
	"xAI":         t.Ivory,
	"Cursor":      t.Lavender,
	"Meta":        t.Cyan,
	"DeepSeek":    t.Cyan,
	"Z.ai":        t.Lavender,
	"Moonshot AI": t.Rose,
	"Alibaba":     t.Gold,
}

func agentProvider(agentName, model string) string {
	switch agentName {
	case "cursor":
		if model == "" {
			return "Cursor"
		}
		return agent.ProviderOf(model)
	case "codex":
		return "OpenAI"
	default:
		return "Anthropic"
	}
}

func providerBadge(p string) string {
	c, ok := providerColors[p]
	if !ok {
		return sFaint.Render(p)
	}
	return t.FG(c).Render(p)
}

func (m *Model) catalog() []agent.Model {
	out := agent.ClaudeModels()
	out = append(out, m.cursorModels...)
	return append(out, agent.CodexModels()...)
}

func (m *Model) loadCatalog() tea.Cmd {
	if len(m.cursorModels) > 0 || m.catalogLoading {
		return nil
	}
	c := m.cache()
	if raw, ok := c.CacheGet(context.Background(), cursorModelsKey); ok {
		var ms []agent.Model
		if json.Unmarshal([]byte(raw), &ms) == nil && len(ms) > 0 {
			m.cursorModels = ms
			return nil
		}
	}
	m.catalogLoading = true
	return func() tea.Msg {
		ms, err := agent.CursorModels(context.Background())
		if err == nil && len(ms) > 0 {
			if raw, jerr := json.Marshal(ms); jerr == nil {
				c.CacheSet(context.Background(), cursorModelsKey, string(raw), time.Hour)
			}
		}
		return catalogMsg{models: ms, err: err}
	}
}

func (m *Model) modelName(agentName, id string) string {
	key := agentName + "\x00" + id
	if v, ok := m.nameMemo[key]; ok {
		return v
	}
	v := agent.ModelName(agentName, id, m.catalog())
	if m.nameMemo == nil {
		m.nameMemo = map[string]string{}
	}
	m.nameMemo[key] = v
	return v
}

func (m *Model) modelLabel() string {
	name := m.modelName(m.opt.Agent, m.opt.Model)
	return agentLabel(m.opt.Agent) + sDim.Render(" · ") + sIvory.Render(trunc(name, 28)) + " " + providerBadge(agentProvider(m.opt.Agent, m.opt.Model))
}

func (m *Model) openModelPicker(back screen, onPick func(agent.Model)) tea.Cmd {
	in := textinput.New()
	in.Prompt = "⌕ "
	in.PromptStyle = sGold
	in.TextStyle = sIvory
	in.PlaceholderStyle = sFaint
	in.Placeholder = "filter by name, id or provider"
	in.CharLimit = 60
	in.Width = max(m.modalWidth()-10, 20)
	curAgent, curModel := m.opt.Agent, m.opt.Model
	if back == scrDetail {
		if s, ok := m.mgr.Get(m.openID); ok {
			curAgent, curModel = s.Agent, s.Model
		}
	}
	m.picker = &modelPicker{filter: in, back: back, onPick: onPick, agent: curAgent, model: curModel}
	m.applyModelFilter()
	for i, idx := range m.picker.view {
		md := m.catalog()[idx]
		if md.Agent == curAgent && md.ID == curModel {
			m.picker.sel = i
		}
	}
	m.scr = scrModels
	return tea.Batch(m.picker.filter.Focus(), m.loadCatalog())
}

func (m *Model) applyModelFilter() {
	p := m.picker
	q := strings.ToLower(strings.TrimSpace(p.filter.Value()))
	p.view = p.view[:0]
	for i, md := range m.catalog() {
		hay := strings.ToLower(md.Name + " " + md.ID + " " + md.Provider + " " + md.Agent)
		ok := true
		for _, word := range strings.Fields(q) {
			if !strings.Contains(hay, word) {
				ok = false
				break
			}
		}
		if ok {
			p.view = append(p.view, i)
		}
	}
	p.sel = min(p.sel, max(len(p.view)-1, 0))
}

func (m *Model) pickModel(md agent.Model) {
	p := m.picker
	m.picker = nil
	m.scr = p.back
	if p.onPick != nil {
		p.onPick(md)
	}
}

func (m *Model) setDefaultModel(md agent.Model) {
	m.opt.Agent, m.opt.Model = md.Agent, md.ID
	_ = m.mgr.Store().SetSetting(DefaultAgentSetting, md.Agent)
	_ = m.mgr.Store().SetSetting(DefaultModelSetting, md.ID)
	if md.ID == "" {
		_ = m.mgr.Store().SetSetting(DefaultModelSetting, "")
	}
	m.mgr.SetDefaults(m.defaults())
	m.setFlash("model: "+md.Name+" ("+md.Provider+", via "+md.Agent+")", false)
}

func (m *Model) modelsKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := m.picker
	switch k.String() {
	case "esc":
		if p.filter.Value() != "" {
			p.filter.SetValue("")
			m.applyModelFilter()
			return m, nil
		}
		m.picker = nil
		m.scr = p.back
		if m.scr == scrDetail {
			return m, m.fi.Focus()
		}
		return m, nil
	case "up", "ctrl+p":
		p.sel = max(p.sel-1, 0)
		return m, nil
	case "down", "ctrl+n":
		p.sel = min(p.sel+1, max(len(p.view)-1, 0))
		return m, nil
	case "pgup":
		p.sel = max(p.sel-10, 0)
		return m, nil
	case "pgdown":
		p.sel = min(p.sel+10, max(len(p.view)-1, 0))
		return m, nil
	case "enter":
		if len(p.view) > 0 {
			m.pickModel(m.catalog()[p.view[p.sel]])
		}
		return m, nil
	}
	var cmd tea.Cmd
	p.filter, cmd = p.filter.Update(k)
	m.applyModelFilter()
	return m, cmd
}

func (m *Model) modelClick(arg string) (tea.Model, tea.Cmd) {
	p := m.picker
	if p == nil {
		return m, nil
	}
	var i int
	fmt.Sscanf(arg, "%d", &i)
	if i < 0 || i >= len(p.view) {
		return m, nil
	}
	if i == p.sel {
		m.pickModel(m.catalog()[p.view[i]])
		return m, nil
	}
	p.sel = i
	return m, nil
}

func (m *Model) modelPickerView() string {
	p := m.picker
	w := m.modalWidth() - 4
	cat := m.catalog()
	var rows []string
	selRow := 0
	lastAgent := ""
	for vi, idx := range p.view {
		md := cat[idx]
		if md.Agent != lastAgent {
			head := sGoldB.Render("✻ CLAUDE CODE")
			switch md.Agent {
			case "cursor":
				head = t.FG(t.Cyan).Bold(true).Render("◆ CURSOR")
			case "codex":
				head = t.FG(t.Mint).Bold(true).Render("⬡ CODEX")
			}
			rows = append(rows, "", head)
			lastAgent = md.Agent
		}
		cur := "  "
		if md.Agent == p.agent && md.ID == p.model {
			cur = sMint.Render("✓ ")
		}
		cursor, style := "  ", sIvory
		if vi == p.sel {
			cursor, style = sGold.Render("› "), sGoldB
			selRow = len(rows)
		} else if m.hover == fmt.Sprintf("model:%d", vi) {
			style = sLavender
		}
		nameW := min(max(w-40, 14), 34)
		id := md.ID
		if id == "" {
			id = "(no --model)"
		}
		line := cursor + cur + style.Render(fmt.Sprintf("%-*s", nameW, trunc(md.Name, nameW))) + " " +
			lipgloss.NewStyle().Width(12).Render(providerBadge(md.Provider)) + " " + sFaint.Render(trunc(id, max(w-nameW-19, 6)))
		rows = append(rows, m.mark(fmt.Sprintf("model:%d", vi), line))
	}
	if len(p.view) == 0 {
		rows = append(rows, "", sDim.Render("  nothing matches"))
	}
	if m.catalogLoading {
		rows = append(rows, "", sCyan.Render("  "+sparkle[(m.frame/3)%len(sparkle)]+" loading models…"))
	}
	if m.catalogErr != "" {
		rows = append(rows, "", sRose.Render("  ✗ cursor: "+trunc(m.catalogErr, w-14)))
	}
	limit := max(m.h-16, 6)
	rows = fitLines(rows, selRow, limit)
	body := p.filter.View() + "\n" + strings.Join(rows, "\n") + "\n\n" +
		m.limitsLine(w) + "\n\n" +
		hints(w, m.chip("enter", "⏎", "use"), key("↑↓ pgup pgdn", "move"), key("type", "filter"), m.chip("esc", "esc", "back"))
	return modal(fmt.Sprintf("⟡ MODEL · %d available", len(cat)), body, m.modalWidth())
}

func limitBar(util float64, cells int) string {
	util = math.Min(math.Max(util, 0), 1)
	filled := int(math.Round(util * float64(cells)))
	style := sMint
	switch {
	case util >= 0.85:
		style = sRose
	case util >= 0.6:
		style = sGold
	}
	return style.Render(strings.Repeat("▰", filled)) + sFaint.Render(strings.Repeat("▱", cells-filled))
}

func untilText(ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	d := time.Until(ts)
	switch {
	case d <= 0:
		return "reset"
	case d < time.Hour:
		return fmt.Sprintf("↻%dm", int(d.Minutes())+1)
	case d < 48*time.Hour:
		return fmt.Sprintf("↻%dh", int(d.Hours()+0.5))
	}
	return fmt.Sprintf("↻%dd", int(d.Hours()/24+0.5))
}

func (m *Model) agentLimits(name string, cells int, withReset bool) string {
	l, ok := m.stats.limits[name]
	if !ok || len(l.Windows) == 0 {
		return sFaint.Render("no data yet")
	}
	var parts []string
	for _, w := range l.Windows {
		s := sDim.Render(agent.WindowLabel(w.Window)+" ") + limitBar(w.Utilization, cells) + " " + sIvory.Render(fmt.Sprintf("%d%%", int(math.Round(w.Utilization*100))))
		if withReset {
			if u := untilText(w.ResetsAt); u != "" {
				s += sFaint.Render(" " + u)
			}
		}
		parts = append(parts, s)
	}
	out := strings.Join(parts, sFaint.Render("  ·  "))
	if age := time.Since(l.Captured); age > 15*time.Minute {
		out += sFaint.Render("  (" + ago(l.Captured) + " ago)")
	}
	return out
}

func (m *Model) agentPercents(name string) string {
	return m.agentPercentsForm(name, true, true)
}

func (m *Model) agentPercentsForm(name string, labels, age bool) string {
	l, ok := m.stats.limits[name]
	if !ok || len(l.Windows) == 0 {
		return sFaint.Render("—")
	}
	var parts []string
	for _, w := range l.Windows {
		pct := sIvory.Render(fmt.Sprintf("%d%%", int(math.Round(w.Utilization*100))))
		if labels {
			parts = append(parts, sDim.Render(agent.WindowLabel(w.Window)+" ")+pct)
		} else {
			parts = append(parts, pct)
		}
	}
	sep := sFaint.Render(" ")
	if !labels {
		sep = sFaint.Render("/")
	}
	out := strings.Join(parts, sep)
	if age {
		if d := time.Since(l.Captured); d > 15*time.Minute {
			out += sFaint.Render(" " + ago(l.Captured))
		}
	}
	return out
}

func (m *Model) agentPeak(name string) string {
	l, ok := m.stats.limits[name]
	if !ok || len(l.Windows) == 0 {
		return sFaint.Render("—")
	}
	peak := 0.0
	for _, w := range l.Windows {
		if w.Utilization > peak {
			peak = w.Utilization
		}
	}
	return sIvory.Render(fmt.Sprintf("%d%%", int(math.Round(peak*100))))
}

func (m *Model) limitsLine(w int) string {
	if m.h < 26 {
		return m.fitLimits(w)
	}
	var lines []string
	for _, name := range agent.Names() {
		line := agentGlyph(name) + " " + m.agentLimits(name, 6, true)
		if name == "cursor" && m.cursorPlan != "" {
			line += sFaint.Render("  ") + sDim.Render(m.cursorPlan)
		}
		if lipgloss.Width(line) > w {
			line = agentGlyph(name) + " " + m.agentLimits(name, 4, false)
		}
		if lipgloss.Width(line) > w {
			line = agentGlyph(name) + " " + m.agentPercents(name)
		}
		if lipgloss.Width(line) > w {
			line = ansi.Truncate(line, w, "…")
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) compactLimits() string {
	return m.fitLimits(0)
}

func (m *Model) fitLimits(w int) string {
	forms := []string{m.limitsForm(true, true), m.limitsForm(false, true), m.limitsForm(false, false), m.peakLimits()}
	for _, line := range forms {
		if w <= 0 || lipgloss.Width(line) <= w {
			return line
		}
	}
	line := forms[len(forms)-1]
	if w > 0 && lipgloss.Width(line) > w {
		return ansi.Truncate(line, w, "…")
	}
	return line
}

func (m *Model) limitsForm(labels, age bool) string {
	var parts []string
	for _, name := range agent.Names() {
		parts = append(parts, agentGlyph(name)+" "+m.agentPercentsForm(name, labels, age))
	}
	gap := "   "
	if !labels {
		gap = "  "
	}
	return strings.Join(parts, sFaint.Render(gap))
}

func (m *Model) peakLimits() string {
	var parts []string
	for _, name := range agent.Names() {
		parts = append(parts, agentGlyph(name)+" "+m.agentPeak(name))
	}
	return strings.Join(parts, sFaint.Render("  "))
}
