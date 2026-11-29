package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func validateConfig(cfg config) error {
	for _, origin := range cfg.AllowedOrigins {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.Contains(origin, "*") {
			return fmt.Errorf("APP_ALLOWED_ORIGINS must contain explicit HTTP(S) origins without paths or wildcards")
		}
	}
	if !cfg.Production {
		return nil
	}
	if len(cfg.Config.SecretKey) < 32 || strings.TrimSpace(cfg.Config.SecretKey) == "" || strings.TrimSpace(cfg.Config.Issuer) == "" || cfg.Config.ExpirationHours <= 0 || cfg.Config.ExpirationHours > int64((time.Duration(1<<63-1))/time.Hour) {
		return fmt.Errorf("production authentication requires a JWT secret of at least 32 bytes, an issuer and positive expiration")
	}
	if cfg.AllowJWTSigningNone {
		return fmt.Errorf("production must disable unsigned JWT signing")
	}
	password := strings.TrimSpace(cfg.Database.Password)
	if password == "" || password == "password" || password == "postgres" {
		return fmt.Errorf("production requires a non-default database password from a secret")
	}
	switch cfg.Database.SSLMode {
	case "require", "verify-ca", "verify-full":
	default:
		return fmt.Errorf("production database SSL mode must be require, verify-ca or verify-full")
	}
	if cfg.DeviceCA.CACertFile == "" || cfg.DeviceCA.CAKeyFile == "" {
		return fmt.Errorf("production requires persistent device CA certificate and key files from a secret")
	}
	return nil
}

func websocketOriginHosts(origins []string) []string {
	hosts := make([]string, 0, len(origins))
	for _, origin := range origins {
		if u, err := url.Parse(origin); err == nil && u.Host != "" {
			hosts = append(hosts, u.Host)
		}
	}
	return hosts
}

type databasePinger interface{ PingContext(context.Context) error }

// Database outages must stop routing requests, not restart a healthy process.
func readinessHandler(db databasePinger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "application/json")
		ready := db.PingContext(ctx) == nil
		if !ready {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": ready})
	})
}

func livenessHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}
