package handler

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"

	"manga-reader/internal/database"
	"manga-reader/internal/ent"
	"manga-reader/internal/ent/tagsyncbaseline"
	"manga-reader/internal/ident"
	"manga-reader/internal/model"
)

type tagQueryCounter struct {
	dialect.Driver
	mu    sync.Mutex
	count int
}

func (d *tagQueryCounter) Query(ctx context.Context, query string, args, v any) error {
	d.add(1)
	return d.Driver.Query(ctx, query, args, v)
}

func (d *tagQueryCounter) Exec(ctx context.Context, query string, args, v any) error {
	d.add(1)
	return d.Driver.Exec(ctx, query, args, v)
}

func (d *tagQueryCounter) Tx(ctx context.Context) (dialect.Tx, error) {
	tx, err := d.Driver.Tx(ctx)
	if err != nil {
		return nil, err
	}
	return &tagQueryCounterTx{Tx: tx, driver: d}, nil
}

func (d *tagQueryCounter) add(n int) {
	d.mu.Lock()
	d.count += n
	d.mu.Unlock()
}

func (d *tagQueryCounter) reset() {
	d.mu.Lock()
	d.count = 0
	d.mu.Unlock()
}

func (d *tagQueryCounter) snapshot() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.count
}

type tagQueryCounterTx struct {
	dialect.Tx
	driver *tagQueryCounter
}

func (tx *tagQueryCounterTx) Query(ctx context.Context, query string, args, v any) error {
	tx.driver.add(1)
	return tx.Tx.Query(ctx, query, args, v)
}

func (tx *tagQueryCounterTx) Exec(ctx context.Context, query string, args, v any) error {
	tx.driver.add(1)
	return tx.Tx.Exec(ctx, query, args, v)
}

func newTagQueryCountingClient(t *testing.T) (*ent.Client, *tagQueryCounter) {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec("PRAGMA foreign_keys=ON"); err != nil {
		t.Fatalf("enable foreign keys: %v", err)
	}
	drv := &tagQueryCounter{Driver: entsql.OpenDB("sqlite3", conn)}
	client := ent.NewClient(ent.Driver(drv))
	if err := client.Schema.Create(t.Context()); err != nil {
		client.Close()
		t.Fatalf("run migrations: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client, drv
}

func TestApplyTagSyncStateBatchesPulls(t *testing.T) {
	client, drv := newTagQueryCountingClient(t)
	userID := ident.UUID{1}
	const n = 10

	for i := range n {
		updateTag := fmt.Sprintf("tag:update%d", i)
		if _, err := client.TagPreference.Create().
			SetUserID(userID).
			SetID(updateTag).
			SetAction(model.TagActionDislike).
			SetWeight(-5).
			Save(t.Context()); err != nil {
			t.Fatalf("seed update rule: %v", err)
		}
		deleteTag := fmt.Sprintf("tag:delete%d", i)
		if _, err := client.TagPreference.Create().
			SetUserID(userID).
			SetID(deleteTag).
			SetAction(model.TagActionLike).
			SetWeight(10).
			Save(t.Context()); err != nil {
			t.Fatalf("seed delete rule: %v", err)
		}
	}

	pulls := make([]tagPullOp, 0, 3*n)
	for i := range n {
		updateTag := fmt.Sprintf("tag:update%d", i)
		existing := model.TagPreference{Tag: updateTag, Action: model.TagActionDislike, Weight: -5}
		remote := model.TagPreference{Tag: updateTag, Action: model.TagActionLike, Weight: 7}
		pulls = append(pulls, tagPullOp{Key: updateTag, Existing: &existing, Remote: &remote})

		deleteTag := fmt.Sprintf("tag:delete%d", i)
		deleted := model.TagPreference{Tag: deleteTag, Action: model.TagActionLike, Weight: 10}
		pulls = append(pulls, tagPullOp{Key: deleteTag, Existing: &deleted})

		importTag := fmt.Sprintf("tag:import%d", i)
		imported := model.TagPreference{Tag: importTag, Action: model.TagActionDislike, Weight: -3}
		pulls = append(pulls, tagPullOp{Key: importTag, Remote: &imported})
	}

	baseline := []model.TagPreference{
		{Tag: "tag:baseline", Action: model.TagActionLike, Weight: 10},
	}
	after := map[string]*model.TagPreference{
		"tag:baseline": nil,
		"tag:import0":  {Tag: "tag:import0", Action: model.TagActionDislike, Weight: -3},
	}

	server := &Server{DB: &database.DB{Client: client}}
	drv.reset()
	if err := server.applyTagSyncState(t.Context(), userID, pulls, baseline, after); err != nil {
		t.Fatalf("apply tag sync state: %v", err)
	}
	queries := drv.snapshot()
	// delete pulls + bulk create pulls + baseline clear + baseline bulk insert.
	if queries > 4 {
		t.Fatalf("applyTagSyncState ran %d queries for %d pulls, want at most 4 batched queries", queries, len(pulls))
	}

	rows, err := client.TagPreference.Query().All(t.Context())
	if err != nil {
		t.Fatalf("query tag preferences: %v", err)
	}
	rules := make(map[string]model.TagPreference, len(rows))
	for _, row := range rows {
		rules[row.ID] = model.TagPreference{Tag: row.ID, Action: row.Action, Weight: row.Weight}
	}
	if len(rules) != 2*n {
		t.Fatalf("rules = %d, want %d", len(rules), 2*n)
	}
	for i := range n {
		updateTag := fmt.Sprintf("tag:update%d", i)
		if got := rules[updateTag]; got.Action != model.TagActionLike || got.Weight != 7 {
			t.Fatalf("updated rule %q = %+v, want like/7", updateTag, got)
		}
		if _, ok := rules[fmt.Sprintf("tag:delete%d", i)]; ok {
			t.Fatalf("deleted rule tag:delete%d still present", i)
		}
		importTag := fmt.Sprintf("tag:import%d", i)
		if got := rules[importTag]; got.Action != model.TagActionDislike || got.Weight != -3 {
			t.Fatalf("imported rule %q = %+v, want dislike/-3", importTag, got)
		}
	}

	baselineRows, err := client.TagSyncBaseline.Query().Where(tagsyncbaseline.UserIDEQ(userID)).All(t.Context())
	if err != nil {
		t.Fatalf("query tag sync baseline: %v", err)
	}
	if len(baselineRows) != 1 || baselineRows[0].ID != "tag:import0" {
		t.Fatalf("baseline rows = %+v, want only tag:import0", baselineRows)
	}
}
