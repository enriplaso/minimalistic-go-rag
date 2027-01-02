package qdrant

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
)

// cleanupTimeout limits the removal of an unfinished rebuild.
const cleanupTimeout = 10 * time.Second

// Rebuild calls fill with an empty store. If fill succeeds, the new content replaces the
// old one in a single step. Otherwise it is discarded and the old content stays.
//
// The new collection has a temporary alias until then, which also makes it possible
// to find and remove what a crashed rebuild left behind.
func (s *Store) Rebuild(ctx context.Context, fill func(ingest.VectorStore) error) error {
	staging := &Store{client: s.client, alias: s.alias + "_rebuild", baseName: s.baseName}
	if err := staging.drop(ctx); err != nil {
		return fmt.Errorf("remove unfinished rebuild: %w", err)
	}

	old, err := s.fillAndSwitch(ctx, staging, fill)
	if err != nil {
		// ctx may be cancelled, but the cleanup should still run.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		return errors.Join(err, staging.dropCreated(cleanupCtx))
	}
	if old != "" {
		if err := s.client.DeleteCollection(ctx, old); err != nil {
			return fmt.Errorf("the rebuilt collection is in use, but the old one could not be deleted: %w", err)
		}
	}
	return nil
}

// fillAndSwitch fills the staging store and points the alias of s to its collection.
// It returns the name of the previous collection, or "" if there was none.
func (s *Store) fillAndSwitch(ctx context.Context, staging *Store, fill func(ingest.VectorStore) error) (string, error) {
	if err := fill(staging); err != nil {
		return "", err
	}
	rebuilt, err := staging.collection(ctx)
	if err != nil {
		return "", err
	}
	if rebuilt == "" {
		return "", errors.New("the documents have no text, so the old collection was kept")
	}
	old, err := s.collection(ctx)
	if err != nil {
		return "", err
	}

	actions := []*qdrant.AliasOperations{qdrant.NewAliasDelete(staging.alias)}
	if old != "" {
		actions = append(actions, qdrant.NewAliasDelete(s.alias))
	}
	actions = append(actions, qdrant.NewAliasCreate(s.alias, rebuilt))
	return old, s.client.UpdateAliases(ctx, actions) // all or nothing
}

// collection returns the name of the collection behind the alias, or "" if there is none.
func (s *Store) collection(ctx context.Context) (string, error) {
	aliases, err := s.client.ListAliases(ctx)
	if err != nil {
		return "", err
	}
	for _, a := range aliases {
		if a.GetAliasName() == s.alias {
			return a.GetCollectionName(), nil
		}
	}
	return "", nil
}

// dropCreated deletes the collection that s created, if it still exists. Unlike drop, it can't
// delete the collection of another rebuild that has started after this one lost the lock.
func (s *Store) dropCreated(ctx context.Context) error {
	if s.created == "" {
		return nil
	}
	err := s.client.DeleteCollection(ctx, s.created)
	if status.Code(err) == codes.NotFound {
		return nil
	}
	return err
}

// drop deletes the collection behind the alias, if there is one. Qdrant removes the alias with it.
func (s *Store) drop(ctx context.Context) error {
	name, err := s.collection(ctx)
	if err != nil || name == "" {
		return err
	}
	return s.client.DeleteCollection(ctx, name)
}
