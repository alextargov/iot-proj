package v1alpha1

import "strconv"

const RunLabel = "iot.platform/run-id"
const WidgetLabel = "iot.platform/widget-id"
const TenantLabel = "iot.platform/tenant-id"
const ComponentLabel = "iot.platform/component"

// ExecutionKey supports legacy Applications while keeping image tags run-specific.
func ExecutionKey(app *Application) string {
	if app.Spec.RunID != "" {
		return app.Spec.RunID
	}
	return "generation-" + strconv.FormatInt(app.Generation, 10)
}

func BuilderName(app *Application) string { return app.Name + "-builder-" + ExecutionKey(app) }
func CodeName(app *Application) string    { return app.Name + "-code-" + ExecutionKey(app) }
func ExecutionLabels(app *Application, component string) map[string]string {
	return map[string]string{RunLabel: ExecutionKey(app), WidgetLabel: app.Spec.WidgetID, TenantLabel: app.Spec.TenantID, ComponentLabel: component}
}
