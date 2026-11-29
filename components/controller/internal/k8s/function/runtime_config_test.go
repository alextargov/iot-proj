package function

import (
	"context"
	"reflect"
	"strings"
	"testing"

	op "github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func loadTestConfig(values map[string]string) (RuntimeConfig, error) {
	return runtimeConfigFromEnv(func(key string) (string, bool) { value, ok := values[key]; return value, ok })
}

func TestRuntimeConfigDefaults(t *testing.T) {
	config, err := loadTestConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(config, DefaultRuntimeConfig()) {
		t.Fatal("unset environment did not retain defaults")
	}
	if config.BuilderImage != "gcr.io/kaniko-project/executor:v1.23.2" || config.RegistrySecret != "docker-secret" || config.RegistrySecretKey != ".dockerconfigjson" {
		t.Fatal("unexpected registry or builder defaults")
	}
	assertResources(t, config.WorkloadResources, "100m", "128Mi", "128Mi", "1", "512Mi", "1Gi")
	assertResources(t, config.BuilderResources, "250m", "512Mi", "1Gi", "2", "2Gi", "8Gi")
	for _, probe := range []*core.Probe{config.WorkloadReadinessProbe, config.WorkloadLivenessProbe, config.WorkloadStartupProbe} {
		if !reflect.DeepEqual(probe.Exec.Command, []string{"node", "-e", "process.kill(1,0)"}) || probe.HTTPGet != nil || probe.TCPSocket != nil {
			t.Fatal("default probe must check process lifecycle, not assume an HTTP server")
		}
	}
}

