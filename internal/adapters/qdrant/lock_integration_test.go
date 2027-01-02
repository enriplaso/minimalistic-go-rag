//go:build integration

package qdrant

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qdrant/go-client/qdrant"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
)

// newTestLocker returns a Locker that is fast enough for tests.
func newTestLocker(t *testing.T) *Locker {
	s := newTestStore(t) // also deletes the collection of the lock
	l := NewLocker(s.client, s.alias)
	l.interval, l.staleAfter = 200*time.Millisecond, 2*time.Second
	return l
}

func wantFree(t *testing.T, l *Locker) {
	t.Helper()
	if state, err := l.read(context.Background()); err != nil || state != (lockState{}) {
		t.Errorf("lock = %+v, %v, want it to be free", state, err)
	}
}

func TestLockIsReleased(t *testing.T) {
	l := newTestLocker(t)
	failed := errors.New("failed")
	if err := l.WithLock(context.Background(), func(context.Context) error { return failed }); !errors.Is(err, failed) {
		t.Errorf("err = %v, want %v", err, failed)
	}
	wantFree(t, l)

	ctx, cancel := context.WithCancel(context.Background())
	err := l.WithLock(ctx, func(ctx context.Context) error {
		cancel()
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	wantFree(t, l)
}

func TestLockRejectsSecondRun(t *testing.T) {
	l := newTestLocker(t)
	err := l.WithLock(context.Background(), func(context.Context) error {
		// Held for longer than staleAfter in total, so this also checks the heartbeat.
		for start := time.Now(); time.Since(start) < l.staleAfter*3/2; {
			err := l.WithLock(context.Background(), func(context.Context) error {
				t.Error("two runs at the same time")
				return nil
			})
			if !errors.Is(err, ingest.ErrLocked) {
				t.Errorf("err = %v, want ErrLocked", err)
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

// compete starts many runs at once and returns how many got the lock.
func compete(t *testing.T, l *Locker) int32 {
	t.Helper()
	var running, succeeded atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := l.WithLock(context.Background(), func(context.Context) error {
				if running.Add(1) > 1 {
					t.Error("two runs at the same time")
				}
				succeeded.Add(1)
				time.Sleep(3 * l.interval) // long enough for the others to see a heartbeat
				running.Add(-1)
				return nil
			})
			if err != nil && !errors.Is(err, ingest.ErrLocked) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	return succeeded.Load()
}

func TestLockWithCompetingRuns(t *testing.T) {
	l := newTestLocker(t)
	for range 3 {
		if n := compete(t, l); n < 1 {
			t.Error("no run got the lock")
		}
		wantFree(t, l)
	}
}

func TestLockOfCrashedRunIsTakenOver(t *testing.T) {
	l := newTestLocker(t)
	ctx := context.Background()
	if err := l.acquire(ctx, "crashed"); err != nil { // without heartbeats
		t.Fatal(err)
	}
	start := time.Now()
	if n := compete(t, l); n < 1 {
		t.Error("no run took over the lock")
	}
	if waited := time.Since(start); waited < l.staleAfter {
		t.Errorf("taken over after %s, want at least %s", waited, l.staleAfter)
	}
	wantFree(t, l)
}

func TestLostLockStopsRun(t *testing.T) {
	l := newTestLocker(t)
	ctx := context.Background()
	other := lockState{owner: "other"}
	err := l.WithLock(ctx, func(lockCtx context.Context) error {
		if _, err := l.write(ctx, other, qdrant.UpdateMode_Upsert, nil); err != nil {
			t.Fatal(err)
		}
		select {
		case <-lockCtx.Done():
			return lockCtx.Err()
		case <-time.After(5 * time.Second):
			t.Error("the run was not stopped")
			return nil
		}
	})
	if !errors.Is(err, errLockLost) {
		t.Errorf("err = %v, want errLockLost", err)
	}
	if state, err := l.read(ctx); err != nil || state != other {
		t.Errorf("lock = %+v, %v, want the one of the other run", state, err)
	}
}
