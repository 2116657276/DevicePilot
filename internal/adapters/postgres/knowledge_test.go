package postgres

import (
	"context"
	"os"
	"testing"
)

func TestOldestParseWaitSeconds(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires a dedicated migrated database")
	}
	ctx := context.Background()
	store, err := New(ctx, url, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// Shadow the live queue on this single-connection pool.
	if _, err := store.Pool.Exec(ctx, `CREATE TEMP TABLE river_job (LIKE public.river_job INCLUDING DEFAULTS INCLUDING IDENTITY)`); err != nil {
		t.Fatal(err)
	}
	check := func(minimum float64) {
		t.Helper()
		seconds, err := store.OldestParseWaitSeconds(ctx)
		if err != nil || seconds < minimum || seconds > minimum+5 || (minimum == 0 && seconds != 0) {
			t.Fatalf("wait=%v, want %v, err=%v", seconds, minimum, err)
		}
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO pg_temp.river_job(kind,args,queue,state,created_at,scheduled_at)
		VALUES ('probe','{}','other','available',now()-interval '1 hour',now()-interval '1 hour'),
		       ('probe','{}','knowledge_parse','scheduled',now()-interval '1 hour',now()+interval '1 hour'),
		       ('probe','{}','knowledge_parse','running',now()-interval '1 hour',now()-interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	check(0)
	if _, err := store.Pool.Exec(ctx, `INSERT INTO pg_temp.river_job(kind,args,queue,state,created_at,scheduled_at)
		VALUES ('probe','{}','knowledge_parse','retryable',now()-interval '1 hour',now()-interval '60 seconds'),
		       ('probe','{}','knowledge_parse','available',now()-interval '10 seconds',now()-interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	check(60)
}
