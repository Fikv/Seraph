package tui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"seraph/internal/agent"
	"seraph/internal/orch"
	"seraph/internal/store"
)

type viewStats struct {
	at              time.Time
	limits          map[string]agent.Limits
	hasLimits       bool
	activeMissions  int
	missions        []store.Mission
	waitingMissions int
	badges          map[string]string
	permissions     []store.Permission
	waitingFor      map[string]string
	teams           map[string]string
	limitBadge      string
}

func (m *Model) refreshStats() {
	s := viewStats{at: time.Now(), permissions: m.stats.permissions, waitingFor: m.stats.waitingFor, limits: map[string]agent.Limits{}}
	for _, name := range agent.Names() {
		if l, ok := m.mgr.Limits(name); ok && len(l.Windows) > 0 {
			s.limits[name] = l
			s.hasLimits = true
		}
	}
	s.limitBadge = m.limitBadge()
	if avail, total, ok := agent.MemAvailableMB(); ok && avail < max(1200, total/6) {
		badge := sGold.Render(fmt.Sprintf("⚠ RAM %d MB free", avail))
		if avail < orch.MinFreeMB {
			badge = sRose.Render(fmt.Sprintf("⚠ RAM %d MB free · new agents wait", avail))
		}
		if s.limitBadge != "" {
			badge = s.limitBadge + "  " + badge
		}
		s.limitBadge = badge
	}
	if all, err := m.mgr.Missions(); err == nil {
		s.missions = all
		for _, ms := range all {
			if m.project != nil && ms.ProjectID != m.project.ID {
				continue
			}
			if ms.Active() {
				s.activeMissions++
			}
			if ms.State == store.MissionWaiting || ms.State == store.MissionBlocked {
				s.waitingMissions++
			}
		}
	}
	s.teams = map[string]string{}
	for _, x := range m.mgr.Sessions() {
		if x.Role == "orchestrator" {
			total, running := m.mgr.TeamStats(x.ID)
			s.teams[x.ID] = fmt.Sprintf("⟁ %d agents", total)
			if running > 0 {
				s.teams[x.ID] += fmt.Sprintf(" (%d working)", running)
			}
		}
	}
	s.badges = map[string]string{}
	if rs, err := m.mgr.Store().Releases(""); err == nil {
		latest := map[string]store.Release{}
		for _, r := range rs {
			latest[r.Kind+":"+r.TargetID] = r
		}
		for k, r := range latest {
			if b := releaseBadge(r, true); b != "" {
				s.badges[strings.TrimPrefix(strings.TrimPrefix(k, store.TargetSession+":"), store.TargetMission+":")] = b
			}
		}
	}
	m.stats = s
}

func (m *Model) followCurrentProject() {
	id := m.mgr.Store().Setting(store.CurrentProjectSetting)
	cur := ""
	if m.project != nil {
		cur = m.project.ID
	}
	if id == cur {
		return
	}
	if id == "" {
		m.useProject(nil)
		return
	}
	if p, ok, _ := m.mgr.Store().Project(id); ok {
		m.useProject(&p)
		m.setFlash("switched to project "+p.Name+" (changed in another terminal)", false)
	}
}

var (
	mouseSeq      = regexp.MustCompile(`\[?<\d+;\d+;\d+[Mm]`)
	mouseFragment = regexp.MustCompile(`^\[?<?[\d;]*[Mm]?$`)
)

const swallowFor = 60 * time.Millisecond

func (m *Model) mouseGarbage(k tea.KeyMsg) bool {
	s := k.String()
	raw := string(k.Runes)
	switch {
	case s == "alt+[" || s == "alt+<":
		m.swallowAt = time.Now()
		return true
	case k.Type != tea.KeyRunes || k.Paste:
		return false
	case mouseSeq.MatchString(raw), strings.Contains(raw, "[<"):
		m.swallowAt = time.Now()
		return true
	case len(k.Runes) > 1 && strings.ContainsAny(raw, "<;") && strings.ContainsAny(raw, "0123456789") && mouseFragment.MatchString(raw):
		m.swallowAt = time.Now()
		return true
	case time.Since(m.swallowAt) < swallowFor && mouseFragment.MatchString(raw):
		m.swallowAt = time.Now()
		return true
	}
	return false
}
