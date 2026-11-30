package main

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func localSeedFixture(t *testing.T) (string, string, []string) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq required for migrator URL encoding")
	}
	dir := filepath.Join(t.TempDir(), "working directory with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"pg_isready": "#!/bin/sh\ntouch \"$CAPTURE/database-command\"\n",
		"migrate": `#!/bin/sh
printf '%s\n' "$@" > "$CAPTURE/migrate-args"
printf '%s\n' "$APP_PRODUCTION" "$RUN_SEEDS" > "$CAPTURE/mode"
if [ "${FAIL_STEP:-}" = migrate ]; then exit 42; fi
`,
		"psql": `#!/bin/sh
printf '%s\n' "$@" > "$CAPTURE/psql-args"
printf '%s\n' "$PGOPTIONS" > "$CAPTURE/seed-options"
if [ "${FAIL_STEP:-}" = seed ]; then exit 42; fi
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "scripts", "seed-local.sh"))
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "CAPTURE="+dir,
		"APP_PRODUCTION=false", "DB_HOST=", "DB_PORT=", "DB_USER=", "DB_NAME=", "DB_SSL=", "DB_PASSWORD=synthetic secret '@/#%", "FAIL_STEP=")
	return script, dir, env
}

func runLocalSeed(t *testing.T, script, dir string, env []string, input string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", append([]string{script}, args...)...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestLocalSeedScriptUsesExplicitDevelopmentModeAndCurrentCheckout(t *testing.T) {
	for _, args := range [][]string{{"--yes"}, {"--yes", "--host", "127.0.0.1", "--port", "5544", "--user", "fixture user", "--database", "fixture database"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			script, dir, env := localSeedFixture(t)
			out, err := runLocalSeed(t, script, dir, env, "", args...)
			if err != nil {
				t.Fatalf("local seed failed: %v\n%s", err, out)
			}
			if strings.Contains(out, "synthetic secret") || strings.Contains(out, "postgres://") {
				t.Fatal("seeding exposed database credentials")
			}
			mode, err := os.ReadFile(filepath.Join(dir, "mode"))
			if err != nil || string(mode) != "false\ntrue\n" {
				t.Fatal("wrapper did not explicitly enable development seeding")
			}
			data, err := os.ReadFile(filepath.Join(dir, "migrate-args"))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			connection, err := url.Parse(lines[1])
			if err != nil {
				t.Fatal(err)
			}
			wantHost, wantDB := "localhost:5432", "/postgres"
			if len(args) > 1 {
				wantHost, wantDB = "127.0.0.1:5544", "/fixture database"
			}
			password, _ := connection.User.Password()
			if connection.Host != wantHost || connection.Path != wantDB || password != "synthetic secret '@/#%" {
				t.Fatal("target overrides/password did not reach the existing migrator intact")
			}
			root := filepath.Dir(filepath.Dir(script))
			migrationPath, err := filepath.Abs(lines[3])
			if err != nil || migrationPath != filepath.Join(root, "components", "database", "migrations") {
				t.Fatal("migration path depends on the caller's working directory")
			}
			seed, err := os.ReadFile(filepath.Join(dir, "psql-args"))
			if err != nil || !strings.Contains(string(seed), "ON_ERROR_STOP=1") || !strings.Contains(string(seed), "/seeds/seed.sql") {
				t.Fatal("wrapper did not run the current guarded seed")
			}
			options, err := os.ReadFile(filepath.Join(dir, "seed-options"))
			if err != nil || !strings.Contains(string(options), "iot.allow_demo_seed=on") || !strings.Contains(string(options), "iot.production=off") {
				t.Fatal("development SQL seed guards were not enabled")
			}
		})
	}
}

func TestLocalSeedScriptRequiresConsentAndRejectsUnsafeTargets(t *testing.T) {
	for _, scenario := range []struct {
		name, input string
		env         []string
		args        []string
	}{
		{name: "declined", input: "no\n"},
		{name: "confirmation EOF"},
		{name: "production", env: []string{"APP_PRODUCTION=true"}, args: []string{"--yes"}},
		{name: "invalid production flag", env: []string{"APP_PRODUCTION=TRUE"}, args: []string{"--yes"}},
		{name: "remote target", args: []string{"--yes", "--host", "database.example.test"}},
		{name: "missing password", env: []string{"DB_PASSWORD="}, args: []string{"--yes"}},
		{name: "invalid port", args: []string{"--yes", "--port", "65536"}},
		{name: "zero port", args: []string{"--yes", "--port", "0"}},
		{name: "missing value", args: []string{"--database"}},
		{name: "password argument", args: []string{"--password", "must-not-be-logged"}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			script, dir, env := localSeedFixture(t)
			out, err := runLocalSeed(t, script, dir, append(env, scenario.env...), scenario.input, scenario.args...)
			if err == nil {
				t.Fatalf("unsafe/unconfirmed seeding was accepted:\n%s", out)
			}
			if strings.Contains(out, "must-not-be-logged") || strings.Contains(out, "synthetic secret") {
				t.Fatal("wrapper exposed a credential")
			}
			if _, err := os.Stat(filepath.Join(dir, "database-command")); !os.IsNotExist(err) {
				t.Fatal("wrapper contacted the database before validation/consent")
			}
		})
	}
}

func TestLocalSeedScriptAcceptsConfirmationAndPropagatesFailures(t *testing.T) {
	t.Run("confirmation", func(t *testing.T) {
		script, dir, env := localSeedFixture(t)
		out, err := runLocalSeed(t, script, dir, env, "yes\n")
		if err != nil || !strings.Contains(out, "Development showcase loaded") {
			t.Fatalf("confirmed seed failed: %v\n%s", err, out)
		}
	})
	for _, step := range []string{"migrate", "seed"} {
		t.Run(step, func(t *testing.T) {
			script, dir, env := localSeedFixture(t)
			out, err := runLocalSeed(t, script, dir, append(env, "FAIL_STEP="+step), "", "--yes")
			if err == nil || strings.Contains(out, "Development showcase loaded") {
				t.Fatalf("wrapper swallowed %s failure: %v\n%s", step, err, out)
			}
			if step == "migrate" {
				if _, err := os.Stat(filepath.Join(dir, "psql-args")); !os.IsNotExist(err) {
					t.Fatal("seed ran after a failed migration")
				}
			}
		})
	}
}

func TestLocalSeedScriptHelpAndTracingDoNotExposeCredentials(t *testing.T) {
	t.Run("help", func(t *testing.T) {
		script, dir, env := localSeedFixture(t)
		out, err := runLocalSeed(t, script, dir, append(env, "APP_PRODUCTION=true"), "", "--help")
		if err != nil || !strings.Contains(out, "Usage:") {
			t.Fatalf("help failed: %v\n%s", err, out)
		}
		if _, err := os.Stat(filepath.Join(dir, "database-command")); !os.IsNotExist(err) {
			t.Fatal("help contacted the database")
		}
	})
	t.Run("tracing", func(t *testing.T) {
		script, dir, env := localSeedFixture(t)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "bash", "-x", script, "--yes")
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("traced seed failed: %v\n%s", err, out)
		}
		if strings.Contains(string(out), "synthetic secret") || strings.Contains(string(out), "postgres://") {
			t.Fatal("bash -x exposed database credentials")
		}
	})
}
