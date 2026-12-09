package filetransfer

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/didou07/dcc-lite/src/core"
)

// A transfer that is cut by a flaky network or a busy receiver is retried by itself, resuming
// where it stopped, so the user does not have to babysit a multi-gigabyte recording.
const maxAutoRetries = 4

// retryDelay is a variable so tests can run without waiting.
var retryDelay = func(attempt int) time.Duration {
	return []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second}[min(attempt, 3)]
}

var replyCode = regexp.MustCompile(`\((\d{3})\)`)

// isTransientTransferError tells a cut connection (worth retrying) from a refusal or a local
// problem (not worth retrying: the same thing would happen again).
func isTransientTransferError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) { // our own disk, not the network
		return false
	}
	text := strings.ToLower(err.Error())
	for _, permanent := range []string{
		"no space left", "disk quota", "permission denied", "read-only file system", "already exists",
		"login failed", "unsupported", "verification failed", "is a directory", "not a directory",
		"exceeds", "changed", "no longer available", "invalid ftp", "contains control characters",
	} {
		if strings.Contains(text, permanent) {
			return false
		}
	}
	if match := replyCode.FindStringSubmatch(text); match != nil {
		code, _ := strconv.Atoi(match[1])
		switch code {
		case 421, 425, 426, 450, 451, 434:
			return true
		}
		if code >= 400 {
			return false // 530, 550, 552, 553 ... the receiver said no
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	for _, transient := range []string{
		"timeout", "timed out", "connection reset", "broken pipe", "unexpected eof", "eof",
		"use of closed network connection", "connection refused", "no route to host", "network is unreachable",
		"ftp transfer failed", "close ftp data connection", "read ftp control response", "write ftp command",
		"connect to ftp server", "data connection", "length mismatch", "passive negotiation", "closed the ftp connection",
	} {
		if strings.Contains(text, transient) {
			return true
		}
	}
	return false
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// retryTransient reruns op after a pause when it failed for a transient reason. The budget of
// maxAutoRetries restarts whenever progressed (optional) reports that bytes moved since last time.
func retryTransient(ctx context.Context, onRetry func(attempt int), op func(attempt int) error, progressed func() bool) error {
	failures := 0
	for attempt := 0; ; attempt++ {
		err := op(attempt)
		if err == nil {
			return nil
		}
		if progressed != nil && progressed() {
			failures = 0
		}
		if ctx.Err() != nil || failures >= maxAutoRetries || !isTransientTransferError(err) {
			return err
		}
		if onRetry != nil {
			onRetry(failures + 1)
		}
		if !sleepContext(ctx, retryDelay(failures)) {
			return err
		}
		failures++
	}
}

// retryingAdapter retries each file of a folder transfer on its own, so one dropped connection
// does not throw away the files that were already copied.
type retryingAdapter struct {
	core.FileTransfer
	onRetry func(attempt int)
}

func (r *retryingAdapter) Upload(ctx context.Context, local, remote string, progress func(core.TransferProgress)) error {
	return retryTransient(ctx, r.onRetry, func(int) error { return r.FileTransfer.Upload(ctx, local, remote, progress) }, nil)
}

func (r *retryingAdapter) Download(ctx context.Context, remote, local string, progress func(core.TransferProgress)) error {
	return retryTransient(ctx, r.onRetry, func(int) error { return r.FileTransfer.Download(ctx, remote, local, progress) }, nil)
}

func (r *retryingAdapter) List(ctx context.Context, remote string) (entries []core.FileEntry, err error) {
	err = retryTransient(ctx, r.onRetry, func(int) error {
		var listErr error
		entries, listErr = r.FileTransfer.List(ctx, remote)
		return listErr
	}, nil)
	return entries, err
}
