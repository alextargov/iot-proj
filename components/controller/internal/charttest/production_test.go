package charttest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// These synthetic image references are rendering fixtures, not deployment advice.
const productionImages = `
global:
  istio:
    gateway:
      hosts: [iot.example.test]
      tls: {credentialName: iot-ingress-tls}
  database:
    existingSecret: external-database
    tls: {existingSecret: database-ca, caKey: root.pem}
  auth: {existingSecret: external-auth, secretKey: signing-key}
  registry: {existingSecret: external-registry}
  deviceCA: {existingSecret: persistent-device-ca, certificateKey: certificate.pem, privateKeyKey: private.pem}
  schemaMigrator:
    job:
      image: {name: registry.example.test/iot/migrator, version: 1.2.3}
orchestrator:
  deployment:
    image: {name: registry.example.test/iot/orchestrator, version: 1.2.3}
controller:
  deployment:
    image: {name: registry.example.test/iot/controller, version: 1.2.3}
  widget:
    imagePrefix: registry.example.test/iot/widget-
    builder: {image: registry.example.test/approved/kaniko:1.2.3}
dashboard:
  deployment:
    image: {name: registry.example.test/iot/dashboard, version: 1.2.3}
function:
  runtime: {baseImage: registry.example.test/approved/node:22.16.0-bookworm-slim}
`

type renderedChart struct {
	deployments map[string]appsv1.Deployment
	jobs        []batchv1.Job
	services    map[string]corev1.Service
	configMaps  map[string]corev1.ConfigMap
	secrets     []corev1.Secret
	stateful    []appsv1.StatefulSet
	roles       []rbacv1.Role
	routes      []virtualService
}

type stringMatch struct {
	Exact  string `json:"exact"`
	Prefix string `json:"prefix"`
}

type virtualService struct {
	Spec struct {
		HTTP []struct {
			Name  string `json:"name"`
			Match []struct {
				URI    stringMatch `json:"uri"`
				Method stringMatch `json:"method"`
			} `json:"match"`
			Route []struct {
				Destination struct {
					Host string `json:"host"`
				} `json:"destination"`
			} `json:"route"`
		} `json:"http"`
	} `json:"spec"`
}

