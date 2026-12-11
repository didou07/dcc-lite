package httpapi

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyslogPathOK(t *testing.T) {
	good := []string{
		"/home/root/logs/enigma2_crash_1700000000.log",
		"/home/root/logs/Enigma2-20240101-120000.log",
		"/media/hdd/enigma2_crash_1.log",
		"/tmp/enigma2.log",
		"/media/hdd/logs/enigma2_crash_1.log",
	}
	bad := []string{
		"/etc/passwd",
		"/home/root/logs/../../etc/enigma2.log",
		"/media/../enigma2.log",
		"/home/root/logs/other.log",
		"/home/root/logs/enigma2_crash_1.sh",
		"/home/root/logs/sub/enigma2.log",
		"/media/hdd/logs/sub/enigma2.log",
		"/tmp/enigma2.log;reboot",
		"/tmp/enigma2'.log",
	}
	for _, p := range good {
		if !syslogPathOK(p) {
			t.Errorf("%q should be allowed", p)
		}
	}
	for _, p := range bad {
		if syslogPathOK(p) {
			t.Errorf("%q must be refused", p)
		}
	}
}

func TestSyslogCommandsAreSingleLineAndShellValid(t *testing.T) {
	cmds := map[string]string{
		"list":   syslogListCommand,
		"dmesg":  syslogReadCommand("dmesg", "", 500, syslogViewCap),
		"syslog": syslogReadCommand("syslog", "", 500, syslogViewCap),
		"file":   syslogReadCommand("file", "/tmp/enigma2.log", 500, syslogViewCap),
	}
	for name, c := range cmds {
		if strings.ContainsAny(c, "\r\n\x00") || len(c) > 6000 {
			t.Errorf("%s is not a valid single Telnet command (%d bytes)", name, len(c))
		}
		if sh, err := exec.LookPath("sh"); err == nil {
			if out, err := exec.Command(sh, "-n", "-c", c).CombinedOutput(); err != nil {
				t.Errorf("%s: invalid shell: %v %s", name, err, out)
			}
		}
	}
}

func TestSyslogFileCommandRuns(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "enigma2.log")
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		b.WriteString("line " + strings.Repeat("x", i%7) + "\n")
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("sh", "-c", syslogReadCommand("file", file, 50, syslogViewCap)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	res := parseSyslogRead(string(out))
	if res.Total != 300 || res.Size != int64(b.Len()) || strings.Count(res.Text, "\n") != 50 {
		t.Fatalf("unexpected result: total=%d size=%d lines=%d", res.Total, res.Size, strings.Count(res.Text, "\n"))
	}
	out, _ = exec.Command("sh", "-c", syslogReadCommand("file", filepath.Join(dir, "none.log"), 50, syslogViewCap)).CombinedOutput()
	if !parseSyslogRead(string(out)).Missing {
		t.Fatal("a missing file must be reported as missing")
	}
}

func TestSyslogListParse(t *testing.T) {
	out := "@@f|100|2048|/home/root/logs/enigma2_crash_1.log\r\n@@f|300| 77|/tmp/enigma2.log\n@@f|200|5|/etc/passwd\n@@f|100|2048|/home/root/logs/enigma2_crash_1.log\nnoise\n"
	files := parseSyslogList(out)
	if len(files) != 2 || files[0].Path != "/tmp/enigma2.log" || files[0].Kind != "enigma2" || files[1].Kind != "crash" || files[0].Size != 77 {
		t.Fatalf("unexpected list: %+v", files)
	}
}

func TestSyslogListCommandFindsFiles(t *testing.T) {
	// fixed directories, so only the shell and glob logic are exercised
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "enigma2_crash_1.log"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := strings.ReplaceAll(syslogListCommand, "/home/root/logs", dir)
	out, err := exec.Command("sh", "-c", cmd).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "@@f|") || !strings.Contains(string(out), "enigma2_crash_1.log") {
		t.Fatalf("%v %s", err, out)
	}
}

func TestSyslogFallsBackToJournal(t *testing.T) {
	if c := syslogReadCommand("syslog", "", 500, syslogViewCap); !strings.Contains(c, "journalctl") || !strings.Contains(c, "-n 501") {
		t.Fatalf("the system log has no journal fallback: %s", c)
	}
}

func TestTimerSpanOK(t *testing.T) {
	cases := []struct {
		begin, end int64
		zap, want  bool
	}{
		{100, 200, false, true},
		{100, 200, true, true},
		{100, 100, true, true},
		{100, 100, false, false},
		{100, 99, true, false},
		{0, 100, false, false},
	}
	for _, c := range cases {
		if got := timerSpanOK(c.begin, c.end, c.zap); got != c.want {
			t.Errorf("timerSpanOK(%d, %d, zap=%v) = %v, want %v", c.begin, c.end, c.zap, got, c.want)
		}
	}
}
