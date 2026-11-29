package domain

import (
	"context"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/group"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
)

// Local construction avoids adding fields or hooks to RootResolver.
func workspaceTransaction[T any](ctx context.Context, r *RootResolver, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	tx, err := r.persistence.Begin()
	if err != nil {
		return zero, err
	}
	defer r.persistence.RollbackUnlessCommitted(ctx, tx)
	ctx = persistence.SaveToContext(ctx, tx)
	out, err := fn(ctx)
	if err != nil {
		return zero, err
	}
	if err := tx.Commit(); err != nil {
		return zero, err
	}
	return out, nil
}

func graphqlWorkspace(w *workspace.Workspace) *graphql.Workspace {
	return &graphql.Workspace{ID: w.ID, Name: w.Name, Role: graphql.Role(w.Role), IsPersonal: w.IsPersonal}
}

func graphqlGroup(g *group.Group) *graphql.DeviceGroup {
	return &graphql.DeviceGroup{ID: g.ID, Name: g.Name, Description: g.Description, ParentID: g.ParentID, DeviceIds: g.DeviceIDs}
}

func groupInput(in graphql.DeviceGroupInput) group.Input {
	return group.Input{Name: in.Name, Description: in.Description, ParentID: in.ParentID}
}

func (r *queryResolver) Workspaces(ctx context.Context) ([]*graphql.Workspace, error) {
	return workspaceTransaction(ctx, r.RootResolver, func(ctx context.Context) ([]*graphql.Workspace, error) {
		items, err := workspace.List(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]*graphql.Workspace, 0, len(items))
		for _, w := range items {
			out = append(out, graphqlWorkspace(w))
		}
		return out, nil
	})
}

func (r *queryResolver) ActiveWorkspace(ctx context.Context) (*graphql.Workspace, error) {
	return workspaceTransaction(ctx, r.RootResolver, func(ctx context.Context) (*graphql.Workspace, error) {
		u, err := workspace.CurrentUser(ctx)
		if err != nil {
			return nil, err
		}
		id, err := tenant.LoadFromContext(ctx)
		if err != nil {
			return nil, err
		}
		w, err := workspace.Resolve(ctx, u, id)
		if err != nil {
			return nil, err
		}
		return graphqlWorkspace(w), nil
	})
}

func (r *queryResolver) DeviceGroups(ctx context.Context, first *int, after *string) ([]*graphql.DeviceGroup, error) {
	return workspaceTransaction(ctx, r.RootResolver, func(ctx context.Context) ([]*graphql.DeviceGroup, error) {
		items, err := group.NewService(group.NewRepository()).List(ctx, first, after)
		if err != nil {
			return nil, err
		}
		out := make([]*graphql.DeviceGroup, 0, len(items))
		for _, g := range items {
			out = append(out, graphqlGroup(g))
		}
		return out, nil
	})
}

func (r *queryResolver) DeviceGroup(ctx context.Context, id string) (*graphql.DeviceGroup, error) {
	return workspaceTransaction(ctx, r.RootResolver, func(ctx context.Context) (*graphql.DeviceGroup, error) {
		g, err := group.NewService(group.NewRepository()).Get(ctx, id)
		if apperrors.IsNotFoundError(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return graphqlGroup(g), nil
	})
}

func (r *mutationResolver) CreateDeviceGroup(ctx context.Context, input graphql.DeviceGroupInput) (*graphql.DeviceGroup, error) {
	return workspaceTransaction(ctx, r.RootResolver, func(ctx context.Context) (*graphql.DeviceGroup, error) {
		g, err := group.NewService(group.NewRepository()).Create(ctx, groupInput(input))
		if err != nil {
			return nil, err
		}
		return graphqlGroup(g), nil
	})
}

func (r *mutationResolver) UpdateDeviceGroup(ctx context.Context, id string, input graphql.DeviceGroupInput) (*graphql.DeviceGroup, error) {
	return workspaceTransaction(ctx, r.RootResolver, func(ctx context.Context) (*graphql.DeviceGroup, error) {
		g, err := group.NewService(group.NewRepository()).Update(ctx, id, groupInput(input))
		if err != nil {
			return nil, err
		}
		return graphqlGroup(g), nil
	})
}

func (r *mutationResolver) DeleteDeviceGroup(ctx context.Context, id string) (string, error) {
	return workspaceTransaction(ctx, r.RootResolver, func(ctx context.Context) (string, error) {
		if err := group.NewService(group.NewRepository()).Delete(ctx, id); err != nil {
			return "", err
		}
		return id, nil
	})
}

func (r *mutationResolver) AssignDevicesToGroup(ctx context.Context, groupID string, deviceIds []string) (*graphql.DeviceGroup, error) {
	return r.setGroupDevices(ctx, groupID, deviceIds, true)
}

func (r *mutationResolver) RemoveDevicesFromGroup(ctx context.Context, groupID string, deviceIds []string) (*graphql.DeviceGroup, error) {
	return r.setGroupDevices(ctx, groupID, deviceIds, false)
}

func (r *mutationResolver) setGroupDevices(ctx context.Context, id string, deviceIDs []string, assign bool) (*graphql.DeviceGroup, error) {
	return workspaceTransaction(ctx, r.RootResolver, func(ctx context.Context) (*graphql.DeviceGroup, error) {
		g, err := group.NewService(group.NewRepository()).SetDevices(ctx, id, deviceIDs, assign)
		if err != nil {
			return nil, err
		}
		return graphqlGroup(g), nil
	})
}