func chartPath(t *testing.T, name string) string {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("Helm is required for chart rendering regression tests")
	}
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "charts", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func helmRender(t *testing.T, name string, production bool, overrides ...string) ([]byte, error) {
	t.Helper()
	chart := chartPath(t, name)
	args := []string{"template", "review", chart, "--namespace", "review-workspace"}
	if production {
		args = append(args, "-f", filepath.Join(chart, "values-production.yaml"))
	}
	for i, values := range overrides {
		path := filepath.Join(t.TempDir(), string(rune('a'+i))+"-values.yaml")
		if err := os.WriteFile(path, []byte(values), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "-f", path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "helm", args...).CombinedOutput()
}

func decodeChart(t *testing.T, out []byte) renderedChart {
	t.Helper()
	r := renderedChart{
		deployments: map[string]appsv1.Deployment{}, services: map[string]corev1.Service{},
		configMaps: map[string]corev1.ConfigMap{},
	}
	for _, doc := range strings.Split(string(out), "\n---") {
		data, err := yaml.YAMLToJSON([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		var meta metav1.TypeMeta
		if err := json.Unmarshal(data, &meta); err != nil {
			t.Fatal(err)
		}
		decode := func(target interface{}) {
			if err := json.Unmarshal(data, target); err != nil {
				t.Fatalf("decode %s: %v", meta.Kind, err)
			}
		}
		switch meta.Kind {
		case "Deployment":
			var value appsv1.Deployment
			decode(&value)
			r.deployments[value.Labels["app"]] = value
		case "Job":
			var value batchv1.Job
			decode(&value)
			r.jobs = append(r.jobs, value)
		case "Service":
			var value corev1.Service
			decode(&value)
			r.services[value.Labels["app"]] = value
		case "Secret":
			var value corev1.Secret
			decode(&value)
			r.secrets = append(r.secrets, value)
		case "ConfigMap":
			var value corev1.ConfigMap
			decode(&value)
			r.configMaps[value.Name] = value
		case "StatefulSet":
			var value appsv1.StatefulSet
			decode(&value)
			r.stateful = append(r.stateful, value)
		case "Role", "ClusterRole":
			var value rbacv1.Role
			decode(&value)
			r.roles = append(r.roles, value)
		case "VirtualService":
			var value virtualService
			decode(&value)
			r.routes = append(r.routes, value)
		}
	}
	return r
}

func containerEnv(c corev1.Container, name string) corev1.EnvVar {
	for _, env := range c.Env {
		if env.Name == name {
			return env
		}
	}
	return corev1.EnvVar{}
}

func checkSecretRef(t *testing.T, c corev1.Container, envName, secret, key string) {
	t.Helper()
	env := containerEnv(c, envName)
	if env.Value != "" || env.ValueFrom == nil || env.ValueFrom.SecretKeyRef == nil {
		t.Fatalf("%s must reference a secret", envName)
	}
	ref := env.ValueFrom.SecretKeyRef
	if ref.Name != secret || ref.Key != key {
		t.Errorf("%s references %s/%s, want %s/%s", envName, ref.Name, ref.Key, secret, key)
	}
}

func checkHardenedPod(t *testing.T, pod corev1.PodSpec, uid int64, registry string, probes bool) {
	t.Helper()
	if pod.SecurityContext == nil || pod.SecurityContext.RunAsNonRoot == nil || !*pod.SecurityContext.RunAsNonRoot || pod.SecurityContext.RunAsUser == nil || *pod.SecurityContext.RunAsUser != uid {
		t.Fatalf("pod must run as non-root UID %d", uid)
	}
	if pod.SecurityContext.SeccompProfile == nil || pod.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Error("pod must use RuntimeDefault seccomp")
	}
	if len(pod.ImagePullSecrets) != 1 || pod.ImagePullSecrets[0].Name != registry {
		t.Errorf("pod imagePullSecrets = %v", pod.ImagePullSecrets)
	}
	c := pod.Containers[0]
	s := c.SecurityContext
	if s == nil || s.AllowPrivilegeEscalation == nil || *s.AllowPrivilegeEscalation || s.ReadOnlyRootFilesystem == nil || !*s.ReadOnlyRootFilesystem || s.Capabilities == nil || len(s.Capabilities.Drop) != 1 || s.Capabilities.Drop[0] != "ALL" {
		t.Fatal("container is not restricted/read-only")
	}
	for _, resources := range []corev1.ResourceList{c.Resources.Requests, c.Resources.Limits} {
		if resources.Cpu().IsZero() || resources.Memory().IsZero() {
			t.Error("CPU and memory requests/limits must be non-zero")
		}
	}
	if probes && (c.StartupProbe == nil || c.ReadinessProbe == nil || c.LivenessProbe == nil) {
		t.Error("deployment must have startup, readiness and liveness probes")
	}
	writableTmp := false
	for _, mount := range c.VolumeMounts {
		for _, volume := range pod.Volumes {
			if mount.MountPath == "/tmp" && mount.Name == volume.Name && volume.EmptyDir != nil && !mount.ReadOnly {
				writableTmp = true
			}
		}
	}
	if !writableTmp {
		t.Error("read-only rootfs requires a writable /tmp emptyDir")
	}
}

func TestHelmDefaultAndProductionDeploymentContracts(t *testing.T) {
	for _, production := range []bool{false, true} {
		name := "development"
		var overrides []string
		registry, database, auth, authKey := "docker-secret", "iot-postgresql", "iot-auth", "jwt-secret"
		if production {
			name, overrides = "production", []string{productionImages}
			registry, database, auth, authKey = "external-registry", "external-database", "external-auth", "signing-key"
		}
		t.Run(name, func(t *testing.T) {
			out, err := helmRender(t, "components", production, overrides...)
			if err != nil {
				t.Fatalf("render failed: %v\n%s", err, out)
			}
			r := decodeChart(t, out)
			if len(r.secrets) != 0 {
				t.Fatal("chart must not create database/auth/registry credentials by default")
			}
			for app, uid := range map[string]int64{"orchestrator": 1000, "dashboard": 101, "controller": 65532} {
				d, exists := r.deployments[app]
				if !exists || d.Namespace != "review-workspace" {
					t.Fatalf("missing deployment %s in release namespace", app)
				}
				checkHardenedPod(t, d.Spec.Template.Spec, uid, registry, true)
			}
			orch := r.deployments["orchestrator"].Spec.Template.Spec.Containers[0]
			checkSecretRef(t, orch, "APP_AUTH_SECRET", auth, authKey)
			keys := map[string]string{"USER": "postgresql-orchestrator-username", "PASSWORD": "postgresql-orchestrator-password", "HOST": "postgresql-serviceName", "PORT": "postgresql-servicePort", "NAME": "postgresql-orchestrator-db-name", "SSL": "postgresql-sslMode"}
			if len(r.jobs) != 1 {
				t.Fatal("expected one migration hook")
			}
			job := r.jobs[0]
			checkHardenedPod(t, job.Spec.Template.Spec, 65532, registry, false)
			if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds <= 0 || job.Annotations["helm.sh/hook"] != "pre-install,pre-upgrade" || job.Spec.Template.Annotations["sidecar.istio.io/inject"] != "false" {
				t.Error("migration must be a bounded, sidecar-free pre-install/pre-upgrade hook")
			}
			migrator := job.Spec.Template.Spec.Containers[0]
			for suffix, key := range keys {
				checkSecretRef(t, orch, "APP_DB_"+suffix, database, key)
				checkSecretRef(t, migrator, "DB_"+suffix, database, key)
			}
			if containerEnv(migrator, "RUN_SEEDS").Value != "false" {
				t.Error("migration must not seed demo credentials")
			}
			for _, role := range r.roles {
				for _, rule := range role.Rules {
					for _, resource := range rule.Resources {
						if resource == "secrets" || resource == "*" {
							t.Errorf("role %s unnecessarily grants secret access", role.Name)
						}
					}
				}
			}
			if r.services["dashboard"].Spec.Ports[0].Port != 80 || r.services["dashboard"].Spec.Ports[0].TargetPort.IntVal != 8080 {
				t.Error("dashboard service must expose 80 and target non-root nginx 8080")
			}
			if !strings.Contains(r.configMaps["dockerfile-config"].Data["Dockerfile"], "node:22.") || !strings.Contains(r.configMaps["dockerfile-config"].Data["Dockerfile"], `CMD [ "node", "server.js" ]`) {
				t.Error("widget runtime must use Node 22 and preserve JavaScript execution")
			}
			if production {
				if containerEnv(orch, "APP_PRODUCTION").Value != "true" || containerEnv(orch, "APP_DEVICE_CA_CERT").Value != "/var/run/device-ca/ca.crt" || containerEnv(orch, "APP_DEVICE_CA_KEY").Value != "/var/run/device-ca/ca.key" {
					t.Error("production flag and persistent CA env must be present")
				}
				if containerEnv(orch, "APP_DB_SSL_ROOT_CERT").Value != "/var/run/database-ca/ca.crt" || containerEnv(migrator, "DB_SSL_ROOT_CERT").Value != "/var/run/database-ca/ca.crt" {
					t.Error("both DB clients must reference the optional trust bundle")
				}
				caFound, dbFound := false, false
				for _, volume := range r.deployments["orchestrator"].Spec.Template.Spec.Volumes {
					if volume.Secret != nil {
						if volume.Secret.SecretName == "persistent-device-ca" {
							caFound = len(volume.Secret.Items) == 2 && volume.Secret.Items[0].Key == "certificate.pem" && volume.Secret.Items[1].Key == "private.pem"
						}
						if volume.Secret.SecretName == "database-ca" {
							dbFound = len(volume.Secret.Items) == 1 && volume.Secret.Items[0].Key == "root.pem"
						}
					}
				}
				if !caFound || !dbFound {
					t.Error("CA volumes must reference configured secret names and keys")
				}
			}
			checkWidgetEnv(t, r.deployments["controller"].Spec.Template.Spec.Containers[0], registry)
			checkRoutes(t, r)
		})
	}
}

func TestLocalOverridesDoNotChangeChartDefaultsOrContainPrivateKeys(t *testing.T) {
	path := filepath.Join(chartPath(t, "components"), "..", "..", "scripts", "resources", "overrides-local.yaml")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := yaml.Unmarshal(contents, &values); err != nil {
		t.Fatal("local overrides must be valid YAML")
	}
	var check func(any)
	check = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			for _, child := range value {
				check(child)
			}
		case []any:
			for _, child := range value {
				check(child)
			}
		case string:
			decoded, _ := base64.StdEncoding.DecodeString(value)
			if strings.Contains(value, "PRIVATE KEY") || bytes.Contains(decoded, []byte("PRIVATE KEY")) {
				t.Fatal("local overrides must not contain inline private keys, including base64-encoded PEM")
			}
		}
	}
	check(values)
	for _, key := range []string{"connector", "gateway", "operations-controller", "system-broker"} {
		if _, exists := values[key]; exists {
			t.Fatalf("local overrides retain unused Kyma setting %s", key)
		}
	}
	if global, ok := values["global"].(map[string]any); ok {
		for _, key := range []string{"kubernetes", "isForTesting", "auditlog", "adminPassword", "domainName", "http", "ingress", "isLocalEnv"} {
			if _, exists := global[key]; exists {
				t.Fatalf("local overrides retain unused global setting %s", key)
			}
		}
		if istio, ok := global["istio"].(map[string]any); ok {
			if _, exists := istio["discoveryMtlsGateway"]; exists {
				t.Fatal("local overrides retain the obsolete discovery CA configuration")
			}
		}
	}
	for _, chart := range []string{"components", "database"} {
		t.Run(chart, func(t *testing.T) {
			defaults, err := helmRender(t, chart, false)
			if err != nil {
				t.Fatal(err)
			}
			local, err := helmRender(t, chart, false, string(contents))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(defaults, local) {
				t.Fatal("cleaned local overrides unexpectedly change chart defaults")
			}
		})
	}
}

