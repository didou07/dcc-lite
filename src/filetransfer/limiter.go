package filetransfer

import (
	"context"
	"sync"
)

const (
	defaultParallelTransfers = 2
	maxParallelTransfers     = 6
)

// slotLimiter hands out transfer slots in queue order; the limit can change while transfers run.
type slotLimiter struct {
	mu      sync.Mutex
	limit   int
	used    int
	waiters []*slotWaiter
}

type slotWaiter struct {
	id      string
	rank    int64
	ready   chan struct{}
	granted bool
}

func newSlotLimiter(limit int) *slotLimiter { return &slotLimiter{limit: clampParallel(limit)} }

func clampParallel(n int) int {
	if n < 1 {
		return 1
	}
	if n > maxParallelTransfers {
		return maxParallelTransfers
	}
	return n
}

func (l *slotLimiter) dispatchLocked() {
	for l.used < l.limit && len(l.waiters) > 0 {
		w := l.waiters[0]
		l.waiters = l.waiters[1:]
		l.used++
		w.granted = true
		close(w.ready)
	}
}

// enqueue takes a place in line at once. Calling it while the task is created, not from the
// goroutine that later runs it, is what keeps the order the user queued things in.
func (l *slotLimiter) enqueue(id string, rank int64) *slotWaiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := &slotWaiter{id: id, rank: rank, ready: make(chan struct{})}
	at := len(l.waiters)
	for i, other := range l.waiters {
		if other.rank > rank {
			at = i
			break
		}
	}
	l.waiters = append(l.waiters, nil)
	copy(l.waiters[at+1:], l.waiters[at:])
	l.waiters[at] = w
	l.dispatchLocked()
	return w
}

// wait blocks until the place in line comes up (the caller must then release) or ctx ends.
func (l *slotLimiter) wait(ctx context.Context, w *slotWaiter) error {
	select {
	case <-w.ready:
		return nil
	case <-ctx.Done():
		l.mu.Lock()
		if w.granted {
			l.used--
			l.dispatchLocked()
		} else {
			for i, other := range l.waiters {
				if other == w {
					l.waiters = append(l.waiters[:i], l.waiters[i+1:]...)
					break
				}
			}
		}
		l.mu.Unlock()
		return ctx.Err()
	}
}

func (l *slotLimiter) acquire(ctx context.Context, id string, rank int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.wait(ctx, l.enqueue(id, rank))
}

func (l *slotLimiter) release() {
	l.mu.Lock()
	if l.used > 0 {
		l.used--
	}
	l.dispatchLocked()
	l.mu.Unlock()
}

func (l *slotLimiter) setLimit(n int) {
	l.mu.Lock()
	l.limit = clampParallel(n)
	l.dispatchLocked()
	l.mu.Unlock()
}

func (l *slotLimiter) getLimit() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limit
}

// promote moves a waiting transfer to the front of the line.
func (l *slotLimiter) promote(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, w := range l.waiters {
		if w.id == id {
			w.rank = l.waiters[0].rank - 1
			copy(l.waiters[1:i+1], l.waiters[:i])
			l.waiters[0] = w
			return true
		}
	}
	return false
}
