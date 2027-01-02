package qdrant

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
)

const (
	fieldOwner     = "owner"
	fieldHeartbeat = "heartbeat"

	heartbeatInterval = 10 * time.Second
	staleAfter        = 60 * time.Second
)

// lockID is the ID of the only point in the lock collection.
var lockID = qdrant.NewIDNum(1)

var errLockLost = errors.New("the lock was lost, because this ingest could not renew it in time")

// Locker makes sure that only one ingest runs at a time, on any machine.
//
// The lock is a point in a collection of its own, holding a random owner and a heartbeat
// that the owner increases regularly. Qdrant applies each conditional write in a single
// step, so only one of several competing runs can succeed.
type Locker struct {
	client     *qdrant.Client
	collection string
	interval   time.Duration // time between heartbeats
	staleAfter time.Duration // a lock whose heartbeat stands still for this long is abandoned
}

// NewLocker returns a Locker for the collection with the given alias.
func NewLocker(client *qdrant.Client, alias string) *Locker {
	return &Locker{client: client, collection: alias + "_lock", interval: heartbeatInterval, staleAfter: staleAfter}
}

// lockState is the content of the lock. The zero value means that it is free.
type lockState struct {
	owner     string
	heartbeat int64
}

// WithLock calls fn while holding the lock. It returns ingest.ErrLocked if another ingest
// holds it. The context passed to fn is cancelled if the lock is lost.
func (l *Locker) WithLock(ctx context.Context, fn func(context.Context) error) error {
	owner := rand.Text()
	if err := l.acquire(ctx, owner); err != nil {
		return err
	}

	lockCtx, cancel := context.WithCancelCause(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		l.keepAlive(lockCtx, owner, cancel)
	}()

	err := fn(lockCtx)
	lost := errors.Is(context.Cause(lockCtx), errLockLost)
	cancel(nil)
	<-stopped
	if lost {
		return errors.Join(errLockLost, err)
	}

	// Also release the lock if ctx was cancelled, e.g. by Ctrl+C.
	releaseCtx, cancelRelease := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancelRelease()
	if releaseErr := l.release(releaseCtx, owner); releaseErr != nil {
		log.Printf("the lock could not be released and expires by itself: %v", releaseErr)
	}
	return err
}

// acquire takes the lock if it is free or abandoned.
func (l *Locker) acquire(ctx context.Context, owner string) error {
	if err := l.ensureCollection(ctx); err != nil {
		return fmt.Errorf("create lock: %w", err)
	}

	var seen lockState
	var since time.Time
	for {
		// Only succeeds if there is no lock.
		current, err := l.write(ctx, lockState{owner: owner}, qdrant.UpdateMode_InsertOnly, nil)
		if err != nil {
			return fmt.Errorf("take lock: %w", err)
		}
		if current.owner == owner {
			return nil
		}
		if current == (lockState{}) {
			continue // released just now, so try again
		}

		switch {
		case seen == (lockState{}):
			log.Print("another ingest holds the lock, checking if it is still running")
			seen, since = current, time.Now()
		case current != seen:
			return ingest.ErrLocked // it is alive
		case time.Since(since) >= l.staleAfter:
			// Only succeeds if nobody else has taken it over in the meantime.
			current, err = l.write(ctx, lockState{owner: owner}, qdrant.UpdateMode_UpdateOnly, unchanged(seen))
			if err != nil {
				return fmt.Errorf("take over lock: %w", err)
			}
			if current.owner != owner {
				return ingest.ErrLocked
			}
			log.Print("took over the lock of an ingest that is no longer running")
			return nil
		}

		// Comparing heartbeats instead of times, as the clocks of two machines may differ.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(l.interval / 5):
		}
	}
}