func checkWidgetEnv(t *testing.T, manager corev1.Container, registry string) {
	t.Helper()
	if containerEnv(manager, "WIDGET_REGISTRY_SECRET").Value != registry || containerEnv(manager, "WIDGET_REGISTRY_SECRET_KEY").Value != ".dockerconfigjson" || containerEnv(manager, "WIDGET_BUILDER_IMAGE").Value == "" || containerEnv(manager, "IMAGE_PREFIX").Value == "" {
		t.Error("controller registry/builder configuration is missing")
	}
	for _, name := range []string{"WIDGET_WORKLOAD_RESOURCES", "WIDGET_BUILDER_RESOURCES"} {
		var resources corev1.ResourceRequirements
		if err := json.Unmarshal([]byte(containerEnv(manager, name).Value), &resources); err != nil || resources.Limits.Cpu().IsZero() || resources.Limits.Memory().IsZero() {
			t.Errorf("%s must be valid Kubernetes ResourceRequirements JSON", name)
		}
	}
	for _, name := range []string{"WIDGET_WORKLOAD_READINESS_PROBE", "WIDGET_WORKLOAD_LIVENESS_PROBE", "WIDGET_WORKLOAD_STARTUP_PROBE"} {
		var probe corev1.Probe
		if err := json.Unmarshal([]byte(containerEnv(manager, name).Value), &probe); err != nil || probe.Exec == nil || probe.HTTPGet != nil || probe.TCPSocket != nil || strings.Join(probe.Exec.Command, " ") != "node -e process.kill(1, 0)" {
			t.Errorf("%s must use a generic Node process probe, not a forced HTTP/TCP port", name)
		}
	}
	var workload, builder corev1.SecurityContext
	if err := json.Unmarshal([]byte(containerEnv(manager, "WIDGET_WORKLOAD_SECURITY_CONTEXT").Value), &workload); err != nil || workload.ReadOnlyRootFilesystem == nil || !*workload.ReadOnlyRootFilesystem || workload.Capabilities == nil || workload.Capabilities.Drop[0] != "ALL" {
		t.Error("widget workload must be restricted/read-only")
	}
	if err := json.Unmarshal([]byte(containerEnv(manager, "WIDGET_BUILDER_SECURITY_CONTEXT").Value), &builder); err != nil || builder.RunAsUser == nil || *builder.RunAsUser != 0 || builder.ReadOnlyRootFilesystem == nil || *builder.ReadOnlyRootFilesystem || builder.AllowPrivilegeEscalation == nil || *builder.AllowPrivilegeEscalation || builder.SeccompProfile == nil {
		t.Error("builder requires the documented root/writable-rootfs exception, no escalation and seccomp")
	}
	var pod corev1.PodSecurityContext
	if err := json.Unmarshal([]byte(containerEnv(manager, "WIDGET_WORKLOAD_POD_SECURITY_CONTEXT").Value), &pod); err != nil || pod.RunAsUser == nil || *pod.RunAsUser != 1000 || pod.RunAsGroup == nil || *pod.RunAsGroup != 1000 || pod.SeccompProfile == nil {
		t.Error("widget pod must run as 1000:1000 with seccomp")
	}
}

