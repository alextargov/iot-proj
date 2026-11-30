package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// All cluster-facing commands are mocked; these tests never contact Docker or Kubernetes.
func installerFixture(t *testing.T) (string, string, []string) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq required to validate installer status handling")
	}
	dir := filepath.Join(t.TempDir(), "working directory with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	stubs := map[string]string{
		"cancel-step": `cancel_step() {
  local stage="$1"
  if [[ "${CANCEL_STAGE:-}" != "$stage" ]]; then return 0; fi
  # Synchronize with a blocked command, not a sleep or a timing assumption.
  mkfifo "$CAPTURE/cancel-block"
  exec 9<> "$CAPTURE/cancel-block"
  printf '%s\n' "$$" > "$CAPTURE/cancel-child-pid"
  trap 'printf "child-stopped %s\n" "$stage" >> "$CAPTURE/commands"; exit 0' TERM
  kill -s "$CANCEL_SIGNAL" "$(cat "$CAPTURE/installer-pid")"
  read -r ignored <&9
  echo 'blocked installation child unexpectedly resumed' >&2
  exit 99
}
`,
		"helm": `#!/usr/bin/env bash
set -eu
source "$CAPTURE/cancel-step"
if [[ "$*" == "upgrade --help" ]]; then
  if [[ "${HELM_MAJOR:-4}" == 4 ]]; then echo --rollback-on-failure; else echo --atomic; fi
  exit 0
fi
printf 'helm %s\n' "$*" >> "$CAPTURE/commands"
if [[ "$1" == upgrade ]]; then
  args=("$@")
  release="${args[${#args[@]}-2]}"
  printf '%s\n' "$@" > "$CAPTURE/$release-args"
  if [[ "$release" == iot && ! -s "$CAPTURE/auth-secret" && "${EXISTING_AUTH_SECRET:-}" != valid ]]; then
    echo 'Error: secret "iot-auth" not found' >&2
    exit 1
  fi
  shift
  while [[ $# -gt 0 ]]; do
    if [[ "$1" == -f ]]; then
      if [[ ! -f "$2" ]]; then echo "missing values file: $2" >&2; exit 1; fi
      shift
    fi
    shift
  done
  cancel_step "$release"
  if [[ "${FAIL_STEP:-}" == "$release" ]]; then exit 42; fi
  touch "$CAPTURE/$release-installed"
elif [[ "$1" == status ]]; then
  if [[ "${FAIL_STEP:-}" == "$2-status" ]]; then exit 42; fi
  [[ -f "$CAPTURE/$2-installed" ]]
  if [[ "${FAIL_STEP:-}" == "$2-json" ]]; then echo invalid; else
    status="${RELEASE_STATUS:-deployed}"
    if [[ "${FAIL_STEP:-}" == "$2-status-value" ]]; then status=failed; fi
    printf '{"info":{"status":"%s"}}\n' "$status"
  fi
else
  exit 1
fi
`,
		"kubectl": `#!/usr/bin/env bash
set -eu
source "$CAPTURE/cancel-step"
printf 'kubectl %s\n' "$*" >> "$CAPTURE/commands"
if [[ "$1" == config && "$2" == current-context ]]; then
  echo "${KUBE_CONTEXT:-k3d-iot}"
elif [[ "$1" == get && "$2" == secret ]]; then
  if [[ "${FAIL_STEP:-}" == auth-read ]]; then exit 42; fi
  if [[ "${EXISTING_AUTH_SECRET:-}" == valid || -s "$CAPTURE/auth-secret" ]]; then
    echo 'iot-auth:present'
  elif [[ "${EXISTING_AUTH_SECRET:-}" == missing-key ]]; then
    echo 'iot-auth:'
  fi
elif [[ "$1" == create && "$2" == secret ]]; then
  [[ "$3" == generic && "$4" == iot-auth ]]
  for arg in "$@"; do
    if [[ "$arg" == --from-file=jwt-secret=* ]]; then
      file="${arg#--from-file=jwt-secret=}"
    fi
  done
  [[ -s "$file" ]]
  if [[ "$(uname)" == Darwin ]]; then mode="$(stat -f '%Lp' "$file")"; else mode="$(stat -c '%a' "$file")"; fi
  [[ "$mode" == 600 ]]
  printf '%s\n' "$file" > "$CAPTURE/auth-temp-path"
  cancel_step auth
  if [[ "${FAIL_STEP:-}" == auth-create ]]; then exit 42; fi
  cp "$file" "$CAPTURE/auth-secret"
elif [[ "$1" == create ]]; then
  cancel_step namespace
  if [[ "${FAIL_STEP:-}" == namespace ]]; then exit 42; fi
  echo 'kind: Namespace'
elif [[ "$1" == apply ]]; then
  cat > /dev/null
fi
`,
		"k3d": `#!/usr/bin/env bash
set -eu
source "$CAPTURE/cancel-step"
printf 'k3d %s\n' "$*" >> "$CAPTURE/commands"
if [[ "$*" == "cluster list -o json" ]]; then
  if [[ "${FAIL_STEP:-}" == cluster-list ]]; then exit 42; fi
  if [[ "${EXISTING_CLUSTER:-false}" == true ]]; then echo '[{"name":"iot"}]'; else echo '[]'; fi
elif [[ "$*" == cluster\ create* ]]; then
  cancel_step cluster
  if [[ "${FAIL_STEP:-}" == cluster ]]; then exit 42; fi
elif [[ "$*" == "cluster delete iot" && "${FAIL_DELETE:-false}" == true ]]; then
  exit 42
fi
`,
		"istioctl": "#!/usr/bin/env bash\nsource \"$CAPTURE/cancel-step\"\nprintf 'istioctl %s\\n' \"$*\" >> \"$CAPTURE/commands\"\ncancel_step istio\nif [ \"${FAIL_STEP:-}\" = istio ]; then exit 42; fi\n",
		"yq":       "#!/bin/sh\necho 'installer must not depend on yq' >&2\nexit 99\n",
		"openssl":  "#!/bin/sh\nprintf 'openssl %s\\n' \"$*\" >> \"$CAPTURE/commands\"\nif [ \"${FAIL_STEP:-}\" = auth-random ]; then exit 42; fi\nprintf '%064d\\n' 1\n",
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "CAPTURE="+dir,
		"HELM_MAJOR=4", "FAIL_STEP=", "EXISTING_CLUSTER=false", "RELEASE_STATUS=deployed",
		"EXISTING_AUTH_SECRET=", "KUBE_CONTEXT=k3d-iot", "TMPDIR="+dir,
		"CANCEL_STAGE=", "CANCEL_SIGNAL=INT", "FAIL_DELETE=false")
	return root, dir, env
}

