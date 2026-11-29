package auth

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	jwt "github.com/alextargov/iot-proj/components/orchestrator/internal/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/stretchr/testify/require"
)

const aliceID = "11111111-1111-4111-8111-111111111111"
const teamID = "22222222-2222-4222-8222-222222222222"

type fakeJWT struct{}

func (fakeJWT) ValidateToken(string) (*jwt.JwtClaim, error) {
	return &jwt.JwtClaim{Username: "alice"}, nil
}

type fakeUsers struct{}

func (fakeUsers) GetByUsername(context.Context, string) (*model.User, error) {
	return &model.User{ID: aliceID, Username: "alice", Role: model.RoleAdmin}, nil
}

type authTX struct {
	persistence.PersistenceTx
	member bool
	checks int
}

func (tx *authTX) Commit() error { return nil }
func (tx *authTX) GetContext(ctx context.Context, dest any, query string, args ...any) error {
	tx.checks++
	if !tx.member {
		return sql.ErrNoRows
	}
	*dest.(*workspace.Workspace) = workspace.Workspace{ID: teamID, Name: "Team", Role: model.RoleViewer}
	return nil
}

type authDB struct {
	persistence.Transactioner
	tx *authTX
}

func (d authDB) Begin() (persistence.PersistenceTx, error) { return d.tx, nil }
func (d authDB) RollbackUnlessCommitted(context.Context, persistence.PersistenceTx) bool {
	return false
}

func TestHTTPSelectionChecksEveryRequest(t *testing.T) {
	tx := &authTX{member: true}
	m := NewMiddleware(authDB{tx: tx}, fakeJWT{}, fakeUsers{})
	calls := 0
	h := m.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		id, err := tenant.LoadFromContext(r.Context())
		require.NoError(t, err)
		require.Equal(t, teamID, id)
		require.Error(t, workspace.RequireRole(r.Context(), model.RoleOperator))
		_, err = persistence.FromCtx(r.Context())
		require.Error(t, err, "committed auth transaction must not leak downstream")
		w.WriteHeader(http.StatusNoContent)
	}))
	request := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/graphql", nil)
		r.Header.Set("Authorization", "Bearer valid")
		r.Header.Set(workspace.Header, teamID)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, http.StatusNoContent, request().Code)
	tx.member = false
	require.Equal(t, http.StatusUnauthorized, request().Code)
	require.Equal(t, 1, calls)
	require.Equal(t, 2, tx.checks)
}

func TestBrowserWebsocketHandshakeDefersToMandatoryInitAuthentication(t *testing.T) {
	m := NewMiddleware(authDB{tx: &authTX{}}, fakeJWT{}, fakeUsers{})
	h := m.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusSwitchingProtocols) }))
	r := httptest.NewRequest(http.MethodGet, "/graphql", nil)
	r.Header.Set("Upgrade", "websocket")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equal(t, http.StatusSwitchingProtocols, w.Code)
	_, err := m.Authenticate(context.Background(), "", teamID)
	require.Error(t, err, "connection-init still requires Authorization")
	ctx, err := m.Authenticate(context.Background(), "Bearer valid", "")
	require.NoError(t, err)
	id, err := tenant.LoadFromContext(ctx)
	require.NoError(t, err)
	require.Equal(t, aliceID, id)
}

func TestHTTPMissingAuthAndMalformedWorkspaceRejected(t *testing.T) {
	m := NewMiddleware(authDB{tx: &authTX{}}, fakeJWT{}, fakeUsers{})
	h := m.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("must not execute") }))
	r := httptest.NewRequest(http.MethodPost, "/graphql", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set(workspace.Header, "not-a-uuid")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equal(t, http.StatusBadRequest, w.Code)
}
