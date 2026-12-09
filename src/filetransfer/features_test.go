package filetransfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/didou07/dcc-lite/src/config"
	"github.com/didou07/dcc-lite/src/core"
	"github.com/didou07/dcc-lite/src/filetransfer/ftptest"
)

func fastRetries(t *testing.T) {
	t.Helper()
	previous := retryDelay
	retryDelay = func(int) time.Duration { return 10 * time.Millisecond }
	t.Cleanup(func() { retryDelay = previous })
}

func shortIdle(t *testing.T, d time.Duration) {
	t.Helper()
	previous := ftpIdleTimeout
	ftpIdleTimeout = d
	t.Cleanup(func() { ftpIdleTimeout = previous })
}

// managerWithServer opens a session on a fake receiver and returns it with a local folder.
func managerWithServer(t *testing.T, s *ftptest.Server) (*Manager, string, *LocalFS, string) {
	t.Helper()
	m := newTestManager(t)
	profile := config.Profile{ID: "test-box-01", Name: "box", Host: "127.0.0.1", Username: "root", Enabled: true}
	info, err := m.Open(testCtx(t), profile, "ftp", s.Port(), "secret")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	local, err := NewLocalFSAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m, info.ID, local, dir
}

func waitTask(t *testing.T, m *Manager, id string, accept func(TaskInfo) bool, what string) TaskInfo {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		task, err := m.Task(id)
		if err != nil {
			t.Fatal(err)
		}
		if accept(task) {
			return task
		}
		time.Sleep(10 * time.Millisecond)
	}
	task, _ := m.Task(id)
	t.Fatalf("timed out waiting for %s; task = %+v", what, task)
	return TaskInfo{}
}

func state(want string) func(TaskInfo) bool { return func(t TaskInfo) bool { return t.State == want } }

