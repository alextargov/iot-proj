//go:build integration

package domain

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	platformauth "github.com/alextargov/iot-proj/components/orchestrator/internal/auth"
	domainauth "github.com/alextargov/iot-proj/components/orchestrator/internal/domain/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/user"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/widget"
	authmiddleware "github.com/alextargov/iot-proj/components/orchestrator/internal/middlewares/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/uuid"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/graphql"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	googleuuid "github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// The existing fixture already migrates a unique schema using only the parent
// script's disposable APP_TEST_DATABASE_URL. Clear only its synthetic rows so
// these tests exercise the checked-in seed, not the fixture's example records.
func newDemoDatasetFixture(t *testing.T) *backlogFixture {
	t.Helper()
	f := newBacklogFixture(t)
	var schema string
	require.NoError(t, f.db.Get(&schema, `SELECT current_schema()`))
	require.True(t, strings.HasPrefix(schema, "backlog_api_"))
	_, err := f.db.Exec(`TRUNCATE TABLE ` + pq.QuoteIdentifier(schema) + `.users CASCADE`)
	require.NoError(t, err)
	return f
}

// SET and the seed must use the SAME connection: session GUCs on a pooled DB
// are not reliable. seed.sql owns BEGIN/COMMIT; roll back an aborted seed before
// returning the connection to the pool, and reset both session guard settings.
func applyDemoDataset(t *testing.T, f *backlogFixture, allow, production bool) error {
	t.Helper()
	seed, err := os.ReadFile("../../../database/seeds/seed.sql")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := f.db.Conn(ctx)
	require.NoError(t, err)
	defer conn.Close()
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		_, err := conn.ExecContext(context.Background(), `RESET iot.allow_demo_seed; RESET iot.production`)
		require.NoError(t, err)
	}()
	allowSetting, productionSetting := "off", "off"
	if allow {
		allowSetting = "on"
	}
	if production {
		productionSetting = "on"
	}
	_, err = conn.ExecContext(ctx, `SET iot.allow_demo_seed = '`+allowSetting+`'; SET iot.production = '`+productionSetting+`'`)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, string(seed))
	return err
}

func demoDatasetCounts(t *testing.T, f *backlogFixture) map[string]int {
	t.Helper()
	var tables []string
	require.NoError(t, f.db.Select(&tables, `SELECT tablename FROM pg_tables WHERE schemaname=current_schema() ORDER BY tablename`))
	counts := make(map[string]int, len(tables))
	for _, table := range tables {
		var count int
		require.NoError(t, f.db.Get(&count, `SELECT count(*) FROM `+pq.QuoteIdentifier(table)))
		counts[table] = count
	}
	return counts
}

func demoDatasetZero(t *testing.T, f *backlogFixture, query string, args ...any) {
	t.Helper()
	var count int
	require.NoError(t, f.db.Get(&count, query, args...))
	require.Zero(t, count, query)
}

func demoDatasetStableRows(t *testing.T, f *backlogFixture) map[string][]string {
	t.Helper()
	rows := map[string][]string{}
	for table := range demoDatasetCounts(t, f) {
		expression := `to_jsonb(r)`
		switch table {
		case "device_metrics":
			expression += ` - 'recorded_at' - 'created_at'`
		case "discovered_devices":
			expression += ` - 'last_seen_at' - 'expires_at'`
		}
		var records []string
		require.NoError(t, f.db.Select(&records, `SELECT (`+expression+`)::text FROM `+pq.QuoteIdentifier(table)+` r ORDER BY 1`))
		rows[table] = records
	}
	return rows
}

func TestDemoSeedRejectsUnapprovedAndProductionSessions(t *testing.T) {
	for _, tc := range []struct {
		name              string
		allow, production bool
	}{
		{name: "explicit opt-in required"},
		{name: "production wins over opt-in", allow: true, production: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDemoDatasetFixture(t)
			before := demoDatasetCounts(t, f)
			err := applyDemoDataset(t, f, tc.allow, tc.production)
			require.Error(t, err, "the seed must reject unsafe sessions before inserting rows")
			if tc.production {
				require.Contains(t, strings.ToLower(err.Error()), "production")
			} else {
				require.Contains(t, err.Error(), "iot.allow_demo_seed")
			}
			require.Equal(t, before, demoDatasetCounts(t, f), "rollback must leave no partial seed rows")
		})
	}
}

