package main

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigratorUsesSecretEnvironmentWithoutLoggingCredentials(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq required for migrator URL encoding")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"pg_isready": "#!/bin/sh\nexit 0\n",
		"migrate":    "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CAPTURE/migrate-args\"\n",
		"psql":       "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CAPTURE/psql-args\"\nprintf '%s\\n' \"$PGSSLMODE\" > \"$CAPTURE/ssl\"\nprintf '%s\\n' \"$PGOPTIONS\" > \"$CAPTURE/seed-options\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "..", "database", "migrate.sh"))
	if err != nil {
		t.Fatal(err)
	}
	password := `synthetic secret '@/#%\`
	cmd := exec.Command("bash", script)
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "CAPTURE="+dir, "DB_HOST=database.example.test", "DB_USER=synthetic user", "DB_PASSWORD="+password, "DB_NAME=database name", "DB_SSL=verify-full", "DB_SSL_ROOT_CERT=/secrets/db ca.crt", "RUN_SEEDS=true", "APP_PRODUCTION=false")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("isolated migrator failed: %v\n%s", err, out)
	}
	if strings.Contains(string(out), password) || strings.Contains(string(out), "postgres://") {
		t.Fatal("migration logs exposed connection credentials")
	}
	args, err := os.ReadFile(filepath.Join(dir, "migrate-args"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(args)), "\n")
	if len(lines) < 2 || lines[0] != "-database" {
		t.Fatal("migrator did not receive connection URL")
	}
	u, err := url.Parse(lines[1])
	if err != nil {
		t.Fatal(err)
	}
	decoded, _ := u.User.Password()
	if decoded != password || u.User.Username() != "synthetic user" || u.Query().Get("sslmode") != "verify-full" || u.Query().Get("sslrootcert") != "/secrets/db ca.crt" {
		t.Fatal("secret/SSL parameters were not preserved")
	}
	psql, err := os.ReadFile(filepath.Join(dir, "psql-args"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(psql), "postgres://") || !strings.Contains(string(psql), "ON_ERROR_STOP=1") {
		t.Fatal("seed command must use secret environment and fail on SQL errors")
	}
	seedOptions, err := os.ReadFile(filepath.Join(dir, "seed-options"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(seedOptions), "iot.allow_demo_seed=on") || !strings.Contains(string(seedOptions), "iot.production=off") {
		t.Fatal("explicit development SQL seed guard was not enabled")
	}
	if err := os.Remove(filepath.Join(dir, "psql-args")); err != nil {
		t.Fatal(err)
	}
	production := exec.Command("bash", script)
	production.Env = append(cmd.Env, "APP_PRODUCTION=true", "RUN_SEEDS=false")
	if out, err := production.CombinedOutput(); err != nil {
		t.Fatalf("isolated production migration failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "psql-args")); !os.IsNotExist(err) {
		t.Fatal("production migration ran demo seed SQL")
	}
	insecure := exec.Command("bash", script)
	insecure.Env = append(cmd.Env, "APP_PRODUCTION=true", "RUN_SEEDS=true")
	if _, err := insecure.CombinedOutput(); err == nil {
		t.Fatal("production seed opt-in was not rejected")
	}
}
