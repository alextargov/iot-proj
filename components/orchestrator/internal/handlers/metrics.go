package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/user"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/gorilla/mux"
)

// MetricService defines the interface for recording metrics
type MetricService interface {
	RecordMetricWithTenant(ctx context.Context, input model.DeviceMetricInput, tenantID string) (*model.DeviceMetric, error)
}

// DeviceService defines the interface for device operations
type DeviceService interface {
	GetByID(ctx context.Context, id string) (*model.Device, error)
	GetByToken(ctx context.Context, token string) (*model.Device, error)
}

// MetricsHandler handles REST API requests for device metrics
type MetricsHandler struct {
	db             persistence.Transactioner
	metricSvc      MetricService
	deviceSvc      DeviceService
	userSvc        UserService
	jwtSvc         JWTService
	workspaceScope func(context.Context, *model.User, string) (string, model.Role, error)
	audit          AuditRecorder
}

func (h *MetricsHandler) SetWorkspaceResolver(resolve func(context.Context, *model.User, string) (string, model.Role, error)) {
	h.workspaceScope = resolve
}

func (h *MetricsHandler) SetAuditRecorder(recorder AuditRecorder) { h.audit = recorder }

// MetricPayload represents the JSON payload for recording a metric
type MetricPayload struct {
	DeviceID    string  `json:"deviceId"`
	MetricName  string  `json:"metricName"`
	MetricValue float64 `json:"metricValue"`
	Unit        *string `json:"unit,omitempty"`
	RecordedAt  *string `json:"recordedAt,omitempty"`
}

// MetricsPayload represents a batch of metrics
type MetricsPayload struct {
	Metrics []MetricPayload `json:"metrics"`
}

// NewMetricsHandler creates a new metrics handler
func NewMetricsHandler(db persistence.Transactioner, metricSvc MetricService, deviceSvc DeviceService, userSvc UserService, jwtSvc JWTService) *MetricsHandler {
	return &MetricsHandler{
		db:        db,
		metricSvc: metricSvc,
		deviceSvc: deviceSvc,
		userSvc:   userSvc,
		jwtSvc:    jwtSvc,
	}
}

// authResult holds the result of authentication
type authResult struct {
	// For device token auth
	Device *model.Device
	// For JWT auth
	User     *model.User
	TenantID string
	Role     model.Role
}

// authenticateRequest tries to authenticate the request using either device token or JWT
// Returns authResult with either Device (for device token) or User (for JWT)
func (h *MetricsHandler) authenticateRequest(ctx context.Context, r *http.Request, expectedDeviceID string) (*authResult, error) {
	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		return nil, nil
	}

	parts := strings.SplitN(authHeader, " ", 2)
	if len(parts) != 2 {
		return nil, nil
	}

	scheme := strings.ToLower(parts[0])
	token := parts[1]

	// Try device token auth first (scheme: "device")
	if scheme == "device" {
		device, err := h.deviceSvc.GetByToken(ctx, token)
		if err != nil {
			return nil, err
		}
		if expectedDeviceID != "" && device.ID != expectedDeviceID {
			return nil, nil // Token doesn't match expected device
		}
		return &authResult{Device: device, TenantID: device.TenantID}, nil
	}

	// Try JWT auth (scheme: "bearer")
	if scheme == "bearer" {
		// First try as device token (backward compatibility)
		device, err := h.deviceSvc.GetByToken(ctx, token)
		if err == nil {
			if expectedDeviceID == "" || device.ID == expectedDeviceID {
				return &authResult{Device: device, TenantID: device.TenantID}, nil
			}
		}

		// Try as JWT
		if h.jwtSvc != nil {
			claims, err := h.jwtSvc.ValidateToken(token)
			if err == nil && h.userSvc != nil {
				user, err := h.userSvc.GetByUsername(ctx, claims.Username)
				if err == nil {
					tenantID, role := user.ID, user.Role
					if h.workspaceScope != nil {
						tenantID, role, err = h.workspaceScope(ctx, user, r.Header.Get("X-Workspace-ID"))
						if err != nil {
							return nil, err
						}
					} else if requested := r.Header.Get("X-Workspace-ID"); requested != "" && requested != user.ID {
						return nil, fmt.Errorf("workspace access denied")
					}
					return &authResult{User: user, TenantID: tenantID, Role: role}, nil
				}
			}
		}
	}

	return nil, nil
}

