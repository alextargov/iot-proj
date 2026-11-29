package widget

import (
	"context"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence/automock"
	"github.com/stretchr/testify/mock"
)

type widgetRepoStub struct {
	WidgetRepository
	creates, updates, associations int
}

func (r *widgetRepoStub) Create(context.Context, model.Widget) error { r.creates++; return nil }
func (r *widgetRepoStub) Update(context.Context, model.Widget) error { r.updates++; return nil }
func (r *widgetRepoStub) SetDeviceIDs(context.Context, string, []string) error {
	r.associations++
	return nil
}
func (*widgetRepoStub) Get(_ context.Context, id, tnt string) (*model.Widget, error) {
	return &model.Widget{ID: id, TenantID: tnt}, nil
}

type uuidStub struct{}

func (uuidStub) Generate() string { return "widget" }

func TestWidgetAssociationsRejectCrossTenantBeforeMutation(t *testing.T) {
	for _, update := range []bool{false, true} {
		for _, owned := range []bool{false, true} {
			t.Run(map[bool]string{true: "update", false: "create"}[update]+map[bool]string{true: "-owned", false: "-foreign"}[owned], func(t *testing.T) {
				db := automock.NewPersistenceOp(t)
				db.On("GetContext", mock.Anything, mock.Anything, "SELECT EXISTS(SELECT 1 FROM devices WHERE id = $1 AND tenant_id = $2)", "device", "tenant").Run(func(args mock.Arguments) { *(args[1].(*bool)) = owned }).Return(nil).Once()
				ctx := tenant.SaveToContext(persistence.SaveToContext(context.Background(), db), "tenant")
				repo := &widgetRepoStub{}
				service := NewService(repo, uuidStub{})
				input := model.WidgetInput{DeviceIDs: []string{"device"}}
				var err error
				if update {
					err = service.Update(ctx, "widget", input)
				} else {
					_, err = service.Create(ctx, input)
				}
				if owned {
					if err != nil || repo.associations != 1 {
						t.Fatal("owned association rejected", err)
					}
				} else {
					if err == nil || repo.creates+repo.updates+repo.associations != 0 {
						t.Fatal("foreign association changed widget")
					}
				}
			})
		}
	}
}
