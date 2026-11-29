package devicetools

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
)

var ErrNotFound = errors.New("device tool not found")

type Store interface {
	ListSimulators(context.Context, string) ([]*Simulator, error)
	GetSimulator(context.Context, string, string) (*Simulator, error)
	SaveSimulator(context.Context, *Simulator, bool) error
	DeleteSimulator(context.Context, string, string) error
	ClaimDue(context.Context, time.Time) (*Simulator, error)
	FinishSample(context.Context, *Simulator) error
	HandleOperation(context.Context, string, string, string, time.Time) (bool, error)
	ListDiscoveries(context.Context, string, time.Time) ([]*Discovery, error)
	ReportDiscoveries(context.Context, string, []*Discovery, time.Time) ([]*Discovery, error)
	DeleteDiscovery(context.Context, string, string) error
}

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

const simulatorColumns = `id,tenant_id,device_id,name,metric_name,unit,pattern,min_value,max_value,interval_seconds,period_seconds,simulate_operations,state,sample_count,last_run_at,next_run_at,last_error,created_at,updated_at`
const discoveryColumns = `id,tenant_id,fingerprint,name,protocol,address,service_type,location,server,last_seen_at,expires_at`

func (r *Repository) ListSimulators(ctx context.Context, tnt string) ([]*Simulator, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*Simulator, 0)
	err = db.SelectContext(ctx, &items, `SELECT `+simulatorColumns+` FROM device_simulators WHERE tenant_id=$1 ORDER BY created_at,id LIMIT 100`, tnt)
	return items, err
}

