package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/internal/testutil"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	_ "modernc.org/sqlite"
)

func openSQLite(t *testing.T) *sql.DB {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "s.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err == nil {
		_, err = db.Exec(strings.Replace(Schema, "BYTEA", "BLOB ", 1))
	}
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func openPostgres(t *testing.T) *sql.DB {
	testutil.SkipIfNoDocker(t)
	server, err := testcontainers.GenericContainer(t.Context(), testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "postgres:17-alpine", ExposedPorts: []string{"5432/tcp"},
			Env:        map[string]string{"POSTGRES_PASSWORD": "test"},
			WaitingFor: wait.ForLog("ready to accept connections").WithOccurrence(2).WithStartupTimeout(time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Terminate(context.Background()) })
	address, err := server.PortEndpoint(t.Context(), "5432/tcp", "")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", "postgres://postgres:test@"+address+"/postgres?sslmode=disable")
	if err == nil {
		_, err = db.Exec(Schema)
	}
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// The code of docs/references/session.md is the code of sqlstore.go.
func TestSQLExample(t *testing.T) {
	code, err := os.ReadFile("sqlstore.go")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile("../../docs/references/session.md")
	if err != nil {
		t.Fatal(err)
	}
	_, code2, _ := strings.Cut(string(code), "\n)\n\n")
	if !strings.Contains(string(doc), "```go\n"+code2+"```\n") {
		t.Error("the code in docs/references/session.md is not the one of sqlstore.go")
	}
	for name, open := range map[string]func(*testing.T) *sql.DB{"SQLite": openSQLite, "PostgreSQL": openPostgres} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := open(t)
			t.Cleanup(func() { _ = db.Close() })
			store := SQLStore{db}
			if err := livetemplate.CheckSessionStore(t.Context(), store); err != nil {
				t.Fatal(err)
			}

			// Two servers have one database.
			one, two := newServer(t, store), newServer(t, store)
			tb := openTab(t, one+"/a")
			want(t, "a form on the other server", post(t, two+"/a", "set", 5, "two"), "count-5 note-two.")
			tb.click(t, "add", 0, "") // a save has all fields of its tab, and this one was empty
			want(t, "a load", load(t, two+"/a"), "count-1 note-.")

			testRemoveOld(t, store)
		})
	}
}

func testRemoveOld(t *testing.T, store SQLStore) {
	ctx, version := t.Context(), int64(0)
	add := func(session string, pages int, age time.Duration) {
		for i := range pages {
			version++
			page := fmt.Sprintf("%02d", i)
			if saved, err := store.Set(ctx, session, page, []byte("{}"), 0, version); !saved || err != nil {
				t.Fatal(saved, err)
			}
			used := time.Now().Add(-age).Unix() + int64(i) // the last page is the newest one
			if _, err := store.DB.Exec(`UPDATE lvt_sessions SET used = $1 WHERE session = $2 AND page = $3`, used, session, page); err != nil {
				t.Fatal(err)
			}
		}
	}
	has := func(session, page string) bool {
		_, version, err := store.Get(ctx, session, page)
		if err != nil {
			t.Fatal(err)
		}
		return version != 0
	}
	add("many", 60, time.Hour)
	add("few", 3, 23*time.Hour)
	add("old", 3, 25*time.Hour)
	if err := store.RemoveOld(ctx); err != nil {
		t.Fatal(err)
	}
	for i := range 60 {
		if page := fmt.Sprintf("%02d", i); has("many", page) != (i >= 10) {
			t.Errorf("page %s of the session with 60 pages: there is %t", page, i < 10)
		}
	}
	for _, page := range []string{"00", "01", "02"} {
		if !has("few", page) || has("old", page) {
			t.Error("the cleanup removes a page that is not old, or keeps an old one")
		}
	}
	if saved, err := store.Set(ctx, "old", "00", []byte("{}"), 0, 1); !saved || err != nil {
		t.Error("a new record after the cleanup:", saved, err)
	}
}
