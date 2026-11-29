package device

import (
	"context"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/pagination"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/repo"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/resource"
)

const (
	tableName    string = `public.devices`
	tenantColumn        = `tenant_id`
)

var (
	updatableTableColumns = []string{"name", "description", "tenant_id", "status", "data_model_id", "auth", "tags", "communication_token", "client_cert", "client_cert_key", "client_cert_serial", "client_cert_expires_at", "created_at", "updated_at"}
	idTableColumns        = []string{"id"}
	tableColumns          = append(idTableColumns, updatableTableColumns...)
)

type EntityConverter interface {
	ToEntity(model model.Device) (*Entity, error)
	FromEntity(entity *Entity) (*model.Device, error)
}

type repository struct {
	creator               repo.CreatorGlobal
	existQuerierGlobal    repo.ExistQuerierGlobal
	singleGetter          repo.SingleGetter
	singleGetterGlobal    repo.SingleGetterGlobal
	pageableQuerier       repo.PageableQuerier
	pageableQuerierGlobal repo.PageableQuerierGlobal
	updaterGlobal         repo.UpdaterGlobal
	statusUpdater         repo.Updater
	deleterGlobal         repo.DeleterGlobal
	deleter               repo.Deleter
	listerGlobal          repo.ListerGlobal
	lister                repo.Lister
	conv                  EntityConverter
}

func NewRepository(converter EntityConverter) *repository {
	return &repository{
		creator:               repo.NewCreatorGlobal(resource.Device, tableName, tableColumns),
		existQuerierGlobal:    repo.NewExistQuerierGlobal(resource.Device, tableName),
		singleGetter:          repo.NewSingleGetterWithEmbeddedTenant(tableName, tenantColumn, tableColumns),
		singleGetterGlobal:    repo.NewSingleGetterGlobal(resource.Device, tableName, tableColumns),
		pageableQuerier:       repo.NewPageableQuerierWithEmbeddedTenant(tableName, tenantColumn, tableColumns),
		pageableQuerierGlobal: repo.NewPageableQuerierGlobal(resource.Device, tableName, tableColumns),
		updaterGlobal:         repo.NewUpdaterGlobal(resource.Device, tableName, updatableTableColumns, idTableColumns),
		statusUpdater:         repo.NewTenantScopedUpdater(tableName, []string{"status", "updated_at"}, tenantColumn, idTableColumns),
		deleterGlobal:         repo.NewDeleterGlobal(resource.Device, tableName),
		deleter:               repo.NewDeleter(tableName),
		listerGlobal:          repo.NewListerGlobal(resource.Device, tableName, tableColumns),
		lister:                repo.NewListerWithEmbeddedTenant(tableName, tenantColumn, tableColumns),
		conv:                  converter,
	}
}

// Create missing godoc
func (r *repository) Create(ctx context.Context, item model.Device) error {
	logger.C(ctx).Debugf("Converting Application Template with id %s to entity", item.ID)
	entity, err := r.conv.ToEntity(item)
	if err != nil {
		return err
	}

	now := time.Now()
	entity.CreatedAt = &now
	entity.UpdatedAt = &now

	logger.C(ctx).Debugf("Persisting Application Template entity with id %s to db", item.ID)
	return r.creator.Create(ctx, entity)
}

// Get missing godoc
func (r *repository) Get(ctx context.Context, id, tnt string) (*model.Device, error) {
	var entity Entity
	if err := r.singleGetter.Get(ctx, resource.Device, tnt, repo.Conditions{repo.NewEqualCondition("id", id)}, repo.NoOrderBy, &entity); err != nil {
		return nil, err
	}

	result, err := r.conv.FromEntity(&entity)
	if err != nil {
		return nil, err
	}

	return result, nil
}

func (r *repository) ListByIDs(ctx context.Context, tenant string, ids []string) ([]*model.Device, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var entities EntityCollection
	if err := r.lister.List(ctx, resource.Device, tenant, &entities, repo.NewInConditionForStringValues("id", ids)); err != nil {
		return nil, err
	}

	return r.multipleFromEntities(entities)
}

// Exists missing godoc
func (r *repository) Exists(ctx context.Context, id string) (bool, error) {
	return r.existQuerierGlobal.ExistsGlobal(ctx, repo.Conditions{repo.NewEqualCondition("id", id)})
}

// ListAll missing godoc
func (r *repository) ListAll(ctx context.Context, tenantID string) ([]*model.Device, error) {
	var entities EntityCollection

	err := r.lister.List(ctx, resource.Device, tenantID, &entities)

	if err != nil {
		return nil, err
	}

	return r.multipleFromEntities(entities)
}

// ListPage returns a page of devices for the given tenant
func (r *repository) ListPage(ctx context.Context, tenantID string, pageSize int, cursor string) ([]*model.Device, *pagination.Page, int, error) {
	var entities EntityCollection

	page, totalCount, err := r.pageableQuerier.List(ctx, resource.Device, tenantID, pageSize, cursor, "created_at", &entities)
	if err != nil {
		return nil, nil, 0, err
	}

	items, err := r.multipleFromEntities(entities)
	if err != nil {
		return nil, nil, 0, err
	}

	return items, page, totalCount, nil
}

// ListAllGlobal missing godoc
func (r *repository) ListAllGlobal(ctx context.Context) ([]*model.Device, error) {
	var entities EntityCollection

	err := r.listerGlobal.ListGlobal(ctx, &entities)

	if err != nil {
		return nil, err
	}

	return r.multipleFromEntities(entities)
}

// Update missing godoc
func (r *repository) Update(ctx context.Context, model model.Device) error {
	entity, err := r.conv.ToEntity(model)
	if err != nil {
		return err
	}

	now := time.Now()
	entity.UpdatedAt = &now

	return r.updaterGlobal.UpdateSingleGlobal(ctx, entity)
}

// UpdateStatus changes only operational status and its timestamp, preserving
// concurrent configuration and credential changes. Scope comes from the caller,
// not from a previously fetched device snapshot.
func (r *repository) UpdateStatus(ctx context.Context, id string, status model.DeviceStatus) error {
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	entity := &Entity{ID: id, Status: string(status), UpdatedAt: &now}
	return r.statusUpdater.UpdateSingle(ctx, resource.Device, tnt, entity)
}

// Delete missing godoc
func (r *repository) Delete(ctx context.Context, id, tenantID string) error {
	return r.deleter.DeleteOne(ctx, resource.Device, tenantID, repo.Conditions{repo.NewEqualCondition("id", id)})
}

// CountByDataModelID returns the number of devices using the given data model
func (r *repository) CountByDataModelID(ctx context.Context, tenantID, dataModelID string) (int, error) {
	return r.lister.Count(ctx, resource.Device, tenantID, repo.NewEqualCondition("data_model_id", dataModelID))
}

// GetByToken retrieves a device by its communication token (global lookup, no tenant filter)
func (r *repository) GetByToken(ctx context.Context, token string) (*model.Device, error) {
	var entity Entity
	if err := r.singleGetterGlobal.GetGlobal(ctx, repo.Conditions{repo.NewEqualCondition("communication_token", token)}, repo.NoOrderBy, &entity); err != nil {
		return nil, err
	}

	return r.conv.FromEntity(&entity)
}

func (r *repository) multipleFromEntities(entities EntityCollection) ([]*model.Device, error) {
	items := make([]*model.Device, 0, len(entities))
	for _, ent := range entities {
		m, err := r.conv.FromEntity(&ent)
		if err != nil {
			return nil, err
		}

		items = append(items, m)
	}
	return items, nil
}
