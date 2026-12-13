package postgres_test

import (
	"github.com/mental1104/immich/server/internal/adapters/postgres"
	"github.com/mental1104/immich/server/internal/config"
	"sync"
	"testing"
)

func TestPhotoPairTransaction(t *testing.T) {
	ctx, pool := rawPairTestPool(t)
	const owner = "10000000-0000-4000-8000-000000000001"
	const raw = "20000000-0000-4000-8000-000000000001"
	const jpg = "20000000-0000-4000-8000-000000000002"
	const id = "30000000-0000-4000-8000-000000000001"
	m := "FC8482"
	stamp := "2026-01-02T00:00:00Z"
	item := rawPairScenario{Assets: []rawPairAsset{{ID: raw, OwnerID: owner, Name: "a.DNG", Path: "/cam/a.DNG", Type: "IMAGE", Visibility: "timeline", Model: &m, CapturedAt: &stamp}, {ID: jpg, OwnerID: owner, Name: "a.JPG", Path: "/cam/a.JPG", Type: "IMAGE", Visibility: "timeline", Model: &m, CapturedAt: &stamp}}}
	s := postgres.NewRawPairingStore(pool, nil)
	for _, orphan := range []bool{false, true} {
		resetRawPairFixture(t, ctx, pool, item)
		if orphan {
			if _, e := pool.Exec(ctx, `insert into stack(id,"ownerId","primaryAssetId") values($1,$2,$3)`, id, owner, jpg); e != nil {
				t.Fatal(e)
			}
		}
		var wg sync.WaitGroup
		for _, asset := range []string{jpg, raw, jpg, raw} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, e := s.AutoStackRawPair(ctx, asset, owner); e != nil {
					t.Error(e)
				}
			}()
		}
		wg.Wait()
		assets, stacks := readRawPairState(t, ctx, pool)
		if len(stacks) != 1 || stacks[0].PrimaryAssetID != jpg || assets[0].StackID == nil || assets[1].StackID == nil || *assets[0].StackID != *assets[1].StackID || orphan && stacks[0].ID != id {
			t.Fatal("unexpected stack")
		}
		store := postgres.NewWorkerMediaStore(pool, config.IphoneBackup{})
		versions, e := store.PhotoVersionStacks(ctx, owner, []string{stacks[0].ID})
		if e != nil || len(versions) != 1 || versions[0] != stacks[0].ID {
			t.Fatal("missing photo versions", e)
		}
		foreign, e := store.PhotoVersionStacks(ctx, "10000000-0000-4000-8000-000000000002", versions)
		if e != nil || len(foreign) != 0 {
			t.Fatal("cross owner versions", e)
		}
		if changed, e := s.AutoStackRawPair(ctx, jpg, owner); e != nil || changed != "" {
			t.Fatal("not idempotent", e)
		}
	}
}
