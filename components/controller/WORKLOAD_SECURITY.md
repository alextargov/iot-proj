# Widget workload runtime policy

The operator validates its runtime environment before registering the controller.
Invalid values stop startup; errors name the setting without logging its contents.
These settings are operator-wide, not user-controlled widget fields. Configure them
only through trusted deployment administration. No secrets are created by the
operator.

## Defaults

| Container | Requests (CPU / memory / ephemeral storage) | Limits |
| --- | --- | --- |
| Widget | `100m` / `128Mi` / `128Mi` | `1` / `512Mi` / `1Gi` |
| Kaniko builder | `250m` / `512Mi` / `1Gi` | `2` / `2Gi` / `8Gi` |

Widgets run with UID/GID 1000, `runAsNonRoot`, no privilege escalation, a read-only
root filesystem, all capabilities dropped, and `RuntimeDefault` seccomp at both
container and pod levels. The pod filesystem group is 1000. `/tmp` is a writable,
disk-backed `emptyDir` limited to 128 MiB (also accounted against ephemeral storage).
Neither workloads nor builders receive an automounted service account token.

Startup, readiness, and liveness use `node -e 'process.kill(1,0)'`. **Readiness means
PID 1 is alive, not that widget business logic completed or that an HTTP service is
ready.** Generic JavaScript does not necessarily listen on port 3000. The probes do
not detect event-loop stalls or business failures. One-shot scripts can exit before
becoming ready; this Deployment-based runtime does not reinterpret exit as execution
success or inject an HTTP wrapper. Use an explicit HTTP/TCP (or gRPC) probe for code
that exposes an application health endpoint. Startup allows 30 attempts at 5-second
intervals; readiness uses 10-second intervals and liveness 20-second intervals, each
with three tolerated failures and 5-second timeouts.

### Kaniko exception

The default builder image is version-pinned
`gcr.io/kaniko-project/executor:v1.23.2`; use a vetted mirror/digest in production.
This upstream project is archived: a version pin is not a promise of continued
security maintenance. Builders have `restartPolicy: Never` and a 900-second active
deadline, matching the pipeline timeout. Existing run-specific builder Pods are
not recreated on reconciliation retries or policy changes; the next run gets the
new policy.

Kaniko must unpack/chown the base image, preserve file metadata/capabilities, and
execute Dockerfile steps. It therefore runs as root with a writable filesystem,
but is not privileged, disallows privilege escalation, and uses `RuntimeDefault`
seccomp. It drops all capabilities before adding only `CHOWN`, `DAC_OVERRIDE`,
`FOWNER`, `FSETID`, `SETGID`, `SETUID`, and `SETFCAP` for filesystem access/metadata
and user switching. It does not receive mount, network administration, or general
system administration capabilities. Custom base images/Dockerfiles may need a
different profile; verify compatibility before rollout rather than silently
disabling security. This is an exception to Kubernetes Restricted Pod Security;
use a dedicated, policy-controlled namespace/node pool for builders. These
container controls are defense in depth, not a sandbox for hostile JavaScript;
network isolation and stronger runtime isolation remain deployment responsibilities.

## Environment contract

| Setting | Kubernetes JSON type / default |
| --- | --- |
| `WIDGET_WORKLOAD_RESOURCES` | `core/v1.ResourceRequirements` |
| `WIDGET_BUILDER_RESOURCES` | `core/v1.ResourceRequirements` |
| `WIDGET_WORKLOAD_READINESS_PROBE` | `core/v1.Probe` |
| `WIDGET_WORKLOAD_LIVENESS_PROBE` | `core/v1.Probe` |
| `WIDGET_WORKLOAD_STARTUP_PROBE` | `core/v1.Probe` |
| `WIDGET_WORKLOAD_SECURITY_CONTEXT` | `core/v1.SecurityContext` |
| `WIDGET_WORKLOAD_POD_SECURITY_CONTEXT` | `core/v1.PodSecurityContext` |
| `WIDGET_BUILDER_SECURITY_CONTEXT` | `core/v1.SecurityContext` |
| `WIDGET_REGISTRY_SECRET` | `docker-secret` |
| `WIDGET_REGISTRY_SECRET_KEY` | `.dockerconfigjson` |
| `WIDGET_BUILDER_IMAGE` | `gcr.io/kaniko-project/executor:v1.23.2` |
| `IMAGE_PREFIX` | Existing image prefix configuration (CLI override supported) |

JSON settings accept one object and reject unknown fields. Omitted resource/security
fields retain defaults; resource maps merge by key. An overridden probe **replaces
the handler** while retaining omitted timing defaults, so HTTP/TCP opt-in does not
leave a second exec handler. Empty environment values and `null` objects fail
startup. CPU, memory, and ephemeral-storage requests/limits must stay positive and
finite, with requests no greater than limits. Probe timings/thresholds must be
positive, delay nonnegative, and exactly one handler must be present. Required
security defaults cannot be removed by setting their fields to `null`; weakening
a security guard requires an explicit override.
Builder images require a valid explicit version tag (not `latest`) or a SHA-256
digest; a digest-pinned `latest@sha256:...` reference is also allowed.

Example HTTP readiness opt-in:

```sh
WIDGET_WORKLOAD_READINESS_PROBE='{"httpGet":{"path":"/ready","port":3000},"periodSeconds":10}'
```

Runtime code that writes to `/workdir` will fail under the read-only default. Prefer
writing temporary files to `/tmp`. If a vetted workload requires mutable image
contents, explicitly set
`WIDGET_WORKLOAD_SECURITY_CONTEXT='{"readOnlyRootFilesystem":false}'`; this does
not change filesystem ownership (root-owned work directories may still reject
writes by UID 1000). Prefer preparing writable ownership in the build template
rather than granting runtime root. Changing UID/GID may also require explicitly
changing both container and pod contexts/filesystem group. Overrides are a trusted
administrator's policy decision and must be reviewed, not silently applied as a
fallback after runtime errors.

The named registry Secret must already exist **in each Application namespace**.
Workload and builder `imagePullSecrets` reference it. For kubelet pulling, provision
a standard `kubernetes.io/dockerconfigjson` Secret with a `.dockerconfigjson` key.
The builder projects `WIDGET_REGISTRY_SECRET_KEY` as `config.json` and mounts it
read-only at `/kaniko/.docker/config.json`; only that key is projected. A custom
builder key does not change kubelet's required standard key: retain
`.dockerconfigjson` too when using the same Secret for image pulls. Legacy Secrets
that only contain `config.json` must be migrated; credentials are not embedded in
environment settings, images, or source ConfigMaps.

Deploying a new run reapplies the current profile and can trigger a rollout.
Existing READY applications are not automatically rebuilt when operator environment
settings change: rerun/redeploy those widgets to apply the new policy. Size
workloads and admission quotas before rollout. Builder
deadline/ephemeral-storage eviction failures retain the existing pipeline's
run-specific logs/retry behavior; no API calls to a live cluster are needed for
the fake-client policy tests.