func TestDemoSeedRerunIsBoundedAndPreservesUserEdits(t *testing.T) {
	f := newDemoDatasetFixture(t)
	require.NoError(t, applyDemoDataset(t, f, true, false))
	var actor, team, device, panel, automation, alert, integration, simulator, source, metric string
	require.NoError(t, f.db.Get(&actor, `SELECT id FROM users WHERE username='alex'`))
	require.NoError(t, f.db.Get(&team, `SELECT id FROM organizations WHERE owner_user_id=$1 ORDER BY id LIMIT 1`, actor))
	for _, lookup := range []struct {
		dest  *string
		query string
	}{
		{&device, `SELECT id FROM devices WHERE tenant_id=$1 ORDER BY id LIMIT 1`},
		{&panel, `SELECT id FROM dashboard_widgets WHERE tenant_id=$1 ORDER BY id LIMIT 1`},
		{&automation, `SELECT id FROM automation_rules WHERE tenant_id=$1 ORDER BY id LIMIT 1`},
		{&alert, `SELECT id FROM alert_rules WHERE tenant_id=$1 ORDER BY id LIMIT 1`},
		{&integration, `SELECT id FROM integrations WHERE tenant_id=$1 ORDER BY id LIMIT 1`},
		{&simulator, `SELECT id FROM device_simulators WHERE tenant_id=$1 ORDER BY id LIMIT 1`},
		{&source, `SELECT id FROM widgets WHERE tenant_id=$1 ORDER BY id LIMIT 1`},
		{&metric, `SELECT id FROM device_metrics WHERE tenant_id=$1::text ORDER BY id LIMIT 1`},
	} {
		require.NoError(t, f.db.Get(lookup.dest, lookup.query, actor), lookup.query)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("user-edited-password"), bcrypt.MinCost)
	require.NoError(t, err)
	for _, edit := range []struct {
		query string
		args  []any
	}{
		{`UPDATE users SET role='VIEWER', password=$1 WHERE id=$2`, []any{string(hash), actor}},
		{`UPDATE organization_members SET role='VIEWER' WHERE organization_id=$1 AND user_id=$2`, []any{team, actor}},
		{`DELETE FROM organization_members WHERE organization_id=$1 AND user_id=(SELECT id FROM users WHERE username='demo-operator')`, []any{team}},
		{`UPDATE devices SET name='User-edited device', auth=$1::jsonb, tags='["user-edited"]'::jsonb WHERE id=$2`, []any{`{"CredentialForDevice":{"BearerToken":{"Token":"user-edited-demo-token"}}}`, device}},
		{`UPDATE dashboard_widgets SET title='User-edited panel', config='{"userEdited":true}'::jsonb WHERE id=$1`, []any{panel}},
		{`UPDATE automation_rules SET enabled=false, cooldown_seconds=321, description='User-edited automation' WHERE id=$1`, []any{automation}},
		{`UPDATE alert_rules SET enabled=false, cooldown_minutes=123, description='User-edited alert' WHERE id=$1`, []any{alert}},
		{`UPDATE integrations SET enabled=false, config='{"userEdited":true}'::jsonb WHERE id=$1`, []any{integration}},
		{`UPDATE device_simulators SET state='PAUSED', name='User-edited simulator', interval_seconds=321 WHERE id=$1`, []any{simulator}},
		{`UPDATE widgets SET status='INACTIVE', code='console.log("user-edited-source");', workspace='<xml xmlns="https://developers.google.com/blockly/xml"></xml>' WHERE id=$1`, []any{source}},
		{`UPDATE device_metrics SET recorded_at=now()-interval '90 days' WHERE id=$1`, []any{metric}},
	} {
		_, err := f.db.Exec(edit.query, edit.args...)
		require.NoError(t, err, edit.query)
	}
	// A non-seed metric must never be swept up by synthetic freshness updates.
	customMetric := googleuuid.NewString()
	_, err = f.db.Exec(`INSERT INTO device_metrics(id,device_id,tenant_id,metric_name,metric_value,recorded_at,created_at)
		VALUES($1,$2,$3,'user_metric',17,'2001-01-01','2001-01-01')`, customMetric, device, actor)
	require.NoError(t, err)
	before := demoDatasetCounts(t, f)
	unchanged := demoDatasetStableRows(t, f)
	require.NoError(t, applyDemoDataset(t, f, true, false))
	require.Equal(t, before, demoDatasetCounts(t, f), "second load must not duplicate any domain or accumulate history")
	require.Equal(t, unchanged, demoDatasetStableRows(t, f), "only synthetic telemetry/discovery timestamps may change; preserve every edit and removed membership")
	var password, role, name, auth, tags, config, code, state string
	require.NoError(t, f.db.QueryRow(`SELECT password,role FROM users WHERE id=$1`, actor).Scan(&password, &role))
	require.Equal(t, string(hash), password)
	require.Equal(t, "VIEWER", role)
	require.NoError(t, f.db.QueryRow(`SELECT name,auth::text,tags::text FROM devices WHERE id=$1`, device).Scan(&name, &auth, &tags))
	require.Equal(t, "User-edited device", name)
	require.Contains(t, auth, "user-edited-demo-token")
	require.JSONEq(t, `["user-edited"]`, tags)
	require.NoError(t, f.db.QueryRow(`SELECT title,config::text FROM dashboard_widgets WHERE id=$1`, panel).Scan(&name, &config))
	require.Equal(t, "User-edited panel", name)
	require.JSONEq(t, `{"userEdited":true}`, config)
	require.NoError(t, f.db.Get(&config, `SELECT config::text FROM integrations WHERE id=$1`, integration))
	require.JSONEq(t, `{"userEdited":true}`, config)
	require.NoError(t, f.db.QueryRow(`SELECT code,status::text FROM widgets WHERE id=$1`, source).Scan(&code, &state))
	require.Equal(t, `console.log("user-edited-source");`, code)
	require.Equal(t, "INACTIVE", state)
	var interval, cooldown int
	require.NoError(t, f.db.QueryRow(`SELECT state,name,interval_seconds FROM device_simulators WHERE id=$1`, simulator).Scan(&state, &name, &interval))
	require.Equal(t, "PAUSED", state)
	require.Equal(t, "User-edited simulator", name)
	require.Equal(t, 321, interval)
	var enabled bool
	require.NoError(t, f.db.QueryRow(`SELECT enabled,cooldown_seconds,description FROM automation_rules WHERE id=$1`, automation).Scan(&enabled, &cooldown, &name))
	require.False(t, enabled)
	require.Equal(t, 321, cooldown)
	require.Equal(t, "User-edited automation", name)
	require.NoError(t, f.db.QueryRow(`SELECT enabled,cooldown_minutes,description FROM alert_rules WHERE id=$1`, alert).Scan(&enabled, &cooldown, &name))
	require.False(t, enabled)
	require.Equal(t, 123, cooldown)
	require.Equal(t, "User-edited alert", name)
	var refreshed bool
	require.NoError(t, f.db.Get(&refreshed, `SELECT recorded_at>now()-interval '30 days' AND recorded_at<=now() FROM device_metrics WHERE id=$1`, metric))
	require.True(t, refreshed, "bounded synthetic telemetry is refreshed into a useful chart range")
	require.NoError(t, f.db.Get(&refreshed, `SELECT recorded_at='2001-01-01'::timestamp AND created_at='2001-01-01'::timestamp AND metric_value=17 FROM device_metrics WHERE id=$1`, customMetric))
	require.True(t, refreshed, "user telemetry must remain untouched")
	demoDatasetZero(t, f, `SELECT count(*) FROM integrations WHERE enabled`)
	demoDatasetZero(t, f, `SELECT count(*) FROM widget_executions WHERE status IN ('QUEUED','BUILDING','DEPLOYING','READY')`)
}

