package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"seraph/internal/md"
	"seraph/internal/orch"
	"seraph/internal/store"
	"seraph/internal/team"
	"seraph/internal/workspace"
)

type viewMode int

const (
	viewCommand viewMode = iota
	viewBoard
)

const ViewSetting = "home_view"

type cmdKind int

const (
	cmdTeam cmdKind = iota
	cmdMission
	cmdSolo
)

type cmdItem struct {
	kind    cmdKind
	s       store.Session
	ms      store.Mission
	urgency int
}

func (it cmdItem) key() string {
	if it.kind == cmdMission {
		return "m:" + it.ms.ID
	}
	return "s:" + it.s.ID
}

func (m *Model) commandItems() (conductors, solos []cmdItem) {
	for _, s := range m.mgr.Sessions() {
		if m.project != nil && s.ProjectID != m.project.ID {
			continue
		}
		switch {
		case s.Role == "orchestrator":
			it := cmdItem{kind: cmdTeam, s: s}
			it.urgency = m.sessionUrgency(s)
			for _, x := range m.mgr.TeamMembers(s.ID) {
				if u := m.sessionUrgency(x); u < it.urgency {
					it.urgency = u
				}
			}
			conductors = append(conductors, it)
		case s.Role == "" && s.MissionID == "" && s.TeamID == "":
			solos = append(solos, cmdItem{kind: cmdSolo, s: s, urgency: m.sessionUrgency(s)})
		}
	}
	for _, ms := range m.stats.missions {
		if m.project != nil && ms.ProjectID != m.project.ID {
			continue
		}
		it := cmdItem{kind: cmdMission, ms: ms, urgency: 3}
		switch ms.State {
		case store.MissionWaiting, store.MissionBlocked:
			it.urgency = 0
		case store.MissionRunning:
			it.urgency = 1
		case store.MissionCancelled:
			it.urgency = 4
		}
		conductors = append(conductors, it)
	}
	order := func(xs []cmdItem) {
		sort.SliceStable(xs, func(i, j int) bool {
			if xs[i].urgency != xs[j].urgency {
				return xs[i].urgency < xs[j].urgency
			}
			return xs[i].updated().After(xs[j].updated())
		})
	}
	order(conductors)
	order(solos)
	return conductors, solos
}

func (it cmdItem) updated() time.Time {
	if it.kind == cmdMission {
		return it.ms.UpdatedAt
	}
	return it.s.UpdatedAt
}

func (m *Model) sessionUrgency(s store.Session) int {
	switch {
	case m.stats.waitingFor[s.ID] != "":
		return 0
	case s.Status == store.StatusFailed:
		return 0
	case s.Status == store.StatusWorking || s.Status == store.StatusQueued:
		return 1
	case s.Status == store.StatusStopped:
		return 2
	}
	return 3
}

func (m *Model) commandList() []cmdItem {
	c, s := m.commandItems()
	return append(c, s...)
}

func (m *Model) commandCurrent() (cmdItem, bool) {
	items := m.commandList()
	if len(items) == 0 {
		return cmdItem{}, false
	}
	if m.cmdKey != "" {
		for i, it := range items {
			if it.key() == m.cmdKey {
				m.cmdSel = i
				return it, true
			}
		}
	}
	m.cmdSel = min(max(m.cmdSel, 0), len(items)-1)
	m.cmdKey = items[m.cmdSel].key()
	return items[m.cmdSel], true
}

func (m *Model) commandGlyph(it cmdItem) string {
	switch it.kind {
	case cmdMission:
		return map[store.MissionState]string{
			store.MissionRunning: sCyan.Render("⟡"), store.MissionWaiting: sGold.Render("⏸"), store.MissionBlocked: sRose.Render("☩"),
			store.MissionDone: sGold.Render("✦"), store.MissionCancelled: sFaint.Render("–"),
		}[it.ms.State]
	}
	if m.stats.waitingFor[it.s.ID] != "" {
		return sGold.Render("⚿")
	}
	return sessionGlyph(it.s, m.frame)
}

