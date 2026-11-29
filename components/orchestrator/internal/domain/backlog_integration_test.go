//go:build integration

package domain

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	gqlgen "github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	platformauth "github.com/alextargov/iot-proj/components/orchestrator/internal/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/metric"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/user"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/k8s"
	authmiddleware "github.com/alextargov/iot-proj/components/orchestrator/internal/middlewares/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/notification"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/uuid"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/workspace"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/logger"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	googleuuid "github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

type backlogTransactions struct {
	*sqlx.DB
	schema string
}

var backlogLoggerOnce sync.Once

func (d backlogTransactions) Begin() (persistence.PersistenceTx, error) {
	tx, err := d.DB.Beginx()
	if err != nil {
		return nil, err
	}
	return &backlogSQLTransaction{Transaction: &persistence.Transaction{Tx: tx}, schema: d.schema}, nil
}

// Legacy repositories qualify tables with public, while newer repositories use
// search_path. Redirect ONLY that fixed schema qualifier into the migrated test
// schema; SQL predicates, arguments, row locks and transaction behavior remain
// those of the real repositories. No query results or persistence are mocked.
type backlogSQLTransaction struct {
	*persistence.Transaction
	schema string
}

func (tx *backlogSQLTransaction) query(query string) string {
	return strings.ReplaceAll(query, "public.", pq.QuoteIdentifier(tx.schema)+".")
}
func (tx *backlogSQLTransaction) GetContext(ctx context.Context, dest any, query string, args ...any) error {
	return tx.Transaction.GetContext(ctx, dest, tx.query(query), args...)
}
func (tx *backlogSQLTransaction) SelectContext(ctx context.Context, dest any, query string, args ...any) error {
	return tx.Transaction.SelectContext(ctx, dest, tx.query(query), args...)
}
func (tx *backlogSQLTransaction) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return tx.Transaction.ExecContext(ctx, tx.query(query), args...)
}
func (tx *backlogSQLTransaction) NamedExecContext(ctx context.Context, query string, arg any) (sql.Result, error) {
	return tx.Transaction.NamedExecContext(ctx, tx.query(query), arg)
}

func (d backlogTransactions) RollbackUnlessCommitted(_ context.Context, tx persistence.PersistenceTx) bool {
	return tx.Rollback() == nil
}

// JWT verification is the only authentication stub: identities and both global
// and workspace roles are always loaded through real SQL-backed services.
type backlogJWT struct{ usernames map[string]bool }

func (j backlogJWT) ValidateToken(token string) (*platformauth.JwtClaim, error) {
	if !j.usernames[token] {
		return nil, errors.New("invalid synthetic token")
	}
	// Deliberately misleading claim: a global VIEWER must never inherit it.
	return &platformauth.JwtClaim{Username: token, Role: "ADMIN"}, nil
}

type backlogNoScheduler struct{}

func (backlogNoScheduler) Schedule(context.Context, *k8s.Application) (string, error) {
	return "", errors.New("integration test must not schedule Kubernetes workloads")
}
func (backlogNoScheduler) GetApplication(context.Context, string) (*k8s.Application, error) {
	return nil, errors.New("integration test has no Kubernetes cluster")
}