func TestDemoSeedRejectsReservedUsernameCollisionWithoutHijackingAccount(t *testing.T) {
	f := newDemoDatasetFixture(t)
	actor := googleuuid.NewString()
	hash, err := bcrypt.GenerateFromPassword([]byte("existing-account-password"), bcrypt.MinCost)
	require.NoError(t, err)
	_, err = f.db.Exec(`INSERT INTO users(id,username,password,role) VALUES($1,'alex',$2,'VIEWER')`, actor, string(hash))
	require.NoError(t, err)
	require.ErrorContains(t, applyDemoDataset(t, f, true, false), "reserved demo username/UUID collision")
	var accounts int
	require.NoError(t, f.db.Get(&accounts, `SELECT count(*) FROM users WHERE username='alex'`))
	require.Equal(t, 1, accounts)
	var id, password, role string
	require.NoError(t, f.db.QueryRow(`SELECT id,password,role FROM users WHERE username='alex'`).Scan(&id, &password, &role))
	require.Equal(t, actor, id)
	require.Equal(t, string(hash), password)
	require.Equal(t, "VIEWER", role)
	var devices int
	require.NoError(t, f.db.Get(&devices, `SELECT count(*) FROM devices WHERE tenant_id=$1`, actor))
	require.Zero(t, devices, "a conflicting reserved account must abort the entire fixture")
	demoDatasetZero(t, f, `SELECT count(*) FROM organizations`)
	demoDatasetZero(t, f, `SELECT count(*) FROM tenants WHERE user_id IS NOT NULL AND id<>user_id`)
}