func checkRoutes(t *testing.T, r renderedChart) {
	t.Helper()
	if len(r.routes) != 1 || len(r.routes[0].Spec.HTTP) != 2 || len(r.routes[0].Spec.HTTP[1].Match) != 0 {
		t.Fatal("backend routes and SPA fallback must share one ordered VirtualService")
	}
	for _, tc := range []struct{ method, path, app string }{
		{"POST", "/graphql", "orchestrator"}, {"GET", "/graphql", "orchestrator"},
		{"POST", "/login", "orchestrator"}, {"POST", "/register", "orchestrator"},
		{"GET", "/api/v1", "orchestrator"}, {"POST", "/api/v1/devices/id/metrics", "orchestrator"},
		{"GET", "/login", "dashboard"}, {"GET", "/dashboard", "dashboard"},
		{"POST", "/loginwhatever", "dashboard"}, {"POST", "/registerwhatever", "dashboard"},
		{"POST", "/graphqlwhatever", "dashboard"}, {"POST", "/api/v123", "dashboard"},
	} {
		got := ""
		for _, route := range r.routes[0].Spec.HTTP {
			matches := len(route.Match) == 0
			for _, match := range route.Match {
				uri := match.URI.Exact == tc.path || (match.URI.Prefix != "" && strings.HasPrefix(tc.path, match.URI.Prefix))
				if uri && (match.Method.Exact == "" || match.Method.Exact == tc.method) {
					matches = true
				}
			}
			if matches {
				got = route.Route[0].Destination.Host
				break
			}
		}
		if got != r.services[tc.app].Name {
			t.Errorf("%s %s -> %s, want service %s", tc.method, tc.path, got, r.services[tc.app].Name)
		}
	}
}