func (h *MetricsHandler) authorize(ctx context.Context, r *http.Request, deviceID string) (context.Context, *authResult, error) {
	auth, err := h.authenticateRequest(ctx, r, deviceID)
	if err != nil || auth == nil {
		return ctx, nil, fmt.Errorf("authentication required")
	}
	if auth.User != nil && !auth.Role.AtLeast(model.RoleOperator) {
		return ctx, nil, fmt.Errorf("metric writes require OPERATOR")
	}
	ctx = tenant.SaveToContext(ctx, auth.TenantID)
	if auth.User != nil {
		ctx = context.WithValue(ctx, user.UserContextKey, auth.User)
	}
	return ctx, auth, nil
}

func validMetric(m MetricPayload) error {
	if strings.TrimSpace(m.MetricName) == "" || len(m.MetricName) > 128 || math.IsNaN(m.MetricValue) || math.IsInf(m.MetricValue, 0) {
		return fmt.Errorf("invalid metric name or value")
	}
	if m.RecordedAt != nil {
		if _, err := time.Parse(time.RFC3339, *m.RecordedAt); err != nil {
			return fmt.Errorf("invalid recordedAt")
		}
	}
	return nil
}

func (h *MetricsHandler) recordUpload(ctx context.Context, auth *authResult, count int) {
	if h.audit == nil || auth == nil || auth.User == nil {
		return
	}
	details, _ := json.Marshal(map[string]any{"operation": "recordDeviceMetrics", "count": count})
	h.audit.Record(ctx, &model.AuditLogInput{TenantID: auth.TenantID, UserID: auth.User.ID, Username: auth.User.Username, Action: model.AuditActionCreate, ResourceType: "DeviceMetric", Status: model.AuditStatusSuccess, Details: details})
}

// RecordMetrics handles POST /api/v1/metrics
// Accepts a batch of metrics to record
// Supports both device token auth and JWT auth
func (h *MetricsHandler) RecordMetrics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Content-Type", "application/json")

	var payload MetricsPayload
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		logger.C(ctx).Errorf("Error decoding metrics payload: %v", err)
		apperrors.WriteBadRequest(w, "Invalid request payload")
		return
	}

	if len(payload.Metrics) == 0 || len(payload.Metrics) > 1000 {
		apperrors.WriteBadRequest(w, "Provide between 1 and 1000 metrics")
		return
	}

	tx, err := h.db.Begin()
	if err != nil {
		logger.C(ctx).Errorf("Error starting transaction: %v", err)
		apperrors.WriteInternalError(w, "Internal server error")
		return
	}
	defer h.db.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)
	ctx, authRes, err := h.authorize(ctx, r, "")
	if err != nil {
		apperrors.WriteForbidden(w, "Authenticated metric write access required")
		return
	}

	recorded := 0
	for _, m := range payload.Metrics {
		if m.DeviceID == "" || validMetric(m) != nil {
			apperrors.WriteBadRequest(w, "Invalid metric payload")
			return
		}
		if authRes.Device != nil && m.DeviceID != authRes.Device.ID {
			apperrors.WriteForbidden(w, "Token does not match device")
			return
		}

		// Get device to determine tenant
		device, err := h.deviceSvc.GetByID(ctx, m.DeviceID)
		if err != nil {
			apperrors.WriteNotFound(w, "Device not found in selected workspace")
			return
		}
		if device.TenantID != authRes.TenantID {
			apperrors.WriteForbidden(w, "Device not owned by selected workspace")
			return
		}

		input := model.DeviceMetricInput{
			DeviceID:    m.DeviceID,
			MetricName:  m.MetricName,
			MetricValue: m.MetricValue,
			Unit:        m.Unit,
		}

		if m.RecordedAt != nil {
			t, err := time.Parse(time.RFC3339, *m.RecordedAt)
			if err == nil {
				input.RecordedAt = &t
			}
		}

		if _, err := h.metricSvc.RecordMetricWithTenant(ctx, input, device.TenantID); err != nil {
			logger.C(ctx).Errorf("Error recording metric: %v", err)
			apperrors.WriteInternalError(w, "Failed to save metrics")
			return
		}
		recorded++
	}

	if err := tx.Commit(); err != nil {
		logger.C(ctx).Errorf("Error committing transaction: %v", err)
		apperrors.WriteInternalError(w, "Failed to save metrics")
		return
	}

	h.recordUpload(ctx, authRes, recorded)
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"recorded": recorded,
		"total":    len(payload.Metrics),
	})
}

