package group

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const personalID = "11111111-1111-4111-8111-111111111111"
const teamID = "22222222-2222-4222-8222-222222222222"
const foreignID = "33333333-3333-4333-8333-333333333333"

type memoryRepo struct {
	groups        map[string]map[string]*Group
	devices       map[string]map[string]bool
	locks         int
	writes        int
	countOverride int
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{groups: make(map[string]map[string]*Group), devices: make(map[string]map[string]bool)}
}
func (r *memoryRepo) Lock(context.Context, string) error { r.locks++; return nil }
func (r *memoryRepo) Count(ctx context.Context, tenant string) (int, error) {
	if r.countOverride > 0 {
		return r.countOverride, nil
	}
	return len(r.groups[tenant]), nil
}
func (r *memoryRepo) List(ctx context.Context, tenant string, n int, after string) ([]*Group, error) {
	items := make([]*Group, 0)
	for _, g := range r.groups[tenant] {
		if g.ID > after {
			items = append(items, g)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	if len(items) > n {
		items = items[:n]
	}
	return items, nil
}
func (r *memoryRepo) Get(ctx context.Context, tenant, id string) (*Group, error) {
	g := r.groups[tenant][id]
	if g == nil {
		return nil, apperrors.NewNotFoundError("DeviceGroup", id)
	}
	copy := *g
	copy.DeviceIDs = append([]string{}, g.DeviceIDs...)
	return &copy, nil
}
func (r *memoryRepo) Ancestors(ctx context.Context, tenant, id string) ([]string, error) {
	ids := []string{}
	seen := map[string]bool{}
	for !seen[id] {
		g := r.groups[tenant][id]
		if g == nil {
			break
		}
		seen[id] = true
		ids = append(ids, id)
		if g.ParentID == nil {
			break
		}
		id = *g.ParentID
	}
	return ids, nil
}
func (r *memoryRepo) Create(ctx context.Context, tenant string, g *Group) error {
	if r.groups[tenant] == nil {
		r.groups[tenant] = make(map[string]*Group)
	}
	copy := *g
	r.groups[tenant][g.ID] = &copy
	r.writes++
	return nil
}
func (r *memoryRepo) Update(ctx context.Context, tenant string, g *Group) error {
	return r.Create(ctx, tenant, g)
}
func (r *memoryRepo) Delete(ctx context.Context, tenant, id string) error {
	for _, g := range r.groups[tenant] {
		if g.ParentID != nil && *g.ParentID == id {
			g.ParentID = nil
		}
	}
	delete(r.groups[tenant], id)
	r.writes++
	return nil
}
func (r *memoryRepo) ExistingDevices(ctx context.Context, tenant string, ids []string) ([]string, error) {
	existing := []string{}
	for _, id := range ids {
		if r.devices[tenant][id] {
			existing = append(existing, id)
		}
	}
	return existing, nil
}
func (r *memoryRepo) SetDevices(ctx context.Context, tenant, id string, ids []string, assign bool) error {
	g := r.groups[tenant][id]
	set := map[string]bool{}
	for _, id := range g.DeviceIDs {
		set[id] = true
	}
	for _, id := range ids {
		if assign {
			set[id] = true
		} else {
			delete(set, id)
		}
	}
	g.DeviceIDs = []string{}
	for id := range set {
		g.DeviceIDs = append(g.DeviceIDs, id)
	}
	sort.Strings(g.DeviceIDs)
	r.writes++
	return nil
}

func teamContext(global, team model.Role) context.Context {
	return workspace.Attach(context.Background(), &model.User{ID: personalID, Role: global}, &workspace.Workspace{ID: teamID, Role: team})
}

func TestGroupCRUDHierarchyAndCyclePrevention(t *testing.T) {
	r := newMemoryRepo()
	s := NewService(r)
	ctx := teamContext(model.RoleViewer, model.RoleOperator)
	root, err := s.Create(ctx, Input{Name: "  Building  "})
	require.NoError(t, err)
	require.Equal(t, "Building", root.Name)
	child, err := s.Create(ctx, Input{Name: "Floor", ParentID: &root.ID})
	require.NoError(t, err)
	grandchild, err := s.Create(ctx, Input{Name: "Room", ParentID: &child.ID})
	require.NoError(t, err)
	_, err = s.Update(ctx, root.ID, Input{Name: "Building", ParentID: &grandchild.ID})
	require.Equal(t, apperrors.InvalidData, apperrors.ErrorCode(err))
	_, err = s.Update(ctx, child.ID, Input{Name: "Floor", ParentID: &child.ID})
	require.Equal(t, apperrors.InvalidData, apperrors.ErrorCode(err))
	root, err = s.Get(ctx, root.ID)
	require.NoError(t, err)
	require.Nil(t, root.ParentID, "failed update must not persist")
	require.NoError(t, s.Delete(ctx, root.ID))
	child, err = s.Get(ctx, child.ID)
	require.NoError(t, err)
	require.Nil(t, child.ParentID, "delete makes direct children root")
	grandchild, err = s.Get(ctx, grandchild.ID)
	require.NoError(t, err)
	require.Equal(t, child.ID, *grandchild.ParentID)
	require.Equal(t, 6, r.locks, "every mutation locks tenant before hierarchy reads")
}

func TestCrossTenantGroupsAndDevicesRejectedAtomically(t *testing.T) {
	r := newMemoryRepo()
	s := NewService(r)
	ctx := teamContext(model.RoleAdmin, model.RoleOperator)
	foreignContext := workspace.Attach(context.Background(), &model.User{ID: personalID, Role: model.RoleAdmin}, &workspace.Workspace{ID: foreignID, Role: model.RoleOperator})
	foreign, err := s.Create(foreignContext, Input{Name: "Private"})
	require.NoError(t, err)
	_, err = s.Create(ctx, Input{Name: "Bad parent", ParentID: &foreign.ID})
	require.True(t, apperrors.IsNotFoundError(err))
	_, err = s.Get(ctx, foreign.ID)
	require.True(t, apperrors.IsNotFoundError(err))
	require.Error(t, s.Delete(ctx, foreign.ID))
	_, err = s.Update(ctx, foreign.ID, Input{Name: "Intrusion"})
	require.Error(t, err)
	g, err := s.Create(ctx, Input{Name: "Shared"})
	require.NoError(t, err)
	localDevice, foreignDevice := uuid.NewString(), uuid.NewString()
	r.devices[teamID] = map[string]bool{localDevice: true}
	r.devices[foreignID] = map[string]bool{foreignDevice: true}
	writes := r.writes
	_, err = s.SetDevices(ctx, g.ID, []string{localDevice, foreignDevice}, true)
	require.Error(t, err)
	require.Equal(t, writes, r.writes, "invalid batch makes no assignments")
	_, err = s.SetDevices(ctx, g.ID, []string{foreignDevice}, false)
	require.Error(t, err)
	g, err = s.SetDevices(ctx, g.ID, []string{localDevice, localDevice}, true)
	require.NoError(t, err)
	require.Equal(t, []string{localDevice}, g.DeviceIDs)
	g, err = s.SetDevices(ctx, g.ID, []string{localDevice}, true)
	require.NoError(t, err)
	require.Len(t, g.DeviceIDs, 1, "assignment is idempotent")
	g, err = s.SetDevices(ctx, g.ID, []string{localDevice}, false)
	require.NoError(t, err)
	require.Empty(t, g.DeviceIDs)
	require.True(t, r.devices[teamID][localDevice], "removal never deletes device")
}

func TestViewerCannotWriteAndPersonalLegacyRetainsRole(t *testing.T) {
	r := newMemoryRepo()
	s := NewService(r)
	ctx := teamContext(model.RoleAdmin, model.RoleViewer)
	_, err := s.Create(ctx, Input{Name: "Denied"})
	require.Equal(t, apperrors.Unauthorized, apperrors.ErrorCode(err))
	_, err = s.Update(ctx, uuid.NewString(), Input{Name: "Denied"})
	require.Error(t, err)
	require.Error(t, s.Delete(ctx, uuid.NewString()))
	_, err = s.SetDevices(ctx, uuid.NewString(), []string{uuid.NewString()}, true)
	require.Error(t, err)
	require.Zero(t, r.locks, "authorization happens before database work")
	items, err := s.List(ctx, nil, nil)
	require.NoError(t, err)
	require.Empty(t, items)
	personal := workspace.Attach(context.Background(), &model.User{ID: personalID, Role: model.RoleOperator}, &workspace.Workspace{ID: personalID, Role: model.RoleOperator, IsPersonal: true})
	g, err := s.Create(personal, Input{Name: "Personal group"})
	require.NoError(t, err)
	_, err = s.Get(ctx, g.ID)
	require.True(t, apperrors.IsNotFoundError(err), "org member cannot read personal group")
}

func TestPaginationValidationAndSizeBounds(t *testing.T) {
	r := newMemoryRepo()
	s := NewService(r)
	ctx := teamContext(model.RoleViewer, model.RoleOperator)
	for i := 0; i < 3; i++ {
		_, err := s.Create(ctx, Input{Name: "Room"})
		require.NoError(t, err)
	}
	n := 2
	page, err := s.List(ctx, &n, nil)
	require.NoError(t, err)
	require.Len(t, page, 2)
	next, err := s.List(ctx, &n, &page[1].ID)
	require.NoError(t, err)
	require.Len(t, next, 1)
	for _, n := range []int{0, -1, 101} {
		_, err := s.List(ctx, &n, nil)
		require.Error(t, err)
	}
	bad := "invalid"
	_, err = s.List(ctx, nil, &bad)
	require.Error(t, err)
	for _, name := range []string{"", "   ", string(make([]byte, 257))} {
		_, err := s.Create(ctx, Input{Name: name})
		require.Error(t, err)
	}
	ids := make([]string, 101)
	_, err = s.SetDevices(ctx, page[0].ID, ids, true)
	require.Error(t, err)
	r.countOverride = MaxGroups
	_, err = s.Create(ctx, Input{Name: "Overflow"})
	require.Error(t, err)
}

func TestGroupDeviceCapacityAndTextValidation(t *testing.T) {
	r := newMemoryRepo()
	s := NewService(r)
	ctx := teamContext(model.RoleViewer, model.RoleOperator)
	for _, name := range []string{"has\x00nul", strings.Repeat("界", 257)} {
		_, err := s.Create(ctx, Input{Name: name})
		require.Error(t, err)
	}
	for _, description := range []string{"has\x00nul", strings.Repeat("x", 4097)} {
		_, err := s.Create(ctx, Input{Name: "Valid", Description: &description})
		require.Error(t, err)
	}
	g, err := s.Create(ctx, Input{Name: "Full"})
	require.NoError(t, err)
	for i := 0; i < MaxDevicesPerGroup; i++ {
		r.groups[teamID][g.ID].DeviceIDs = append(r.groups[teamID][g.ID].DeviceIDs, uuid.NewString())
	}
	extra := uuid.NewString()
	r.devices[teamID] = map[string]bool{extra: true}
	writes := r.writes
	_, err = s.SetDevices(ctx, g.ID, []string{extra}, true)
	require.Error(t, err)
	require.Equal(t, writes, r.writes)
}