func TestHelmRejectsIncompleteOrUnsafeProductionValues(t *testing.T) {
	for _, tc := range []struct{ name, override, message string }{
		{"missing-device-ca", "global:\n  deviceCA: {existingSecret: ''}\n", "persistent managed device CA"},
		{"missing-database", "global:\n  database: {existingSecret: ''}\n", "existingSecret"},
		{"missing-auth", "global:\n  auth: {existingSecret: ''}\n", "global.auth.existingSecret"},
		{"missing-registry", "global:\n  registry: {existingSecret: ''}\n", "registry.existingSecret"},
		{"legacy-registry-key", "global:\n  registry: {secretKey: auth}\n", ".dockerconfigjson"},
		{"create-registry", "global:\n  registry: {create: true}\n", "pre-provisioned"},
		{"manage-database-credentials", "global:\n  database: {manageSecrets: true}\n", "pre-provisioned"},
		{"unsigned-jwt", "global:\n  orchestrator:\n    authentication: {allowJWTSigningNone: true}\n", "forbids"},
		{"demo-seeding", "global:\n  schemaMigrator: {seed: true}\n", "forbids"},
		{"rolling-image", "dashboard:\n  deployment:\n    image: {version: latest}\n", "immutable"},
		{"missing-image", "dashboard:\n  deployment:\n    image: {version: ''}\n", "image.version"},
		{"invalid-digest", "dashboard:\n  deployment:\n    image: {digest: 'sha256:bad'}\n", "valid sha256 digest"},
		{"missing-limits", "controller:\n  deployment:\n    resources:\n      limits: {memory: null}\n", "resources.limits.memory"},
		{"root-workload", "controller:\n  widget:\n    workload:\n      podSecurityContext: {runAsUser: 0}\n", "non-root"},
		{"writable-app-root", "orchestrator:\n  deployment:\n    securityContext: {readOnlyRootFilesystem: false}\n", "readOnlyRootFilesystem"},
		{"privileged-app", "dashboard:\n  deployment:\n    securityContext: {privileged: true}\n", "privileged"},
		{"container-root-override", "orchestrator:\n  deployment:\n    securityContext: {runAsUser: 0}\n", "root user"},
		{"added-capability", "dashboard:\n  deployment:\n    securityContext:\n      capabilities: {add: [NET_ADMIN]}\n", "added capabilities"},
		{"unconfined-workload", "controller:\n  widget:\n    workload:\n      securityContext:\n        seccompProfile: {type: Unconfined}\n", "seccomp"},
		{"missing-probe", "dashboard:\n  deployment: {readinessProbe: null}\n", "readinessProbe"},
		{"two-probe-handlers", "controller:\n  widget:\n    workload:\n      readinessProbe:\n        httpGet: {path: /healthz, port: 8080}\n", "exactly one"},
		{"legacy-builder", "controller:\n  widget:\n    builder: {image: gcr.io/kaniko-project/executor:v1.23.2}\n", "archived"},
		{"unpinned-node", "function:\n  runtime: {baseImage: node:22}\n", "immutable"},
		{"no-https", "global:\n  istio:\n    gateway:\n      tls: {enabled: false}\n", "trusted HTTPS edge"},
		{"wildcard-host", "global:\n  istio:\n    gateway: {hosts: ['*']}\n", "no wildcard"},
		{"wildcard-origin", "global:\n  orchestrator:\n    authentication: {allowedOrigins: ['*']}\n", "wildcard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := helmRender(t, "components", true, productionImages, tc.override)
			if err == nil || !strings.Contains(string(out), tc.message) {
				t.Fatalf("expected failure containing %q, got %v\n%s", tc.message, err, out)
			}
		})
	}
	if out, err := helmRender(t, "components", true); err == nil {
		t.Fatalf("unconfigured production profile must fail, got:\n%s", out)
	}
}

