package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/auth"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/certmanager"
	"github.com/alextargov/iot-proj/components/orchestrator/pkg/persistence"
	"github.com/vrischmann/envconfig"
)

func secureConfig() config {
	return config{Production: true, Config: auth.Config{SecretKey: strings.Repeat("s", 32), Issuer: "orchestrator", ExpirationHours: 4},
		Database: persistence.DatabaseConfig{Password: "synthetic-production-secret", SSLMode: "require"},
		DeviceCA: certmanager.Config{CACertFile: "/secrets/ca.crt", CAKeyFile: "/secrets/ca.key"}}
}

func TestProductionConfigurationFailsClosed(t *testing.T) {
	if err := validateConfig(secureConfig()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*config)
	}{
		{"weak JWT key", func(c *config) { c.Config.SecretKey = "veryBigSecret" }},
		{"missing issuer", func(c *config) { c.Config.Issuer = "" }},
		{"unsigned JWT", func(c *config) { c.AllowJWTSigningNone = true }},
		{"default DB password", func(c *config) { c.Database.Password = "password" }},
		{"unencrypted DB", func(c *config) { c.Database.SSLMode = "disable" }},
		{"missing persistent CA", func(c *config) { c.DeviceCA.CAKeyFile = "" }},
		{"wildcard origin", func(c *config) { c.AllowedOrigins = []string{"https://*.example.test"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := secureConfig()
			tc.change(&c)
			if validateConfig(c) == nil {
				t.Fatal("insecure production configuration accepted")
			}
		})
	}
}

func TestProductionEnvironmentUsesSecretBackedVariableNames(t *testing.T) {
	for name, value := range map[string]string{"APP_PRODUCTION": "true", "APP_AUTH_SECRET": strings.Repeat("s", 32), "APP_AUTH_ISS": "orchestrator", "APP_AUTH_EXP": "4", "APP_ALLOW_JWT_SIGNING_NONE": "false", "APP_DB_PASSWORD": "synthetic-production-secret", "APP_DB_SSL": "require", "APP_DEVICE_CA_CERT": "/secrets/ca.crt", "APP_DEVICE_CA_KEY": "/secrets/ca.key", "APP_ALLOWED_ORIGINS": ""} {
		t.Setenv(name, value)
	}
	var cfg config
	if err := envconfig.InitWithPrefix(&cfg, envPrefix); err != nil {
		t.Fatal(err)
	}
	if !cfg.Production || cfg.Config.SecretKey != strings.Repeat("s", 32) || cfg.DeviceCA.CAKeyFile != "/secrets/ca.key" {
		t.Fatal("chart environment contract was not loaded")
	}
	if err := validateConfig(cfg); err != nil {
		t.Fatal(err)
	}
}

type readinessDB struct {
	err      error
	deadline time.Time
}

func (d *readinessDB) PingContext(ctx context.Context) error {
	d.deadline, _ = ctx.Deadline()
	return d.err
}

func TestReadinessChecksDatabaseWithoutFailingLiveness(t *testing.T) {
	for _, healthy := range []bool{true, false} {
		db := &readinessDB{}
		if !healthy {
			db.err = errors.New("database unavailable")
		}
		w := httptest.NewRecorder()
		readinessHandler(db).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		want := http.StatusOK
		if !healthy {
			want = http.StatusServiceUnavailable
		}
		if w.Code != want || db.deadline.IsZero() || time.Until(db.deadline) > 2*time.Second {
			t.Fatal("incorrect/boundless readiness response")
		}
		live := httptest.NewRecorder()
		livenessHandler(live, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if live.Code != http.StatusOK {
			t.Fatal("database outage must not restart the process")
		}
	}
}