// keepAlive increases the heartbeat until ctx is done. If the lock was taken over, or could
// not be renewed for too long, it cancels the run with errLockLost.
func (l *Locker) keepAlive(ctx context.Context, owner string, cancel context.CancelCauseFunc) {
	ticker := time.NewTicker(l.interval)
	defer ticker.Stop()

	state, renewed := lockState{owner: owner}, time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		next := lockState{owner: owner, heartbeat: state.heartbeat + 1}
		writeCtx, cancelWrite := context.WithTimeout(ctx, l.interval)
		// Any heartbeat of this owner will do, in case an earlier write had arrived after all.
		current, err := l.write(writeCtx, next, qdrant.UpdateMode_UpdateOnly, ownedBy(owner))
		cancelWrite()
		switch {
		case ctx.Err() != nil:
			return
		case err == nil && current.owner == owner:
			state, renewed = next, time.Now()
		case err == nil:
			cancel(errLockLost)
			return
		case time.Since(renewed) > l.staleAfter/2:
			// Stop well before another run may take over.
			log.Printf("lock: %v", err)
			cancel(errLockLost)
			return
		}
	}
}

// ownedBy matches a lock of owner, with any heartbeat.
func ownedBy(owner string) *qdrant.Filter {
	return &qdrant.Filter{Must: []*qdrant.Condition{qdrant.NewMatch(fieldOwner, owner)}}
}

// unchanged matches a lock that still has the owner and heartbeat of state.
func unchanged(state lockState) *qdrant.Filter {
	return &qdrant.Filter{Must: []*qdrant.Condition{
		qdrant.NewMatch(fieldOwner, state.owner),
		qdrant.NewMatchInt(fieldHeartbeat, state.heartbeat),
	}}
}

// write stores state if mode allows it and an existing lock matches condition,
// which may be nil. It returns what is stored afterwards.
func (l *Locker) write(ctx context.Context, state lockState, mode qdrant.UpdateMode, condition *qdrant.Filter) (lockState, error) {
	_, err := l.client.Upsert(ctx, &qdrant.UpsertPoints{
		CollectionName: l.collection,
		Points: []*qdrant.PointStruct{{
			Id:      lockID,
			Vectors: qdrant.NewVectorsMap(map[string]*qdrant.Vector{}),
			Payload: qdrant.NewValueMap(map[string]any{
				fieldOwner:     state.owner,
				fieldHeartbeat: state.heartbeat,
			}),
		}},
		UpdateMode:   mode.Enum(),
		UpdateFilter: condition,
		Wait:         qdrant.PtrOf(true),
		Ordering:     &qdrant.WriteOrdering{Type: qdrant.WriteOrderingType_Strong},
	})
	if err != nil {
		return lockState{}, err
	}
	return l.read(ctx)
}

func (l *Locker) read(ctx context.Context) (lockState, error) {
	points, err := l.client.Get(ctx, &qdrant.GetPoints{
		CollectionName: l.collection,
		Ids:            []*qdrant.PointId{lockID},
		WithPayload:    qdrant.NewWithPayload(true),
	})
	if err != nil || len(points) == 0 {
		return lockState{}, err
	}
	payload := points[0].GetPayload()
	return lockState{
		owner:     payload[fieldOwner].GetStringValue(),
		heartbeat: payload[fieldHeartbeat].GetIntegerValue(),
	}, nil
}

// release deletes the lock, but only if it still belongs to owner.
func (l *Locker) release(ctx context.Context, owner string) error {
	_, err := l.client.Delete(ctx, &qdrant.DeletePoints{
		CollectionName: l.collection,
		Points:         qdrant.NewPointsSelectorFilter(ownedBy(owner)),
		Wait:           qdrant.PtrOf(true),
		Ordering:       &qdrant.WriteOrdering{Type: qdrant.WriteOrderingType_Strong},
	})
	return err
}

// ensureCollection creates the collection of the lock, which has no vectors.
func (l *Locker) ensureCollection(ctx context.Context) error {
	exists, err := l.client.CollectionExists(ctx, l.collection)
	if err != nil || exists {
		return err
	}
	err = l.client.CreateCollection(ctx, &qdrant.CreateCollection{
		CollectionName: l.collection,
		VectorsConfig:  qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{}),
		ShardNumber:    qdrant.PtrOf(uint32(1)),
	})
	if status.Code(err) == codes.AlreadyExists {
		return nil // another run was faster
	}
	return err
}