type backlogResponse struct {
	Data   map[string]json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

type backlogFixture struct {
	db                 *sqlx.DB
	root               *RootResolver
	handler            http.Handler
	org                string
	adminViewer        string
	viewerOperator     string
	viewerAdmin        string
	adminViewerName    string
	viewerOperatorName string
	viewerAdminName    string
	personalDevice     string
	teamDevice         string
	personalModel      string
	teamModel          string
}

// Only the explicitly disposable parent-script database is accepted. Each test
// owns a separate schema and applies migrations there, never using public data.
func newBacklogFixture(t *testing.T) *backlogFixture {
	t.Helper()
	dsn := os.Getenv("APP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires scripts/test-backlog-database.sh disposable PostgreSQL")
	}
	backlogLoggerOnce.Do(func() {
		logger.InitLogger(context.Background(), logger.Config{Level: "error", Format: "text", Output: os.Stderr.Name()})
	})
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	host := u.Query().Get("host")
	if host == "" {
		host = u.Hostname()
	}
	require.True(t, strings.HasPrefix(host, "/") || host == "localhost" || host == "127.0.0.1" || host == "::1", "test database must use a local socket or loopback")
	admin, err := sqlx.Connect("postgres", dsn)
	require.NoError(t, err)
	schema := "backlog_api_" + strings.ReplaceAll(googleuuid.NewString(), "-", "")
	_, err = admin.Exec(`CREATE SCHEMA ` + pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(schema) + ` CASCADE`)
		require.NoError(t, err)
		require.NoError(t, admin.Close())
	})
	query := u.Query()
	query.Set("options", "-csearch_path="+schema)
	u.RawQuery = query.Encode()
	db, err := sqlx.Connect("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	db.SetMaxOpenConns(12)
	files, err := filepath.Glob("../../../database/migrations/*.up.sql")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	version := func(path string) int { n, _ := strconv.Atoi(strings.Split(filepath.Base(path), "_")[0]); return n }
	sort.Slice(files, func(i, j int) bool { return version(files[i]) < version(files[j]) })
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, "isolated migration %s", file)
	}
	f := &backlogFixture{db: db, org: googleuuid.NewString(), adminViewer: googleuuid.NewString(), viewerOperator: googleuuid.NewString(), viewerAdmin: googleuuid.NewString(), personalDevice: googleuuid.NewString(), teamDevice: googleuuid.NewString(), personalModel: googleuuid.NewString(), teamModel: googleuuid.NewString()}
	f.adminViewerName = "admin_viewer_" + schema
	f.viewerOperatorName = "viewer_operator_" + schema
	f.viewerAdminName = "viewer_admin_" + schema
	_, err = db.Exec(`INSERT INTO users(id,username,password,role) VALUES
		($1,$2,'synthetic','ADMIN'),($3,$4,'synthetic','VIEWER'),($5,$6,'synthetic','VIEWER')`, f.adminViewer, f.adminViewerName, f.viewerOperator, f.viewerOperatorName, f.viewerAdmin, f.viewerAdminName)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO organizations(id,name,owner_user_id) VALUES ($1,'Shared API fixture',$2)`, f.org, f.viewerAdmin)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO organization_members(id,organization_id,user_id,role) VALUES
		($1,$2,$3,'VIEWER'),($4,$2,$5,'OPERATOR'),($6,$2,$7,'ADMIN')`, googleuuid.NewString(), f.org, f.adminViewer, googleuuid.NewString(), f.viewerOperator, googleuuid.NewString(), f.viewerAdmin)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO data_models(id,tenant_id,name,description,schema) VALUES
		($1,$2,'Personal model','','{}'),($3,$4,'Team model','','{}')`, f.personalModel, f.adminViewer, f.teamModel, f.org)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO devices(id,tenant_id,name,status,data_model_id) VALUES
		($1,$2,'Personal device','ACTIVE',$3),($4,$5,'Team device','ACTIVE',$6)`, f.personalDevice, f.adminViewer, f.personalModel, f.teamDevice, f.org, f.teamModel)
	require.NoError(t, err)
	transactions := backlogTransactions{DB: db, schema: schema}
	uuidSvc := uuid.NewService()
	metricSvc := metric.NewService(metric.NewRepository(metric.NewConverter()), uuidSvc)
	log := logrus.New()
	log.SetOutput(io.Discard)
	f.root = NewRootResolver(transactions, notification.SMTPConfig{}, backlogNoScheduler{}, nil, log, metricSvc, nil)
	users := user.NewService(user.NewRepository(user.NewConverter()), uuidSvc)
	auth := authmiddleware.NewMiddleware(transactions, backlogJWT{usernames: map[string]bool{f.adminViewerName: true, f.viewerOperatorName: true, f.viewerAdminName: true}}, users)
	srv := handler.New(graphql.NewExecutableSchema(graphql.Config{Resolvers: f.root, Directives: graphql.DirectiveRoot{HasRole: NewHasRoleDirective()}}))
	srv.AddTransport(transport.POST{})
	srv.AddTransport(transport.GET{})
	srv.AddTransport(&transport.Websocket{
		InitTimeout: 2 * time.Second,
		InitFunc: func(ctx context.Context, payload transport.InitPayload) (context.Context, *transport.InitPayload, error) {
			authorized, err := auth.Authenticate(ctx, payload.Authorization(), payload.GetString(workspace.Header))
			if err != nil {
				return ctx, nil, err
			}
			return authorized, nil, nil
		},
		Implementation: transport.CoderWebsocketImplementation{},
	})
	srv.AroundFields(f.root.AuditRecorder().AroundFields)
	srv.AroundOperations(func(ctx context.Context, next gqlgen.OperationHandler) gqlgen.ResponseHandler {
		if payload := transport.GetInitPayload(ctx); payload != nil {
			authorized, err := auth.Authenticate(ctx, payload.Authorization(), payload.GetString(workspace.Header))
			if err != nil {
				return gqlgen.OneShot(&gqlgen.Response{Errors: gqlerror.List{gqlerror.Errorf("authentication or workspace access denied")}})
			}
			ctx = authorized
		}
		return next(ctx)
	})
	f.handler = auth.Handler(srv)
	return f
}