func TestHelmProductionDigestAndServiceProbeOverrides(t *testing.T) {
	overrides := `
orchestrator:
  deployment:
    image:
      version: ''
      digest: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
global:
  database:
    secretKeys: {username: user, password: password, host: host, port: port, database: db, sslMode: tls-mode}
controller:
  widget:
    workload:
      readinessProbe:
        exec: null
        httpGet: {path: /ready, port: 8080}
      resources:
        requests: {cpu: 200m}
        limits: {memory: 512Mi}
`
	out, err := helmRender(t, "components", true, productionImages, overrides)
	if err != nil {
		t.Fatalf("valid overrides failed: %v\n%s", err, out)
	}
	r := decodeChart(t, out)
	orch := r.deployments["orchestrator"].Spec.Template.Spec.Containers[0]
	if !strings.HasSuffix(orch.Image, "@sha256:"+strings.Repeat("a", 64)) {
		t.Error("digest override must render name@sha256:digest, not name:tag")
	}
	checkSecretRef(t, orch, "APP_DB_USER", "external-database", "user")
	checkSecretRef(t, r.jobs[0].Spec.Template.Spec.Containers[0], "DB_USER", "external-database", "user")
	manager := r.deployments["controller"].Spec.Template.Spec.Containers[0]
	var probe corev1.Probe
	if err := json.Unmarshal([]byte(containerEnv(manager, "WIDGET_WORKLOAD_READINESS_PROBE").Value), &probe); err != nil || probe.Exec != nil || probe.HTTPGet == nil || probe.HTTPGet.Path != "/ready" || probe.HTTPGet.Port.IntVal != 8080 {
		t.Error("service-specific HTTP probe override must be valid Probe JSON")
	}
	var resources corev1.ResourceRequirements
	if err := json.Unmarshal([]byte(containerEnv(manager, "WIDGET_WORKLOAD_RESOURCES").Value), &resources); err != nil || resources.Requests.Cpu().String() != "200m" || resources.Limits.Memory().String() != "512Mi" {
		t.Error("resource overrides must reach the controller JSON configuration")
	}
}

