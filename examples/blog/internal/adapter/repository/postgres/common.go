package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// txKey is the context key for transactions (avoids staticcheck SA1029)
type txKey struct{}

type queryExecutor interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func getExecutor(ctx context.Context, pool *pgxpool.Pool) queryExecutor {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return tx
	}
	return pool
}

type TxManager struct {
	pool *pgxpool.Pool
}

func NewTxManager(pool *pgxpool.Pool) *TxManager {
	return &TxManager{pool: pool}
}

// WithTx runs fn in a transaction. Called with a ctx that already carries one
// (a service method calling another from inside its own WithTx), it joins it
// as a savepoint instead of beginning a second, independent transaction on
// another pooled connection: the inner work then commits or rolls back with
// the outer transaction, and an inner failure rolls back only to the
// savepoint. An independent inner transaction committed even when the outer
// one rolled back (a stock reservation kept for an offer that was never
// accepted), deadlocked on rows the outer one had locked, and held two pool
// connections per request, so a burst of such requests starved the pool.
func (tm *TxManager) WithTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if outer, ok := ctx.Value(txKey{}).(pgx.Tx); ok && outer != nil {
		savepoint, err := outer.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = savepoint.Rollback(ctx) }()
		if err := fn(context.WithValue(ctx, txKey{}, savepoint)); err != nil {
			return err
		}
		return savepoint.Commit(ctx)
	}
	tx, err := tm.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	txCtx := context.WithValue(ctx, txKey{}, tx)
	if err := fn(txCtx); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func nullString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{Valid: false}
	}
	return sql.NullString{String: s, Valid: true}
}

// nullTime converts time values to sql.NullTime; supports time.Time, *time.Time, RFC3339 string.
func nullTime(t any) sql.NullTime {
	if t == nil {
		return sql.NullTime{Valid: false}
	}
	switch v := t.(type) {
	case time.Time:
		if v.IsZero() {
			return sql.NullTime{Valid: false}
		}
		return sql.NullTime{Time: v, Valid: true}
	case *time.Time:
		if v == nil || v.IsZero() {
			return sql.NullTime{Valid: false}
		}
		return sql.NullTime{Time: *v, Valid: true}
	case string:
		if v == "" {
			return sql.NullTime{Valid: false}
		}
		if parsed, ok := parseTimeFlexible(v); ok {
			return sql.NullTime{Time: parsed, Valid: true}
		}
	}
	return sql.NullTime{Valid: false}
}

func nullInt(i int) sql.NullInt64 {
	return sql.NullInt64{Int64: int64(i), Valid: true}
}

func nullFloat64(f any) sql.NullFloat64 {
	switch v := f.(type) {
	case nil:
		return sql.NullFloat64{Valid: false}
	case float64:
		return sql.NullFloat64{Float64: v, Valid: true}
	case *float64:
		if v == nil {
			return sql.NullFloat64{Valid: false}
		}
		return sql.NullFloat64{Float64: *v, Valid: true}
	case string:
		if v == "" {
			return sql.NullFloat64{Valid: false}
		}
		if parsed, err := strconv.ParseFloat(v, 64); err == nil {
			return sql.NullFloat64{Float64: parsed, Valid: true}
		}
	}
	return sql.NullFloat64{Valid: false}
}

func nullJSON(v any) sql.NullString {
	if v == nil {
		return sql.NullString{Valid: false}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return sql.NullString{Valid: false}
	}
	return sql.NullString{String: string(b), Valid: true}
}

func unmarshalJSON(data string, target any) {
	if data == "" || data == "null" {
		return
	}
	_ = json.Unmarshal([]byte(data), target)
}

func parseTimeFlexible(value string) (time.Time, bool) {
	if value == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02 15:04:05.999999999Z07", value); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02 15:04:05.999999Z07", value); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02 15:04:05Z07", value); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02 15:04:05.999999999Z07:00", value); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02 15:04:05.999999Z07:00", value); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02 15:04:05Z07:00", value); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02 15:04:05.999999999", value); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02 15:04:05.999999", value); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02 15:04:05", value); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func normalizeTimeString(value string) string {
	if t, ok := parseTimeFlexible(value); ok {
		return t.UTC().Format(time.RFC3339)
	}
	return value
}
