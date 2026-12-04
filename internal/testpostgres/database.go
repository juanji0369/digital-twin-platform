// Package testpostgres 为集成测试分配空的临时 schema，结束时只清理本测试创建的对象。
package testpostgres

import (
	"database/sql"
	"net/url"
	"os"
	"testing"

	"github.com/lib/pq"
	"github.com/juanji0369/digital-twin-platform/internal/model"
)

func URL(t *testing.T) string {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("需要 TEST_DATABASE_URL 运行 PostgreSQL 集成测试")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("postgres", raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "lsm_test_" + model.ID()
	name := pq.QuoteIdentifier(schema)
	if _, err = admin.Exec("CREATE SCHEMA " + name); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer admin.Close()
		if _, err := admin.Exec("DROP SCHEMA " + name + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	q := u.Query()
	q.Set("search_path", name+",public")
	u.RawQuery = q.Encode()
	return u.String()
}
func DB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
