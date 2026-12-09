package filetransfer

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRetryBudgetResetsWhenBytesMove(t *testing.T) {
	old := retryDelay
	retryDelay = func(int) time.Duration { return 0 }
	defer func() { retryDelay = old }()
	cut := errors.New("read ftp control response: connection reset")
	runs, moved := 0, false
	err := retryTransient(context.Background(), nil, func(int) error {
		runs++
		moved = true
		if runs <= maxAutoRetries*3 {
			return cut
		}
		return nil
	}, func() bool { m := moved; moved = false; return m })
	if err != nil || runs != maxAutoRetries*3+1 {
		t.Fatalf("runs=%d err=%v", runs, err)
	}
}

func TestRetryBudgetStillEndsWithoutProgress(t *testing.T) {
	old := retryDelay
	retryDelay = func(int) time.Duration { return 0 }
	defer func() { retryDelay = old }()
	runs := 0
	err := retryTransient(context.Background(), nil, func(int) error {
		runs++
		return errors.New("connection reset")
	}, func() bool { return false })
	if err == nil || runs != maxAutoRetries+1 {
		t.Fatalf("runs=%d err=%v", runs, err)
	}
}
