package main

import (
	"errors"
	"fmt"
	"strings"

	"seraph/internal/agent"
	"seraph/internal/skill"
	t "seraph/internal/theme"
)

func cmdSkill(args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "install":
		paths, err := skill.Install()
		for _, p := range paths {
			fmt.Println(t.FG(t.Mint).Render("✓ ") + p)
		}
		return err
	case "show":
		fmt.Print(skill.Raw())
		return nil
	case "status":
		inst, cur := skill.Status()
		state := "not installed (seraph skill install)"
		switch {
		case inst && cur:
			state = "installed, up to date"
		case inst:
			state = "installed, outdated (seraph skill install updates it)"
		}
		fmt.Printf("%s %s\n", skill.Name, state)
		for _, p := range skill.Targets() {
			fmt.Println("  " + p)
		}
		return nil
	}
	return errors.New("usage: seraph skill install|show|status")
}

func cmdFallback(args []string) error {
	mgr, stg, err := openManager()
	if err != nil {
		return err
	}
	defer func() { mgr.Close(); stg.close() }()
	r := mgr.Resilience()
	if len(args) > 0 {
		switch args[0] {
		case "on":
			r.Fallback = true
		case "off":
			r.Fallback = false
		case "journal":
			if len(args) < 2 || (args[1] != "on" && args[1] != "off") {
				return errors.New("usage: seraph fallback journal on|off")
			}
			r.Journal = args[1] == "on"
		case "resume":
			if len(args) < 2 || (args[1] != "on" && args[1] != "off") {
				return errors.New("usage: seraph fallback resume on|off")
			}
			r.AutoResume = args[1] == "on"
		case "clear":
			for _, a := range agent.Names() {
				mgr.ClearLimited(a)
			}
			fmt.Println("limit flags cleared")
			return nil
		case "set":
			if len(args) < 2 {
				return errors.New("usage: seraph fallback set <agent>[:<model>]   e.g. cursor:gpt-5, claude:claude-sonnet-5-5")
			}
			a, md, _ := strings.Cut(args[1], ":")
			if _, err := agent.Get(a); err != nil {
				return err
			}
			r.Agent, r.Model, r.Fallback = a, md, true
		default:
			return errors.New("usage: seraph fallback [on|off|set <agent>[:<model>]|journal on|off|resume on|off|clear]")
		}
		if err := mgr.SetResilience(r); err != nil {
			return err
		}
	}
	onoff := map[bool]string{true: "on", false: "off"}
	fmt.Printf("fallback        %s → %s · %s\n", onoff[r.Fallback], r.Agent, firstNonEmptyArg(r.Model, "default"))
	fmt.Printf("handoff journal %s\n", onoff[r.Journal])
	fmt.Printf("auto resume     %s\n", onoff[r.AutoResume])
	for _, a := range agent.Names() {
		if l, ok := mgr.LimitedUntil(a); ok {
			fmt.Printf("%s out of usage until %s (%s)\n", a, l.Until.Format("Mon 15:04"), l.Reason)
		}
	}
	return nil
}

func firstNonEmptyArg(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}
