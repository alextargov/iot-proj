package persistence

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"

	"github.com/pkg/errors"

	// Importing the database driver (postgresql)
	_ "github.com/lib/pq"

	"github.com/jmoiron/sqlx"
)

// RetryCount is a number of retries when trying to open the database
const RetryCount int = 50

// SaveToContext missing godoc
func SaveToContext(ctx context.Context, persistOp PersistenceOp) context.Context {
	return context.WithValue(ctx, PersistenceCtxKey, persistOp)
}

// FromCtx extracts DatabaseOp interface from context
func FromCtx(ctx context.Context) (PersistenceOp, error) {
	dbCtx := ctx.Value(PersistenceCtxKey)

	if db, ok := dbCtx.(PersistenceOp); ok {
		return db, nil
	}

	return nil, apperrors.NewInternalError("unable to fetch database from context")
}

// Transactioner missing godoc
//
//go:generate mockery --name=Transactioner --output=automock --outpkg=automock --case=underscore --disable-version-string
type Transactioner interface {
	Begin() (PersistenceTx, error)
	RollbackUnlessCommitted(ctx context.Context, tx PersistenceTx) (didRollback bool)
	PingContext(ctx context.Context) error
	Stats() sql.DBStats
}

type db struct {
	sqlDB *sqlx.DB
}

// PingContext missing godoc
func (db *db) PingContext(ctx context.Context) error {
	return db.sqlDB.PingContext(ctx)
}

// Stats missing godoc
func (db *db) Stats() sql.DBStats {
	return db.sqlDB.Stats()
}

// Begin missing godoc
func (db *db) Begin() (PersistenceTx, error) {
	return db.BeginContext(context.Background())
}

// BeginContext bounds both waiting for a pooled connection and the transaction
// lifetime, while preserving the existing Transactioner interface for callers.
func (db *db) BeginContext(ctx context.Context) (PersistenceTx, error) {
	tx, err := db.sqlDB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	customTx := &Transaction{
		Tx:        tx,
		committed: false,
	}
	return PersistenceTx(customTx), err
}

func BeginContext(ctx context.Context, transact Transactioner) (PersistenceTx, error) {
	if contextual, ok := transact.(interface {
		BeginContext(context.Context) (PersistenceTx, error)
	}); ok {
		return contextual.BeginContext(ctx)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return transact.Begin()
}

// RollbackUnlessCommitted missing godoc
func (db *db) RollbackUnlessCommitted(ctx context.Context, tx PersistenceTx) (didRollback bool) {
	customTx, ok := tx.(*Transaction)
	if !ok {
		logger.C(ctx).Warn("State aware transaction is not in use")
		db.rollback(ctx, tx)
		return true
	}
	customTx.mu.Lock()
	committed := customTx.committed
	customTx.mu.Unlock()
	if committed {
		return false
	}
	db.rollback(ctx, customTx)
	return true
}

func (db *db) rollback(ctx context.Context, tx PersistenceTx) {
	if err := tx.Rollback(); err == nil {
		logger.C(ctx).Warn("Transaction rolled back")
	} else if err != sql.ErrTxDone {
		logger.C(ctx).Warn(err)
	}
}

// Transaction missing godoc
type Transaction struct {
	*sqlx.Tx
	mu          sync.Mutex
	committed   bool
	finished    bool
	afterCommit []commitCallback
	savepoints  []callbackSavepoint
}

// Commit missing godoc
func (db *Transaction) Commit() error {
	db.mu.Lock()
	if db.finished {
		db.mu.Unlock()
		return apperrors.NewInternalError("transaction already committed")
	}
	db.finished = true
	callbacks := db.afterCommit
	db.afterCommit, db.savepoints = nil, nil
	if err := db.Tx.Commit(); err != nil {
		db.mu.Unlock()
		return errors.Wrap(err, "while committing transaction")
	}
	db.committed = true
	db.mu.Unlock()
	// A callback failure cannot undo a committed transaction or make callers
	// retry it. Each callback is isolated, including from panics.
	for _, callback := range callbacks {
		runCommitCallback(callback)
	}
	return nil
}

// PersistenceTx missing godoc
//
//go:generate mockery --name=PersistenceTx --output=automock --outpkg=automock --case=underscore --disable-version-string
type PersistenceTx interface {
	Commit() error
	Rollback() error
	PersistenceOp
}

// PersistenceOp missing godoc
//
//go:generate mockery --name=PersistenceOp --output=automock --outpkg=automock --case=underscore --disable-version-string
type PersistenceOp interface {
	GetContext(ctx context.Context, dest interface{}, query string, args ...interface{}) error
	SelectContext(ctx context.Context, dest interface{}, query string, args ...interface{}) error

	NamedExecContext(ctx context.Context, query string, arg interface{}) (sql.Result, error)
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
}

// Configure returns the instance of the database
func Configure(context context.Context, conf DatabaseConfig) (Transactioner, func() error, error) {
	db, closeFunc, err := waitForPersistance(context, conf, RetryCount)

	return db, closeFunc, err
}

func waitForPersistance(ctx context.Context, conf DatabaseConfig, retryCount int) (Transactioner, func() error, error) {
	var sqlxDB *sqlx.DB
	var err error

	for i := 0; i < retryCount; i++ {
		if i > 0 {
			time.Sleep(5 * time.Second)
		}
		logger.C(ctx).Info("Trying to connect to DB...")

		sqlxDB, err = sqlx.Open("postgres", conf.GetConnString())
		if err != nil {
			return nil, nil, err
		}
		ctxWithTimeout, cancelFunc := context.WithTimeout(ctx, time.Second)
		err = sqlxDB.PingContext(ctxWithTimeout)
		cancelFunc()
		if err != nil {
			logger.C(ctx).Info("Database ping failed; retrying connection")
			continue
		}

		logger.C(ctx).Infof("Configuring MaxOpenConnections: [%d], MaxIdleConnections: [%d], ConnectionMaxLifetime: [%s]", conf.MaxOpenConnections, conf.MaxIdleConnections, conf.ConnMaxLifetime.String())
		sqlxDB.SetMaxOpenConns(conf.MaxOpenConnections)
		sqlxDB.SetMaxIdleConns(conf.MaxIdleConnections)
		sqlxDB.SetConnMaxLifetime(conf.ConnMaxLifetime)
		return &db{sqlDB: sqlxDB}, sqlxDB.Close, nil
	}

	return nil, nil, err
}
