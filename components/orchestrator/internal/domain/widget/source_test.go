package widget

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/k8s"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence/automock"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestWidgetSourceConverterRoundTrip(t *testing.T) {
	c := NewConverter()
	input := graphql.WidgetInput{Name: "Starter", Status: graphql.WidgetStatusInactive,
		Code: "console.log('温度');\n", Workspace: `<xml xmlns="https://developers.google.com/blockly/xml"><block type="text_print"/></xml>`}
	converted := c.InputFromGraphQL(input)
	w := converted.ToWidget("widget")
	w.TenantID = "tenant"
	entity, err := c.ToEntity(w)
	require.NoError(t, err)
	require.Equal(t, input.Code, entity.Code)
	require.Equal(t, input.Workspace, entity.Workspace)
	for _, devices := range []bool{false, true} {
		var result *model.Widget
		if devices {
			result, err = c.FromEntityWithDeviceIDs(entity, []string{"device"})
			require.Equal(t, []string{"device"}, result.DeviceIDs)
		} else {
			result, err = c.FromEntity(entity)
		}
		require.NoError(t, err)
		require.Equal(t, w.Code, result.Code)
		require.Equal(t, w.Workspace, result.Workspace)
		gql := c.ToGraphQL(result)
		require.Equal(t, input.Code, gql.Code)
		require.Equal(t, input.Workspace, gql.Workspace)
		list := c.MultipleToGraphQL([]*model.Widget{result})
		require.Equal(t, gql, list[0])
	}
}

func TestWidgetSaveSourceByteLimitsAndEmptyDrafts(t *testing.T) {
	boundary := strings.Repeat("é", 1048576/2)
	for _, input := range []model.WidgetInput{{}, {Code: boundary}, {Workspace: boundary}} {
		require.NoError(t, validateSourceSize(input))
	}
	for _, input := range []model.WidgetInput{{Code: boundary + "a"}, {Workspace: boundary + "a"}} {
		require.ErrorContains(t, validateSourceSize(input), "1 MiB")
		for _, update := range []bool{false, true} {
			r := &widgetRepoStub{}
			s := NewService(r, uuidStub{})
			ctx := tenant.SaveToContext(context.Background(), "tenant")
			var err error
			if update {
				err = s.Update(ctx, "widget", input)
			} else {
				_, err = s.Create(ctx, input)
			}
			require.ErrorContains(t, err, "1 MiB")
			require.Zero(t, r.creates+r.updates+r.associations)
		}
	}
}

type sourceScheduler struct {
	app       *k8s.Application
	err       error
	reads     int
	submitted []*k8s.Application
}

func (s *sourceScheduler) GetApplication(context.Context, string) (*k8s.Application, error) {
	s.reads++
	return s.app, s.err
}

func (s *sourceScheduler) Schedule(_ context.Context, app *k8s.Application) (string, error) {
	copy := *app
	s.submitted = append(s.submitted, &copy)
	return "uid", nil
}

type sourceWidgets struct {
	WidgetSvc
	w       model.Widget
	updates int
}

func (s *sourceWidgets) GetByID(_ context.Context, id string) (*model.Widget, error) {
	w := s.w
	w.ID = id
	return &w, nil
}

func (s *sourceWidgets) Clone(context.Context, string) (string, error) { return "copy", nil }

func (s *sourceWidgets) Update(_ context.Context, id string, input model.WidgetInput) error {
	s.w = input.ToWidget(id)
	s.updates++
	return nil
}

func newSourceResolver(t *testing.T, widgets *sourceWidgets, scheduler *sourceScheduler, beforeCommit func()) *Resolver {
	t.Helper()
	tx := automock.NewPersistenceTx(t)
	tx.On("Commit").Run(func(mock.Arguments) {
		if beforeCommit != nil {
			beforeCommit()
		}
	}).Return(nil).Once()
	db := automock.NewTransactioner(t)
	db.On("Begin").Return(tx, nil).Once()
	db.On("RollbackUnlessCommitted", mock.Anything, tx).Return(false).Once()
	return NewResolver(db, widgets, NewConverter(), scheduler, nil)
}

func TestWidgetReadAndCloneNeverOverwriteStoredSourceWithStaleCR(t *testing.T) {
	for _, action := range []string{"read", "clone"} {
		for _, code := range []string{"console.log('fresh')", ""} {
			t.Run(action+"/"+code, func(t *testing.T) {
				widgets := &sourceWidgets{w: model.Widget{Code: code, Workspace: "fresh workspace", Status: model.DeviceStatusInactive}}
				scheduler := &sourceScheduler{app: &k8s.Application{SourceCode: "stale", Workspace: "stale"}}
				r := newSourceResolver(t, widgets, scheduler, nil)
				var result *graphql.Widget
				var err error
				if action == "read" {
					result, err = r.Widget(context.Background(), "original")
				} else {
					result, err = r.CloneWidget(context.Background(), "original")
					require.Equal(t, code, scheduler.submitted[0].SourceCode)
					require.Equal(t, "fresh workspace", scheduler.submitted[0].Workspace)
				}
				require.NoError(t, err)
				require.Equal(t, code, result.Code)
				require.Equal(t, "fresh workspace", result.Workspace)
				require.Zero(t, scheduler.reads)
				require.Zero(t, widgets.updates)
			})
		}
	}
}

func TestLegacyClonePersistsFallbackBeforeCommit(t *testing.T) {
	widgets := &sourceWidgets{w: model.Widget{Name: "Legacy (copy)", Status: model.DeviceStatusInactive}}
	scheduler := &sourceScheduler{app: &k8s.Application{SourceCode: "legacy source", Workspace: "legacy workspace"}}
	r := newSourceResolver(t, widgets, scheduler, func() {
		require.Equal(t, 1, widgets.updates)
		require.Equal(t, "legacy source", widgets.w.Code)
		require.Equal(t, "legacy workspace", widgets.w.Workspace)
		require.Empty(t, scheduler.submitted, "save must commit before cluster submission")
	})
	result, err := r.CloneWidget(context.Background(), "original")
	require.NoError(t, err)
	require.Equal(t, "legacy source", result.Code)
	require.Equal(t, "legacy workspace", result.Workspace)
	require.Equal(t, 1, scheduler.reads)
}

func TestLegacyWidgetReadUsesCRWithoutPersistingIt(t *testing.T) {
	widgets := &sourceWidgets{}
	scheduler := &sourceScheduler{app: &k8s.Application{SourceCode: "legacy source", Workspace: "legacy workspace"}}
	r := newSourceResolver(t, widgets, scheduler, nil)
	result, err := r.Widget(context.Background(), "original")
	require.NoError(t, err)
	require.Equal(t, "legacy source", result.Code)
	require.Equal(t, "legacy workspace", result.Workspace)
	require.Empty(t, widgets.w.Code)
	require.Zero(t, widgets.updates)
}

func TestLegacyRunSourceFetchErrorDoesNotSubmitEmptySource(t *testing.T) {
	widgets := &sourceWidgets{}
	scheduler := &sourceScheduler{err: errors.New("cluster unavailable")}
	tx := automock.NewPersistenceTx(t)
	db := automock.NewTransactioner(t)
	db.On("Begin").Return(tx, nil).Once()
	db.On("RollbackUnlessCommitted", mock.Anything, tx).Return(true).Once()
	r := NewResolver(db, widgets, NewConverter(), scheduler, nil)
	_, err := r.RunWidget(context.Background(), "original")
	require.ErrorContains(t, err, "cluster unavailable")
	require.Empty(t, scheduler.submitted)
}
