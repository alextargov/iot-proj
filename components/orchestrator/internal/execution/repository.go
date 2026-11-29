package execution

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/pagination"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
)

type Run struct {
	ID          string     `db:"id"`
	WidgetID    string     `db:"widget_id"`
	TenantID    string     `db:"tenant_id"`
	Status      string     `db:"status"`
	Trigger     string     `db:"trigger"`
	CreatedAt   time.Time  `db:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
	FinishedAt  *time.Time `db:"finished_at"`
	SubmittedAt *time.Time `db:"submitted_at"`
	Message     string     `db:"message"`
	Output      string     `db:"output"`
	SourceCode  string     `db:"source_code"`
	Workspace   string     `db:"workspace"`
}

type Repository interface {
	Insert(context.Context, *Run) error
	Save(context.Context, *Run) error
	Get(context.Context, string, string, string) (*Run, error)
	List(context.Context, string, string, int, string) ([]*Run, *pagination.Page, int, error)
	Pending(context.Context, int) ([]*Run, error)
	Touch(context.Context, *Run) error
}

func (r *repository) Touch(ctx context.Context, run *Run) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE widget_executions SET updated_at=$1 WHERE id=$2 AND widget_id=$3 AND tenant_id=$4 AND status IN ('QUEUED','BUILDING','DEPLOYING','READY')`, time.Now().UTC(), run.ID, run.WidgetID, run.TenantID)
	return err
}

type repository struct{}

func NewRepository() Repository { return &repository{} }

func (r *repository) Insert(ctx context.Context, run *Run) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	_, err = db.NamedExecContext(ctx, `INSERT INTO widget_executions (id, widget_id, tenant_id, status, trigger, created_at, updated_at, source_code, workspace)
 VALUES (:id, :widget_id, :tenant_id, :status, :trigger, :created_at, :updated_at, :source_code, :workspace)`, run)
	return err
}

func (r *repository) Save(ctx context.Context, run *Run) error {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return err
	}
	// A stale observer must never resurrect a superseded or failed run.
	_, err = db.NamedExecContext(ctx, `UPDATE widget_executions SET status=:status, updated_at=:updated_at, finished_at=:finished_at, submitted_at=COALESCE(submitted_at,:submitted_at), message=:message, output=:output,
 source_code=CASE WHEN :status='QUEUED' THEN source_code ELSE '' END, workspace=CASE WHEN :status='QUEUED' THEN workspace ELSE '' END
 WHERE id=:id AND widget_id=:widget_id AND tenant_id=:tenant_id AND status NOT IN ('FAILED', 'SUPERSEDED')`, run)
	return err
}

func (r *repository) Get(ctx context.Context, tnt, widgetID, id string) (*Run, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	run := &Run{}
	err = db.GetContext(ctx, run, `SELECT * FROM widget_executions WHERE tenant_id=$1 AND widget_id=$2 AND id=$3`, tnt, widgetID, id)
	return run, err
}

type cursor struct {
	Time time.Time `json:"t"`
	ID   string    `json:"id"`
}

func encodeCursor(run *Run) string {
	data, _ := json.Marshal(cursor{run.CreatedAt, run.ID})
	return base64.RawURLEncoding.EncodeToString(data)
}
func decodeCursor(value string) (*cursor, error) {
	if len(value) > 512 {
		return nil, fmt.Errorf("invalid execution cursor")
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("invalid execution cursor")
	}
	var c cursor
	if json.Unmarshal(data, &c) != nil || c.Time.IsZero() || uuid.Validate(c.ID) != nil {
		return nil, fmt.Errorf("invalid execution cursor")
	}
	return &c, nil
}

func (r *repository) List(ctx context.Context, tnt, widgetID string, first int, after string) ([]*Run, *pagination.Page, int, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, nil, 0, err
	}
	query := `SELECT * FROM widget_executions WHERE tenant_id=$1 AND widget_id=$2`
	args := []interface{}{tnt, widgetID}
	if after != "" {
		c, err := decodeCursor(after)
		if err != nil {
			return nil, nil, 0, err
		}
		query += ` AND (created_at, id) < ($3, $4)`
		args = append(args, c.Time, c.ID)
	}
	args = append(args, first+1)
	query += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))
	items := []*Run{}
	if err := db.SelectContext(ctx, &items, query, args...); err != nil {
		return nil, nil, 0, err
	}
	page := &pagination.Page{HasNextPage: len(items) > first}
	if len(items) > first {
		items = items[:first]
	}
	if len(items) > 0 {
		page.StartCursor = encodeCursor(items[0])
		page.EndCursor = encodeCursor(items[len(items)-1])
	}
	var count int
	err = db.GetContext(ctx, &count, `SELECT count(*) FROM widget_executions WHERE tenant_id=$1 AND widget_id=$2`, tnt, widgetID)
	return items, page, count, err
}

func (r *repository) Pending(ctx context.Context, limit int) ([]*Run, error) {
	db, err := persistence.FromCtx(ctx)
	if err != nil {
		return nil, err
	}
	items := []*Run{}
	err = db.SelectContext(ctx, &items, `SELECT * FROM widget_executions WHERE status IN ('QUEUED','BUILDING','DEPLOYING','READY') ORDER BY updated_at, id LIMIT $1`, limit)
	return items, err
}
