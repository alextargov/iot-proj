package audit

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"time"

	gqlgen "github.com/99designs/gqlgen/graphql"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/user"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/google/uuid"
)

type OperationLogger interface {
	LogOperation(context.Context, *model.AuditLogInput) error
}

// Recorder writes after the business transaction has finished. In particular,
// failed operations must not lose their audit entry when that transaction rolls
// back. Recording is synchronous and bounded, without changing the operation's
// response if the audit store is unavailable.
type Recorder struct {
	db  persistence.Transactioner
	svc OperationLogger
}

func NewRecorder(db persistence.Transactioner, svc OperationLogger) *Recorder {
	return &Recorder{db: db, svc: svc}
}

func (r *Recorder) Record(ctx context.Context, input *model.AuditLogInput) {
	if input == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tx, err := persistence.BeginContext(ctx, r.db)
	if err != nil {
		logger.C(ctx).Error("Audit recording failed: could not start transaction")
		return
	}
	defer r.db.RollbackUnlessCommitted(ctx, tx)
	ctx = persistence.SaveToContext(ctx, tx)
	if err := r.svc.LogOperation(ctx, input); err != nil {
		logger.C(ctx).Error("Audit recording failed: could not store entry")
		return
	}
	if err := tx.Commit(); err != nil {
		logger.C(ctx).Error("Audit recording failed: could not commit entry")
	}
}

// AroundFields records exactly one entry per root mutation (aliases and nested
// selections do not create duplicate records). Only an allowlisted identifier
// and the schema field name are retained; never serialize arguments or results.
func (r *Recorder) AroundFields(ctx context.Context, next gqlgen.Resolver) (any, error) {
	result, err := next(ctx)
	fc := gqlgen.GetFieldContext(ctx)
	if fc == nil || fc.Object != "Mutation" || fc.Field.Field == nil {
		return result, err
	}
	actor, ok := ctx.Value(user.UserContextKey).(*model.User)
	if !ok || actor == nil {
		return result, err
	}
	tnt, tenantErr := tenant.LoadFromContext(ctx)
	if tenantErr != nil {
		return result, err
	}
	operation := fc.Field.Name
	action := mutationAction(operation)
	resourceID := mutationResourceID(fc.Args, result, err == nil)
	if err == nil && action == model.AuditActionCreate {
		if createdID := resultResourceID(result); createdID != nil {
			resourceID = createdID
		}
	}
	// Successful organization mutations are authorized against their target,
	// independently of the caller's selected workspace. Record where the affected
	// administrators can see them. Rejected requests retain the caller's scope.
	if err == nil && mutationResource(operation) == "Organization" && resourceID != nil {
		tnt = *resourceID
	}
	details, _ := json.Marshal(map[string]string{"operation": operation})
	input := &model.AuditLogInput{
		TenantID: tnt, UserID: actor.ID, Username: actor.Username,
		Action: action, ResourceType: mutationResource(operation),
		ResourceID: resourceID,
		Details:    details, Status: model.AuditStatusSuccess,
	}
	if err != nil {
		input.Status = model.AuditStatusFailure
		message := "operation failed"
		input.ErrorMessage = &message
	}
	r.Record(ctx, input)
	return result, err
}

func mutationAction(operation string) model.AuditAction {
	switch {
	case strings.HasPrefix(operation, "create"), strings.HasPrefix(operation, "clone"), strings.HasPrefix(operation, "report"), operation == "addDashboardWidget":
		return model.AuditActionCreate
	case strings.HasPrefix(operation, "delete"), strings.HasPrefix(operation, "remove"):
		return model.AuditActionDelete
	default:
		return model.AuditActionUpdate
	}
}

func mutationResource(operation string) string {
	// Specific names must precede the general Device/Widget names.
	for _, resource := range []string{"DeviceSimulator", "DiscoveredDevice", "DeviceGroup", "DeviceMetric", "DeviceCertificate", "DeviceToken", "DashboardWidget", "DashboardLayout", "AutomationRule", "AlertRule", "AlertEvent", "DataModel", "Organization", "Integration", "Widget", "Device", "User"} {
		if strings.Contains(strings.ToLower(operation), strings.ToLower(resource)) {
			return resource
		}
	}
	return "Operation"
}

func mutationResourceID(args map[string]any, result any, success bool) *string {
	for _, key := range []string{"id", "deviceId", "widgetId", "organizationId", "dataModelId", "userId", "groupId", "layoutId"} {
		if id, ok := args[key].(string); ok {
			if parsed, err := uuid.Parse(id); err == nil {
				value := parsed.String()
				return &value
			}
		}
	}
	if !success {
		return nil
	}
	return resultResourceID(result)
}

func resultResourceID(result any) *string {
	if result == nil {
		return nil
	}
	value := reflect.ValueOf(result)
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}
		value = value.Elem()
	}
	if value.Kind() == reflect.Struct {
		id := value.FieldByName("ID")
		if id.IsValid() && id.Kind() == reflect.String {
			if parsed, err := uuid.Parse(id.String()); err == nil {
				value := parsed.String()
				return &value
			}
		}
	}
	return nil
}
