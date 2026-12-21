package orch

import (
	"context"
	"testing"
	"time"

	"seraph/internal/agent"
	"seraph/internal/store"
)

func TestRefreshLimitsKeepsLastSnapshot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SERAPH_HOME", t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("CODEX_HOME", home)
	t.Setenv("PATH", t.TempDir())
	st, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m, err := New(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	snap := agent.Limits{Agent: "claude", Windows: []agent.Limit{{Window: "five_hour", Utilization: 0.5}}, Captured: time.Now().Add(-time.Hour)}
	m.StoreLimits(snap)
	m.RefreshLimits(context.Background())
	got, ok := m.Limits("claude")
	if !ok || len(got.Windows) != 1 || got.Windows[0].Utilization != 0.5 {
		t.Fatalf("snapshot lost: %+v ok=%v", got, ok)
	}
}
