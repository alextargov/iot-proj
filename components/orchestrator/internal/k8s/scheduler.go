package k8s

import (
	"context"
	"fmt"
	"github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"time"
)

type K8SClient interface {
	Create(ctx context.Context, operation *v1alpha1.Application) (*v1alpha1.Application, error)
	Get(ctx context.Context, name string, options metav1.GetOptions) (*v1alpha1.Application, error)
	Update(ctx context.Context, operation *v1alpha1.Application) (*v1alpha1.Application, error)
}

type scheduler struct {
	client K8SClient
}

func NewScheduler(kcli K8SClient) *scheduler {
	return &scheduler{
		client: kcli,
	}
}

func (s *scheduler) Schedule(ctx context.Context, app *Application) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return "", err
	}
	if app.TenantID != "" && app.TenantID != tnt {
		return "", fmt.Errorf("application tenant mismatch")
	}
	app.TenantID = tnt
	if app.RunID == "" {
		app.RunID = uuid.NewString()
	}
	if app.NodeVersion == "" {
		app.NodeVersion = "22"
	}
	if app.ReplicasCount == 0 {
		app.ReplicasCount = 1
	}
	operationName := fmt.Sprintf("%s", app.WidgetID)
	getApp, err := s.client.Get(ctx, operationName, metav1.GetOptions{})
	if err != nil {
		if errors.IsNotFound(err) {
			k8sOp := toK8SOperation(app)
			createdOperation, err := s.client.Create(ctx, k8sOp)
			if err != nil {
				return "", err
			}
			return string(createdOperation.UID), nil
		}
		return "", err
	}
	if getApp.Spec.TenantID != "" && getApp.Spec.TenantID != tnt {
		return "", fmt.Errorf("application tenant mismatch")
	}
	getApp = updateOperationSpec(app, getApp)
	updatedOperation, err := s.client.Update(ctx, getApp)
	if err != nil {
		if errors.IsConflict(err) {
			return "", fmt.Errorf("another Application is in progress for resource with ID %q", app.WidgetID)
		}
		return "", err
	}
	return string(updatedOperation.UID), err
}

func (s *scheduler) GetApplication(ctx context.Context, widgetID string) (*Application, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return nil, err
	}
	getApp, err := s.client.Get(ctx, widgetID, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}

	if getApp.Spec.TenantID != "" && getApp.Spec.TenantID != tnt {
		return nil, fmt.Errorf("application tenant mismatch")
	}
	return &Application{
		RunID:         getApp.Spec.RunID,
		TenantID:      getApp.Spec.TenantID,
		ObservedRunID: getApp.Status.RunID,
		Phase:         string(getApp.Status.Phase),
		Message:       getApp.Status.Error.Message,
		ApplicationID: getApp.Spec.ApplicationID,
		WidgetID:      getApp.Spec.WidgetID,
		SourceCode:    getApp.Spec.SourceCode,
		Workspace:     getApp.Spec.Workspace,
		NodeVersion:   getApp.Spec.NodeVersion,
		ReplicasCount: getApp.Spec.ReplicasCount,
	}, nil
}

// DeleteApplication is optional on Scheduler to preserve callers' narrow API.
func (s *scheduler) DeleteApplication(ctx context.Context, widgetID string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tnt, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return err
	}
	app, err := s.client.Get(ctx, widgetID, metav1.GetOptions{})
	if errors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if app.Spec.TenantID != "" && app.Spec.TenantID != tnt {
		return fmt.Errorf("application tenant mismatch")
	}
	deleter, ok := s.client.(interface {
		Delete(context.Context, string, metav1.DeleteOptions) error
	})
	if !ok {
		return fmt.Errorf("Kubernetes client cannot delete Applications")
	}
	err = deleter.Delete(ctx, widgetID, metav1.DeleteOptions{})
	if errors.IsNotFound(err) {
		return nil
	}
	return err
}

func toK8SOperation(op *Application) *v1alpha1.Application {
	result := &v1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name: op.WidgetID,
		},
	}
	return updateOperationSpec(op, result)
}

func updateOperationSpec(app *Application, k8sApp *v1alpha1.Application) *v1alpha1.Application {
	k8sApp.Spec = v1alpha1.ApplicationSpec{
		RunID:         app.RunID,
		TenantID:      app.TenantID,
		ApplicationID: app.ApplicationID,
		WidgetID:      app.WidgetID,
		SourceCode:    app.SourceCode,
		Workspace:     app.Workspace,
		NodeVersion:   app.NodeVersion,
		ReplicasCount: app.ReplicasCount,
	}
	return k8sApp
}
