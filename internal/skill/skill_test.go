package skill

import (
	"os"
	"strings"
	"testing"
)

func TestProtocolAndInstall(t *testing.T) {
	p := Protocol("/tmp/x/HANDOFF.md")
	if strings.HasPrefix(p, "---") || !strings.Contains(p, "/tmp/x/HANDOFF.md") || !strings.Contains(p, "## Micro-tasks") || strings.Contains(p, "{{JOURNAL}}") {
		t.Fatalf("protocol:\n%s", p)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	_ = os.MkdirAll(home+"/.cursor", 0o755)
	if inst, _ := Status(); inst {
		t.Fatal("nothing installed yet")
	}
	paths, err := Install()
	if err != nil || len(paths) != 2 {
		t.Fatalf("install %v %v", paths, err)
	}
	data, _ := os.ReadFile(paths[0])
	if !strings.HasPrefix(string(data), "---\nname: seraph-handoff") || strings.Contains(string(data), "{{JOURNAL}}") {
		t.Fatalf("installed skill:\n%s", data)
	}
	if inst, cur := Status(); !inst || !cur {
		t.Fatal("status after install")
	}
}
