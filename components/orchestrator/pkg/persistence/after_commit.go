package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
)

type commitCallback struct {
	ctx  context.Context
	work func(context.Context)
}

type callbackSavepoint struct {
	name  string
	count int
}

var savepointCommand = regexp.MustCompile(`(?is)^\s*(SAVEPOINT|RELEASE(?:\s+SAVEPOINT)?|ROLLBACK\s+TO(?:\s+SAVEPOINT)?)\s+("(?:[^"]|"")*"|[a-z_][a-z0-9_$]*)\s*;?\s*$`)

// DetachedContext retains actor/tenant/logging values, but never a completed
// database transaction or the originating request's cancellation. External work
// must install its own timeout and, if necessary, a fresh transaction.
func DetachedContext(ctx context.Context) context.Context {
	return context.WithValue(context.WithoutCancel(ctx), PersistenceCtxKey, nil)
}

// RequireAfterCommit fails closed for legacy/raw transactions. Their Commit
// cannot safely dispatch side effects; never substitute immediate execution.
func RequireAfterCommit(ctx context.Context) error {
	op, err := FromCtx(ctx)
	if err != nil {
		return err
	}
	if _, ok := op.(interface {
		AfterCommit(context.Context, func(context.Context)) error
	}); !ok {
		return fmt.Errorf("transaction does not support post-commit callbacks")
	}
	return nil
}

// AfterCommit registers work on the active transaction. Work runs once after a
// successful SQL commit, never on rollback or failed commit. Callbacks should be
// short; long external operations can launch their own bounded work here.
func AfterCommit(ctx context.Context, work func(context.Context)) error {
	if err := RequireAfterCommit(ctx); err != nil {
		return err
	}
	op, _ := FromCtx(ctx)
	return op.(interface {
		AfterCommit(context.Context, func(context.Context)) error
	}).AfterCommit(ctx, work)
}

func (tx *Transaction) AfterCommit(ctx context.Context, work func(context.Context)) error {
	if work == nil {
		return fmt.Errorf("post-commit callback is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tx.mu.Lock()
	defer tx.mu.Unlock()
	if tx.finished {
		return sql.ErrTxDone
	}
	tx.afterCommit = append(tx.afterCommit, commitCallback{ctx: DetachedContext(ctx), work: work})
	return nil
}

func runCommitCallback(callback commitCallback) {
	ctx, cancel := context.WithTimeout(callback.ctx, 30*time.Second)
	defer cancel()
	defer func() {
		if recover() != nil {
			// Panic values can contain credentials or request payloads.
			logger.C(ctx).Error("Post-commit callback panicked")
		}
	}()
	callback.work(ctx)
}

func (tx *Transaction) Rollback() error {
	tx.mu.Lock()
	defer tx.mu.Unlock()
	if tx.finished {
		return sql.ErrTxDone
	}
	tx.finished = true
	tx.afterCommit, tx.savepoints = nil, nil
	return tx.Tx.Rollback()
}

// ExecContext tracks callback checkpoints alongside SQL savepoints. In
// particular, a simulator's ROLLBACK TO SAVEPOINT must discard callbacks from
// the rejected metric even when its outer schedule/error transaction commits.
func (tx *Transaction) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	tx.mu.Lock()
	defer tx.mu.Unlock()
	result, err := tx.Tx.ExecContext(ctx, query, args...)
	if err != nil {
		return result, err
	}
	command := savepointCommand.FindStringSubmatch(query)
	if command == nil {
		return result, nil
	}
	operation, name := strings.ToUpper(strings.Fields(command[1])[0]), command[2]
	if strings.HasPrefix(name, `"`) {
		name = strings.ReplaceAll(name[1:len(name)-1], `""`, `"`)
	} else {
		name = strings.ToLower(name)
	}
	if operation == "SAVEPOINT" {
		tx.savepoints = append(tx.savepoints, callbackSavepoint{name: name, count: len(tx.afterCommit)})
	} else {
		for i := len(tx.savepoints) - 1; i >= 0; i-- {
			if tx.savepoints[i].name != name {
				continue
			}
			if operation == "ROLLBACK" {
				clear(tx.afterCommit[tx.savepoints[i].count:])
				tx.afterCommit = tx.afterCommit[:tx.savepoints[i].count]
				tx.savepoints = tx.savepoints[:i+1]
			} else if operation == "RELEASE" {
				tx.savepoints = tx.savepoints[:i]
			}
			break
		}
	}
	return result, nil
}