func runInstaller(t *testing.T, root, dir string, env []string, script string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// exec keeps the recorded PID stable so nested Helm mocks can signal the
	// main installer rather than merely signalling the database script's shell.
	cmd := exec.CommandContext(ctx, "bash", append([]string{"-c", `printf '%s\n' "$$" > "$CAPTURE/installer-pid"; exec bash "$@"`, "installer-test-driver", filepath.Join(root, "scripts", script)}, args...)...)
	cmd.Dir, cmd.Env = dir, env
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		// A broken cancellation handler must not leave a blocked mock orphaned.
		if data, err := os.ReadFile(filepath.Join(dir, "cancel-child-pid")); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGTERM)
			}
		}
		t.Fatalf("installer timed out: %s", out)
	}
	return string(out), err
}

func capturedInstallArgs(t *testing.T, dir, release string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, release+"-args"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInstallerKeepsReleaseValuesSeparateAndSupportsHelmVersions(t *testing.T) {
	for _, version := range []string{"3", "4"} {
		t.Run("helm"+version, func(t *testing.T) {
			root, dir, env := installerFixture(t)
			env = append(env, "HELM_MAJOR="+version)
			sentinel := filepath.Join(dir, "mergedOverrides.yaml")
			if err := os.WriteFile(sentinel, []byte("user-owned sentinel\n"), 0600); err != nil {
				t.Fatal(err)
			}
			out, err := runInstaller(t, root, dir, env, "install.sh")
			if err != nil || strings.Contains(out, "missing values file") || !strings.Contains(out, "Installation finished successfully") {
				t.Fatalf("installation did not succeed: %v\n%s", err, out)
			}
			commands, err := os.ReadFile(filepath.Join(dir, "commands"))
			if err != nil || strings.Contains(string(commands), "k3d cluster delete") {
				t.Fatal("successful installation must keep its cluster")
			}
			flag := "--atomic"
			if version == "4" {
				flag = "--rollback-on-failure"
			}
			for _, release := range []string{"database", "iot"} {
				args := capturedInstallArgs(t, dir, release)
				chart := "database"
				if release == "iot" {
					chart = "components"
				}
				for _, required := range []string{flag + "\n", "--wait\n", "--wait-for-jobs\n", "/charts/" + chart + "/values.yaml\n"} {
					if !strings.Contains(args, required) {
						t.Fatalf("%s lost required argument %q:\n%s", release, required, args)
					}
				}
				if strings.Contains(args, "mergedOverrides") {
					t.Fatal("installer still uses a shared mutable values file")
				}
				if release == "iot" && strings.Contains(args, "/charts/database/") {
					t.Fatal("database defaults leaked into the app release")
				}
				if release == "iot" && !strings.Contains(args, "/charts/components/values-showcase.yaml\n") {
					t.Fatal("local installation must explicitly enable its demo dataset")
				}
			}
			data, err := os.ReadFile(sentinel)
			if err != nil || string(data) != "user-owned sentinel\n" {
				t.Fatal("installer modified/deleted caller-owned mergedOverrides.yaml")
			}
		})
	}
}

func TestInstallerStopsBeforeSuccessOnFailures(t *testing.T) {
	for _, step := range []string{"cluster-list", "cluster", "istio", "namespace", "auth-read", "auth-random", "auth-create", "database", "database-status", "database-json", "database-status-value", "iot", "iot-status", "iot-json", "iot-status-value"} {
		t.Run(step, func(t *testing.T) {
			root, dir, env := installerFixture(t)
			out, err := runInstaller(t, root, dir, append(env, "FAIL_STEP="+step), "install.sh")
			if err == nil {
				t.Fatalf("installer swallowed %s failure:\n%s", step, out)
			}
			if strings.Contains(out, "Installation finished successfully") || strings.Contains(out, "http://localhost:8080") {
				t.Fatalf("installer announced success after %s failure:\n%s", step, out)
			}
			commands, _ := os.ReadFile(filepath.Join(dir, "commands"))
			if strings.Contains(string(commands), "k3d cluster delete") {
				t.Fatal("ordinary errors should preserve the cluster for diagnosis/retry")
			}
			if !strings.HasPrefix(step, "iot") {
				if _, err := os.Stat(filepath.Join(dir, "iot-args")); !os.IsNotExist(err) {
					t.Fatal("app installation ran after a prerequisite failure")
				}
			}
		})
	}
}

func TestInstallerCancellationCleansOnlyNewCluster(t *testing.T) {
	for _, scenario := range []struct {
		stage, signal string
		existing      bool
		failDelete    bool
	}{
		{stage: "cluster", signal: "INT"},
		{stage: "cluster", signal: "TERM"},
		{stage: "istio", signal: "INT"},
		{stage: "namespace", signal: "TERM"},
		{stage: "auth", signal: "TERM"},
		{stage: "database", signal: "INT"},
		{stage: "database", signal: "TERM"},
		{stage: "iot", signal: "INT"},
		{stage: "iot", signal: "TERM"},
		{stage: "iot", signal: "HUP"},
		{stage: "istio", signal: "INT", existing: true},
		{stage: "database", signal: "TERM", existing: true},
		{stage: "iot", signal: "INT", existing: true},
		{stage: "iot", signal: "TERM", failDelete: true},
	} {
		name := scenario.stage + "/" + scenario.signal + "/existing=" + strconv.FormatBool(scenario.existing) + "/delete-failure=" + strconv.FormatBool(scenario.failDelete)
		t.Run(name, func(t *testing.T) {
			root, dir, env := installerFixture(t)
			env = append(env, "CANCEL_STAGE="+scenario.stage, "CANCEL_SIGNAL="+scenario.signal,
				"EXISTING_CLUSTER="+strconv.FormatBool(scenario.existing), "FAIL_DELETE="+strconv.FormatBool(scenario.failDelete))
			if scenario.existing {
				env = append(env, "EXISTING_AUTH_SECRET=valid")
			}
			out, err := runInstaller(t, root, dir, env, "install.sh")
			exit, ok := err.(*exec.ExitError)
			wantCode := map[string]int{"INT": 130, "TERM": 143, "HUP": 129}[scenario.signal]
			if !ok || exit.ExitCode() != wantCode {
				t.Fatalf("cancellation lost its exit status %d: %v\n%s", wantCode, err, out)
			}
			if strings.Contains(out, "Installation finished successfully") || strings.Contains(out, "http://localhost:8080") {
				t.Fatalf("cancelled installation announced success:\n%s", out)
			}
			data, err := os.ReadFile(filepath.Join(dir, "commands"))
			if err != nil {
				t.Fatal(err)
			}
			commands := string(data)
			deleteCount := strings.Count(commands, "k3d cluster delete iot")
			wantDeletes := 1
			if scenario.existing {
				wantDeletes = 0
			}
			if deleteCount != wantDeletes {
				t.Fatalf("cancellation deleted the wrong cluster/number of times:\n%s", commands)
			}
			stopped := strings.Index(commands, "child-stopped "+scenario.stage)
			if stopped < 0 || (deleteCount > 0 && stopped > strings.Index(commands, "k3d cluster delete iot")) {
				t.Fatalf("child command must stop before cluster deletion:\n%s", commands)
			}
			if scenario.failDelete && !strings.Contains(out, "Cluster cleanup failed") {
				t.Fatal("failed deletion must be reported, not silently claimed successful")
			}
			paths, err := filepath.Glob(filepath.Join(dir, "iot-auth.*"))
			if err != nil || len(paths) != 0 {
				t.Fatal("cancellation leaked temporary JWT material")
			}
		})
	}
}

func TestInstallerProvisionsLocalAuthWithoutRotatingOrLeakingSecrets(t *testing.T) {
	for _, existing := range []string{"", "valid", "missing-key"} {
		t.Run("existing="+existing, func(t *testing.T) {
			root, dir, env := installerFixture(t)
			out, err := runInstaller(t, root, dir, append(env, "EXISTING_AUTH_SECRET="+existing), "install.sh")
			if existing == "missing-key" {
				if err == nil || !strings.Contains(out, "jwt-secret") {
					t.Fatalf("existing secret with missing key was accepted: %v\n%s", err, out)
				}
			} else if err != nil {
				t.Fatalf("auth provisioning failed: %v\n%s", err, out)
			}
			data, err := os.ReadFile(filepath.Join(dir, "commands"))
			if err != nil {
				t.Fatal(err)
			}
			commands := string(data)
			created := strings.Contains(commands, "create secret generic iot-auth")
			if created != (existing == "") {
				t.Fatalf("existing secret was replaced or missing secret was not created:\n%s", commands)
			}
			if existing != "" && strings.Contains(commands, "openssl ") {
				t.Fatal("installer generated a replacement key for an existing secret")
			}
			if existing == "" {
				if !strings.Contains(commands, "openssl rand -hex 32") {
					t.Fatal("installer must generate a high-entropy JWT signing key")
				}
				secret, err := os.ReadFile(filepath.Join(dir, "auth-secret"))
				if err != nil || len(secret) != 64 || strings.Contains(string(secret), "\n") {
					t.Fatal("JWT key must contain 32 random bytes encoded as hex, without a newline")
				}
				if strings.Contains(out, string(secret)) || strings.Contains(commands, string(secret)) || strings.Contains(commands, "--from-literal") {
					t.Fatal("installer exposed JWT key in logs or process arguments")
				}
				if strings.Index(commands, "create secret generic iot-auth") > strings.Index(commands, "helm upgrade") {
					t.Fatal("JWT secret was provisioned after Helm started")
				}
				path, err := os.ReadFile(filepath.Join(dir, "auth-temp-path"))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Dir(strings.TrimSpace(string(path)))); !os.IsNotExist(err) {
					t.Fatal("temporary JWT material was not cleaned up")
				}
			}
		})
	}
	for _, scenario := range []string{"auth-random", "auth-create", "wrong-context"} {
		t.Run(scenario, func(t *testing.T) {
			root, dir, env := installerFixture(t)
			env = append(env, "FAIL_STEP="+scenario)
			if scenario == "wrong-context" {
				env = append(env, "KUBE_CONTEXT=production")
			}
			out, err := runInstaller(t, root, dir, env, "install.sh")
			if err == nil || strings.Contains(out, "Installation finished successfully") {
				t.Fatalf("unsafe/failed provisioning was accepted: %v\n%s", err, out)
			}
			paths, err := filepath.Glob(filepath.Join(dir, "iot-auth.*"))
			if err != nil || len(paths) != 0 {
				t.Fatal("temporary key directory leaked on failure")
			}
			if _, err := os.Stat(filepath.Join(dir, "auth-secret")); !os.IsNotExist(err) {
				t.Fatal("secret was created on a failed/unsafe path")
			}
		})
	}
}

