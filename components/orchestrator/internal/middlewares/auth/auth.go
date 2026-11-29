package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
)

type middleware struct {
	db          persistence.Transactioner
	jwtService  JWTService
	userService UserService
}

type sessionExpiryKey struct{}

// SessionExpired prevents an already-open subscription from outliving its JWT.
func SessionExpired(ctx context.Context) bool {
	expires, ok := ctx.Value(sessionExpiryKey{}).(int64)
	return ok && expires > 0 && time.Now().Unix() >= expires
}

type UserService interface {
	GetByUsername(ctx context.Context, username string) (*model.User, error)
}

type JWTService interface {
	ValidateToken(username string) (*auth.JwtClaim, error)
}

func NewMiddleware(db persistence.Transactioner, jwtService JWTService, userService UserService) middleware {
	return middleware{
		db:          db,
		jwtService:  jwtService,
		userService: userService,
	}
}

func (m middleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Browsers authenticate in connection-init, not the HTTP handshake.
		// The GraphQL server MUST install an authenticated Websocket.InitFunc.
		if r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			next.ServeHTTP(w, r)
			return
		}
		authHeader := r.Header.Get("Authorization")
		ctx, err := m.AuthenticateContext(r.Context(), authHeader, r.Header.Get(workspace.Header))
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			status := http.StatusInternalServerError
			message := "Authentication failed"
			switch apperrors.ErrorCode(err) {
			case apperrors.Unauthorized:
				status = http.StatusUnauthorized
			case apperrors.InvalidData:
				status = http.StatusBadRequest
			}
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(message)
			return
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (m middleware) Authenticate(ctx context.Context, authorization, workspaceID string) (context.Context, error) {
	return m.AuthenticateContext(ctx, authorization, workspaceID)
}

// AuthenticateContext also supports WebSocket connection-init Authorization and
// X-Workspace-ID values. The resulting user retains their GLOBAL role.
func (m middleware) AuthenticateContext(ctx context.Context, authorization, workspaceID string) (context.Context, error) {
	parts := strings.Fields(authorization)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return nil, apperrors.NewUnauthorizedError("invalid Authorization header")
	}
	claims, err := m.jwtService.ValidateToken(parts[1])
	if err != nil || claims == nil {
		return nil, apperrors.NewUnauthorizedError("invalid or expired token")
	}
	tx, err := m.db.Begin()
	if err != nil {
		return nil, err
	}
	defer m.db.RollbackUnlessCommitted(ctx, tx)
	txCtx := persistence.SaveToContext(ctx, tx)
	u, err := m.userService.GetByUsername(txCtx, claims.Username)
	if err != nil {
		if apperrors.IsNotFoundError(err) || errors.Is(err, sql.ErrNoRows) {
			return nil, apperrors.NewUnauthorizedError("authentication required")
		}
		return nil, err
	}
	w, err := workspace.Resolve(txCtx, u, workspaceID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// Do not leak the now-committed authentication transaction downstream.
	if claims.ExpiresAt > 0 {
		ctx = context.WithValue(ctx, sessionExpiryKey{}, claims.ExpiresAt)
	}
	return workspace.WithWorkspace(ctx, u, w), nil
}
