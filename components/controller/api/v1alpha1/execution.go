package v1alpha1

import "strconv"

const RunLabel = "iot.platform/run-id"
const GenerationLabel = "iot.platform/generation"
const WidgetLabel = "iot.platform/widget-id"
const TenantLabel = "iot.platform/tenant-id"
const ComponentLabel = "iot.platform/component"

// ExecutionKey is the logical run identifier used by execution log readers.
func ExecutionKey(app *Application) string {
	if app.Spec.RunID != "" {
		return app.Spec.RunID
	}
	return "generation-" + strconv.FormatInt(app.Generation, 10)
}

// ArtifactKey keeps source, builders and images immutable across spec edits,
// even when a Kubernetes client retains the same logical run ID. Legacy runs
// already use the generation as their execution key.
func ArtifactKey(app *Application) string {
	if app.Spec.RunID == "" {
		return ExecutionKey(app)
	}
	return ExecutionKey(app) + "-g" + strconv.FormatInt(app.Generation, 10)
}

func BuilderName(app *Application) string { return app.Name + "-builder-" + ArtifactKey(app) }
func CodeName(app *Application) string    { return app.Name + "-code-" + ArtifactKey(app) }
func ExecutionLabels(app *Application, component string) map[string]string {
	return map[string]string{RunLabel: ExecutionKey(app), GenerationLabel: strconv.FormatInt(app.Generation, 10), WidgetLabel: app.Spec.WidgetID, TenantLabel: app.Spec.TenantID, ComponentLabel: component}
}
