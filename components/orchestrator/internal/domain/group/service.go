package group

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/google/uuid"
)

const MaxGroups = 1000
const MaxDevicesPerGroup = 1000
const MaxBatchSize = 100
const MaxPageSize = 100

type Group struct {
	ID          string
	Name        string
	Description *string
	ParentID    *string
	DeviceIDs   []string
}

type Input struct {
	Name        string
	Description *string
	ParentID    *string
}

// All repository operations include tenantID, even when ids are globally unique.
type Repository interface {
	Lock(context.Context, string) error
	Count(context.Context, string) (int, error)
	List(context.Context, string, int, string) ([]*Group, error)
	Get(context.Context, string, string) (*Group, error)
	Ancestors(context.Context, string, string) ([]string, error)
	Create(context.Context, string, *Group) error
	Update(context.Context, string, *Group) error
	Delete(context.Context, string, string) error
	ExistingDevices(context.Context, string, []string) ([]string, error)
	SetDevices(context.Context, string, string, []string, bool) error
}

type Service struct{ repo Repository }

func NewService(repo Repository) *Service { return &Service{repo: repo} }

func scope(ctx context.Context, minimum model.Role) (string, error) {
	if err := workspace.RequireRole(ctx, minimum); err != nil {
		return "", err
	}
	return tenant.LoadFromContext(ctx)
}

func validID(id string) (string, error) {
	u, err := uuid.Parse(id)
	if err != nil || u == uuid.Nil {
		return "", apperrors.NewInvalidDataError("invalid id")
	}
	return u.String(), nil
}

func (s *Service) List(ctx context.Context, first *int, after *string) ([]*Group, error) {
	t, err := scope(ctx, model.RoleViewer)
	if err != nil {
		return nil, err
	}
	n := MaxPageSize
	if first != nil {
		n = *first
	}
	if n < 1 || n > MaxPageSize {
		return nil, apperrors.NewInvalidDataError("first must be 1..100")
	}
	cursor := ""
	if after != nil {
		cursor, err = validID(*after)
		if err != nil {
			return nil, err
		}
	}
	return s.repo.List(ctx, t, n, cursor)
}

func (s *Service) Get(ctx context.Context, id string) (*Group, error) {
	t, err := scope(ctx, model.RoleViewer)
	if err != nil {
		return nil, err
	}
	id, err = validID(id)
	if err != nil {
		return nil, err
	}
	return s.repo.Get(ctx, t, id)
}

// Parent changes serialize per tenant before reading ancestors, preventing two
// concurrent valid edits from jointly introducing a cycle (A->B and B->A).
func (s *Service) validateInput(ctx context.Context, t, id string, in Input) (Input, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !utf8.ValidString(in.Name) || strings.ContainsRune(in.Name, '\x00') || utf8.RuneCountInString(in.Name) < 1 || utf8.RuneCountInString(in.Name) > 256 {
		return in, apperrors.NewInvalidDataError("name must be 1..256 characters")
	}
	if in.Description != nil && (!utf8.ValidString(*in.Description) || strings.ContainsRune(*in.Description, '\x00') || utf8.RuneCountInString(*in.Description) > 4096) {
		return in, apperrors.NewInvalidDataError("description must be at most 4096 characters")
	}
	if in.ParentID == nil {
		return in, nil
	}
	parent, err := validID(*in.ParentID)
	if err != nil {
		return in, err
	}
	in.ParentID = &parent
	if parent == id {
		return in, apperrors.NewInvalidDataError("group cannot be its own parent")
	}
	if _, err := s.repo.Get(ctx, t, parent); err != nil {
		return in, err
	}
	ancestors, err := s.repo.Ancestors(ctx, t, parent)
	if err != nil {
		return in, err
	}
	if len(ancestors) > MaxGroups {
		return in, apperrors.NewInvalidDataError("group hierarchy too deep")
	}
	for _, ancestor := range ancestors {
		if ancestor == id {
			return in, apperrors.NewInvalidDataError("group hierarchy would contain a cycle")
		}
	}
	return in, nil
}

