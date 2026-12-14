package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func commonsURI(dataPath string) (url.URL, error) {
	if dataPath == "" {
		return url.URL{}, errors.New("missing instance data path")
	}
	path, err := filepath.Abs(filepath.Join(dataPath+".commons", "workspace.db"))
	if err != nil {
		return url.URL{}, err
	}
	if business, err := os.Stat(dataPath); err == nil {
		if shared, err := os.Stat(path); err == nil && os.SameFile(business, shared) {
			return url.URL{}, errors.New("workspace and business database must be separate files")
		}
	}
	return url.URL{Scheme: "file", Path: filepath.ToSlash(path)}, nil
}

// RunCommons opens only the instance's shared workspace. No business schema,
// migrations, history or agent-specific state lives in this database.
func RunCommons(ctx context.Context, dataPath, query string, snapshot bool, out io.Writer) error {
	uri, err := commonsURI(dataPath)
	if err != nil {
		return err
	}
	dir := filepath.Dir(uri.Path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", uri.String()+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)")
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := openCommons(ctx, db)
	if err != nil {
		return fmt.Errorf("open workspace: %w", err)
	}
	defer conn.Close()

	if snapshot {
		name, err := snapshotCommons(ctx, db, dir, "")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, name)
		return err
	}
	// Serialize the daily snapshot check and the SQL script under the same
	// writer lock. Deferred read-to-write upgrades can fail with BUSY_SNAPSHOT.
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = dailySnapshot(ctx, db, tx, dir, time.Now()); err != nil {
		return err
	}

	// The authorizer runs on the pinned SQLite connection for every statement.
	setPolicy := func(policy sqlite.AuthorizerFn) error {
		return conn.Raw(func(driver any) error {
			return driver.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(policy)
		})
	}
	if err = setPolicy(func(action sqlite.AuthorizerActionCode, _, _, _, _ string) sqlite.AuthorizerReturnCode {
		switch action {
		case sqlite.AuthAttach, sqlite.AuthDetach, sqlite.AuthTransaction:
			return sqlite.AuthorizerDeny
		}
		return sqlite.AuthorizerOK
	}); err != nil {
		return err
	}
	err = queryCommons(ctx, tx, query, out)
	resetErr := setPolicy(nil)
	if err != nil {
		return err
	}
	if resetErr != nil {
		return resetErr
	}
	return tx.Commit()
}

// Simultaneous first opens can race when switching the file to WAL, before
// busy_timeout can help. Never replay user SQL.
func openCommons(ctx context.Context, db *sql.DB) (*sql.Conn, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := db.Conn(ctx)
		var e *sqlite.Error
		if !errors.As(err, &e) || e.Code() != sqlite3.SQLITE_BUSY || time.Now().After(deadline) {
			return conn, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func dailySnapshot(ctx context.Context, db *sql.DB, tx *sql.Tx, dir string, now time.Time) error {
	// Keep one automatic snapshot per weekday, leaving manual copies alone.
	daily := filepath.Join(dir, now.Format("Mon")+".db")
	info, err := os.Stat(daily)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info != nil && info.ModTime().Format(time.DateOnly) == now.Format(time.DateOnly) {
		return nil
	}
	var populated bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&populated)
	if err != nil || !populated {
		return err
	}
	_, err = snapshotCommons(ctx, db, dir, daily)
	return err
}

func queryCommons(ctx context.Context, tx *sql.Tx, query string, out io.Writer) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	if err = enc.Encode(columns); err != nil {
		return err
	}
	values := make([]any, len(columns))
	dest := make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	for rows.Next() {
		if err = rows.Scan(dest...); err != nil {
			return err
		}
		if err = enc.Encode(values); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Publish only complete SQLite snapshots, including committed WAL changes.
func snapshotCommons(ctx context.Context, db *sql.DB, dir, daily string) (string, error) {
	f, err := os.CreateTemp(dir, "snapshot-*.db")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err = f.Close(); err == nil {
		_, err = db.ExecContext(ctx, "VACUUM INTO ?", name)
	}
	if err == nil && daily != "" {
		err = os.Rename(name, daily)
		if err == nil {
			return daily, nil
		}
	}
	if err != nil {
		os.Remove(name)
		return "", fmt.Errorf("snapshot workspace: %w", err)
	}
	return name, nil
}

// CommonsEntry is the only contract with the optional, member-owned view.
type CommonsEntry struct {
	Content  string
	Keywords string
}

// ReadCommonsContext never creates a workspace, takes a writer lock or runs snapshots.
func ReadCommonsContext(ctx context.Context, dataPath string) ([]CommonsEntry, error) {
	if dataPath == "" {
		return nil, nil
	}
	uri, err := commonsURI(dataPath)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(uri.Path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	db, err := sql.Open("sqlite", uri.String()+"?mode=ro&_pragma=trusted_schema(OFF)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// A table with the same name is not consent to publish its contents.
	var exists bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema
		WHERE type='view' AND name='context' COLLATE NOCASE)`).Scan(&exists)
	if err != nil || !exists {
		return nil, err
	}

	// Return one bounded result so the driver's cancellable first SQLite
	// step covers the entire view, including expensive subsequent rows.
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT json_group_array(json_object('content',content,'keywords',keywords))
		FROM (SELECT content,keywords FROM main.context LIMIT 512)
		WHERE typeof(content)='text' AND instr(content,char(0))=0 AND length(content) BETWEEN 1 AND 512
		  AND (keywords IS NULL OR (typeof(keywords)='text' AND instr(keywords,char(0))=0 AND length(keywords)<=512))`).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var entries []CommonsEntry
	if err = json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}
