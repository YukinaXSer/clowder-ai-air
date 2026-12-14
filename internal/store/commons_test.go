package store

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommonsContextOptIn(t *testing.T) {
	data := filepath.Join(t.TempDir(), "cafe #1?.db")
	ctx := t.Context()
	checkEmpty := func() {
		t.Helper()
		if rows, err := ReadCommonsContext(ctx, data); err != nil || len(rows) != 0 {
			t.Fatalf("unexpected context %v %v", rows, err)
		}
	}
	run := func(q string) {
		t.Helper()
		if err := RunCommons(ctx, data, q, false, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	checkEmpty()
	if _, err := os.Stat(data + ".commons"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read initialized workspace")
	}
	run("CREATE TABLE context(content,keywords); INSERT INTO context VALUES('private', NULL)")
	checkEmpty()
	run(`ALTER TABLE context RENAME TO notes;
	INSERT INTO notes VALUES ('ok',NULL),('invalid',3),(NULL,''),(x'01',''),
	('long',printf('%513s','a')), (printf('%512s','a'),'测试'), (printf('%513s','b'),'');
	CREATE VIEW context AS SELECT * FROM notes WHERE content!='private'`)
	rows, err := ReadCommonsContext(ctx, data)
	if err != nil || len(rows) != 2 || rows[0].Content != "ok" || rows[0].Keywords != "" || rows[1].Keywords != "测试" {
		t.Fatalf("unexpected rows: %v %v", rows, err)
	}
	run("DROP VIEW context; CREATE VIEW context AS SELECT * FROM missing")
	if _, err := ReadCommonsContext(ctx, data); err == nil {
		t.Fatal("expected invalid view error")
	}
	if err := os.Link(filepath.Join(data+".commons", "workspace.db"), data); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCommonsContext(ctx, data); err == nil || !strings.Contains(err.Error(), "separate files") {
		t.Fatalf("alias not rejected: %v", err)
	}
}

func TestCommonsContextSlowSecondRow(t *testing.T) {
	data := filepath.Join(t.TempDir(), "cafe.db")
	err := RunCommons(t.Context(), data, `CREATE VIEW context(content,keywords) AS
	SELECT 'fast', NULL UNION ALL
	SELECT (WITH RECURSIVE counter(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM counter WHERE x<100000000)
	SELECT CAST(sum(x) AS TEXT) FROM counter),NULL`, false, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	rows, err := ReadCommonsContext(ctx, data)
	if err == nil || ctx.Err() == nil || len(rows) != 0 || time.Since(start) > 2*time.Second {
		t.Fatalf("slow view: rows=%v err=%v elapsed=%s", rows, err, time.Since(start))
	}
}