func (m *Model) commandRow(i int, it cmdItem, w int, selected bool) []string {
	cursor, style := "  ", sIvory
	if selected {
		cursor, style = sGold.Render("› "), sGoldB
	} else if m.hover == fmt.Sprintf("cmd:%d", i) {
		style = sLavender
	}
	var icon, title, right, sub string
	switch it.kind {
	case cmdTeam:
		icon = sLavender.Render("⟁ ")
		title = strings.TrimPrefix(it.s.Title, "Orchestrator: ")
		total, running := m.mgr.TeamStats(it.s.ID)
		right = sFaint.Render(fmt.Sprintf("%d", total))
		if running > 0 {
			right = sCyan.Render(fmt.Sprintf("⟡%d", running)) + sFaint.Render(fmt.Sprintf("/%d", total))
		}
		sub = m.teamAttention(it.s)
	case cmdMission:
		icon = sGold.Render("☩ ")
		title = it.ms.Title
		right = sFaint.Render(string(it.ms.Phase))
		switch it.ms.State {
		case store.MissionWaiting:
			sub = sGold.Render("⏸ your call: " + gateName(it.ms.Gate))
		case store.MissionBlocked:
			sub = sRose.Render("☩ " + it.ms.Error)
		}
	case cmdSolo:
		icon = sFaint.Render("◇ ")
		title = it.s.Title
		if ask := m.stats.waitingFor[it.s.ID]; ask != "" {
			sub = sGold.Render("⚿ asks: " + ask)
		}
	}
	nameW := max(w-lipgloss.Width(right)-8, 6)
	line := cursor + m.commandGlyph(it) + " " + icon + style.Render(trunc(title, nameW-2))
	line += strings.Repeat(" ", max(w-lipgloss.Width(line)-lipgloss.Width(right)-1, 1)) + right
	out := []string{m.mark(fmt.Sprintf("cmd:%d", i), line)}
	if sub != "" {
		out = append(out, "      "+ansi.Truncate(sub, max(w-7, 4), "…"))
	}
	return out
}

func (m *Model) teamAttention(lead store.Session) string {
	if w := m.stats.waitingFor[lead.ID]; w != "" {
		return sGold.Render("⚿ asks: " + w)
	}
	for _, x := range m.mgr.TeamMembers(lead.ID) {
		if w := m.stats.waitingFor[x.ID]; w != "" {
			return sGold.Render("⚿ " + team.DisplayName(x) + " asks: " + w)
		}
		if x.Status == store.StatusFailed && x.ID != lead.ID {
			return sRose.Render("✗ " + team.DisplayName(x) + " failed")
		}
	}
	if lead.Status == store.StatusWorking || lead.Status == store.StatusQueued {
		return sDim.Render(prettyLine(firstNonEmptyStr(lead.LastLine, "planning…")))
	}
	return ""
}

func (m *Model) commandView(h int) string {
	conductors, solos := m.commandItems()
	all := append(append([]cmdItem{}, conductors...), solos...)
	if len(all) == 0 {
		return m.emptyView(h)
	}
	cur, _ := m.commandCurrent()
	listW := min(max(m.w*2/5, 34), 56)
	detailW := m.w - listW - 3
	if detailW < 40 {
		listW, detailW = m.w, 0
	}
	var rows []string
	selRow := 0
	rows = append(rows, sLavender.Bold(true).Render(fmt.Sprintf("⟁ CONDUCTORS · %d", len(conductors))))
	if len(conductors) == 0 {
		rows = append(rows, sFaint.Render("  none yet · N starts an orchestrator, M a mission"))
	}
	for i, it := range conductors {
		if i == m.cmdSel {
			selRow = len(rows)
		}
		rows = append(rows, m.commandRow(i, it, listW, i == m.cmdSel)...)
	}
	rows = append(rows, "", sFaint.Bold(true).Render(fmt.Sprintf("◇ SOLO WORKERS · %d", len(solos))))
	if len(solos) == 0 {
		rows = append(rows, sFaint.Render("  none · n summons one"))
	}
	for j, it := range solos {
		i := len(conductors) + j
		if i == m.cmdSel {
			selRow = len(rows)
		}
		rows = append(rows, m.commandRow(i, it, listW, i == m.cmdSel)...)
	}
	rows = fitLines(rows, selRow, h)
	list := lipgloss.NewStyle().Width(listW).Render(strings.Join(rows, "\n"))
	if detailW == 0 {
		return list
	}
	return joinPanels(list, m.commandDetail(cur, detailW, h), detailW, h)
}