func (s *Service) Create(ctx context.Context, in Input) (*Group, error) {
	t, err := scope(ctx, model.RoleOperator)
	if err != nil {
		return nil, err
	}
	if err := s.repo.Lock(ctx, t); err != nil {
		return nil, err
	}
	n, err := s.repo.Count(ctx, t)
	if err != nil {
		return nil, err
	}
	if n >= MaxGroups {
		return nil, apperrors.NewInvalidDataError("workspace group limit reached")
	}
	id := uuid.NewString()
	in, err = s.validateInput(ctx, t, id, in)
	if err != nil {
		return nil, err
	}
	g := &Group{ID: id, Name: in.Name, Description: in.Description, ParentID: in.ParentID, DeviceIDs: []string{}}
	if err := s.repo.Create(ctx, t, g); err != nil {
		return nil, err
	}
	return g, nil
}

func (s *Service) Update(ctx context.Context, id string, in Input) (*Group, error) {
	t, err := scope(ctx, model.RoleOperator)
	if err != nil {
		return nil, err
	}
	id, err = validID(id)
	if err != nil {
		return nil, err
	}
	if err := s.repo.Lock(ctx, t); err != nil {
		return nil, err
	}
	g, err := s.repo.Get(ctx, t, id)
	if err != nil {
		return nil, err
	}
	in, err = s.validateInput(ctx, t, id, in)
	if err != nil {
		return nil, err
	}
	g.Name, g.Description, g.ParentID = in.Name, in.Description, in.ParentID
	if err := s.repo.Update(ctx, t, g); err != nil {
		return nil, err
	}
	return g, nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	t, err := scope(ctx, model.RoleOperator)
	if err != nil {
		return err
	}
	id, err = validID(id)
	if err != nil {
		return err
	}
	if err := s.repo.Lock(ctx, t); err != nil {
		return err
	}
	if _, err := s.repo.Get(ctx, t, id); err != nil {
		return err
	}
	return s.repo.Delete(ctx, t, id)
}

func (s *Service) SetDevices(ctx context.Context, id string, deviceIDs []string, assign bool) (*Group, error) {
	t, err := scope(ctx, model.RoleOperator)
	if err != nil {
		return nil, err
	}
	id, err = validID(id)
	if err != nil {
		return nil, err
	}
	if len(deviceIDs) < 1 || len(deviceIDs) > MaxBatchSize {
		return nil, apperrors.NewInvalidDataError("device batch must contain 1..100 ids")
	}
	seen := make(map[string]bool, len(deviceIDs))
	ids := make([]string, 0, len(deviceIDs))
	for _, raw := range deviceIDs {
		deviceID, err := validID(raw)
		if err != nil {
			return nil, err
		}
		if !seen[deviceID] {
			ids = append(ids, deviceID)
			seen[deviceID] = true
		}
	}
	if err := s.repo.Lock(ctx, t); err != nil {
		return nil, err
	}
	g, err := s.repo.Get(ctx, t, id)
	if err != nil {
		return nil, err
	}
	existing, err := s.repo.ExistingDevices(ctx, t, ids)
	if err != nil {
		return nil, err
	}
	if len(existing) != len(ids) {
		return nil, apperrors.NewInvalidDataError("one or more devices do not exist in this workspace")
	}
	if assign {
		combined := make(map[string]bool, len(g.DeviceIDs)+len(ids))
		for _, deviceID := range g.DeviceIDs {
			combined[deviceID] = true
		}
		for _, deviceID := range ids {
			combined[deviceID] = true
		}
		if len(combined) > MaxDevicesPerGroup {
			return nil, apperrors.NewInvalidDataError("group device limit reached")
		}
	}
	if err := s.repo.SetDevices(ctx, t, id, ids, assign); err != nil {
		return nil, err
	}
	return s.repo.Get(ctx, t, id)
}