func TestHelmExplicitDevelopmentRegistryCreation(t *testing.T) {
	values := `global:
  schemaMigrator: {enabled: false}
  registry:
    create: true
    dockerconfigjson: '{"auths":{"registry.example.test":{"auth":"dGVzdDp0ZXN0"}}}'
`
	out, err := helmRender(t, "components", false, values)
	if err != nil {
		t.Fatalf("explicit development registry creation: %v\n%s", err, out)
	}
	r := decodeChart(t, out)
	if len(r.secrets) != 1 || r.secrets[0].Type != corev1.SecretTypeDockerConfigJson || len(r.secrets[0].Data[corev1.DockerConfigJsonKey]) == 0 {
		t.Fatal("explicit registry creation must use the standard DockerConfigJson secret type/key")
	}
	if _, err := helmRender(t, "components", false, "global:\n  registry: {create: true}\n"); err == nil {
		t.Fatal("implicit or incomplete registry creation must fail")
	}
}

func TestHelmDatabaseExistingSecretAndProductionSettings(t *testing.T) {
	for _, production := range []bool{false, true} {
		values := "existingSecret: external-database\nusePasswordFile: true\n"
		if production {
			values += "image: {tag: 16.6.0-debian-12-r1}\n"
		}
		out, err := helmRender(t, "database", production, values)
		if err != nil {
			t.Fatalf("database render: %v\n%s", err, out)
		}
		r := decodeChart(t, out)
		if len(r.secrets) != 0 || len(r.stateful) != 1 {
			t.Fatal("external database credentials must not render a Secret")
		}
		pod := r.stateful[0].Spec.Template.Spec
		c := pod.Containers[0]
		checkSecretRef(t, c, "POSTGRES_USER", "external-database", "postgresql-orchestrator-username")
		checkSecretRef(t, c, "POSTGRES_DB", "external-database", "postgresql-orchestrator-db-name")
		if c.Resources.Limits.Cpu().IsZero() || c.Resources.Limits.Memory().IsZero() || c.StartupProbe == nil || c.ReadinessProbe == nil || c.LivenessProbe == nil || c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
			t.Fatal("database requires limits, probes and no privilege escalation")
		}
		passwordVolume := false
		for _, mount := range c.VolumeMounts {
			for _, volume := range pod.Volumes {
				if mount.Name == volume.Name && mount.MountPath == "/opt/bitnami/postgresql/secrets/" && volume.Secret != nil && volume.Secret.SecretName == "external-database" && len(volume.Secret.Items) > 0 && volume.Secret.Items[0].Key == "postgresql-orchestrator-password" && volume.Secret.Items[0].Path == "postgresql-password" {
					passwordVolume = true
				}
			}
		}
		if !passwordVolume {
			t.Fatal("password file volume must project legacy-compatible key to expected filename")
		}
		if production && len(pod.InitContainers) != 0 {
			t.Error("production must not run the legacy root volume-permissions init container")
		}
	}
	for _, override := range []string{"existingSecret: ''\n", "persistence: {enabled: false}\n", "postgresqlPassword: unsafe-inline\n", "image: {tag: 11.15.0-debian-10-r93}\n"} {
		if out, err := helmRender(t, "database", true, "image: {tag: 16.6.0-debian-12-r1}\n", override); err == nil {
			t.Fatalf("unsafe database production configuration accepted:\n%s", out)
		}
	}
	if out, err := helmRender(t, "database", false); err != nil {
		t.Fatalf("legacy development database chart no longer renders: %v\n%s", err, out)
	}
}