func (m *Model) commandDetail(it cmdItem, w, h int) string {
	var head, sub []string
	var tree []string
	answer := ""
	var hintsLine string
	switch it.kind {
	case cmdMission:
		ms := it.ms
		head = append(head, sGoldB.Render("☩ "+trunc(ms.Title, w-24))+"  "+missionStateLabel(ms))
		sub = append(sub, phaseLine(ms, w))
		if ms.Error != "" {
			sub = append(sub, sRose.Render(trunc(ms.Error, w)))
		}
		_, nodes, _ := m.mgr.Mission(ms.ID)
		for _, r := range buildTree(nodes) {
			n := r.node
			role := orch.RoleNames[n.Role]
			tree = append(tree, strings.Repeat("  ", r.depth)+m.nodeStatus(n)+" "+roleStyles[n.Role].Render(role)+" "+sIvory.Render(trunc(n.Title, w/2))+verdictBadge(n.Verdict))
		}
		hintsLine = hints(w, m.chip("enter", "⏎", "open mission"), m.chip("M", "M", "missions"))
	default:
		s := it.s
		if live, ok := m.mgr.Get(s.ID); ok {
			s = live
		}
		title := strings.TrimPrefix(s.Title, "Orchestrator: ")
		icon := "◇ "
		if it.kind == cmdTeam {
			icon = "⟁ "
		}
		head = append(head, sGoldB.Render(icon+trunc(title, w-26))+"  "+statusPill(s.Status, m.frame)+"  "+approvalLabel(orDefault(s.Approval, "safe")))
		where := agentGlyph(s.Agent) + " " + sFaint.Render(m.modelName(s.Agent, s.Model))
		switch {
		case it.kind == cmdTeam && !s.Worktree:
			where += sDim.Render(" · in your checkout on ") + sGoldB.Render(s.Branch)
		case s.Branch != "":
			where += sDim.Render(" · ") + sLavender.Render(s.Branch)
		}
		cost := s.Cost
		if it.kind == cmdTeam {
			for _, x := range m.mgr.TeamMembers(s.ID) {
				if x.ID != s.ID {
					cost += x.Cost
				}
			}
		}
		if cost > 0 {
			where += sFaint.Render(" · " + money(cost))
		}
		sub = append(sub, where)
		if ask := m.stats.waitingFor[s.ID]; ask != "" {
			sub = append(sub, sGoldB.Render("⚿ asks: ")+sIvory.Render(trunc(ask, max(w-10, 10))))
		}
		if it.kind == cmdTeam {
			tree = m.compactTree(s.ID, w)
			hintsLine = hints(w, m.chip("i", "i", "reply"), m.chip("enter", "⏎", "open"), m.chip("T", "T", "tree"), m.chip("v", "v", "diff"), m.chip("x", "x", "stop"))
		} else {
			hintsLine = hints(w, m.chip("i", "i", "reply"), m.chip("enter", "⏎", "open"), m.chip("v", "v", "diff"), m.chip("w", "w", "release"), m.chip("x", "x", "stop"))
		}
		evs, _ := m.mgr.Log(s.ID)
		turns := chatTurns(evs)
		if n := len(turns); n > 0 {
			live := (s.Status == store.StatusWorking || s.Status == store.StatusQueued) && m.mgr.Active(s.ID)
			last := turns[n-1]
			if a, _ := last.answer(); a != "" && !(live && !last.done) {
				answer = a
			} else if n > 1 {
				if a, _ := turns[n-2].answer(); a != "" {
					answer = a
				}
			}
		}
	}
	var lines []string
	lines = append(lines, head...)
	lines = append(lines, sub...)
	if len(tree) > 0 {
		lines = append(lines, "")
		maxTree := max(h/2-len(lines), 3)
		if len(tree) > maxTree {
			tree = append(tree[:maxTree-1], sFaint.Render(fmt.Sprintf("  … %d more · T shows the whole tree", len(tree)-maxTree+1)))
		}
		lines = append(lines, tree...)
	}
	bottom := []string{hintsLine}
	if m.cmdTyping {
		m.cmdInput.Width = max(w-6, 10)
		bottom = []string{m.cmdInput.View(), hints(w, m.chip("enter", "⏎", "send"), m.chip("esc", "esc", "cancel"))}
	}
	room := h - len(lines) - len(bottom) - 2
	if answer != "" && room > 2 {
		lines = append(lines, "", sFaint.Render("── last answer "+strings.Repeat("─", max(w-15, 0))))
		ans := strings.Split(strings.TrimRight(md.Render(answer, w-1), "\n"), "\n")
		if len(ans) > room-1 {
			ans = append(ans[:room-2], sFaint.Render("  … ⏎ opens the full conversation"))
		}
		lines = append(lines, ans...)
	}
	for len(lines) < h-len(bottom) {
		lines = append(lines, "")
	}
	lines = append(lines[:min(len(lines), h-len(bottom))], bottom...)
	return lipgloss.NewStyle().Width(w).MaxHeight(h).Render(strings.Join(lines, "\n"))
}