func (f *backlogFixture) request(t *testing.T, username, workspaceID, query string, variables map[string]any) backlogResponse {
	t.Helper()
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/graphql", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+username)
	if workspaceID != "" {
		r.Header.Set(workspace.Header, workspaceID)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response backlogResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response), w.Body.String())
	return response
}

func backlogIDs(t *testing.T, data json.RawMessage) []string {
	t.Helper()
	var rows []struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(data, &rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

func backlogObjectID(t *testing.T, data json.RawMessage) string {
	t.Helper()
	var row struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(data, &row))
	require.NotEmpty(t, row.ID)
	return row.ID
}

func TestBacklogViewerCannotReadDeviceCredentials(t *testing.T) {
	f := newBacklogFixture(t)
	auth := model.Auth{CredentialForDevice: model.CredentialData{Basic: &model.BasicCredentialData{Username: "fixture", Password: "synthetic-secret-password"}}}
	encoded, err := json.Marshal(auth)
	require.NoError(t, err)
	_, err = f.db.Exec(`UPDATE devices SET auth=$1::jsonb WHERE id=$2`, string(encoded), f.teamDevice)
	require.NoError(t, err)
	query := `query($id:ID!){ device(id:$id){id auth{credentialForDevice{... on BasicCredentialData{username password}}}} }`
	viewer := f.request(t, f.adminViewerName, f.org, query, map[string]any{"id": f.teamDevice})
	require.Empty(t, viewer.Errors)
	var device struct {
		Auth json.RawMessage `json:"auth"`
	}
	require.NoError(t, json.Unmarshal(viewer.Data["device"], &device))
	require.JSONEq(t, `null`, string(device.Auth), "workspace VIEWER must not inherit global ADMIN secret access")
	operator := f.request(t, f.viewerOperatorName, f.org, query, map[string]any{"id": f.teamDevice})
	require.Empty(t, operator.Errors)
	require.Contains(t, string(operator.Data["device"]), "synthetic-secret-password", "workspace OPERATOR retains configuration access")
}

func TestBacklogViewerCannotReadNotificationCredentials(t *testing.T) {
	f := newBacklogFixture(t)
	secretConfig := `{"url":"https://webhook.invalid/with/key/synthetic-secret","headers":{"Authorization":"Bearer synthetic-notification-secret"}}`
	conditions := []any{map[string]any{"groupId": 1, "metricName": "temperature", "operator": "GT", "threshold": 20}}
	alert := f.request(t, f.viewerOperatorName, f.org, `mutation($input:CreateAlertRuleInput!){createAlertRule(input:$input){id}}`, map[string]any{"input": map[string]any{
		"deviceId": f.teamDevice, "name": "Alert", "conditions": conditions, "notifications": []any{map[string]any{"type": "webhook", "config": secretConfig}},
	}})
	require.Empty(t, alert.Errors)
	automation := f.request(t, f.viewerOperatorName, f.org, `mutation($input:CreateAutomationRuleInput!){createAutomationRule(input:$input){id}}`, map[string]any{"input": map[string]any{
		"deviceId": f.teamDevice, "name": "Automation", "conditions": conditions, "actions": []any{map[string]any{"seqOrder": 1, "type": "NOTIFICATION", "notificationType": "webhook", "notificationConfig": secretConfig}},
	}})
	require.Empty(t, automation.Errors)
	query := `query{alertRules{data{id name notifications{type config}}} automationRules{data{id name actions{notificationConfig}}}}`
	viewer := f.request(t, f.adminViewerName, f.org, query, nil)
	require.Empty(t, viewer.Errors, "read-only configuration metadata should remain queryable")
	combined := string(viewer.Data["alertRules"]) + string(viewer.Data["automationRules"])
	require.NotContains(t, combined, "synthetic-secret")
	require.NotContains(t, combined, "synthetic-notification-secret")
	require.Contains(t, combined, `"config":"{}"`)
	require.Contains(t, combined, `"notificationConfig":null`)
	operator := f.request(t, f.viewerOperatorName, f.org, query, nil)
	require.Empty(t, operator.Errors)
	require.Contains(t, string(operator.Data["alertRules"]), "synthetic-notification-secret")
	require.Contains(t, string(operator.Data["automationRules"]), "synthetic-notification-secret")
}

func TestBacklogOrganizationAuditUsesTargetWorkspace(t *testing.T) {
	f := newBacklogFixture(t)
	target := googleuuid.NewString()
	_, err := f.db.Exec(`INSERT INTO organizations(id,name,owner_user_id) VALUES($1,'Other team',$2)`, target, f.viewerAdmin)
	require.NoError(t, err)
	_, err = f.db.Exec(`INSERT INTO organization_members(id,organization_id,user_id,role) VALUES($1,$2,$3,'ADMIN'),($4,$2,$5,'VIEWER')`, googleuuid.NewString(), target, f.viewerAdmin, googleuuid.NewString(), f.viewerOperator)
	require.NoError(t, err)
	result := f.request(t, f.viewerAdminName, f.org, `mutation($org:ID!,$user:ID!){updateOrganizationMemberRole(organizationId:$org,userId:$user,role:OPERATOR){id}}`, map[string]any{"org": target, "user": f.viewerOperator})
	require.Empty(t, result.Errors)
	var count int
	query := `SELECT count(*) FROM audit_logs WHERE tenant_id=$1 AND details->>'operation'='updateOrganizationMemberRole'`
	require.NoError(t, f.db.Get(&count, query, target))
	require.Equal(t, 1, count, "target administrators must see their membership change")
	require.NoError(t, f.db.Get(&count, query, f.org))
	require.Zero(t, count, "an unrelated selected workspace must not own the audit entry")
	visible := f.request(t, f.viewerAdminName, target, `query{auditLogs{data{resourceId details}}}`, nil)
	require.Empty(t, visible.Errors)
	require.Contains(t, string(visible.Data["auditLogs"]), target)
}

func TestBacklogCloneAuditReferencesNewResource(t *testing.T) {
	f := newBacklogFixture(t)
	result := f.request(t, f.viewerOperatorName, f.org, `mutation($id:ID!){cloneDevice(id:$id){id}}`, map[string]any{"id": f.teamDevice})
	require.Empty(t, result.Errors)
	clone := backlogObjectID(t, result.Data["cloneDevice"])
	var recorded string
	require.NoError(t, f.db.Get(&recorded, `SELECT resource_id FROM audit_logs WHERE tenant_id=$1 AND details->>'operation'='cloneDevice'`, f.org))
	require.Equal(t, clone, recorded)
	require.NotEqual(t, f.teamDevice, recorded)
}

func TestBacklogGraphQLWorkspaceAuthorizationAndAudit(t *testing.T) {
	f := newBacklogFixture(t)
	createGroup := `mutation($input:DeviceGroupInput!){ result:createDeviceGroup(input:$input){id name} }`
	personal := f.request(t, f.adminViewerName, "", createGroup, map[string]any{"input": map[string]any{"name": "Personal group"}})
	require.Empty(t, personal.Errors)
	personalGroup := backlogObjectID(t, personal.Data["result"])
	shared := f.request(t, f.viewerOperatorName, f.org, createGroup, map[string]any{"input": map[string]any{"name": "sensitive-group-name", "description": "secret-success-payload"}})
	require.Empty(t, shared.Errors, "global VIEWER with team OPERATOR can create groups")
	teamGroup := backlogObjectID(t, shared.Data["result"])
	denied := f.request(t, f.adminViewerName, f.org, createGroup, map[string]any{"input": map[string]any{"name": "Denied group", "description": "secret-denied-payload"}})
	require.NotEmpty(t, denied.Errors, "global ADMIN must not override team VIEWER")
	var groupCount int
	require.NoError(t, f.db.Get(&groupCount, `SELECT count(*) FROM device_groups WHERE tenant_id=$1`, f.org))
	require.Equal(t, 1, groupCount)

	createSimulator := `mutation($input:DeviceSimulatorInput!){ createDeviceSimulator(input:$input){id state} }`
	simulatorInput := map[string]any{"deviceId": f.teamDevice, "name": "secret-simulator-name", "metricName": "temperature", "pattern": "CONSTANT", "minValue": 20, "maxValue": 20, "intervalSeconds": 1, "periodSeconds": 60}
	sim := f.request(t, f.viewerOperatorName, f.org, createSimulator, map[string]any{"input": simulatorInput})
	require.Empty(t, sim.Errors, "team OPERATOR can create simulator despite global VIEWER")
	simID := backlogObjectID(t, sim.Data["createDeviceSimulator"])
	simDenied := f.request(t, f.adminViewerName, f.org, createSimulator, map[string]any{"input": simulatorInput})
	require.NotEmpty(t, simDenied.Errors)
	var simulatorCount int
	require.NoError(t, f.db.Get(&simulatorCount, `SELECT count(*) FROM device_simulators WHERE tenant_id=$1`, f.org))
	require.Equal(t, 1, simulatorCount)

	query := `query { devices{id tenantId} dataModels{id} deviceGroups{id} deviceSimulators{id} activeWorkspace{id role isPersonal} me{id role} }`
	personalRead := f.request(t, f.adminViewerName, "", query, nil)
	require.Empty(t, personalRead.Errors)
	require.Equal(t, []string{f.personalDevice}, backlogIDs(t, personalRead.Data["devices"]))
	require.Equal(t, []string{f.personalModel}, backlogIDs(t, personalRead.Data["dataModels"]))
	require.Equal(t, []string{personalGroup}, backlogIDs(t, personalRead.Data["deviceGroups"]))
	require.Empty(t, backlogIDs(t, personalRead.Data["deviceSimulators"]))
	teamRead := f.request(t, f.adminViewerName, f.org, query, nil)
	require.Empty(t, teamRead.Errors)
	require.Equal(t, []string{f.teamDevice}, backlogIDs(t, teamRead.Data["devices"]))
	require.Equal(t, []string{f.teamModel}, backlogIDs(t, teamRead.Data["dataModels"]))
	require.Equal(t, []string{teamGroup}, backlogIDs(t, teamRead.Data["deviceGroups"]))
	require.Equal(t, []string{simID}, backlogIDs(t, teamRead.Data["deviceSimulators"]))
	var active struct {
		ID         string
		Role       string
		IsPersonal bool
	}
	require.NoError(t, json.Unmarshal(teamRead.Data["activeWorkspace"], &active))
	require.Equal(t, f.org, active.ID)
	require.Equal(t, "VIEWER", active.Role)
	require.False(t, active.IsPersonal)
	var me struct {
		ID   string
		Role string
	}
	require.NoError(t, json.Unmarshal(teamRead.Data["me"], &me))
	require.Equal(t, "ADMIN", me.Role, "workspace display must not mutate global identity")
	operatorPersonal := f.request(t, f.viewerOperatorName, "", query, nil)
	require.Empty(t, operatorPersonal.Errors)
	require.Empty(t, backlogIDs(t, operatorPersonal.Data["devices"]))
	require.Empty(t, backlogIDs(t, operatorPersonal.Data["deviceGroups"]))

	for _, adminQuery := range []string{`query { users{id role} }`, `mutation($id:ID!){ updateUserRole(userId:$id,role:ADMIN){id role} }`} {
		response := f.request(t, f.viewerAdminName, f.org, adminQuery, map[string]any{"id": f.viewerOperator})
		require.NotEmpty(t, response.Errors, "workspace ADMIN must not access global administration")
	}
	var unchangedRole string
	require.NoError(t, f.db.Get(&unchangedRole, `SELECT role FROM users WHERE id=$1`, f.viewerOperator))
	require.Equal(t, "VIEWER", unchangedRole)
	globalUsers := f.request(t, f.adminViewerName, f.org, `query { users{id} }`, nil)
	require.Empty(t, globalUsers.Errors, "global ADMIN remains global ADMIN in a VIEWER workspace")
	require.Len(t, backlogIDs(t, globalUsers.Data["users"]), 3)

	// AroundFields must log rejected directives too, exactly once despite aliases,
	// retaining actor/scope but not argument, credential or result payloads.
	var entries []struct {
		TenantID     string         `db:"tenant_id"`
		UserID       string         `db:"user_id"`
		Username     string         `db:"username"`
		Status       string         `db:"status"`
		Details      string         `db:"details"`
		ResourceID   sql.NullString `db:"resource_id"`
		ErrorMessage sql.NullString `db:"error_message"`
	}
	require.NoError(t, f.db.Select(&entries, `SELECT tenant_id,user_id,username,status,details::text,resource_id,error_message
		FROM audit_logs WHERE tenant_id=$1 AND details->>'operation'='createDeviceGroup' ORDER BY status`, f.org))
	require.Len(t, entries, 2, "one success and one rejected mutation, aliases do not duplicate audit")
	statuses := map[string]bool{}
	for _, entry := range entries {
		require.Equal(t, f.org, entry.TenantID)
		var details map[string]string
		require.NoError(t, json.Unmarshal([]byte(entry.Details), &details))
		require.Equal(t, map[string]string{"operation": "createDeviceGroup"}, details)
		statuses[entry.Status] = true
		if entry.Status == "SUCCESS" {
			require.Equal(t, f.viewerOperator, entry.UserID)
			require.Equal(t, f.viewerOperatorName, entry.Username)
			require.Equal(t, teamGroup, entry.ResourceID.String)
			require.False(t, entry.ErrorMessage.Valid)
		} else {
			require.Equal(t, f.adminViewer, entry.UserID)
			require.Equal(t, f.adminViewerName, entry.Username)
			require.Equal(t, "operation failed", entry.ErrorMessage.String)
			require.False(t, entry.ResourceID.Valid)
		}
	}
	require.Equal(t, map[string]bool{"SUCCESS": true, "FAILURE": true}, statuses)
	var storedPayloads []string
	require.NoError(t, f.db.Select(&storedPayloads, `SELECT row_to_json(a)::text FROM audit_logs a`))
	for _, row := range storedPayloads {
		for _, secret := range []string{"secret-success-payload", "secret-denied-payload", "secret-simulator-name", "sensitive-group-name", "Bearer "} {
			require.NotContains(t, row, secret)
		}
	}
	auditQuery := `query { auditLogs(first:200){data{id userId status details} totalCount} }`
	teamAudit := f.request(t, f.viewerAdminName, f.org, auditQuery, nil)
	require.Empty(t, teamAudit.Errors)
	personalAudit := f.request(t, f.adminViewerName, "", auditQuery, nil)
	require.Empty(t, personalAudit.Errors)
	var teamPage, personalPage struct {
		Data       []struct{ ID string }
		TotalCount int
	}
	require.NoError(t, json.Unmarshal(teamAudit.Data["auditLogs"], &teamPage))
	require.NoError(t, json.Unmarshal(personalAudit.Data["auditLogs"], &personalPage))
	require.Greater(t, teamPage.TotalCount, 0)
	require.Equal(t, 1, personalPage.TotalCount)
	for _, entry := range teamPage.Data {
		var scope string
		require.NoError(t, f.db.Get(&scope, `SELECT tenant_id FROM audit_logs WHERE id=$1`, entry.ID))
		require.Equal(t, f.org, scope)
	}
	viewerAudit := f.request(t, f.adminViewerName, f.org, auditQuery, nil)
	require.NotEmpty(t, viewerAudit.Errors, "global ADMIN cannot read workspace audit as member VIEWER")
}

func TestBacklogGraphQLSharedDataModelVersionActor(t *testing.T) {
	f := newBacklogFixture(t)
	created := f.request(t, f.viewerOperatorName, f.org, `mutation($input:DataModelInput!){createDataModel(input:$input){id currentVersion}}`, map[string]any{"input": map[string]any{"name": "Shared versioned model", "description": "synthetic", "schema": "{}"}})
	require.Empty(t, created.Errors)
	id := backlogObjectID(t, created.Data["createDataModel"])
	crossTenantUpdate := f.request(t, f.adminViewerName, "", `mutation($id:ID!){updateDataModel(id:$id,input:{name:"forbidden cross-tenant rename"}){id}}`, map[string]any{"id": id})
	require.NotEmpty(t, crossTenantUpdate.Errors, "global ADMIN cannot update a team resource through personal scope")
	var unchangedName string
	require.NoError(t, f.db.Get(&unchangedName, `SELECT name FROM data_models WHERE id=$1`, id))
	require.Equal(t, "Shared versioned model", unchangedName)
	updated := f.request(t, f.viewerOperatorName, f.org, `mutation($id:ID!,$input:UpdateDataModelInput!){updateDataModel(id:$id,input:$input){id currentVersion}}`, map[string]any{"id": id, "input": map[string]any{"schema": `{"type":"object"}`, "changeDescription": "synthetic change"}})
	require.Empty(t, updated.Errors)
	rolledBack := f.request(t, f.viewerOperatorName, f.org, `mutation($id:ID!){rollbackDataModel(dataModelId:$id,toVersion:1){id currentVersion}}`, map[string]any{"id": id})
	require.Empty(t, rolledBack.Errors)
	versions := f.request(t, f.adminViewerName, f.org, `query($id:ID!){dataModelVersions(dataModelId:$id){id versionNumber createdBy}}`, map[string]any{"id": id})
	require.Empty(t, versions.Errors)
	var rows []struct {
		VersionNumber int
		CreatedBy     string
	}
	require.NoError(t, json.Unmarshal(versions.Data["dataModelVersions"], &rows))
	require.Len(t, rows, 3)
	for _, row := range rows {
		require.Equal(t, f.viewerOperator, row.CreatedBy)
		require.NotEqual(t, f.org, row.CreatedBy)
	}
	var actors []string
	require.NoError(t, f.db.Select(&actors, `SELECT created_by FROM data_model_versions WHERE data_model_id=$1`, id))
	require.Equal(t, []string{f.viewerOperator, f.viewerOperator, f.viewerOperator}, actors)
	var storedTenant string
	require.NoError(t, f.db.Get(&storedTenant, `SELECT tenant_id FROM data_models WHERE id=$1`, id))
	require.Equal(t, f.org, storedTenant)
	privateHistory := f.request(t, f.adminViewerName, "", `query($id:ID!){dataModelVersions(dataModelId:$id){id}}`, map[string]any{"id": id})
	require.NotEmpty(t, privateHistory.Errors, "team histories cannot be read through personal scope")
}

type backlogWSMessage struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

func TestBacklogBrowserWebsocketMembershipRevocation(t *testing.T) {
	f := newBacklogFixture(t)
	server := httptest.NewServer(f.handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	unauthenticated, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/graphql", &websocket.DialOptions{Subprotocols: []string{"graphql-transport-ws"}})
	require.NoError(t, err)
	require.NoError(t, wsjson.Write(ctx, unauthenticated, backlogWSMessage{Type: "connection_init", Payload: json.RawMessage(`{}`)}))
	var rejected backlogWSMessage
	err = wsjson.Read(ctx, unauthenticated, &rejected)
	require.Error(t, err, "connection-init without credentials must not be acknowledged")
	require.NotEqual(t, -1, int(websocket.CloseStatus(err)), "rejection closes the socket promptly rather than panicking until timeout")
	_ = unauthenticated.CloseNow() // the server already closed this rejected socket
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/graphql", &websocket.DialOptions{Subprotocols: []string{"graphql-transport-ws"}})
	require.NoError(t, err, "browser handshake sends no Authorization HTTP header")
	defer conn.CloseNow()
	initPayload, err := json.Marshal(map[string]string{"Authorization": "Bearer " + f.viewerOperatorName, workspace.Header: f.org})
	require.NoError(t, err)
	require.NoError(t, wsjson.Write(ctx, conn, backlogWSMessage{Type: "connection_init", Payload: initPayload}))
	var message backlogWSMessage
	require.NoError(t, wsjson.Read(ctx, conn, &message))
	require.Equal(t, "connection_ack", message.Type)
	query, err := json.Marshal(map[string]any{"query": `subscription($id:ID!){metricRecorded(deviceId:$id){deviceId metricValue}}`, "variables": map[string]string{"id": f.teamDevice}})
	require.NoError(t, err)
	require.NoError(t, wsjson.Write(ctx, conn, backlogWSMessage{ID: "metrics", Type: "subscribe", Payload: query}))
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for f.root.metricPubSub.SubscriberCount(f.teamDevice) != 1 {
		select {
		case <-ctx.Done():
			t.Fatal("subscription did not become ready")
		case <-ticker.C:
		}
	}
	f.root.metricPubSub.Publish(f.teamDevice, &model.DeviceMetric{ID: googleuuid.NewString(), DeviceID: f.teamDevice, TenantID: f.org, MetricName: "temperature", MetricValue: 21, RecordedAt: time.Now()})
	require.NoError(t, wsjson.Read(ctx, conn, &message))
	require.Equal(t, "next", message.Type)
	require.Equal(t, "metrics", message.ID)
	var event struct {
		Data struct {
			MetricRecorded struct {
				DeviceID    string
				MetricValue float64
			}
		}
	}
	require.NoError(t, json.Unmarshal(message.Payload, &event))
	require.Equal(t, f.teamDevice, event.Data.MetricRecorded.DeviceID)
	require.Equal(t, float64(21), event.Data.MetricRecorded.MetricValue)
	_, err = f.db.Exec(`DELETE FROM organization_members WHERE organization_id=$1 AND user_id=$2`, f.org, f.viewerOperator)
	require.NoError(t, err)
	f.root.metricPubSub.Publish(f.teamDevice, &model.DeviceMetric{ID: googleuuid.NewString(), DeviceID: f.teamDevice, TenantID: f.org, MetricName: "temperature", MetricValue: 99, RecordedAt: time.Now()})
	require.NoError(t, wsjson.Read(ctx, conn, &message))
	require.Equal(t, "complete", message.Type, "revoked member receives no next metric event")
	require.Equal(t, "metrics", message.ID)

	// The existing socket cannot start a new operation using its stale init scope.
	query, err = json.Marshal(map[string]string{"query": `query { activeWorkspace{id} }`})
	require.NoError(t, err)
	require.NoError(t, wsjson.Write(ctx, conn, backlogWSMessage{ID: "after-removal", Type: "subscribe", Payload: query}))
	require.NoError(t, wsjson.Read(ctx, conn, &message))
	require.Equal(t, "after-removal", message.ID)
	require.Contains(t, string(message.Payload), "workspace access denied")
}
