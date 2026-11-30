# iot

## How to:
### Regenerate graphql schema in backend
1. Make changes to schema
2. Run: `gqlgen.sh`

### Regenerate graphql schema in UI
1. Make sure that the schema in the backend is up-to-date
2. The code generator reads the local backend schema files; no running API is required
3. Run: `npm run generate-types`

### Run in Docker
1. Start Docker
2. Run: `./scripts/install.sh`
3. Access from `http://localhost:8080`

The installer requires `k3d`, `istioctl`, `kubectl`, Helm 3/4, `jq`, and `openssl`.
You can rerun it after a failure: it reuses the existing `iot` cluster and selects
that kubeconfig context without deleting the cluster or its database. Each Helm
release uses its own chart defaults and local overrides directly; `yq` and
`mergedOverrides.yaml` are no longer needed. Failures stop the script, and access
URLs are printed only after both releases report `deployed`.

Cancelling with **Ctrl+C**, SIGTERM, or SIGHUP stops active installer commands
and deletes the `iot` cluster **only if this run began creating it**, including
partial creation. This removes that cluster's workloads and database data.
Reused clusters and completed installations are never deleted automatically;
ordinary installation errors also preserve the cluster for diagnosis/retry.
Failed cleanup is reported with a manual retry command. SIGKILL cannot run traps.

For this **development-only** k3d installation, it creates the missing
`iot-system/iot-auth` secret with a random JWT signing key (`jwt-secret`) before
Helm starts. Existing keys are never rotated on reruns; an existing secret missing
that key causes a clear error instead of being overwritten. The temporary key
file is private and removed immediately after provisioning. Production secrets
remain operator-provisioned as described in `PRODUCTION_DEPLOYMENT.md`.

### Initial user
- Username: `alex`
- Password: `pass`

### Local UI development

Run `npm start` from `components/dashboard`, then open `http://localhost:4200`.
The dev server proxies authentication, GraphQL (including WebSockets), and
`/api/v1` to `http://localhost:8080`. Browser API URLs stay same-origin, so no
backend CORS relaxation is needed. GET `/login` remains the Angular login page.
For a different local backend, use `IOT_API_TARGET=http://localhost:8081 npm start`.
Restart the dev server after changing proxy settings. An explicit `APP_API_URL`
runtime override bypasses this proxy; leave it empty for same-origin development.

The Angular 21 dashboard explicitly uses Zone.js-based change detection for its
existing NgModule/RxJS components. Keep the Zone.js polyfill until asynchronous
state across the application has been migrated for zoneless rendering.

## Workspace and device tooling

For an opt-in development showcase, see `DEMO_DATA.md` and
`charts/components/values-showcase.yaml`. Production seeding stays disabled.
For an existing local development database, run `./scripts/seed-local.sh`; it
confirms the database target and prompts for its password without echo.
The showcase uses synthetic data and inactive automations; seed loading requires
explicit `RUN_SEEDS=true` or the documented PostgreSQL session opt-in. Existing
accounts and edited configuration are not reset by rerunning the seed.

Production Kubernetes configuration is documented in `PRODUCTION_DEPLOYMENT.md`.
Use `charts/components/values-production.yaml` plus approved image/host overrides,
and provision the referenced database, JWT, registry and CA secrets **before** the
Helm migration hook. No production credential values are stored in this repository.
The profile configures HTTPS/API routing, resource bounds, probes and non-root
read-only application pods; Kaniko's isolated root/writable builder exception is
documented separately in `components/controller/WORKLOAD_SECURITY.md`.

- Existing data stays in each user's **Personal** workspace. Organization
  workspaces are opt-in; use the dashboard workspace selector or send
  `X-Workspace-ID: <organization-uuid>` with authenticated API requests.
  Team roles do not grant access to another member's personal resources or
  global user administration. Read-only members do not receive stored device
  passwords, bearer tokens, OAuth secrets, service credentials, or opaque
  notification configuration containing webhook credentials.
- Device groups support parents and explicit device membership. Deleting a
  group leaves devices intact and makes its direct children root groups.
- Simulators attach to existing devices and generate constant, random, sine,
  or step metrics through the normal alert/rule/live-update pipeline. Start,
  pause, and stop state persists across restarts. Simulated commands are opt-in.
- Widget details show durable execution history and bounded build/workload
  logs. **Ready means deployment ready**, not successful completion of all
  JavaScript. Log access requires Operator or Administrator; programs should
  never print secrets even though common sensitive patterns are redacted.
- Audit records capture mutation identity and outcomes without storing input
  secrets. Audit reads require the selected workspace's Administrator role.

The dashboard language selector persists English/German choice. App-owned text
and formatting are localized; user content, source code, protocol identifiers,
and arbitrary backend messages are not automatically translated. Keyboard users
can skip navigation to the main landmark, and navigation restores focus to the
page heading. See `components/dashboard/LOCALIZATION.md` for coverage details.

### Local-network discovery

Discovery uses an explicit SSDP collector on the device's LAN, not a Kubernetes
pod on another network. From `components/orchestrator`:

```sh
go run ./cmd/device-discovery --interface en0 --dry-run
go run ./cmd/device-discovery --interface en0 \
  --graphql http://localhost:8080/graphql \
  --workspace <workspace-uuid> --token-file <user-jwt-file>
```

Choose the appropriate interface (`en0`, `eth0`, etc.). Remote APIs must use
HTTPS. Discovered candidates require manual review/onboarding; no reported
endpoint is automatically fetched or trusted.

### Build and validate

The orchestrator builds against the controller module in this checkout. Build
its image **from the repository root**:

```sh
docker build -f components/orchestrator/Dockerfile -t iot-orchestrator .
bash scripts/test-backlog-database.sh
```

Alternatively, run `make build` from `components/orchestrator`; the Makefile
selects the repository-root Docker context automatically. Override `REGISTRY`
and `TAG` for your image namespace, and optionally `PLATFORM=linux/arm64` or
`PLATFORM=linux/amd64`. Keep the local controller module replacement: the pinned
historical controller release does not contain the current execution APIs.

The database test script requires local PostgreSQL tools, Python 3, and Go. It
creates its own temporary loopback-only instance, tests migrations and isolated
fixtures, then stops/removes it. It never uses application DB configuration.

Before deploying the new binaries, apply migrations **20–25** and update the
Application CRD (including `run_id` and `tenant_id`). The Helm migration hook now
runs before installation/upgrades. Rollback to the old per-user schema is
intentionally rejected when shared workspace data exists; do not discard shared
data to force a rollback.

Drain old API/controller replicas before activating shared-workspace or simulator
features: old binaries do not understand workspace selection or simulated
operations. Migrations 22/23 down drop feature tables and are not a safe
populated-data recovery strategy. Migration 24 repairs workspace deletion for
expired discoveries and orphaned hourly metrics without editing earlier migrations.