func TestRuntimeConfigCustomSettings(t *testing.T) {
	config, err := loadTestConfig(map[string]string{
		"WIDGET_WORKLOAD_RESOURCES":            `{"requests":{"cpu":"200m","memory":"256Mi"},"limits":{"cpu":"1500m","memory":"768Mi"}}`,
		"WIDGET_BUILDER_RESOURCES":             `{"requests":{"cpu":"500m","memory":"768Mi","ephemeral-storage":"2Gi"},"limits":{"cpu":"3","memory":"3Gi","ephemeral-storage":"10Gi"}}`,
		"WIDGET_WORKLOAD_READINESS_PROBE":      `{"httpGet":{"path":"/ready","port":3000},"periodSeconds":7,"successThreshold":2}`,
		"WIDGET_WORKLOAD_LIVENESS_PROBE":       `{"tcpSocket":{"port":"http"},"failureThreshold":5}`,
		"WIDGET_WORKLOAD_STARTUP_PROBE":        `{"exec":{"command":["node","-e","process.exit(0)"]},"periodSeconds":3,"failureThreshold":60}`,
		"WIDGET_WORKLOAD_SECURITY_CONTEXT":     `{"runAsUser":2000,"runAsGroup":2000,"readOnlyRootFilesystem":false}`,
		"WIDGET_WORKLOAD_POD_SECURITY_CONTEXT": `{"runAsUser":2000,"runAsGroup":2000,"fsGroup":2000}`,
		"WIDGET_BUILDER_SECURITY_CONTEXT":      `{"capabilities":{"add":["CHOWN","DAC_OVERRIDE","FOWNER","SETGID","SETUID"]}}`,
		"WIDGET_REGISTRY_SECRET":               "registry-auth",
		"WIDGET_REGISTRY_SECRET_KEY":           "registry.json",
		"WIDGET_BUILDER_IMAGE":                 "private.example/kaniko/executor:v1.23.2",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertResources(t, config.WorkloadResources, "200m", "256Mi", "128Mi", "1500m", "768Mi", "1Gi")
	assertResources(t, config.BuilderResources, "500m", "768Mi", "2Gi", "3", "3Gi", "10Gi")
	if config.WorkloadReadinessProbe.Exec != nil || config.WorkloadReadinessProbe.HTTPGet == nil || config.WorkloadReadinessProbe.PeriodSeconds != 7 || config.WorkloadReadinessProbe.SuccessThreshold != 2 {
		t.Fatal("HTTP override did not replace only the default probe handler")
	}
	if config.WorkloadLivenessProbe.Exec != nil || config.WorkloadLivenessProbe.TCPSocket == nil || config.WorkloadLivenessProbe.FailureThreshold != 5 {
		t.Fatal("TCP override did not replace the default probe handler")
	}
	if *config.WorkloadSecurityContext.RunAsUser != 2000 || *config.WorkloadSecurityContext.ReadOnlyRootFilesystem || !*config.WorkloadSecurityContext.RunAsNonRoot || *config.WorkloadSecurityContext.AllowPrivilegeEscalation || !reflect.DeepEqual(config.WorkloadSecurityContext.Capabilities.Drop, []core.Capability{"ALL"}) {
		t.Fatal("partial security override unexpectedly removed defaults")
	}
	if *config.WorkloadPodSecurityContext.FSGroup != 2000 || *config.WorkloadPodSecurityContext.RunAsGroup != 2000 {
		t.Fatal("pod context override ignored")
	}
	if !reflect.DeepEqual(config.BuilderSecurityContext.Capabilities.Drop, []core.Capability{"ALL"}) || len(config.BuilderSecurityContext.Capabilities.Add) != 5 {
		t.Fatal("builder capability override did not retain default drop list")
	}
}

func TestRuntimeConfigInvalidEnvironment(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"WIDGET_WORKLOAD_RESOURCES", ""},
		{"WIDGET_WORKLOAD_RESOURCES", "null"},
		{"WIDGET_WORKLOAD_RESOURCES", "[]"},
		{"WIDGET_WORKLOAD_RESOURCES", "{"},
		{"WIDGET_WORKLOAD_RESOURCES", "{} {}"},
		{"WIDGET_WORKLOAD_RESOURCES", `{"unsupported":"sensitive-marker"}`},
		{"WIDGET_WORKLOAD_RESOURCES", `{"requests":{"cpu":"sensitive-marker"}}`},
		{"WIDGET_WORKLOAD_RESOURCES", `{"requests":{"cpu":"-1"}}`},
		{"WIDGET_WORKLOAD_RESOURCES", `{"requests":{"cpu":"0"}}`},
		{"WIDGET_WORKLOAD_RESOURCES", `{"limits":{"memory":"0"}}`},
		{"WIDGET_WORKLOAD_RESOURCES", `{"limits":{"ephemeral-storage":"0"}}`},
		{"WIDGET_WORKLOAD_RESOURCES", `{"limits":null}`},
		{"WIDGET_WORKLOAD_RESOURCES", `{"requests":{"cpu":"2"}}`},
		{"WIDGET_BUILDER_RESOURCES", `{"limits":{"memory":"100Mi"}}`},
		{"WIDGET_BUILDER_RESOURCES", `{"requests":{"invalid name":"1"}}`},
		{"WIDGET_BUILDER_RESOURCES", `{"requests":{"cpu":"1e999"},"limits":{"cpu":"1e999"}}`},
		{"WIDGET_BUILDER_RESOURCES", `{"claims":[{"name":"device"}]}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"exec":{"command":[]}}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"exec":{"command":[""]}}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"httpGet":{"port":0}}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"httpGet":{"port":65536}}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"httpGet":{"port":3000,"scheme":"FTP"}}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"httpGet":{"port":3000,"sensitive-marker":"value"}}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"tcpSocket":{"port":"invalid_port"}}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"grpc":{"port":0}}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"exec":{"command":["node"]},"tcpSocket":{"port":3000}}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"exec":{"command":["node"]},"periodSeconds":0}`},
		{"WIDGET_WORKLOAD_LIVENESS_PROBE", `{"exec":{"command":["node"]},"timeoutSeconds":-1}`},
		{"WIDGET_WORKLOAD_STARTUP_PROBE", `{"exec":{"command":["node"]},"failureThreshold":0}`},
		{"WIDGET_WORKLOAD_STARTUP_PROBE", `{"exec":{"command":["node"]},"successThreshold":2}`},
		{"WIDGET_WORKLOAD_LIVENESS_PROBE", `{"exec":{"command":["node"]},"initialDelaySeconds":-1}`},
		{"WIDGET_WORKLOAD_LIVENESS_PROBE", `{"exec":{"command":["node"]},"terminationGracePeriodSeconds":0}`},
		{"WIDGET_WORKLOAD_READINESS_PROBE", `{"exec":{"command":["node"]},"terminationGracePeriodSeconds":1}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"runAsUser":-1}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"runAsUser":0}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"runAsNonRoot":null}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"capabilities":null}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"capabilities":{"drop":null}}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"capabilities":{"add":["sensitive-marker"]}}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"procMount":"Unmasked"}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"windowsOptions":{}}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"privileged":true}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"seccompProfile":{"type":"invalid"}}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"seccompProfile":{"localhostProfile":"profile"}}`},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", `{"seccompProfile":{"type":"Localhost","localhostProfile":"../profile"}}`},
		{"WIDGET_WORKLOAD_POD_SECURITY_CONTEXT", `{"fsGroup":-1}`},
		{"WIDGET_WORKLOAD_POD_SECURITY_CONTEXT", `{"supplementalGroups":[-1]}`},
		{"WIDGET_WORKLOAD_POD_SECURITY_CONTEXT", `{"runAsUser":null}`},
		{"WIDGET_WORKLOAD_POD_SECURITY_CONTEXT", `{"fsGroupChangePolicy":"invalid"}`},
		{"WIDGET_WORKLOAD_POD_SECURITY_CONTEXT", `{"supplementalGroupsPolicy":"invalid"}`},
		{"WIDGET_WORKLOAD_POD_SECURITY_CONTEXT", `{"windowsOptions":{}}`},
		{"WIDGET_BUILDER_SECURITY_CONTEXT", `{"allowPrivilegeEscalation":"false"}`},
		{"WIDGET_REGISTRY_SECRET", ""},
		{"WIDGET_REGISTRY_SECRET", "invalid/name-sensitive-marker"},
		{"WIDGET_REGISTRY_SECRET", "UPPERCASE"},
		{"WIDGET_REGISTRY_SECRET_KEY", ""},
		{"WIDGET_REGISTRY_SECRET_KEY", ".."},
		{"WIDGET_REGISTRY_SECRET_KEY", "invalid/key-sensitive-marker"},
		{"WIDGET_BUILDER_IMAGE", ""},
		{"WIDGET_BUILDER_IMAGE", "registry.example/executor"},
		{"WIDGET_BUILDER_IMAGE", "registry.example/executor:latest"},
		{"WIDGET_BUILDER_IMAGE", "registry.example/executor:"},
		{"WIDGET_BUILDER_IMAGE", "https://sensitive-marker/executor:v1"},
		{"WIDGET_BUILDER_IMAGE", "registry.example/executor:v1\nsensitive-marker"},
		{"WIDGET_BUILDER_IMAGE", "INVALID-REPOSITORY:v1"},
		{"WIDGET_BUILDER_IMAGE", "registry.example/executor:invalid!"},
		{"WIDGET_BUILDER_IMAGE", "registry.example//executor:v1"},
		{"WIDGET_BUILDER_IMAGE", "registry.example/executor@sha256:invalid"},
		{"WIDGET_BUILDER_IMAGE", "registry.example/executor@sha256:1234@sha256:1234"},
	} {
		t.Run(tc.name+"/"+tc.value, func(t *testing.T) {
			_, err := loadTestConfig(map[string]string{tc.name: tc.value})
			if err == nil {
				t.Fatal("invalid configuration accepted")
			}
			if !strings.HasPrefix(err.Error(), tc.name+":") || strings.Contains(err.Error(), "sensitive-marker") {
				t.Fatalf("error must identify variable without exposing its contents: %s", err)
			}
		})
	}
}

