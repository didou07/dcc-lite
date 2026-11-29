//go:build linux

package crashlog

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// Notify prints the crash to the terminal and, in a graphical session, shows a dialog.
func Notify(title, text string) {
	defer func() { _ = recover() }()
	fmt.Fprintf(os.Stderr, "%s: %s\n", title, text)
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if p, err := exec.LookPath("zenity"); err == nil {
		if exec.CommandContext(ctx, p, "--error", "--no-markup", "--title", title, "--text", text).Run() == nil {
			return
		}
	}
	if p, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.CommandContext(ctx, p, "-u", "critical", title, text).Run()
	}
}