func TestDemoSeedCoversDomainsWithSafeTenantAssociations(t *testing.T) {
	f := newDemoDatasetFixture(t)
	require.NoError(t, applyDemoDataset(t, f, true, false))
	counts := demoDatasetCounts(t, f)
	for _, table := range []string{"users", "tenants", "organizations", "organization_members", "data_models", "data_model_versions", "devices", "hosts", "widgets", "widget_devices", "device_metrics", "device_metrics_hourly", "alert_rules", "alert_conditions", "alert_notifications", "alert_events", "automation_rules", "rule_conditions", "rule_actions", "integrations", "dashboard_layouts", "dashboard_widgets", "device_groups", "device_group_devices", "device_simulators", "discovered_devices", "widget_executions", "audit_logs"} {
		require.Positive(t, counts[table], "missing seed domain %s", table)
	}
	require.Greater(t, counts["audit_logs"], 20, "audit history should demonstrate pagination")
	for _, coverage := range []struct {
		query string
		want  []string
	}{
		{`SELECT DISTINCT role FROM users ORDER BY role`, []string{"ADMIN", "OPERATOR", "VIEWER"}},
		{`SELECT DISTINCT role FROM organization_members ORDER BY role`, []string{"ADMIN", "OPERATOR", "VIEWER"}},
		{`SELECT DISTINCT status::text FROM devices ORDER BY 1`, []string{"ACTIVE", "ERROR", "INITIAL", "UNREACHABLE"}},
		{`SELECT DISTINCT widget_type::text FROM dashboard_widgets ORDER BY 1`, []string{"GAUGE", "LINE_CHART", "STAT_CARD", "STATUS_INDICATOR", "TABLE"}},
		{`SELECT DISTINCT action_type FROM rule_actions ORDER BY action_type`, []string{"DELAY", "DEVICE_OPERATION", "INTEGRATION", "NOTIFICATION"}},
		{`SELECT DISTINCT type FROM integrations ORDER BY type`, []string{"GENERIC_HTTP", "HOME_ASSISTANT", "IFTTT", "WEBHOOK"}},
		{`SELECT DISTINCT pattern FROM device_simulators ORDER BY pattern`, []string{"CONSTANT", "RANDOM", "SINE", "STEP"}},
	} {
		var values []string
		require.NoError(t, f.db.Select(&values, coverage.query))
		require.ElementsMatch(t, coverage.want, values, coverage.query)
	}
	for _, query := range []string{
		`SELECT count(*) FROM widgets WHERE status<>'INACTIVE'`,
		`SELECT count(*) FROM alert_rules WHERE enabled`,
		`SELECT count(*) FROM automation_rules WHERE enabled`,
		`SELECT count(*) FROM integrations WHERE enabled`,
		`SELECT count(*) FROM device_simulators WHERE state NOT IN ('STOPPED','PAUSED') OR next_run_at IS NOT NULL`,
		`SELECT count(*) FROM widget_executions WHERE status IN ('QUEUED','BUILDING','DEPLOYING','READY') OR finished_at IS NULL`,
		`SELECT count(*) FROM devices d JOIN data_models m ON m.id=d.data_model_id WHERE d.tenant_id<>m.tenant_id`,
		`SELECT count(*) FROM widget_devices a JOIN widgets w ON w.id=a.widget_id JOIN devices d ON d.id=a.device_id WHERE w.tenant_id<>d.tenant_id`,
		`SELECT count(*) FROM device_metrics a LEFT JOIN devices d ON d.id=a.device_id WHERE d.id IS NULL OR a.tenant_id<>d.tenant_id::text`,
		`SELECT count(*) FROM device_metrics_hourly a LEFT JOIN devices d ON d.id=a.device_id WHERE d.id IS NULL OR a.tenant_id<>d.tenant_id::text OR count_value<=0 OR min_value>avg_value OR avg_value>max_value OR abs(sum_value-avg_value*count_value)>0.001`,
		`SELECT count(*) FROM alert_rules a JOIN devices d ON d.id=a.device_id WHERE a.tenant_id<>d.tenant_id`,
		`SELECT count(*) FROM alert_events a JOIN alert_rules r ON r.id=a.alert_rule_id JOIN devices d ON d.id=a.device_id WHERE a.tenant_id<>d.tenant_id OR a.tenant_id<>r.tenant_id OR a.device_id<>r.device_id`,
		`SELECT count(*) FROM automation_rules a JOIN devices d ON d.id=a.device_id WHERE a.tenant_id<>d.tenant_id`,
		`SELECT count(*) FROM rule_actions a JOIN automation_rules r ON r.id=a.rule_id LEFT JOIN devices d ON d.id=a.target_device_id LEFT JOIN integrations i ON i.id=a.integration_id WHERE (a.target_device_id IS NOT NULL AND (d.id IS NULL OR d.tenant_id<>r.tenant_id)) OR (a.integration_id IS NOT NULL AND (i.id IS NULL OR i.tenant_id<>r.tenant_id))`,
		`SELECT count(*) FROM dashboard_widgets a JOIN dashboard_layouts l ON l.id=a.dashboard_layout_id LEFT JOIN devices d ON d.id=a.device_id WHERE a.tenant_id<>l.tenant_id OR (a.device_id IS NOT NULL AND a.tenant_id<>d.tenant_id) OR a.config->>'deviceId' IS DISTINCT FROM a.device_id::text OR jsonb_typeof(a.config)<>'object' OR a.grid_cols<=0 OR a.grid_rows<=0`,
		`SELECT count(*) FROM device_groups a JOIN device_groups p ON p.id=a.parent_id WHERE a.tenant_id<>p.tenant_id`,
		`SELECT count(*) FROM device_group_devices a JOIN device_groups g ON g.id=a.group_id JOIN devices d ON d.id=a.device_id WHERE a.tenant_id<>g.tenant_id OR a.tenant_id<>d.tenant_id`,
		`SELECT count(*) FROM device_simulators a JOIN devices d ON d.id=a.device_id WHERE a.tenant_id<>d.tenant_id`,
		`SELECT count(*) FROM widget_executions a JOIN widgets w ON w.id=a.widget_id WHERE a.tenant_id<>w.tenant_id`,
		`SELECT count(*) FROM discovered_devices WHERE expires_at<=last_seen_at OR expires_at<=now()`,
		`SELECT count(*) FROM audit_logs a LEFT JOIN users u ON u.id=a.user_id LEFT JOIN tenants t ON t.id=a.tenant_id::uuid WHERE u.id IS NULL OR t.id IS NULL OR a.username<>u.username OR (t.user_id IS NOT NULL AND t.user_id<>a.user_id) OR (t.organization_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM organization_members m WHERE m.organization_id=t.organization_id AND m.user_id=a.user_id))`,
		`SELECT count(*) FROM audit_logs a LEFT JOIN (
			SELECT id,tenant_id,'Device' AS kind FROM devices UNION ALL SELECT id,tenant_id,'Widget' FROM widgets
			UNION ALL SELECT id,tenant_id,'DataModel' FROM data_models UNION ALL SELECT id,tenant_id,'AlertRule' FROM alert_rules
			UNION ALL SELECT id,tenant_id,'DashboardLayout' FROM dashboard_layouts UNION ALL SELECT id,tenant_id,'AutomationRule' FROM automation_rules
			UNION ALL SELECT id,tenant_id,'Integration' FROM integrations UNION ALL SELECT id,tenant_id,'DeviceGroup' FROM device_groups
		) r ON r.id=a.resource_id AND r.kind=a.resource_type WHERE a.resource_id IS NOT NULL AND (r.id IS NULL OR r.tenant_id<>a.tenant_id)`,
		`SELECT count(*) FROM data_models m WHERE jsonb_typeof(schema)<>'object' OR jsonb_typeof(schema->'properties') IS DISTINCT FROM 'object' OR current_version<>(SELECT max(version_number) FROM data_model_versions v WHERE v.data_model_id=m.id) OR schema IS DISTINCT FROM (SELECT schema FROM data_model_versions v WHERE v.data_model_id=m.id AND v.version_number=m.current_version)`,
		`SELECT count(*) FROM data_model_versions v JOIN data_models m ON m.id=v.data_model_id JOIN tenants t ON t.id=m.tenant_id LEFT JOIN users u ON u.id=v.created_by WHERE u.id IS NULL OR (t.user_id IS NOT NULL AND t.user_id<>v.created_by) OR (t.organization_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM organization_members a WHERE a.organization_id=t.organization_id AND a.user_id=v.created_by))`,
	} {
		demoDatasetZero(t, f, query)
	}
	var endpoints []string
	require.NoError(t, f.db.Select(&endpoints, `SELECT url FROM hosts UNION ALL SELECT endpoint FROM integrations UNION ALL SELECT location FROM discovered_devices WHERE location IS NOT NULL`))
	for _, endpoint := range endpoints {
		demoDatasetSafeEndpoint(t, endpoint)
	}
	var discoveries []struct{ Name, Address string }
	require.NoError(t, f.db.Select(&discoveries, `SELECT name,address FROM discovered_devices`))
	for _, candidate := range discoveries {
		label := strings.ToLower(candidate.Name)
		require.True(t, strings.Contains(label, "synthetic") || strings.Contains(label, "demo"), "discovery must be clearly synthetic: %s", candidate.Name)
		demoDatasetSafeEndpoint(t, "http://"+candidate.Address)
	}
	var configs []string
	require.NoError(t, f.db.Select(&configs, `SELECT auth::text FROM devices WHERE auth IS NOT NULL UNION ALL SELECT config::text FROM alert_notifications UNION ALL SELECT notification_config::text FROM rule_actions WHERE notification_config IS NOT NULL UNION ALL SELECT config::text FROM integrations WHERE config IS NOT NULL`))
	for _, config := range configs {
		var value any
		require.NoError(t, json.Unmarshal([]byte(config), &value))
		demoDatasetCheckURLs(t, value)
	}
}

