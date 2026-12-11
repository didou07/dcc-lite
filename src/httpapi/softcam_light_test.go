package httpapi

import (
	"strings"
	"testing"
	"time"
)

func TestLightSoftcamReplyKeepsProcessesAndLink(t *testing.T) {
	out := "link=/etc/init.d/softcam.oscam\n@@ps\nproc=812 /usr/bin/oscam -b -c /etc/tuxbox/config\nlisten=812 8888,15000\n"
	info := parseSoftcamInfo(out)
	if info.Link != "/etc/init.d/softcam.oscam" || len(info.Procs) != 1 || info.Procs[0].PID != 812 {
		t.Fatalf("unexpected parse: %+v", info)
	}
	if len(info.Procs[0].Ports) != 2 || len(info.Running) != 1 || info.Running[0] != "oscam" {
		t.Fatalf("ports/running lost: %+v", info)
	}
	if !strings.HasPrefix(softcamLightCommand, "[ -L /etc/init.d/softcam ]") || !strings.Contains(softcamLightCommand, "@@ps") {
		t.Fatal("light command lost its link or process section")
	}
}

func TestSoftcamSnapshotExpires(t *testing.T) {
	const id = "snapshot-test"
	softcamSnapshots.Store(id, softcamSnapshot{info: softcamInfo{Cams: []string{"oscam"}}, at: time.Now()})
	if info, ok := softcamSnapshotFor(id); !ok || len(info.Cams) != 1 {
		t.Fatal("a fresh snapshot was not reused")
	}
	softcamSnapshots.Store(id, softcamSnapshot{at: time.Now().Add(-softcamSnapshotTTL - time.Minute)})
	if _, ok := softcamSnapshotFor(id); ok {
		t.Fatal("an expired snapshot was reused")
	}
	if _, ok := softcamSnapshotFor("never-seen"); ok {
		t.Fatal("a snapshot appeared out of nowhere")
	}
}