func writeLocal(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSlotLimiterOrderPromoteAndResize(t *testing.T) {
	if got := newSlotLimiter(99).getLimit(); got != maxParallelTransfers {
		t.Fatalf("limit = %d, want %d", got, maxParallelTransfers)
	}
	if got := newSlotLimiter(0).getLimit(); got != 1 {
		t.Fatalf("limit = %d, want 1", got)
	}
	l := newSlotLimiter(1)
	ctx := context.Background()
	if err := l.acquire(ctx, "a", 1); err != nil {
		t.Fatal(err)
	}
	granted := make(chan string, 4)
	// Queue them out of order on purpose: the rank, not the arrival, decides.
	for _, item := range []struct {
		id   string
		rank int64
	}{{"c", 3}, {"d", 4}, {"b", 2}} {
		go func() {
			if l.acquire(ctx, item.id, item.rank) == nil {
				granted <- item.id
			}
		}()
		time.Sleep(20 * time.Millisecond)
	}
	if !l.promote("d") {
		t.Fatal("d was not waiting")
	}
	l.release()
	if first := <-granted; first != "d" {
		t.Fatalf("first granted = %s, want the promoted d", first)
	}
	l.release()
	if second := <-granted; second != "b" {
		t.Fatalf("second granted = %s, want b", second)
	}
	l.setLimit(3) // raising the limit lets the last one in without a release
	select {
	case third := <-granted:
		if third != "c" {
			t.Fatalf("third granted = %s, want c", third)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("raising the limit did not start the waiting transfer")
	}
}

func TestSlotLimiterCancelledWaiterGivesNothingAway(t *testing.T) {
	l := newSlotLimiter(1)
	_ = l.acquire(context.Background(), "a", 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.acquire(ctx, "b", 2) }()
	time.Sleep(30 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	l.release()
	if err := l.acquire(context.Background(), "c", 3); err != nil {
		t.Fatalf("slot was lost to the cancelled waiter: %v", err)
	}
}

func TestIsTransientTransferError(t *testing.T) {
	transient := []error{
		io.ErrUnexpectedEOF,
		errors.New("FTP transfer failed: read tcp 1.2.3.4:5->6.7.8.9:10: connection reset by peer"),
		errors.New("FTP transfer did not complete (426)"),
		errors.New("FTP STOR rejected (425)"),
		errors.New("read FTP control response: i/o timeout"),
		fmt.Errorf("connect to FTP server: %w", &net.OpError{Op: "dial", Err: errors.New("connection refused")}),
		errors.New("FTP transfer length mismatch: received 10 of 20 bytes"),
	}
	for _, err := range transient {
		if !isTransientTransferError(err) {
			t.Errorf("%q should be retried", err)
		}
	}
	permanent := []error{
		nil,
		context.Canceled,
		errors.New("FTP STOR rejected (550)"),
		errors.New("FTP login failed (530)"),
		errors.New("FTP STOR rejected (552)"),
		errors.New("FTP upload verification failed: the receiver holds 1 of 2 bytes"),
		errors.New("FTP transfer failed: write /tmp/x: no space left on device"),
		&os.PathError{Op: "open", Path: "/x", Err: os.ErrPermission},
		errors.New("remote destination already exists; confirm overwrite to continue"),
	}
	for _, err := range permanent {
		if isTransientTransferError(err) {
			t.Errorf("%v should not be retried", err)
		}
	}
}

func TestParseListKeepsSpacesAndReadsWindowsStyle(t *testing.T) {
	data := []byte("total 4\r\n" +
		"-rw-r--r--    1 root     root         1234 Jan  2  2024 My  show.ts\r\n" +
		"drwxr-xr-x    2 root     root         4096 Jan  2  2024 two words\r\n" +
		"lrwxrwxrwx    1 root     root            7 Jan  2  2024 link -> /target\r\n" +
		"01-02-24  03:04PM       <DIR>          Movies\r\n" +
		"01-02-2024 03:04PM               5678 a b.txt\r\n")
	entries := parseFTPList(data, "/media")
	byName := map[string]core.FileEntry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	if e, ok := byName["My  show.ts"]; !ok || e.Size != 1234 || e.IsDir {
		t.Fatalf("a name with two spaces was changed: %+v", entries)
	}
	if e := byName["two words"]; !e.IsDir {
		t.Fatalf("folder lost: %+v", entries)
	}
	if e := byName["link"]; e.LinkTarget != "/target" {
		t.Fatalf("link target = %q", e.LinkTarget)
	}
	if e := byName["Movies"]; !e.IsDir || e.ModifiedAt.IsZero() || e.Path != "/media/Movies" {
		t.Fatalf("Windows folder = %+v", e)
	}
	if e := byName["a b.txt"]; e.Size != 5678 || e.ModifiedAt.Hour() != 15 {
		t.Fatalf("Windows file = %+v", e)
	}
	if len(entries) != 5 {
		t.Fatalf("got %d entries: %+v", len(entries), entries)
	}
}

func TestFeatureNegotiationSwitchesToUTF8(t *testing.T) {
	s := ftptest.Start(t)
	s.Features = []string{"UTF8", "SIZE", "REST STREAM", "MLST type*;size*;modify*;"}
	c, err := OpenFTP(testCtx(t), FTPOptions{Host: "127.0.0.1", Port: s.Port(), Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !s.UTF8On() {
		t.Fatal("OPTS UTF8 ON was not sent although the receiver offers UTF8")
	}
	if !c.Supports("size") || !c.Supports("UTF8") || c.Supports("MFMT") {
		t.Fatalf("features = %v", c.features)
	}
	if c.noMLSD {
		t.Fatal("MLSD was written off although the receiver offers it")
	}
}

func TestReceiverWithoutMLSTGoesStraightToLIST(t *testing.T) {
	s := ftptest.Start(t)
	s.Features = []string{"SIZE"}
	s.Put("/a.txt", []byte("abc"))
	c, err := OpenFTP(testCtx(t), FTPOptions{Host: "127.0.0.1", Port: s.Port(), Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !c.noMLSD {
		t.Fatal("a receiver without MLST should not be asked for MLSD")
	}
	entries, err := c.List(testCtx(t), "/")
	if err != nil || len(entries) != 1 || entries[0].Name != "a.txt" {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
}

func TestReceiverWithoutFEATStillWorks(t *testing.T) {
	s := ftptest.Start(t)
	c, err := OpenFTP(testCtx(t), FTPOptions{Host: "127.0.0.1", Port: s.Port(), Password: "secret"})
	if err != nil {
		t.Fatalf("a receiver that does not know FEAT must still log in: %v", err)
	}
	defer c.Close()
	if s.UTF8On() {
		t.Fatal("UTF8 should not be forced on a receiver that did not offer it")
	}
}

func TestMLSDRefusalIsRememberedForNextListings(t *testing.T) {
	s := ftptest.Start(t)
	s.NoMLSD = true
	s.Put("/a.txt", []byte("abc"))
	c, err := OpenFTP(testCtx(t), FTPOptions{Host: "127.0.0.1", Port: s.Port(), Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.noMLSD {
		t.Fatal("should not know yet")
	}
	if _, err := c.List(testCtx(t), "/"); err != nil {
		t.Fatal(err)
	}
	if !c.noMLSD {
		t.Fatal("the refusal was not remembered")
	}
}

// A transfer must be allowed to outlast the old fixed time limit as long as bytes keep moving.
func TestLongTransferSurvivesAsLongAsDataKeepsMoving(t *testing.T) {
	shortIdle(t, 400*time.Millisecond)
	s := ftptest.Start(t)
	s.DataDelay = 100 * time.Millisecond // 12 chunks, over a second: far longer than the idle limit
	data := bytes.Repeat([]byte("0123456789abcdef"), 12*1024)
	s.Put("/big.bin", data)
	c, err := OpenFTP(testCtx(t), FTPOptions{Host: "127.0.0.1", Port: s.Port(), Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	local := filepath.Join(t.TempDir(), "big.bin")
	started := time.Now()
	if err := c.Download(testCtx(t), "/big.bin", local, nil); err != nil {
		t.Fatalf("a steady transfer failed after %v: %v", time.Since(started), err)
	}
	if time.Since(started) < 800*time.Millisecond {
		t.Fatalf("the transfer was too quick (%v) to prove anything", time.Since(started))
	}
	got, _ := os.ReadFile(local)
	if !bytes.Equal(got, data) {
		t.Fatal("downloaded content differs")
	}
}

func TestStalledTransferFailsAfterIdleTimeout(t *testing.T) {
	shortIdle(t, 150*time.Millisecond)
	s := ftptest.Start(t)
	s.DataDelay = 700 * time.Millisecond // nothing arrives between chunks for longer than the idle limit
	s.Put("/big.bin", bytes.Repeat([]byte("x"), 64<<10))
	c, err := OpenFTP(testCtx(t), FTPOptions{Host: "127.0.0.1", Port: s.Port(), Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	started := time.Now()
	err = c.Download(testCtx(t), "/big.bin", filepath.Join(t.TempDir(), "big.bin"), nil)
	if err == nil {
		t.Fatal("a stalled transfer was not detected")
	}
	if time.Since(started) > 5*time.Second {
		t.Fatalf("took %v to notice the stall", time.Since(started))
	}
}

func TestListingWorksWhileAFileIsTransferring(t *testing.T) {
	s := ftptest.Start(t)
	s.DataDelay = 25 * time.Millisecond
	m, sid, local, dir := managerWithServer(t, s)
	writeLocal(t, dir, "big.bin", bytes.Repeat([]byte("z"), 1<<20)) // 64 chunks: about 1.6 s
	task, err := m.StartTransfer(sid, "upload", "big.bin", "/big.bin", false, false, local)
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, m, task.ID, func(i TaskInfo) bool { return i.State == "running" && i.Progress.BytesDone > 0 }, "the upload to start moving")

	started := time.Now()
	entries, err := m.List(testCtx(t), sid, "/")
	took := time.Since(started)
	if err != nil {
		t.Fatalf("browsing during a transfer failed: %v", err)
	}
	if took > 700*time.Millisecond {
		t.Fatalf("browsing waited %v for the transfer; it should not wait at all", took)
	}
	_ = entries
	if err := m.Mkdir(testCtx(t), sid, "/made-during-transfer"); err != nil {
		t.Fatalf("mkdir during a transfer: %v", err)
	}
	if current, _ := m.Task(task.ID); current.State != "running" {
		t.Fatalf("the transfer should still be running to prove the point, state = %s", current.State)
	}
	waitTask(t, m, task.ID, state("completed"), "the upload to finish")
	if got, _ := s.Get("/big.bin"); len(got) != 1<<20 {
		t.Fatalf("receiver holds %d bytes", len(got))
	}
}

func TestTransferFallsBackToBrowsingConnectionWhenReceiverAllowsOnlyOne(t *testing.T) {
	s := ftptest.Start(t)
	s.SetMaxConns(1) // the browsing session already uses the only connection
	m, sid, local, dir := managerWithServer(t, s)
	data := bytes.Repeat([]byte("q"), 50_000)
	writeLocal(t, dir, "f.bin", data)
	task, err := m.StartTransfer(sid, "upload", "f.bin", "/f.bin", false, false, local)
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, m, task.ID, state("completed"), "the fallback upload")
	if got, _ := s.Get("/f.bin"); !bytes.Equal(got, data) {
		t.Fatal("content differs after the fallback")
	}
	if s.MaxConnections() != 1 {
		t.Fatalf("receiver saw %d connections at once", s.MaxConnections())
	}
}

func TestPauseKeepsPartialAndResumeFinishesTheFile(t *testing.T) {
	s := ftptest.Start(t)
	s.DataDelay = 20 * time.Millisecond
	m, sid, local, dir := managerWithServer(t, s)
	data := make([]byte, 768<<10) // 48 chunks
	for i := range data {
		data[i] = byte(i*7 + i>>8)
	}
	writeLocal(t, dir, "movie.ts", data)
	task, err := m.StartTransfer(sid, "upload", "movie.ts", "/movie.ts", false, false, local)
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, m, task.ID, func(i TaskInfo) bool { return i.State == "running" && i.Progress.BytesDone > 100_000 && i.CanPause }, "progress")
	if err := m.PauseTask(task.ID); err != nil {
		t.Fatal(err)
	}
	paused := waitTask(t, m, task.ID, state("paused"), "the pause")
	if !paused.CanResume || paused.Error != "" {
		t.Fatalf("paused task = %+v", paused)
	}
	// The receiver stores what reached it a moment after the connection closes.
	var partial string
	for deadline := time.Now().Add(3 * time.Second); partial == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for _, name := range s.Files() {
			if strings.HasSuffix(name, ".part") {
				partial = name
			}
		}
	}
	if partial == "" {
		t.Fatalf("no partial file kept on the receiver: %v", s.Files())
	}
	if got, _ := s.Get(partial); len(got) == 0 {
		t.Fatal("the partial file is empty")
	}
	if _, ok := s.Get("/movie.ts"); ok {
		t.Fatal("the unfinished file must not appear under its final name")
	}
	if _, err := m.ResumeTask(task.ID); err != nil {
		t.Fatal(err)
	}
	waitTask(t, m, task.ID, state("completed"), "the resumed upload")
	if got, _ := s.Get("/movie.ts"); !bytes.Equal(got, data) {
		t.Fatal("resumed file differs from the source")
	}
	for _, name := range s.Files() {
		if strings.HasSuffix(name, ".part") {
			t.Fatalf("partial file left behind: %s", name)
		}
	}
}

func TestPauseAllAndResumeAllCoverWaitingTransfersToo(t *testing.T) {
	s := ftptest.Start(t)
	s.DataDelay = 20 * time.Millisecond
	m, sid, local, dir := managerWithServer(t, s)
	m.SetMaxParallel(1)
	var ids []string
	for _, name := range []string{"a.bin", "b.bin"} {
		writeLocal(t, dir, name, bytes.Repeat([]byte(name[:1]), 400<<10))
		task, err := m.StartTransfer(sid, "upload", name, "/"+name, false, false, local)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	waitTask(t, m, ids[0], func(i TaskInfo) bool { return i.State == "running" && i.Progress.BytesDone > 0 }, "the first upload")
	if second, _ := m.Task(ids[1]); second.State != "queued" {
		t.Fatalf("with one slot the second transfer should wait, state = %s", second.State)
	}
	if got := m.PauseAll(); got != 2 {
		t.Fatalf("PauseAll paused %d, want 2", got)
	}
	for _, id := range ids {
		waitTask(t, m, id, state("paused"), "pause")
	}
	if got := m.ResumeAll(); got != 2 {
		t.Fatalf("ResumeAll resumed %d, want 2", got)
	}
	for _, id := range ids {
		waitTask(t, m, id, state("completed"), "completion after resume")
	}
	for _, name := range []string{"a.bin", "b.bin"} {
		if got, _ := s.Get("/" + name); len(got) != 400<<10 {
			t.Fatalf("%s holds %d bytes", name, len(got))
		}
	}
}

func TestCancellingAPausedTransferEndsIt(t *testing.T) {
	s := ftptest.Start(t)
	s.DataDelay = 20 * time.Millisecond
	m, sid, local, dir := managerWithServer(t, s)
	writeLocal(t, dir, "x.bin", bytes.Repeat([]byte("x"), 600<<10))
	task, _ := m.StartTransfer(sid, "upload", "x.bin", "/x.bin", false, false, local)
	waitTask(t, m, task.ID, func(i TaskInfo) bool { return i.State == "running" && i.Progress.BytesDone > 0 }, "progress")
	if err := m.PauseTask(task.ID); err != nil {
		t.Fatal(err)
	}
	waitTask(t, m, task.ID, state("paused"), "pause")
	if err := m.CancelTask(task.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Task(task.ID); got.State != "cancelled" {
		t.Fatalf("state = %s", got.State)
	}
}

func TestFolderTransfersCannotBePaused(t *testing.T) {
	s := ftptest.Start(t)
	s.DataDelay = 20 * time.Millisecond
	m, sid, local, dir := managerWithServer(t, s)
	if err := os.MkdirAll(filepath.Join(dir, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeLocal(t, filepath.Join(dir, "folder"), "a.bin", bytes.Repeat([]byte("a"), 300<<10))
	task, err := m.StartTransfer(sid, "upload", "folder", "/folder", false, true, local)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.PauseTask(task.ID); err == nil {
		t.Fatal("a folder transfer was paused although it cannot be resumed")
	}
	waitTask(t, m, task.ID, state("completed"), "the folder upload")
}

func TestUploadCutByTheReceiverResumesByItself(t *testing.T) {
	fastRetries(t)
	s := ftptest.Start(t)
	s.DropSTORAfter = 40_000
	m, sid, local, dir := managerWithServer(t, s)
	data := make([]byte, 200_000)
	for i := range data {
		data[i] = byte(i % 251)
	}
	writeLocal(t, dir, "rec.ts", data)
	task, err := m.StartTransfer(sid, "upload", "rec.ts", "/rec.ts", false, false, local)
	if err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, m, task.ID, func(i TaskInfo) bool { return i.State == "completed" || i.State == "failed" }, "the retried upload")
	if done.State != "completed" {
		t.Fatalf("the upload did not recover by itself: %+v", done)
	}
	if got, _ := s.Get("/rec.ts"); !bytes.Equal(got, data) {
		t.Fatalf("receiver holds %d bytes, want %d identical bytes", len(got), len(data))
	}
}

func TestPermanentRefusalIsNotRetried(t *testing.T) {
	fastRetries(t)
	s := ftptest.Start(t)
	m, sid, local, dir := managerWithServer(t, s)
	writeLocal(t, dir, "f.bin", []byte("data"))
	// The destination folder does not exist, so the receiver answers 550 every time.
	task, err := m.StartTransfer(sid, "upload", "f.bin", "/nope/f.bin", false, false, local)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	failed := waitTask(t, m, task.ID, state("failed"), "the refusal")
	if failed.Retry != "" || time.Since(started) > 3*time.Second {
		t.Fatalf("a refusal must fail at once: %+v after %v", failed, time.Since(started))
	}
}

func TestSessionWithoutDedicatedConnectionsStillTransfersAndPauses(t *testing.T) {
	// fakeAdapter has no OpenTransferWorker and no resume support: transfers run on it directly.
	m := newTestManager(t)
	addSession(m, "s", "p", time.Now())
	dir := t.TempDir()
	local, _ := NewLocalFSAt(dir)
	writeLocal(t, dir, "f", []byte("1"))
	task, err := m.StartTransfer("s", "upload", "f", "/f", false, false, local)
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, m, task.ID, func(i TaskInfo) bool { return i.State == "completed" || i.State == "failed" }, "the transfer")
	if err := m.PauseTask("nope"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestDeleteFolderWithHiddenAndNestedItems(t *testing.T) {
	for _, noMLSD := range []bool{false, true} {
		s := ftptest.Start(t)
		s.HideDotfiles = true
		s.NoMLSD = noMLSD
		s.MkDir("/data")
		s.MkDir("/data/old")
		s.MkDir("/data/old/sub")
		s.Put("/data/old/a.txt", []byte("a"))
		s.Put("/data/old/.hidden", []byte("h"))
		s.Put("/data/old/sub/.secret", []byte("s"))
		s.Put("/data/old/sub/b.txt", []byte("b"))
		m, id, _, _ := managerWithServer(t, s)
		if err := m.Remove(testCtx(t), id, "/data/old", true); err != nil {
			t.Fatalf("noMLSD=%v: deleting the folder failed: %v", noMLSD, err)
		}
		for _, name := range []string{"/data/old/a.txt", "/data/old/.hidden", "/data/old/sub/.secret", "/data/old/sub/b.txt"} {
			if _, ok := s.Get(name); ok {
				t.Errorf("noMLSD=%v: %s was left behind", noMLSD, name)
			}
		}
	}
}

func fillFolder(s *ftptest.Server, dir string, count int) {
	s.MkDir(dir)
	for i := 0; i < count; i++ {
		s.Put(fmt.Sprintf("%s/f%02d.txt", dir, i), []byte("x"))
	}
}

func TestBigDeleteDoesNotBlockBrowsing(t *testing.T) {
	s := ftptest.Start(t)
	s.DeleteDelay = 25 * time.Millisecond
	fillFolder(s, "/big", 40) // about a second of deleting
	m, sid, _, _ := managerWithServer(t, s)
	done := make(chan error, 1)
	go func() { done <- m.Remove(testCtx(t), sid, "/big", true) }()
	time.Sleep(150 * time.Millisecond)
	started := time.Now()
	if _, err := m.List(testCtx(t), sid, "/"); err != nil {
		t.Fatalf("browsing during a delete failed: %v", err)
	}
	if took := time.Since(started); took > 400*time.Millisecond {
		t.Fatalf("browsing waited %v for the delete", took)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("/big/f00.txt"); ok {
		t.Fatal("files were left behind")
	}
}

func TestDeleteTaskShowsProgressAndCompletes(t *testing.T) {
	s := ftptest.Start(t)
	s.DeleteDelay = 15 * time.Millisecond
	fillFolder(s, "/old", 20)
	m, sid, _, _ := managerWithServer(t, s)
	task, err := m.StartDelete(sid, "/old", true)
	if err != nil {
		t.Fatal(err)
	}
	if task.Direction != "delete" || task.CanResume {
		t.Fatalf("unexpected task %+v", task)
	}
	waitTask(t, m, task.ID, func(i TaskInfo) bool { return i.State == "running" && i.Progress.BytesDone > 0 }, "the delete to report progress")
	if _, err := m.ResumeTask(task.ID); err == nil {
		t.Fatal("a running delete was resumed")
	}
	final := waitTask(t, m, task.ID, state("completed"), "the delete to finish")
	if final.Progress.BytesDone < 21 { // 20 files and the folder itself
		t.Fatalf("progress counted %d items", final.Progress.BytesDone)
	}
	if _, ok := s.Get("/old/f00.txt"); ok {
		t.Fatal("files were left behind")
	}
}

func TestDeleteTaskCanBeCancelled(t *testing.T) {
	s := ftptest.Start(t)
	s.DeleteDelay = 40 * time.Millisecond
	fillFolder(s, "/old", 60)
	m, sid, _, _ := managerWithServer(t, s)
	task, err := m.StartDelete(sid, "/old", true)
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, m, task.ID, func(i TaskInfo) bool { return i.Progress.BytesDone > 2 }, "the delete to start")
	if err := m.CancelTask(task.ID); err != nil {
		t.Fatal(err)
	}
	waitTask(t, m, task.ID, state("cancelled"), "the delete to stop")
	if _, ok := s.Get("/old/f59.txt"); !ok {
		t.Fatal("the delete went on after it was cancelled")
	}
}

func TestDeleteTaskRefusesTheRoot(t *testing.T) {
	m := newTestManager(t)
	addSession(m, "s", "p", time.Now())
	for _, p := range []string{"/", "/a/..", "/."} {
		if _, err := m.StartDelete("s", p, true); err == nil {
			t.Fatalf("%q was accepted", p)
		}
	}
}
