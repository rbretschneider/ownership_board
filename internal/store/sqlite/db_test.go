package sqlite

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbretschneider/ownership_board/internal/app"
)

func TestOpenKeepsIdleConnections(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "pool.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got := db.SQL().Stats().MaxOpenConnections; got != 0 {
		t.Fatalf("max open connections = %d, want unlimited", got)
	}
	// database/sql does not report MaxIdleConns; hold and release more
	// connections than the old default and check they stay idle.
	ctx := context.Background()
	conns := make([]interface{ Close() error }, 0, 4)
	for range 4 {
		c, err := db.SQL().Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	for _, c := range conns {
		c.Close()
	}
	if idle := db.SQL().Stats().Idle; idle != 4 {
		t.Fatalf("idle connections = %d, want 4", idle)
	}
}

func TestSlowWriteTransactionNamesItsCaller(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "slow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Write(context.Background(), func(app.Repos) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if logs.Len() != 0 {
		t.Fatalf("fast transaction logged: %s", logs.String())
	}
	if err := db.Write(context.Background(), func(app.Repos) error { time.Sleep(slowTx + 50*time.Millisecond); return nil }); err != nil {
		t.Fatal(err)
	}
	out := logs.String()
	if !strings.Contains(out, "slow write transaction") || !strings.Contains(out, "TestSlowWriteTransactionNamesItsCaller") {
		t.Fatalf("log = %q, want the slow transaction and this test as caller", out)
	}
}