func (r *Repository) GetSimulator(ctx context.Context, tnt, id string) (*Simulator, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	var item Simulator
	err = db.GetContext(ctx, &item, `SELECT `+simulatorColumns+` FROM device_simulators WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, tnt, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &item, err
}

func quotaLock(ctx context.Context, db persistence.PersistenceOp, tnt string) error {
	_, err := db.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "device-tools:"+tnt)
	return err
}

func (r *Repository) SaveSimulator(ctx context.Context, s *Simulator, create bool) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	if create {
		if err := quotaLock(ctx, db, s.TenantID); err != nil {
			return err
		}
		var count int
		if err := db.GetContext(ctx, &count, `SELECT count(*) FROM device_simulators WHERE tenant_id=$1`, s.TenantID); err != nil {
			return err
		}
		if count >= MaxSimulators {
			return fmt.Errorf("workspace simulator limit (%d) reached", MaxSimulators)
		}
		result, err := db.NamedExecContext(ctx, `INSERT INTO device_simulators (`+simulatorColumns+`) SELECT
		:id,:tenant_id,:device_id,:name,:metric_name,:unit,:pattern,:min_value,:max_value,:interval_seconds,:period_seconds,:simulate_operations,:state,:sample_count,:last_run_at,:next_run_at,:last_error,:created_at,:updated_at
		WHERE EXISTS (SELECT 1 FROM devices WHERE id=:device_id AND tenant_id=:tenant_id)`, s)
		return affected(result, err)
	}
	result, err := db.NamedExecContext(ctx, `UPDATE device_simulators SET device_id=:device_id,name=:name,metric_name=:metric_name,unit=:unit,pattern=:pattern,min_value=:min_value,max_value=:max_value,interval_seconds=:interval_seconds,period_seconds=:period_seconds,simulate_operations=:simulate_operations,state=:state,sample_count=:sample_count,last_run_at=:last_run_at,next_run_at=:next_run_at,last_error=:last_error,updated_at=:updated_at
	WHERE id=:id AND tenant_id=:tenant_id AND EXISTS (SELECT 1 FROM devices WHERE id=:device_id AND tenant_id=:tenant_id)`, s)
	return affected(result, err)
}

func affected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

func (r *Repository) DeleteSimulator(ctx context.Context, tnt, id string) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	result, err := db.ExecContext(ctx, `DELETE FROM device_simulators WHERE tenant_id=$1 AND id=$2`, tnt, id)
	return affected(result, err)
}

// The transaction holds the row lock until emission + schedule persistence
// commit, avoiding duplicate emission by multiple orchestrator replicas.
func (r *Repository) ClaimDue(ctx context.Context, now time.Time) (*Simulator, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	var s Simulator
	err = db.GetContext(ctx, &s, `SELECT `+simulatorColumns+` FROM device_simulators WHERE state='RUNNING' AND next_run_at <= $1 ORDER BY next_run_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`, now)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &s, err
}

func (r *Repository) FinishSample(ctx context.Context, s *Simulator) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	// Don't overwrite state/next_run_at if a rule invoked TURN_OFF in this very
	// transaction while evaluating the emitted metric.
	result, err := db.NamedExecContext(ctx, `UPDATE device_simulators SET sample_count=:sample_count,last_run_at=:last_run_at,last_error=:last_error,updated_at=:updated_at,
	next_run_at=CASE WHEN state='RUNNING' THEN :next_run_at ELSE next_run_at END
	WHERE id=:id AND tenant_id=:tenant_id`, s)
	return affected(result, err)
}

func (r *Repository) HandleOperation(ctx context.Context, tnt, deviceID, state string, now time.Time) (bool, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return false, err
	}
	// TURN_OFF pauses rather than stops, preserving waveform phase. Configurations
	// opt in individually; even STOPPED configs are handled without physical HTTP.
	var next *time.Time
	if state == Running {
		next = &now
	}
	result, err := db.ExecContext(ctx, `UPDATE device_simulators SET state=$3,next_run_at=$4,updated_at=$5 WHERE tenant_id=$1 AND device_id=$2 AND simulate_operations=true`, tnt, deviceID, state, next, now)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (r *Repository) ListDiscoveries(ctx context.Context, tnt string, now time.Time) ([]*Discovery, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*Discovery, 0)
	err = db.SelectContext(ctx, &items, `SELECT `+discoveryColumns+` FROM discovered_devices WHERE tenant_id=$1 AND expires_at>$2 ORDER BY last_seen_at DESC,id LIMIT 500`, tnt, now)
	return items, err
}

func (r *Repository) ReportDiscoveries(ctx context.Context, tnt string, items []*Discovery, now time.Time) ([]*Discovery, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	if err := quotaLock(ctx, db, tnt); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM discovered_devices WHERE tenant_id=$1 AND expires_at <= $2`, tnt, now); err != nil {
		return nil, err
	}
	var count int
	if err := db.GetContext(ctx, &count, `SELECT count(*) FROM discovered_devices WHERE tenant_id=$1`, tnt); err != nil {
		return nil, err
	}
	result := make([]*Discovery, 0, len(items))
	for _, item := range items {
		var exists bool
		if err := db.GetContext(ctx, &exists, `SELECT EXISTS (SELECT 1 FROM discovered_devices WHERE tenant_id=$1 AND fingerprint=$2)`, tnt, item.Fingerprint); err != nil {
			return nil, err
		}
		if !exists {
			if count >= MaxDiscoveries {
				return nil, fmt.Errorf("workspace discovery limit (%d) reached", MaxDiscoveries)
			}
			count++
		}
		_, err := db.NamedExecContext(ctx, `INSERT INTO discovered_devices (`+discoveryColumns+`) VALUES (:id,:tenant_id,:fingerprint,:name,:protocol,:address,:service_type,:location,:server,:last_seen_at,:expires_at)
		ON CONFLICT (tenant_id,fingerprint) DO UPDATE SET name=EXCLUDED.name,protocol=EXCLUDED.protocol,address=EXCLUDED.address,service_type=EXCLUDED.service_type,location=EXCLUDED.location,server=EXCLUDED.server,last_seen_at=EXCLUDED.last_seen_at,expires_at=EXCLUDED.expires_at`, item)
		if err != nil {
			return nil, err
		}
		var stored Discovery
		if err := db.GetContext(ctx, &stored, `SELECT `+discoveryColumns+` FROM discovered_devices WHERE tenant_id=$1 AND fingerprint=$2`, tnt, item.Fingerprint); err != nil {
			return nil, err
		}
		result = append(result, &stored)
	}
	return result, nil
}

func (r *Repository) DeleteDiscovery(ctx context.Context, tnt, id string) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	result, err := db.ExecContext(ctx, `DELETE FROM discovered_devices WHERE tenant_id=$1 AND id=$2`, tnt, id)
	return affected(result, err)
}
