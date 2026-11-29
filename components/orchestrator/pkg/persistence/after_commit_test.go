package persistence

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const callbackDriverName = "postcommit-fixture"

func init() { sql.Register(callbackDriverName, callbackDriver{}) }

func TestMain(m *testing.M) {
	logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
	os.Exit(m.Run())
}

type callbackDriver struct{}
type callbackConn struct{ failCommit bool }
type callbackTx struct{ failCommit bool }

func (callbackDriver) Open(name string) (driver.Conn, error) {
	return &callbackConn{failCommit: name == "fail"}, nil
}
func (*callbackConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*callbackConn) Close() error                        { return nil }
func (c *callbackConn) Begin() (driver.Tx, error)         { return &callbackTx{c.failCommit}, nil }
func (*callbackConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}
func (tx *callbackTx) Commit() error {
	if tx.failCommit {
		return errors.New("injected commit failure")
	}
	return nil
}
func (*callbackTx) Rollback() error { return nil }

func newCallbackTransaction(t *testing.T, ctx context.Context, fail bool) *Transaction {
	t.Helper()
	name := "ok"
	if fail {
		name = "fail"
	}
	db, err := sqlx.Open(callbackDriverName, name)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	raw, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	tx := &Transaction{Tx: raw}
	t.Cleanup(func() { _ = tx.Rollback() })
	return tx
}

func TestAfterCommitSuccessRunsOnceWithDetachedContext(t *testing.T) {
	tx := newCallbackTransaction(t, context.Background(), false)
	type key struct{}
	ctx := SaveToContext(context.WithValue(context.Background(), key{}, "actor"), tx)
	ctx, cancel := context.WithCancel(ctx)
	calls := 0
	require.NoError(t, AfterCommit(ctx, func(work context.Context) {
		calls++
		require.NoError(t, work.Err())
		require.Equal(t, "actor", work.Value(key{}))
		_, err := FromCtx(work)
		require.Error(t, err, "callback must never reuse completed SQL transaction")
		_, bounded := work.Deadline()
		require.True(t, bounded)
		require.True(t, tx.committed)
		require.ErrorIs(t, tx.AfterCommit(work, func(context.Context) {}), sql.ErrTxDone)
	}))
	require.Zero(t, calls)
	cancel() // request cancellation after registration does not undo SQL commit
	require.NoError(t, tx.Commit())
	require.Equal(t, 1, calls)
	require.Error(t, tx.Commit())
	require.ErrorIs(t, tx.Rollback(), sql.ErrTxDone)
	require.Equal(t, 1, calls)
}

func TestAfterCommitRollbackCommitFailureAndCancellationDiscardCallbacks(t *testing.T) {
	for _, outcome := range []string{"rollback", "failed commit", "canceled transaction"} {
		t.Run(outcome, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			tx := newCallbackTransaction(t, ctx, outcome == "failed commit")
			calls := 0
			require.NoError(t, AfterCommit(SaveToContext(ctx, tx), func(context.Context) { calls++ }))
			if outcome == "rollback" {
				require.NoError(t, tx.Rollback())
			} else {
				if outcome == "canceled transaction" {
					cancel()
				}
				require.Error(t, tx.Commit())
			}
			require.Zero(t, calls)
			require.Empty(t, tx.afterCommit)
			require.ErrorIs(t, tx.AfterCommit(context.Background(), func(context.Context) {}), sql.ErrTxDone)
		})
	}
}

func TestAfterCommitPanicDoesNotFailCommitOrSkipLaterCallbacks(t *testing.T) {
	tx := newCallbackTransaction(t, context.Background(), false)
	ctx := SaveToContext(context.Background(), tx)
	require.NoError(t, AfterCommit(ctx, func(context.Context) { panic("synthetic secret") }))
	called := false
	require.NoError(t, AfterCommit(ctx, func(context.Context) { called = true }))
	require.NoError(t, tx.Commit())
	require.True(t, called)
}

func TestAfterCommitSavepointsDiscardOnlyRolledBackWork(t *testing.T) {
	tx := newCallbackTransaction(t, context.Background(), false)
	ctx := SaveToContext(context.Background(), tx)
	var called []string
	register := func(name string) {
		require.NoError(t, AfterCommit(ctx, func(context.Context) { called = append(called, name) }))
	}
	exec := func(query string) { _, err := tx.ExecContext(ctx, query); require.NoError(t, err) }
	register("outer")
	exec("SAVEPOINT sample")
	register("rejected sample")
	exec("SAVEPOINT nested")
	register("rejected nested")
	exec("ROLLBACK TO SAVEPOINT sample")
	register("retry")
	exec("RELEASE SAVEPOINT sample")
	exec("SAVEPOINT sample") // reusing the name starts a new checkpoint
	register("released")
	exec("RELEASE sample")
	exec(`SAVEPOINT "quoted sample"`)
	register("discarded quoted")
	exec(`ROLLBACK TO "quoted sample"`)
	exec(`RELEASE "quoted sample"`)
	exec(`SAVEPOINT "mixed"`)
	register("discarded mixed")
	exec(`ROLLBACK TO mixed`)
	exec(`RELEASE mixed`)
	require.NoError(t, tx.Commit())
	require.Equal(t, []string{"outer", "retry", "released"}, called)
}

func TestAfterCommitUnsupportedTransactionFailsClosed(t *testing.T) {
	tx := newCallbackTransaction(t, context.Background(), false)
	ctx := SaveToContext(context.Background(), tx.Tx) // raw sqlx has no hooks
	called := false
	require.Error(t, AfterCommit(ctx, func(context.Context) { called = true }))
	require.NoError(t, tx.Commit())
	require.False(t, called)
}