func demoDatasetSafeEndpoint(t *testing.T, endpoint string) {
	t.Helper()
	u, err := url.Parse(endpoint)
	require.NoError(t, err)
	require.Contains(t, []string{"http", "https"}, u.Scheme)
	host := strings.ToLower(u.Hostname())
	if strings.HasSuffix(host, ".invalid") {
		return
	}
	ip, err := netip.ParseAddr(host)
	require.NoError(t, err, "demo endpoint must use .invalid or TEST-NET: %s", endpoint)
	for _, cidr := range []string{"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32"} {
		if netip.MustParsePrefix(cidr).Contains(ip) {
			return
		}
	}
	t.Fatalf("demo endpoint must never address a real network: %s", endpoint)
}

func demoDatasetCheckURLs(t *testing.T, value any) {
	t.Helper()
	switch v := value.(type) {
	case map[string]any:
		for _, child := range v {
			demoDatasetCheckURLs(t, child)
		}
	case []any:
		for _, child := range v {
			demoDatasetCheckURLs(t, child)
		}
	case string:
		if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
			demoDatasetSafeEndpoint(t, v)
		}
	}
}

// No authentication result is stubbed: Login checks the actual seed bcrypt
// hashes and JWT verification reloads SQL identities/workspace membership.
type demoDatasetAuthenticator interface {
	Authenticate(context.Context, string, string) (context.Context, error)
}

func demoDatasetAuthentication(t *testing.T, f *backlogFixture) (map[string]string, demoDatasetAuthenticator) {
	t.Helper()
	users := user.NewService(user.NewRepository(user.NewConverter()), uuid.NewService())
	jwt := platformauth.NewJwtWrapper(platformauth.Config{SecretKey: "demo-test-only-secret-32-bytes-long", Issuer: "demo-dataset-integration", ExpirationHours: 4})
	login := domainauth.NewService(users, jwt)
	tokens := map[string]string{}
	for _, username := range []string{"alex", "demo-admin", "demo-operator", "demo-viewer"} {
		tx, err := f.root.persistence.Begin()
		require.NoError(t, err)
		ctx := persistence.SaveToContext(context.Background(), tx)
		token, actor, err := login.Login(ctx, username, "pass")
		if err != nil {
			_ = tx.Rollback()
		}
		require.NoError(t, err, "documented demo credentials must authenticate: %s/pass", username)
		require.Equal(t, username, actor.Username)
		require.NotEmpty(t, token)
		require.NoError(t, tx.Commit())
		claims, err := jwt.ValidateToken(token)
		require.NoError(t, err)
		require.Equal(t, username, claims.Username)
		require.Equal(t, string(actor.Role), claims.Role)
		tokens[username] = token
	}
	middleware := authmiddleware.NewMiddleware(f.root.persistence, jwt, users)
	srv := handler.New(graphql.NewExecutableSchema(graphql.Config{Resolvers: f.root, Directives: graphql.DirectiveRoot{HasRole: NewHasRoleDirective()}}))
	srv.AddTransport(transport.POST{})
	srv.AroundFields(f.root.AuditRecorder().AroundFields)
	f.handler = middleware.Handler(srv)
	return tokens, middleware
}