// RecordDeviceMetrics handles POST /api/v1/devices/{deviceId}/metrics
// Records metrics for a specific device
// Supports dual authentication:
//   - Device token: "Authorization: Device <token>" - device authenticates itself
//   - JWT: "Authorization: Bearer <jwt>" - user/admin records metrics on behalf of device
func (h *MetricsHandler) RecordDeviceMetrics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Content-Type", "application/json")

	vars := mux.Vars(r)
	deviceID := vars["deviceId"]

	if deviceID == "" {
		apperrors.WriteBadRequest(w, "Device ID required")
		return
	}

	var metrics []MetricPayload
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&metrics); err != nil {
		logger.C(ctx).Errorf("Error decoding metrics: %v", err)
		apperrors.WriteBadRequest(w, "Invalid request payload")
		return
	}
	if len(metrics) < 1 || len(metrics) > 1000 {
		apperrors.WriteBadRequest(w, "Provide between 1 and 1000 metrics")
		return
	}

	tx, err := h.db.Begin()
	if err != nil {
		logger.C(ctx).Errorf("Error starting transaction: %v", err)
		apperrors.WriteInternalError(w, "Internal server error")
		return
	}
	defer h.db.RollbackUnlessCommitted(ctx, tx)

	ctx = persistence.SaveToContext(ctx, tx)

	// Try dual authentication (device token or JWT)
	ctx, authRes, err := h.authorize(ctx, r, deviceID)
	if err != nil {
		logger.C(ctx).Warnf("Authentication error: %v", err)
		apperrors.WriteForbidden(w, "Authenticated metric write access required")
		return
	}

	var tenantID string
	var device *model.Device

	if authRes != nil {
		if authRes.Device != nil {
			// Device token auth - device authenticates itself
			device = authRes.Device
			tenantID = authRes.TenantID

			// Verify token belongs to the requested device
			if device.ID != deviceID {
				logger.C(ctx).Warnf("Token device ID mismatch: token=%s, requested=%s", device.ID, deviceID)
				apperrors.WriteForbidden(w, "Token does not match device")
				return
			}
		} else if authRes.User != nil {
			// JWT auth - user/admin recording metrics on behalf of device
			tenantID = authRes.TenantID

			// Verify the device belongs to this user's tenant
			device, err = h.deviceSvc.GetByID(ctx, deviceID)
			if err != nil {
				logger.C(ctx).Errorf("Device %s not found: %v", deviceID, err)
				apperrors.WriteNotFound(w, "Device not found")
				return
			}

			if device.TenantID != tenantID {
				logger.C(ctx).Warnf("User %s attempted to record metrics for device %s owned by different tenant", authRes.User.Username, deviceID)
				apperrors.WriteForbidden(w, "Device not owned by this user")
				return
			}
		}
	}

	recorded := 0
	for _, m := range metrics {
		if validMetric(m) != nil {
			apperrors.WriteBadRequest(w, "Invalid metric payload")
			return
		}

		input := model.DeviceMetricInput{
			DeviceID:    deviceID,
			MetricName:  m.MetricName,
			MetricValue: m.MetricValue,
			Unit:        m.Unit,
		}

		if m.RecordedAt != nil {
			t, err := time.Parse(time.RFC3339, *m.RecordedAt)
			if err == nil {
				input.RecordedAt = &t
			}
		}

		if _, err := h.metricSvc.RecordMetricWithTenant(ctx, input, tenantID); err != nil {
			logger.C(ctx).Errorf("Error recording metric: %v", err)
			apperrors.WriteInternalError(w, "Failed to save metrics")
			return
		}
		recorded++
	}

	if err := tx.Commit(); err != nil {
		logger.C(ctx).Errorf("Error committing transaction: %v", err)
		apperrors.WriteInternalError(w, "Failed to save metrics")
		return
	}

	h.recordUpload(ctx, authRes, recorded)
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"recorded": recorded,
		"total":    len(metrics),
	})
}