func TestPinnedBuilderImageReferences(t *testing.T) {
	for _, image := range []string{
		DefaultBuilderImage,
		"registry.example:5000/mirrors/kaniko-executor:v1.23.2",
		"executor:version_1",
		"registry.example/executor@sha256:" + strings.Repeat("a", 64),
		"registry.example/executor:latest@sha256:" + strings.Repeat("a", 64),
		"[2001:db8::1]:5000/executor:v1",
	} {
		if _, err := loadTestConfig(map[string]string{"WIDGET_BUILDER_IMAGE": image}); err != nil {
			t.Fatalf("valid pinned image rejected: %s: %v", image, err)
		}
	}
}

func TestLoadRuntimeConfigFromEnvRejectsInvalidSetting(t *testing.T) {
	t.Setenv("WIDGET_WORKLOAD_RESOURCES", `{"unknown":"credential-must-not-be-logged"}`)
	_, err := LoadRuntimeConfigFromEnv()
	if err == nil || !strings.HasPrefix(err.Error(), "WIDGET_WORKLOAD_RESOURCES:") || strings.Contains(err.Error(), "credential-must-not-be-logged") {
		t.Fatalf("invalid environment must fail without disclosing its value: %v", err)
	}
}

func TestRuntimeProfilesAppliedToFakeClientResources(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{name: "default"},
		{name: "custom", env: map[string]string{
			"WIDGET_WORKLOAD_RESOURCES":            `{"requests":{"cpu":"200m","memory":"256Mi","ephemeral-storage":"256Mi"},"limits":{"cpu":"2","memory":"1Gi","ephemeral-storage":"2Gi"}}`,
			"WIDGET_BUILDER_RESOURCES":             `{"requests":{"cpu":"500m","memory":"1Gi","ephemeral-storage":"2Gi"},"limits":{"cpu":"4","memory":"4Gi","ephemeral-storage":"12Gi"}}`,
			"WIDGET_WORKLOAD_READINESS_PROBE":      `{"httpGet":{"path":"/ready","port":3000}}`,
			"WIDGET_WORKLOAD_LIVENESS_PROBE":       `{"tcpSocket":{"port":3000}}`,
			"WIDGET_WORKLOAD_STARTUP_PROBE":        `{"httpGet":{"path":"/started","port":"http"},"failureThreshold":60}`,
			"WIDGET_WORKLOAD_SECURITY_CONTEXT":     `{"runAsUser":2000,"runAsGroup":2000,"readOnlyRootFilesystem":false}`,
			"WIDGET_WORKLOAD_POD_SECURITY_CONTEXT": `{"runAsUser":2000,"runAsGroup":2000,"fsGroup":2000}`,
			"WIDGET_BUILDER_SECURITY_CONTEXT":      `{"capabilities":{"add":["CHOWN","DAC_OVERRIDE","FOWNER","SETGID","SETUID"]}}`,
			"WIDGET_REGISTRY_SECRET":               "custom-registry",
			"WIDGET_REGISTRY_SECRET_KEY":           "custom-config",
			"WIDGET_BUILDER_IMAGE":                 "custom.example/executor:v1.23.2",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, err := loadTestConfig(tc.env)
			if err != nil {
				t.Fatal(err)
			}
			cli, application := newRuntimeFakeClient(t)
			builder := NewFunctionBuilder(cli, "registry/widgets-")
			if tc.name == "custom" {
				builder = NewFunctionBuilder(cli, "registry/widgets-", WithRuntimeConfig(config))
			}
			ctx := context.Background()
			for retry := 0; retry < 2; retry++ {
				if err := builder.DeployImageBuilderWithOwner(ctx, application); err != nil {
					t.Fatal(err)
				}
				if err := builder.PushFunctionDeploymentWithOwner(ctx, application); err != nil {
					t.Fatal(err)
				}
			}
			pod := &core.Pod{}
			if err := cli.Get(ctx, client.ObjectKey{Namespace: application.Namespace, Name: op.BuilderName(application)}, pod); err != nil {
				t.Fatal(err)
			}
			if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken || pod.Spec.RestartPolicy != core.RestartPolicyNever || pod.Spec.ActiveDeadlineSeconds == nil || *pod.Spec.ActiveDeadlineSeconds != 900 {
				t.Fatal("builder must have no service account token, no restart, and a 900-second deadline")
			}
			assertPullSecret(t, pod.Spec.ImagePullSecrets, config.RegistrySecret)
			container := pod.Spec.Containers[0]
			if container.Image != config.BuilderImage || !reflect.DeepEqual(container.Resources, config.BuilderResources) || !reflect.DeepEqual(container.SecurityContext, config.BuilderSecurityContext) {
				t.Fatal("builder policy was not applied")
			}
			if *container.SecurityContext.RunAsUser != 0 || *container.SecurityContext.Privileged || *container.SecurityContext.AllowPrivilegeEscalation || *container.SecurityContext.ReadOnlyRootFilesystem || container.SecurityContext.SeccompProfile.Type != core.SeccompProfileTypeRuntimeDefault {
				t.Fatal("builder must retain the constrained root/writable filesystem exception")
			}
			foundSecret, foundMount := false, false
			for _, volume := range pod.Spec.Volumes {
				if volume.Name == "docker-secret" {
					foundSecret = volume.Secret != nil && volume.Secret.SecretName == config.RegistrySecret && reflect.DeepEqual(volume.Secret.Items, []core.KeyToPath{{Key: config.RegistrySecretKey, Path: "config.json"}})
				}
			}
			for _, mount := range container.VolumeMounts {
				if mount.Name == "docker-secret" {
					foundMount = mount.ReadOnly && mount.MountPath == "/kaniko/.docker/config.json" && mount.SubPath == "config.json"
				}
			}
			if !foundSecret || !foundMount {
				t.Fatal("registry credential key must be projected to Kaniko config.json read-only")
			}
			deployment := &apps.Deployment{}
			if err := cli.Get(ctx, client.ObjectKeyFromObject(application), deployment); err != nil {
				t.Fatal(err)
			}
			workload := deployment.Spec.Template.Spec
			container = workload.Containers[0]
			if workload.AutomountServiceAccountToken == nil || *workload.AutomountServiceAccountToken {
				t.Fatal("workload must not receive a service account token")
			}
			assertPullSecret(t, workload.ImagePullSecrets, config.RegistrySecret)
			if !reflect.DeepEqual(workload.SecurityContext, config.WorkloadPodSecurityContext) || !reflect.DeepEqual(container.SecurityContext, config.WorkloadSecurityContext) || !reflect.DeepEqual(container.Resources, config.WorkloadResources) {
				t.Fatal("workload resource/security policy was not applied")
			}
			if !reflect.DeepEqual(container.ReadinessProbe, config.WorkloadReadinessProbe) || !reflect.DeepEqual(container.LivenessProbe, config.WorkloadLivenessProbe) || !reflect.DeepEqual(container.StartupProbe, config.WorkloadStartupProbe) {
				t.Fatal("workload probes were not applied")
			}
			if len(workload.Volumes) != 1 || workload.Volumes[0].Name != "tmp" || workload.Volumes[0].EmptyDir == nil || workload.Volumes[0].EmptyDir.SizeLimit == nil || workload.Volumes[0].EmptyDir.SizeLimit.Cmp(resource.MustParse("128Mi")) != 0 {
				t.Fatal("workload requires a size-bounded tmp emptyDir")
			}
			if !reflect.DeepEqual(container.VolumeMounts, []core.VolumeMount{{Name: "tmp", MountPath: "/tmp"}}) {
				t.Fatal("writable tmp was not mounted")
			}
			if tc.name == "default" {
				security := container.SecurityContext
				if *security.RunAsUser != 1000 || *security.RunAsGroup != 1000 || !*security.RunAsNonRoot || !*security.ReadOnlyRootFilesystem || *security.Privileged || *security.AllowPrivilegeEscalation || !reflect.DeepEqual(security.Capabilities.Drop, []core.Capability{"ALL"}) || len(security.Capabilities.Add) != 0 || security.SeccompProfile.Type != core.SeccompProfileTypeRuntimeDefault {
					t.Fatal("workload default security guards missing")
				}
			}
			pods := &core.PodList{}
			if err := cli.List(ctx, pods); err != nil || len(pods.Items) != 1 {
				t.Fatalf("retries duplicated builder pods: %v", err)
			}
		})
	}
}

