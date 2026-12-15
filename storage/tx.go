package storage

import (
	"context"
	"database/sql"
	"fmt"
)

// InTx runs fn with Queries bound to one transaction, committed if fn
// returns nil and rolled back otherwise. Queries already bound to a
// transaction run fn on it as they are.
func (q *Queries) InTx(ctx context.Context, fn func(*Queries) error) error {
	db, ok := q.db.(detached)
	if !ok {
		return fn(q)
	}
	conn, ok := db.db.(*sql.DB)
	if !ok {
		return fn(q)
	}
	// Detached like every statement: a transaction cut short by its
	// caller's context would roll back writes the caller counts as done.
	tx, err := conn.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	if err := fn(New(detached{tx})); err != nil {
		tx.Rollback() //nolint:errcheck // fn's error is the one that matters
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing: %w", err)
	}
	return nil
}
