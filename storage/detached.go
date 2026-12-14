package storage

import (
	"context"
	"database/sql"
)

// detached runs every statement to completion whatever becomes of the
// caller's context: one deadline covers a send's network round trips and its
// writes alike, and a write cut short would leave local state, OMEMO
// sessions included, out of step with what went out.
type detached struct{ db DBTX }

func (d detached) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return d.db.ExecContext(context.WithoutCancel(ctx), query, args...)
}

func (d detached) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return d.db.PrepareContext(context.WithoutCancel(ctx), query)
}

func (d detached) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return d.db.QueryContext(context.WithoutCancel(ctx), query, args...)
}

func (d detached) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return d.db.QueryRowContext(context.WithoutCancel(ctx), query, args...)
}