func demoDatasetRows(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(raw, &rows))
	return rows
}

func demoDatasetPage(t *testing.T, raw json.RawMessage) struct {
	Data       []map[string]any
	TotalCount int
	PageInfo   struct {
		EndCursor   string
		HasNextPage bool
	}
} {
	t.Helper()
	var page struct {
		Data       []map[string]any
		TotalCount int
		PageInfo   struct {
			EndCursor   string
			HasNextPage bool
		}
	}
	require.NoError(t, json.Unmarshal(raw, &page))
	return page
}

func demoDatasetBlockly(t *testing.T, workspace string) {
	t.Helper()
	var document struct {
		XMLName xml.Name
		Blocks  []struct {
			Type string `xml:"type,attr"`
		} `xml:"block"`
	}
	require.NoError(t, xml.Unmarshal([]byte(workspace), &document), "stored Blockly workspace must be valid XML")
	require.Equal(t, "xml", document.XMLName.Local)
	require.NotEmpty(t, document.Blocks, "starter workspace should contain editable blocks")
	for _, block := range document.Blocks {
		require.NotEmpty(t, block.Type)
	}
}

func TestDemoSeedGraphQLLoginRolesWorkspacesAndStoredWidgetSource(t *testing.T) {
	f := newDemoDatasetFixture(t)
	require.NoError(t, applyDemoDataset(t, f, true, false))
	tokens, middleware := demoDatasetAuthentication(t, f)
	workspaceQuery := `query{me{id username role} workspaces{id name role isPersonal} activeWorkspace{id role isPersonal}}`
	personal := f.request(t, tokens["alex"], "", workspaceQuery, nil)
	require.Empty(t, personal.Errors)
	var identity struct{ ID, Username, Role string }
	require.NoError(t, json.Unmarshal(personal.Data["me"], &identity))
	require.Equal(t, "alex", identity.Username)
	require.Equal(t, "ADMIN", identity.Role)
	var team string
	for _, candidate := range demoDatasetRows(t, personal.Data["workspaces"]) {
		if candidate["isPersonal"] == false && candidate["role"] == "ADMIN" {
			team = candidate["id"].(string)
			break
		}
	}
	require.NotEmpty(t, team, "discover the shared demo workspace through the API, not fixed UUIDs")
	overview := `query{
		devices{id tenantId name status tags host{url} auth{credentialForDevice{__typename}} dataModel{id schema currentVersion}}
		widgets{id tenantId name status code workspace deviceIds schedule}
		dataModels{id name schema currentVersion deviceCount}
		deviceTags
		deviceGroups{id parentId deviceIds}
		dashboardLayouts{id tenantId isDefault widgets{id widgetType config device{ id tenantId }}}
		defaultDashboardLayout{id}
		alertRules(first:100){data{id enabled device{id tenantId} conditions{groupId conditions{metricName operator threshold}} notifications{type config}} totalCount}
		alertEvents(first:100){data{id status triggeredValues} totalCount}
		automationRules(first:100){data{id enabled device{id tenantId} conditions{groupId conditions{metricName operator threshold}} actions{type targetDeviceId integrationId notificationConfig delaySeconds}} totalCount}
		integrations{id type endpoint enabled hasAuthToken config}
		deviceSimulators{id deviceId pattern state}
		discoveredDevices{id name address location}
		organizations{id ownerUserId members{userId username role}}
		users{id username role}
	}`
	var personalWidgets []map[string]any
	for _, scope := range []string{"", team} {
		read := f.request(t, tokens["alex"], scope, overview, nil)
		require.Empty(t, read.Errors, "all seeded domains must deserialize and resolve in scope %q", scope)
		tenantID := scope
		if tenantID == "" {
			tenantID = identity.ID
		}
		for _, field := range []string{"devices", "widgets", "dataModels", "deviceGroups", "dashboardLayouts", "integrations", "deviceSimulators", "discoveredDevices"} {
			rows := demoDatasetRows(t, read.Data[field])
			require.NotEmpty(t, rows, "demo workspace %s lacks API examples for %s", tenantID, field)
			for _, row := range rows {
				if stored, exists := row["tenantId"]; exists {
					require.Equal(t, tenantID, stored, "API must respect selected tenant for %s", field)
				}
			}
		}
		for _, field := range []string{"alertRules", "alertEvents", "automationRules"} {
			require.Positive(t, demoDatasetPage(t, read.Data[field]).TotalCount, field)
		}
		require.NotEqual(t, "null", string(read.Data["defaultDashboardLayout"]), "each main workspace needs a selected dashboard")
		var tags []string
		require.NoError(t, json.Unmarshal(read.Data["deviceTags"], &tags))
		require.NotEmpty(t, tags)
		for _, row := range demoDatasetRows(t, read.Data["widgets"]) {
			require.NotEmpty(t, row["code"], "code must come from PostgreSQL even when Kubernetes is unavailable")
			for _, networkSource := range []string{"axios", "fetch(", "http://", "https://", "setInterval("} {
				require.NotContains(t, row["code"], networkSource, "starter code must have no external side effects")
			}
			require.Equal(t, "INACTIVE", row["status"])
			demoDatasetBlockly(t, row["workspace"].(string))
			one := f.request(t, tokens["alex"], scope, `query($id:ID!){widget(id:$id){id code workspace}}`, map[string]any{"id": row["id"]})
			require.Empty(t, one.Errors)
			var stored map[string]any
			require.NoError(t, json.Unmarshal(one.Data["widget"], &stored))
			require.Equal(t, row["code"], stored["code"])
			require.Equal(t, row["workspace"], stored["workspace"])
		}
		for _, row := range demoDatasetRows(t, read.Data["dataModels"]) {
			versions := f.request(t, tokens["alex"], scope, `query($id:ID!){dataModelVersions(dataModelId:$id){id versionNumber schema createdBy}}`, map[string]any{"id": row["id"]})
			require.Empty(t, versions.Errors)
			require.NotEmpty(t, demoDatasetRows(t, versions.Data["dataModelVersions"]))
		}
		// Compare live GraphQL telemetry to real SQL aggregates; querying does
		// not record metrics or invoke alert/rule evaluators.
		var metricDevice, metricName string
		require.NoError(t, f.db.QueryRow(`SELECT device_id,metric_name FROM device_metrics WHERE tenant_id=$1 ORDER BY device_id,metric_name LIMIT 1`, tenantID).Scan(&metricDevice, &metricName))
		metrics := f.request(t, tokens["alex"], scope, `query($id:ID!,$metric:String!){
			deviceMetrics(deviceId:$id,filter:{metricName:$metric,limit:5}){id deviceId metricName metricValue recordedAt}
			deviceMetricsSeries(deviceId:$id,metricNames:[$metric],filter:{limit:5}){metricName dataPoints{id metricValue}}
			deviceAggregatedMetrics(deviceId:$id,aggregation:AVERAGE,filter:{metricName:$metric}){metricName value count min max}
		}`, map[string]any{"id": metricDevice, "metric": metricName})
		require.Empty(t, metrics.Errors)
		require.Len(t, demoDatasetRows(t, metrics.Data["deviceMetrics"]), 5)
		require.Len(t, demoDatasetRows(t, metrics.Data["deviceMetricsSeries"]), 1)
		var aggregate struct {
			MetricName      string
			Value, Min, Max float64
			Count           int
		}
		require.NoError(t, json.Unmarshal(metrics.Data["deviceAggregatedMetrics"], &aggregate))
		var average, minimum, maximum float64
		var samples int
		require.NoError(t, f.db.QueryRow(`SELECT avg(metric_value),min(metric_value),max(metric_value),count(*) FROM device_metrics WHERE device_id=$1 AND tenant_id=$2 AND metric_name=$3`, metricDevice, tenantID, metricName).Scan(&average, &minimum, &maximum, &samples))
		require.Equal(t, metricName, aggregate.MetricName)
		require.Equal(t, samples, aggregate.Count)
		require.InDelta(t, average, aggregate.Value, 0.0001)
		require.Equal(t, minimum, aggregate.Min)
		require.Equal(t, maximum, aggregate.Max)
		var historyWidget string
		require.NoError(t, f.db.Get(&historyWidget, `SELECT widget_id FROM widget_executions WHERE tenant_id=$1 GROUP BY widget_id ORDER BY count(*) DESC LIMIT 1`, tenantID))
		history := f.request(t, tokens["alex"], scope, `query($id:ID!){widgetExecutions(widgetId:$id,first:5){data{id widgetId status trigger finishedAt message} totalCount pageInfo{endCursor hasNextPage}}}`, map[string]any{"id": historyWidget})
		require.Empty(t, history.Errors)
		runs := demoDatasetPage(t, history.Data["widgetExecutions"])
		require.Len(t, runs.Data, 5)
		require.True(t, runs.PageInfo.HasNextPage)
		for _, run := range runs.Data {
			require.Contains(t, []string{"FAILED", "SUPERSEDED"}, run["status"])
			require.Equal(t, historyWidget, run["widgetId"])
			require.NotNil(t, run["finishedAt"])
		}
		logs := f.request(t, tokens["alex"], scope, `query($widget:ID!,$run:ID!){widgetExecutionLogs(widgetId:$widget,executionId:$run,tailLines:10)}`, map[string]any{"widget": historyWidget, "run": runs.Data[0]["id"]})
		require.Empty(t, logs.Errors)
		require.Contains(t, strings.ToLower(string(logs.Data["widgetExecutionLogs"])), "synthetic")
		if scope == "" {
			personalWidgets = demoDatasetRows(t, read.Data["widgets"])
		}
	}
	// Small pages prove cursor pagination is populated, not merely table counts.
	pageQuery := `query($after:PageCursor){auditLogs(first:5,after:$after){data{id} totalCount pageInfo{endCursor hasNextPage}}}`
	first := f.request(t, tokens["alex"], "", pageQuery, nil)
	require.Empty(t, first.Errors)
	page := demoDatasetPage(t, first.Data["auditLogs"])
	require.Len(t, page.Data, 5)
	require.True(t, page.PageInfo.HasNextPage)
	second := f.request(t, tokens["alex"], "", pageQuery, map[string]any{"after": page.PageInfo.EndCursor})
	require.Empty(t, second.Errors)
	next := demoDatasetPage(t, second.Data["auditLogs"])
	require.Len(t, next.Data, 5)
	require.Equal(t, page.TotalCount, next.TotalCount)
	seen := map[any]bool{}
	for _, row := range page.Data {
		seen[row["id"]] = true
	}
	for _, row := range next.Data {
		require.False(t, seen[row["id"]], "audit cursor must not repeat records")
	}
	var teamDevice string
	require.NoError(t, f.db.Get(&teamDevice, `SELECT id FROM devices WHERE tenant_id=$1 ORDER BY id LIMIT 1`, team))
	for _, tc := range []struct {
		username, membership string
		globalAdmin          bool
	}{
		{"demo-operator", "OPERATOR", false},
		{"demo-admin", "VIEWER", true},
		{"demo-viewer", "OPERATOR", false},
	} {
		username := tc.username
		read := f.request(t, tokens[username], "", workspaceQuery, nil)
		require.Empty(t, read.Errors)
		var membership string
		for _, candidate := range demoDatasetRows(t, read.Data["workspaces"]) {
			if candidate["id"] == team {
				membership = candidate["role"].(string)
			}
		}
		require.Equal(t, tc.membership, membership)
		resource := f.request(t, tokens[username], team, `query{devices{id tenantId auth{credentialForDevice{__typename}}} deviceGroups{id} deviceSimulators{id state} integrations{id enabled}}`, nil)
		require.Empty(t, resource.Errors)
		for _, row := range demoDatasetRows(t, resource.Data["devices"]) {
			require.Equal(t, team, row["tenantId"])
			if membership == "VIEWER" {
				require.Nil(t, row["auth"], "VIEWER must not read demo credentials")
			}
		}
		write := f.request(t, tokens[username], team, `mutation($id:ID!){updateDevice(id:$id,input:{name:"Operator-edited demonstration"}){id name}}`, map[string]any{"id": teamDevice})
		if membership == "VIEWER" {
			require.NotEmpty(t, write.Errors)
		} else {
			require.Empty(t, write.Errors, "operator write is SQL-only; never send a device command")
		}
		global := f.request(t, tokens[username], team, `query{users{id}}`, nil)
		if tc.globalAdmin {
			require.Empty(t, global.Errors, "team VIEWER must not erase the separate global ADMIN role")
		} else {
			require.NotEmpty(t, global.Errors, "team OPERATOR must not inherit global administration")
		}
		audit := f.request(t, tokens[username], team, `query{auditLogs{totalCount}}`, nil)
		require.NotEmpty(t, audit.Errors, "team %s must not inherit workspace ADMIN", membership)
		isolated := f.request(t, tokens[username], "", `query($id:ID!){device(id:$id){id}}`, map[string]any{"id": teamDevice})
		require.NotEmpty(t, isolated.Errors, "shared devices must not leak into a personal workspace")
	}
	// The globally VIEWER account is an OPERATOR in Smart Building but remains
	// VIEWER in its personal workspace and in the separate Review team.
	viewer := f.request(t, tokens["demo-viewer"], "", workspaceQuery, nil)
	require.Empty(t, viewer.Errors)
	var review string
	for _, candidate := range demoDatasetRows(t, viewer.Data["workspaces"]) {
		if candidate["isPersonal"] == false && candidate["role"] == "VIEWER" {
			review = candidate["id"].(string)
		}
	}
	require.NotEmpty(t, review)
	readOnly := f.request(t, tokens["demo-viewer"], review, `query{devices{id tenantId auth{credentialForDevice{__typename}}}}`, nil)
	require.Empty(t, readOnly.Errors)
	readOnlyDevices := demoDatasetRows(t, readOnly.Data["devices"])
	require.NotEmpty(t, readOnlyDevices)
	for _, row := range readOnlyDevices {
		require.Equal(t, review, row["tenantId"])
		require.Nil(t, row["auth"])
	}
	denied := f.request(t, tokens["demo-viewer"], review, `mutation($id:ID!){updateDevice(id:$id,input:{name:"Forbidden viewer rename"}){id}}`, map[string]any{"id": readOnlyDevices[0]["id"]})
	require.NotEmpty(t, denied.Errors)
	denied = f.request(t, tokens["demo-viewer"], "", `mutation{createDeviceGroup(input:{name:"Forbidden viewer group"}){id}}`, nil)
	require.NotEmpty(t, denied.Errors)
	// The GraphQL clone mutation currently queues an execution even for INACTIVE
	// copies. Exercise the real SQL service clone instead, without triggering a
	// worker/Kubernetes write, then open the clone through the authenticated API.
	original := personalWidgets[0]
	ctx, err := middleware.Authenticate(context.Background(), "Bearer "+tokens["alex"], "")
	require.NoError(t, err)
	tx, err := f.root.persistence.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	widgets := widget.NewService(widget.NewRepository(widget.NewConverter()), uuid.NewService())
	clone, err := widgets.Clone(persistence.SaveToContext(ctx, tx), original["id"].(string))
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	opened := f.request(t, tokens["alex"], "", `query($id:ID!){widget(id:$id){id status code workspace deviceIds}}`, map[string]any{"id": clone})
	require.Empty(t, opened.Errors)
	var copied map[string]any
	require.NoError(t, json.Unmarshal(opened.Data["widget"], &copied))
	require.Equal(t, original["code"], copied["code"])
	require.Equal(t, original["workspace"], copied["workspace"])
	require.Equal(t, "INACTIVE", copied["status"])
	require.ElementsMatch(t, original["deviceIds"], copied["deviceIds"])
	demoDatasetZero(t, f, `SELECT count(*) FROM widget_executions WHERE widget_id=$1`, clone)
	demoDatasetZero(t, f, `SELECT count(*) FROM widget_executions WHERE status IN ('QUEUED','BUILDING','DEPLOYING','READY')`)
}
