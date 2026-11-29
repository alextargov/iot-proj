package group

import (
	"context"
	"database/sql"
	"errors"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/resource"
	"github.com/lib/pq"
)

type repository struct{}

func NewRepository() Repository { return &repository{} }

type entity struct {
	ID          string         `db:"id"`
	Name        string         `db:"name"`
	Description sql.NullString `db:"description"`
	ParentID    sql.NullString `db:"parent_id"`
	DeviceIDs   pq.StringArray `db:"device_ids"`
}

func (e entity) model() *Group {
	g := &Group{ID: e.ID, Name: e.Name, DeviceIDs: append([]string{}, e.DeviceIDs...)}
	if e.Description.Valid {
		g.Description = &e.Description.String
	}
	if e.ParentID.Valid {
		g.ParentID = &e.ParentID.String
	}
	return g
}

const selectGroup = `SELECT g.id, g.name, g.description, g.parent_id,
	ARRAY(SELECT d.device_id::text FROM device_group_devices d
	      WHERE d.tenant_id = g.tenant_id AND d.group_id = g.id ORDER BY d.device_id) AS device_ids
	FROM device_groups g `

func (r *repository) Lock(ctx context.Context, t string) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	var id string
	// Separate statement before hierarchy reads: fresh READ COMMITTED snapshot
	// after lock acquisition observes edits by the preceding transaction.
	return db.GetContext(ctx, &id, `SELECT id FROM tenants WHERE id = $1 FOR UPDATE`, t)
}

func (r *repository) Count(ctx context.Context, t string) (int, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return 0, err
	}
	var n int
	err = db.GetContext(ctx, &n, `SELECT count(*) FROM device_groups WHERE tenant_id = $1`, t)
	return n, err
}

func (r *repository) List(ctx context.Context, t string, n int, after string) ([]*Group, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	entities := make([]entity, 0)
	query := selectGroup + `WHERE g.tenant_id = $1 `
	args := []any{t, n}
	if after != "" {
		query += `AND g.id > $3::uuid `
		args = append(args, after)
	}
	err = db.SelectContext(ctx, &entities, query+`ORDER BY g.id LIMIT $2`, args...)
	if err != nil {
		return nil, err
	}
	items := make([]*Group, 0, len(entities))
	for _, e := range entities {
		items = append(items, e.model())
	}
	return items, nil
}

func (r *repository) Get(ctx context.Context, t, id string) (*Group, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	var e entity
	err = db.GetContext(ctx, &e, selectGroup+`WHERE g.tenant_id = $1 AND g.id = $2`, t, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperrors.NewNotFoundError(resource.Type("DeviceGroup"), id)
	}
	if err != nil {
		return nil, err
	}
	return e.model(), nil
}

func (r *repository) Ancestors(ctx context.Context, t, id string) ([]string, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0)
	// UNION, not UNION ALL, also terminates safely on historical corrupt cycles.
	err = db.SelectContext(ctx, &ids, `WITH RECURSIVE ancestors AS (
		SELECT id, parent_id FROM device_groups WHERE tenant_id = $1 AND id = $2
		UNION
		SELECT g.id, g.parent_id FROM device_groups g JOIN ancestors a ON g.id = a.parent_id
		WHERE g.tenant_id = $1
	) SELECT id FROM ancestors LIMIT $3`, t, id, MaxGroups+1)
	return ids, err
}

func (r *repository) Create(ctx context.Context, t string, g *Group) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO device_groups(id, tenant_id, name, description, parent_id)
		VALUES ($1,$2,$3,$4,$5)`, g.ID, t, g.Name, g.Description, g.ParentID)
	return err
}

func (r *repository) Update(ctx context.Context, t string, g *Group) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE device_groups SET name=$3, description=$4, parent_id=$5,
		updated_at=CURRENT_TIMESTAMP WHERE tenant_id=$1 AND id=$2`, t, g.ID, g.Name, g.Description, g.ParentID)
	return err
}

func (r *repository) Delete(ctx context.Context, t, id string) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE device_groups SET parent_id=NULL, updated_at=CURRENT_TIMESTAMP
		WHERE tenant_id=$1 AND parent_id=$2`, t, id)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM device_groups WHERE tenant_id=$1 AND id=$2`, t, id)
	return err
}

func (r *repository) ExistingDevices(ctx context.Context, t string, ids []string) ([]string, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	existing := make([]string, 0)
	// Lock devices against deletion until assignment is committed.
	err = db.SelectContext(ctx, &existing, `SELECT id FROM devices
		WHERE tenant_id=$1 AND id=ANY($2::uuid[]) ORDER BY id FOR KEY SHARE`, t, pq.Array(ids))
	return existing, err
}

func (r *repository) SetDevices(ctx context.Context, t, id string, ids []string, assign bool) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	if assign {
		_, err = db.ExecContext(ctx, `INSERT INTO device_group_devices(tenant_id, group_id, device_id)
			SELECT $1::uuid, $2::uuid, unnest($3::uuid[]) ON CONFLICT DO NOTHING`, t, id, pq.Array(ids))
	} else {
		_, err = db.ExecContext(ctx, `DELETE FROM device_group_devices
			WHERE tenant_id=$1 AND group_id=$2 AND device_id=ANY($3::uuid[])`, t, id, pq.Array(ids))
	}
	return err
}