func TestRuntimeConfigSnapshotsAndDeploymentPolicyUpdates(t *testing.T) {
	cli, application := newRuntimeFakeClient(t)
	config := DefaultRuntimeConfig()
	builder := NewFunctionBuilder(cli, "", WithRuntimeConfig(config))
	*config.WorkloadSecurityContext.RunAsUser = 9999
	config.WorkloadResources.Limits[core.ResourceCPU] = resource.MustParse("9")
	if *builder.runtime.WorkloadSecurityContext.RunAsUser != 1000 || builder.runtime.WorkloadResources.Limits.Cpu().Cmp(resource.MustParse("1")) != 0 {
		t.Fatal("builder policy aliases caller config")
	}
	ctx := context.Background()
	if err := builder.DeployImageBuilderWithOwner(ctx, application); err != nil {
		t.Fatal(err)
	}
	if err := builder.PushFunctionDeploymentWithOwner(ctx, application); err != nil {
		t.Fatal(err)
	}
	updated, err := loadTestConfig(map[string]string{
		"WIDGET_WORKLOAD_RESOURCES": `{"limits":{"cpu":"2"}}`,
		"WIDGET_BUILDER_RESOURCES":  `{"limits":{"cpu":"3"}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	updatedBuilder := NewFunctionBuilder(cli, "", WithRuntimeConfig(updated))
	if err := updatedBuilder.PushFunctionDeploymentWithOwner(ctx, application); err != nil {
		t.Fatal(err)
	}
	deployment := &apps.Deployment{}
	if err := cli.Get(ctx, client.ObjectKeyFromObject(application), deployment); err != nil {
		t.Fatal(err)
	}
	if deployment.Spec.Template.Spec.Containers[0].Resources.Limits.Cpu().Cmp(resource.MustParse("2")) != 0 {
		t.Fatal("existing deployment did not converge to new policy")
	}
	if err := updatedBuilder.DeployImageBuilderWithOwner(ctx, application); err != nil {
		t.Fatal(err)
	}
	pod := &core.Pod{}
	if err := cli.Get(ctx, client.ObjectKey{Namespace: application.Namespace, Name: op.BuilderName(application)}, pod); err != nil {
		t.Fatal(err)
	}
	if pod.Spec.Containers[0].Resources.Limits.Cpu().Cmp(resource.MustParse("2")) != 0 {
		t.Fatal("policy change must not recreate or mutate the existing run's builder")
	}
	application.Spec.RunID = "run-2"
	if err := updatedBuilder.DeployImageBuilderWithOwner(ctx, application); err != nil {
		t.Fatal(err)
	}
	if err := cli.Get(ctx, client.ObjectKey{Namespace: application.Namespace, Name: op.BuilderName(application)}, pod); err != nil {
		t.Fatal(err)
	}
	if pod.Spec.Containers[0].Resources.Limits.Cpu().Cmp(resource.MustParse("3")) != 0 {
		t.Fatal("new run did not use updated builder policy")
	}
}

func newRuntimeFakeClient(t *testing.T) (client.Client, *op.Application) {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, register := range []func(*runtime.Scheme) error{op.AddToScheme, core.AddToScheme, apps.AddToScheme} {
		if err := register(scheme); err != nil {
			t.Fatal(err)
		}
	}
	application := &op.Application{ObjectMeta: metav1.ObjectMeta{Name: "widget", Namespace: "test", UID: types.UID("owner"), Generation: 1}, Spec: op.ApplicationSpec{WidgetID: "widget", TenantID: "tenant", RunID: "run-1", ReplicasCount: 1}}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(application).Build(), application
}

func assertPullSecret(t *testing.T, refs []core.LocalObjectReference, name string) {
	t.Helper()
	if !reflect.DeepEqual(refs, []core.LocalObjectReference{{Name: name}}) {
		t.Fatal("image pull secret does not match the registry secret")
	}
}

func assertResources(t *testing.T, got core.ResourceRequirements, cpuRequest, memoryRequest, diskRequest, cpuLimit, memoryLimit, diskLimit string) {
	t.Helper()
	want := resources(cpuRequest, memoryRequest, diskRequest, cpuLimit, memoryLimit, diskLimit)
	for _, pair := range []struct{ got, want core.ResourceList }{{got.Requests, want.Requests}, {got.Limits, want.Limits}} {
		for name, quantity := range pair.want {
			if actual := pair.got[name]; actual.Cmp(quantity) != 0 {
				t.Fatalf("unexpected %s resource: got %s, want %s", name, actual.String(), quantity.String())
			}
		}
	}
}
