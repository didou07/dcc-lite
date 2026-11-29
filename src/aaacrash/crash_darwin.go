//go:build darwin

package crashlog

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// Notify prints the crash to the terminal and shows a dialog through osascript.
func Notify(title, text string) {
	defer func() { _ = recover() }()
	fmt.Fprintf(os.Stderr, "%s: %s\n", title, text)
	p, err := exec.LookPath("osascript")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_ = exec.CommandContext(ctx, p,
		"-e", "on run argv",
		"-e", `display dialog (item 1 of argv) with title (item 2 of argv) buttons {"OK"} default button "OK" with icon stop`,
		"-e", "end run", text, title).Run()
}