func (m *Model) compactTree(teamID string, w int) []string {
	all := m.mgr.TeamMembers(teamID)
	kids := map[string][]store.Session{}
	for _, s := range all {
		if live, ok := m.mgr.Get(s.ID); ok {
			s = live
		}
		kids[s.ParentID] = append(kids[s.ParentID], s)
	}
	var out []string
	var walk func(parent string, prefix string)
	walk = func(parent string, prefix string) {
		list := kids[parent]
		for i, s := range list {
			if parent == "" && s.ID != teamID {
				continue
			}
			branch, next := "├─ ", "│  "
			if i == len(list)-1 {
				branch, next = "└─ ", "   "
			}
			name := team.DisplayName(s)
			p := prefix + branch
			if s.ID == teamID {
				name, p, next = "✧ orchestrator", "", ""
			}
			role := ""
			if s.ID != teamID {
				role = sFaint.Render(" · " + strings.ToLower(strings.TrimSpace(strings.SplitN(s.Title, ":", 2)[0])))
			}
			line := sFaint.Render(p) + sessionGlyph(s, m.frame) + " " + sIvory.Render(name) + role
			if a := m.stats.waitingFor[s.ID]; a != "" {
				line += sGold.Render(" ⚿")
			}
			switch {
			case s.Status == store.StatusWorking || s.Status == store.StatusQueued:
				line += sDim.Render("  " + prettyLine(firstNonEmptyStr(s.LastLine, "working…")))
			case s.ID != teamID && m.isMerged(s):
				line += sGold.Render("  ✦ merged")
			}
			out = append(out, ansi.Truncate(line, w, "…"))
			walk(s.ID, prefix+next)
		}
	}
	walk("", "")
	return out
}

func (m *Model) commandKey(key string) (tea.Model, tea.Cmd, bool) {
	items := m.commandList()
	if m.cmdTyping {
		return m, nil, false
	}
	switch key {
	case "up", "k":
		if m.cmdSel > 0 {
			m.cmdSel--
			m.cmdKey = items[m.cmdSel].key()
		}
		return m, nil, true
	case "down", "j":
		if m.cmdSel < len(items)-1 {
			m.cmdSel++
			m.cmdKey = items[m.cmdSel].key()
		}
		return m, nil, true
	case "home":
		if len(items) > 0 {
			m.cmdSel, m.cmdKey = 0, items[0].key()
		}
		return m, nil, true
	case "enter":
		it, ok := m.commandCurrent()
		if !ok {
			return m, nil, true
		}
		if it.kind == cmdMission {
			return m, m.openMissions(it.ms.ID), true
		}
		m.openDetail(it.s.ID)
		return m, textinput.Blink, true
	case "i":
		it, ok := m.commandCurrent()
		if !ok || it.kind == cmdMission {
			return m, nil, true
		}
		m.cmdTyping = true
		m.cmdInput.SetValue("")
		m.cmdInput.Placeholder = "message to " + map[bool]string{true: "the orchestrator", false: "the worker"}[it.kind == cmdTeam]
		return m, m.cmdInput.Focus(), true
	case "T":
		if it, ok := m.commandCurrent(); ok && it.kind != cmdMission && it.s.TeamID != "" {
			return m, m.openTeam(it.s.TeamID, scrBoard), true
		}
		return m, nil, true
	}
	return m, nil, false
}