func TestInstallerRejectsNonDeployedStatusAndReusesExistingCluster(t *testing.T) {
	t.Run("status", func(t *testing.T) {
		root, dir, env := installerFixture(t)
		out, err := runInstaller(t, root, dir, append(env, "RELEASE_STATUS=failed"), "install.sh")
		if err == nil || strings.Contains(out, "Installation finished successfully") {
			t.Fatalf("non-deployed release was accepted: %v\n%s", err, out)
		}
	})
	t.Run("retry", func(t *testing.T) {
		root, dir, env := installerFixture(t)
		out, err := runInstaller(t, root, dir, append(env, "EXISTING_CLUSTER=true"), "install.sh")
		if err != nil {
			t.Fatalf("retry failed: %v\n%s", err, out)
		}
		data, err := os.ReadFile(filepath.Join(dir, "commands"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "k3d cluster create") || !strings.Contains(string(data), "k3d kubeconfig merge iot") {
			t.Fatal("retry should select the existing cluster, not recreate it")
		}
	})
}

func TestDatabaseInstallerStandaloneOverridesAndValidation(t *testing.T) {
	t.Run("overrides", func(t *testing.T) {
		root, dir, env := installerFixture(t)
		first, second := filepath.Join(dir, "first override.yaml"), filepath.Join(dir, "second override.yaml")
		for _, path := range []string{first, second} {
			if err := os.WriteFile(path, []byte("postgresqlPassword: synthetic\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		out, err := runInstaller(t, root, dir, env, "install-db.sh", "--overrides-file", first, "--overrides-file", second, "--timeout", "20m0s")
		if err != nil {
			t.Fatalf("standalone DB install failed: %v\n%s", err, out)
		}
		args := capturedInstallArgs(t, dir, "database")
		if !strings.Contains(args, "/charts/database/values.yaml\n-f\n"+first+"\n-f\n"+second+"\n") || !strings.Contains(args, "--timeout\n20m0s\n") {
			t.Fatalf("overrides lost order, quoting or precedence:\n%s", args)
		}
	})
	for _, args := range [][]string{nil, {"--overrides-file"}, {"--overrides-file", "missing.yaml"}, {"--timeout"}, {"--timeout", "--bad"}, {"--unknown"}, {"unexpected"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			root, dir, env := installerFixture(t)
			out, err := runInstaller(t, root, dir, env, "install-db.sh", args...)
			if len(args) == 0 {
				if err != nil {
					t.Fatalf("default DB install failed: %v\n%s", err, out)
				}
				return
			}
			if err == nil {
				t.Fatalf("invalid arguments were accepted: %v\n%s", args, out)
			}
			if _, err := os.Stat(filepath.Join(dir, "commands")); !os.IsNotExist(err) {
				t.Fatal("invalid arguments should fail before cluster operations")
			}
		})
	}
}
