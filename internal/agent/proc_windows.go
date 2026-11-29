//go:build windows

package agent

import (
	"os/exec"
	"time"
)

func configureProcess(cmd *exec.Cmd) {
	cmd.WaitDelay = 5 * time.Second
}

const OOMScore = 0

func afterStart(*exec.Cmd) {}

func MemAvailableMB() (avail, total int, ok bool) { return 0, 0, false }