func (m *Model) commandTypingKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		m.cmdTyping = false
		m.cmdInput.Blur()
		return m, nil
	case "enter":
		text := strings.TrimSpace(m.cmdInput.Value())
		it, ok := m.commandCurrent()
		if text == "" || !ok || it.kind == cmdMission {
			return m, nil
		}
		if err := m.mgr.Followup(it.s.ID, text); err != nil {
			m.setFlash(err.Error(), true)
			return m, nil
		}
		m.cmdTyping = false
		m.cmdInput.Blur()
		m.setFlash("sent to "+map[bool]string{true: "the orchestrator", false: it.s.ID}[it.kind == cmdTeam], false)
		return m, nil
	}
	var cmd tea.Cmd
	m.cmdInput, cmd = m.cmdInput.Update(k)
	return m, cmd
}

func (m *Model) toggleHomeView() {
	if m.view == viewCommand {
		m.view = viewBoard
	} else {
		m.view = viewCommand
	}
	_ = m.mgr.Store().SetSetting(ViewSetting, map[viewMode]string{viewCommand: "command", viewBoard: "board"}[m.view])
}

func (m *Model) commandClick(arg string) (tea.Model, tea.Cmd) {
	var i int
	fmt.Sscanf(arg, "%d", &i)
	items := m.commandList()
	if i < 0 || i >= len(items) {
		return m, nil
	}
	if i == m.cmdSel {
		mm, cmd, _ := m.commandKey("enter")
		return mm, cmd
	}
	m.cmdSel, m.cmdKey = i, items[i].key()
	return m, nil
}

var teamToolVerbs = map[string]string{
	"spawn_agent": "spawning", "wait_agents": "waiting for", "merge_agent": "merging", "read_result": "reading the report of",
	"write_note": "noting in TEAM.md:", "read_notes": "reading TEAM.md", "list_agents": "checking the team", "message": "messaging",
	"stop_agent": "stopping", "start_mission": "starting a mission:", "mission_status": "checking mission",
}

func prettyLine(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "mcp__") {
		return s
	}
	head, rest, _ := strings.Cut(s, " ")
	parts := strings.SplitN(strings.TrimPrefix(head, "mcp__"), "__", 2)
	if len(parts) != 2 {
		return s
	}
	if parts[0] == "seraph_team" {
		if v, ok := teamToolVerbs[parts[1]]; ok {
			return strings.TrimSpace(v + " " + rest)
		}
	}
	return strings.TrimSpace(parts[0] + " · " + parts[1] + " " + rest)
}

func (m *Model) isMerged(s store.Session) bool {
	if s.Branch == "" || s.Base == "" || s.Repo == "" || s.Status == store.StatusWorking {
		return false
	}
	if e, ok := m.mergedMemo[s.ID]; ok && time.Since(e.at) < 3*time.Second {
		return e.v
	}
	v := workspace.IsAncestor(s.Repo, s.Branch, s.Base)
	if m.mergedMemo == nil {
		m.mergedMemo = map[string]mergedEntry{}
	}
	m.mergedMemo[s.ID] = mergedEntry{v: v, at: time.Now()}
	return v
}

type mergedEntry struct {
	v  bool
	at time.Time
}

func (m *Model) commandCounts() string {
	conductors, solos := m.commandItems()
	working, needs := 0, 0
	for _, it := range append(append([]cmdItem{}, conductors...), solos...) {
		switch it.urgency {
		case 0:
			needs++
		case 1:
			working++
		}
	}
	out := sLavender.Render(fmt.Sprintf("⟁ %d conductors", len(conductors))) + sFaint.Render("  ·  ") +
		sFaint.Render(fmt.Sprintf("◇ %d solo", len(solos))) + sFaint.Render("  ·  ") + sCyan.Render(fmt.Sprintf("⟡ %d working", working))
	if needs > 0 {
		out += sFaint.Render("  ·  ") + sRose.Render(fmt.Sprintf("☩ %d need you", needs))
	}
	return out
}
