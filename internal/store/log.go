package store

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func LogPath() string { return filepath.Join(Home(), "seraph.log") }

func LogLine(format string, args ...any) {
	f, err := os.OpenFile(LogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s pid=%d %s\n", time.Now().Format(time.RFC3339), os.Getpid(), fmt.Sprintf(format, args...))
}

func CrashLog(where, panicValue, stack string) {
	LogLine("PANIC in %s: %s\n%s", where, panicValue, stack)
}
