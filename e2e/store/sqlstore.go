// Package store has the SessionStore for SQL of docs/references/session.md, and tests with
// databases that core itself does not need.
package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SQLStore is a SessionStore in a table of SQLite or PostgreSQL.
type SQLStore struct{ DB *sql.DB }

// In SQLite, use BLOB in place of BYTEA.
const Schema = `CREATE TABLE IF NOT EXISTS lvt_sessions (
	session TEXT   NOT NULL,
	page    TEXT   NOT NULL,
	version BIGINT NOT NULL,
	data    BYTEA  NOT NULL,
	used    BIGINT NOT NULL,
	PRIMARY KEY (session, page)
)`

func (s SQLStore) Get(ctx context.Context, session, page string) (data []byte, version int64, err error) {
	err = s.DB.QueryRowContext(ctx,
		`SELECT data, version FROM lvt_sessions WHERE session = $1 AND page = $2`,
		session, page).Scan(&data, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	return data, version, err
}

func (s SQLStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	query := `UPDATE lvt_sessions SET data = $3, version = $4, used = $5
		WHERE session = $1 AND page = $2 AND version = $6`
	args := []any{session, page, data, new, time.Now().Unix(), old}
	if old == 0 {
		query = `INSERT INTO lvt_sessions (session, page, data, version, used)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`
		args = args[:5]
	}
	result, err := s.DB.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

func (s SQLStore) Delete(ctx context.Context, session string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM lvt_sessions WHERE session = $1`, session)
	return err
}

func (s SQLStore) List(ctx context.Context) (sessions []string, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT session FROM lvt_sessions`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var session string
		if err := rows.Scan(&session); err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

// RemoveOld removes the pages that nobody used for 24 hours, and all but the 50 newest pages
// of each session. Run it each hour.
func (s SQLStore) RemoveOld(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM lvt_sessions WHERE used < $1 OR (session, page) IN (
		SELECT session, page FROM (
			SELECT session, page, ROW_NUMBER() OVER (PARTITION BY session ORDER BY used DESC) AS n
			FROM lvt_sessions) AS pages
		WHERE n > 50)`, time.Now().Add(-24*time.Hour).Unix())
	return err
}
