package function

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strings"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	DefaultBuilderImage          = "gcr.io/kaniko-project/executor:v1.23.2"
	BuilderDeadlineSeconds int64 = 900
)

var (
	imageRepositoryPattern = regexp.MustCompile(`^(?:(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?)*(?::[0-9]+)?|\[[a-fA-F0-9:]+\](?::[0-9]+)?)/)?[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)
	imageTagPattern        = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)
	imageDigestPattern     = regexp.MustCompile(`^sha256:[a-fA-F0-9]{64}$`)
)

// RuntimeConfig is the operator-wide policy for newly built widget workloads.
// JSON environment overrides merge with defaults; probe handlers are replaced.
type RuntimeConfig struct {
	WorkloadResources          core.ResourceRequirements
	BuilderResources           core.ResourceRequirements
	WorkloadReadinessProbe     *core.Probe
	WorkloadLivenessProbe      *core.Probe
	WorkloadStartupProbe       *core.Probe
	WorkloadSecurityContext    *core.SecurityContext
	WorkloadPodSecurityContext *core.PodSecurityContext
	BuilderSecurityContext     *core.SecurityContext
	RegistrySecret             string
	RegistrySecretKey          string
	BuilderImage               string
}

func ptr[T any](v T) *T { return &v }

func DefaultRuntimeConfig() RuntimeConfig {
	processProbe := func(period, failures int32) *core.Probe {
		return &core.Probe{
			ProbeHandler:  core.ProbeHandler{Exec: &core.ExecAction{Command: []string{"node", "-e", "process.kill(1,0)"}}},
			PeriodSeconds: period, TimeoutSeconds: 5, SuccessThreshold: 1, FailureThreshold: failures,
		}
	}
	return RuntimeConfig{
		WorkloadResources:      resources("100m", "128Mi", "128Mi", "1", "512Mi", "1Gi"),
		BuilderResources:       resources("250m", "512Mi", "1Gi", "2", "2Gi", "8Gi"),
		WorkloadReadinessProbe: processProbe(10, 3),
		WorkloadLivenessProbe:  processProbe(20, 3),
		WorkloadStartupProbe:   processProbe(5, 30),
		WorkloadSecurityContext: &core.SecurityContext{
			RunAsUser: ptr(int64(1000)), RunAsGroup: ptr(int64(1000)), RunAsNonRoot: ptr(true),
			Privileged: ptr(false), AllowPrivilegeEscalation: ptr(false), ReadOnlyRootFilesystem: ptr(true),
			Capabilities:   &core.Capabilities{Drop: []core.Capability{"ALL"}},
			SeccompProfile: &core.SeccompProfile{Type: core.SeccompProfileTypeRuntimeDefault},
		},
		WorkloadPodSecurityContext: &core.PodSecurityContext{
			RunAsUser: ptr(int64(1000)), RunAsGroup: ptr(int64(1000)), RunAsNonRoot: ptr(true), FSGroup: ptr(int64(1000)),
			SeccompProfile: &core.SeccompProfile{Type: core.SeccompProfileTypeRuntimeDefault},
		},
		// Kaniko must unpack/chown the base image and execute its Dockerfile.
		// Keep only filesystem ownership/access and UID/GID switching capabilities.
		BuilderSecurityContext: &core.SecurityContext{
			RunAsUser: ptr(int64(0)), RunAsGroup: ptr(int64(0)), RunAsNonRoot: ptr(false),
			Privileged: ptr(false), AllowPrivilegeEscalation: ptr(false), ReadOnlyRootFilesystem: ptr(false),
			Capabilities: &core.Capabilities{
				Drop: []core.Capability{"ALL"},
				Add:  []core.Capability{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "SETGID", "SETUID", "SETFCAP"},
			},
			SeccompProfile: &core.SeccompProfile{Type: core.SeccompProfileTypeRuntimeDefault},
		},
		RegistrySecret: SECRET_DOCKER_AUTH, RegistrySecretKey: ".dockerconfigjson", BuilderImage: DefaultBuilderImage,
	}
}

func resources(cpuRequest, memoryRequest, diskRequest, cpuLimit, memoryLimit, diskLimit string) core.ResourceRequirements {
	return core.ResourceRequirements{
		Requests: core.ResourceList{core.ResourceCPU: resource.MustParse(cpuRequest), core.ResourceMemory: resource.MustParse(memoryRequest), core.ResourceEphemeralStorage: resource.MustParse(diskRequest)},
		Limits:   core.ResourceList{core.ResourceCPU: resource.MustParse(cpuLimit), core.ResourceMemory: resource.MustParse(memoryLimit), core.ResourceEphemeralStorage: resource.MustParse(diskLimit)},
	}
}

// LoadRuntimeConfigFromEnv fails closed before controller registration. Errors
// identify the variable and rule, but never include its value or decoder errors
// (which can contain credential-like input or unknown JSON field names).
func LoadRuntimeConfigFromEnv() (RuntimeConfig, error) {
	return runtimeConfigFromEnv(os.LookupEnv)
}

func runtimeConfigFromEnv(lookup func(string) (string, bool)) (RuntimeConfig, error) {
	c := DefaultRuntimeConfig()
	jsonSettings := []struct {
		name   string
		target any
	}{
		{"WIDGET_WORKLOAD_RESOURCES", &c.WorkloadResources},
		{"WIDGET_BUILDER_RESOURCES", &c.BuilderResources},
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", c.WorkloadSecurityContext},
		{"WIDGET_WORKLOAD_POD_SECURITY_CONTEXT", c.WorkloadPodSecurityContext},
		{"WIDGET_BUILDER_SECURITY_CONTEXT", c.BuilderSecurityContext},
	}
	for _, setting := range jsonSettings {
		if value, ok := lookup(setting.name); ok {
			if err := decodeConfigObject(value, setting.target); err != nil {
				return RuntimeConfig{}, fmt.Errorf("%s: expected one JSON object with only supported Kubernetes fields", setting.name)
			}
		}
	}
	for _, setting := range []struct {
		name  string
		probe *core.Probe
	}{
		{"WIDGET_WORKLOAD_READINESS_PROBE", c.WorkloadReadinessProbe},
		{"WIDGET_WORKLOAD_LIVENESS_PROBE", c.WorkloadLivenessProbe},
		{"WIDGET_WORKLOAD_STARTUP_PROBE", c.WorkloadStartupProbe},
	} {
		if value, ok := lookup(setting.name); ok {
			setting.probe.ProbeHandler = core.ProbeHandler{}
			if err := decodeConfigObject(value, setting.probe); err != nil {
				return RuntimeConfig{}, fmt.Errorf("%s: expected one JSON object with only supported Kubernetes fields", setting.name)
			}
		}
	}
	for _, setting := range []struct {
		name   string
		target *string
	}{
		{"WIDGET_REGISTRY_SECRET", &c.RegistrySecret},
		{"WIDGET_REGISTRY_SECRET_KEY", &c.RegistrySecretKey},
		{"WIDGET_BUILDER_IMAGE", &c.BuilderImage},
	} {
		if value, ok := lookup(setting.name); ok {
			*setting.target = value
		}
	}
	if err := c.Validate(); err != nil {
		return RuntimeConfig{}, err
	}
	return c, nil
}

func decodeConfigObject(value string, target any) error {
	if !strings.HasPrefix(strings.TrimSpace(value), "{") {
		return errors.New("not an object")
	}
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}

func (c RuntimeConfig) Validate() error {
	for _, setting := range []struct {
		name      string
		resources core.ResourceRequirements
	}{
		{"WIDGET_WORKLOAD_RESOURCES", c.WorkloadResources},
		{"WIDGET_BUILDER_RESOURCES", c.BuilderResources},
	} {
		if err := validateResources(setting.resources); err != nil {
			return fmt.Errorf("%s: %s", setting.name, err)
		}
	}
	for _, setting := range []struct {
		name      string
		probe     *core.Probe
		readiness bool
	}{
		{"WIDGET_WORKLOAD_READINESS_PROBE", c.WorkloadReadinessProbe, true},
		{"WIDGET_WORKLOAD_LIVENESS_PROBE", c.WorkloadLivenessProbe, false},
		{"WIDGET_WORKLOAD_STARTUP_PROBE", c.WorkloadStartupProbe, false},
	} {
		if err := validateProbe(setting.probe, setting.readiness); err != nil {
			return fmt.Errorf("%s: %s", setting.name, err)
		}
	}
	for _, setting := range []struct {
		name    string
		context *core.SecurityContext
	}{
		{"WIDGET_WORKLOAD_SECURITY_CONTEXT", c.WorkloadSecurityContext},
		{"WIDGET_BUILDER_SECURITY_CONTEXT", c.BuilderSecurityContext},
	} {
		if err := validateSecurityContext(setting.context); err != nil {
			return fmt.Errorf("%s: %s", setting.name, err)
		}
	}
	pod := c.WorkloadPodSecurityContext
	if pod == nil || pod.RunAsUser == nil || pod.RunAsGroup == nil || pod.RunAsNonRoot == nil || pod.FSGroup == nil || pod.SeccompProfile == nil {
		return errors.New("WIDGET_WORKLOAD_POD_SECURITY_CONTEXT: required default security fields cannot be null")
	}
	if err := validateIDs(pod.RunAsUser, pod.RunAsGroup, pod.RunAsNonRoot); err != nil {
		return fmt.Errorf("WIDGET_WORKLOAD_POD_SECURITY_CONTEXT: %s", err)
	}
	if *pod.FSGroup < 0 {
		return errors.New("WIDGET_WORKLOAD_POD_SECURITY_CONTEXT: fsGroup must be nonnegative")
	}
	for _, group := range pod.SupplementalGroups {
		if group < 0 {
			return errors.New("WIDGET_WORKLOAD_POD_SECURITY_CONTEXT: supplementalGroups must be nonnegative")
		}
	}
	if err := validateSeccomp(pod.SeccompProfile); err != nil {
		return fmt.Errorf("WIDGET_WORKLOAD_POD_SECURITY_CONTEXT: %s", err)
	}
	if pod.FSGroupChangePolicy != nil && *pod.FSGroupChangePolicy != core.FSGroupChangeAlways && *pod.FSGroupChangePolicy != core.FSGroupChangeOnRootMismatch {
		return errors.New("WIDGET_WORKLOAD_POD_SECURITY_CONTEXT: invalid fsGroupChangePolicy")
	}
	if pod.SupplementalGroupsPolicy != nil && *pod.SupplementalGroupsPolicy != core.SupplementalGroupsPolicyMerge && *pod.SupplementalGroupsPolicy != core.SupplementalGroupsPolicyStrict {
		return errors.New("WIDGET_WORKLOAD_POD_SECURITY_CONTEXT: invalid supplementalGroupsPolicy")
	}
	if pod.WindowsOptions != nil {
		return errors.New("WIDGET_WORKLOAD_POD_SECURITY_CONTEXT: Windows options are not supported by this Linux runtime")
	}
	if len(validation.IsDNS1123Subdomain(c.RegistrySecret)) != 0 {
		return errors.New("WIDGET_REGISTRY_SECRET: must be a nonempty DNS subdomain name")
	}
	if c.RegistrySecretKey == "" || len(validation.IsConfigMapKey(c.RegistrySecretKey)) != 0 || c.RegistrySecretKey == "." || c.RegistrySecretKey == ".." {
		return errors.New("WIDGET_REGISTRY_SECRET_KEY: must be a valid nonempty Secret data key")
	}
	if !validPinnedImage(c.BuilderImage) {
		return errors.New("WIDGET_BUILDER_IMAGE: must be a valid container image with an explicit non-latest tag or SHA-256 digest")
	}
	return nil
}

func validPinnedImage(image string) bool {
	parts := strings.Split(image, "@")
	if len(parts) > 2 || (len(parts) == 2 && !imageDigestPattern.MatchString(parts[1])) {
		return false
	}
	repository := parts[0]
	hasDigest := len(parts) == 2
	if colon := strings.LastIndex(repository, ":"); colon > strings.LastIndex(repository, "/") {
		tag := repository[colon+1:]
		if !imageTagPattern.MatchString(tag) || (tag == "latest" && !hasDigest) {
			return false
		}
		repository = repository[:colon]
	} else if !hasDigest {
		return false
	}
	return len(repository) <= 255 && imageRepositoryPattern.MatchString(repository)
}

func validateResources(r core.ResourceRequirements) error {
	if len(r.Claims) != 0 {
		return errors.New("resource claims are not supported")
	}
	for _, list := range []core.ResourceList{r.Requests, r.Limits} {
		for name, quantity := range list {
			if len(validation.IsQualifiedName(string(name))) != 0 {
				return errors.New("resource names must be valid qualified names")
			}
			value := quantity.AsApproximateFloat64()
			if quantity.Sign() < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
				return errors.New("resource quantities must be finite and nonnegative")
			}
		}
		for _, name := range []core.ResourceName{core.ResourceCPU, core.ResourceMemory, core.ResourceEphemeralStorage} {
			q, ok := list[name]
			if !ok || q.Sign() <= 0 {
				return errors.New("cpu, memory, and ephemeral-storage requests and limits must be positive")
			}
		}
	}
	for name, request := range r.Requests {
		if limit, ok := r.Limits[name]; ok && request.Cmp(limit) > 0 {
			return errors.New("resource requests must not exceed limits")
		}
	}
	return nil
}

func validateProbe(p *core.Probe, readiness bool) error {
	if p == nil {
		return errors.New("probe cannot be null")
	}
	handlers := 0
	if p.Exec != nil {
		handlers++
		if len(p.Exec.Command) == 0 || p.Exec.Command[0] == "" {
			return errors.New("exec probe requires a command")
		}
	}
	if p.HTTPGet != nil {
		handlers++
		if !validProbePort(p.HTTPGet.Port) || (p.HTTPGet.Scheme != "" && p.HTTPGet.Scheme != core.URISchemeHTTP && p.HTTPGet.Scheme != core.URISchemeHTTPS) {
			return errors.New("HTTP probe requires a valid port and HTTP/HTTPS scheme")
		}
	}
	if p.TCPSocket != nil {
		handlers++
		if !validProbePort(p.TCPSocket.Port) {
			return errors.New("TCP probe requires a valid port")
		}
	}
	if p.GRPC != nil {
		handlers++
		if p.GRPC.Port < 1 || p.GRPC.Port > 65535 {
			return errors.New("gRPC probe requires a valid port")
		}
	}
	if handlers != 1 {
		return errors.New("probe must have exactly one handler")
	}
	if p.InitialDelaySeconds < 0 || p.TimeoutSeconds < 1 || p.PeriodSeconds < 1 || p.SuccessThreshold < 1 || p.FailureThreshold < 1 {
		return errors.New("probe delay must be nonnegative and timing/thresholds positive")
	}
	if !readiness && p.SuccessThreshold != 1 {
		return errors.New("liveness/startup successThreshold must be 1")
	}
	if p.TerminationGracePeriodSeconds != nil && (readiness || *p.TerminationGracePeriodSeconds < 1) {
		return errors.New("terminationGracePeriodSeconds is only supported for liveness/startup and must be positive")
	}
	return nil
}

func validProbePort(port intstr.IntOrString) bool {
	if port.Type == intstr.Int {
		return port.IntVal >= 1 && port.IntVal <= 65535
	}
	return port.Type == intstr.String && port.StrVal != "" && len(validation.IsValidPortName(port.StrVal)) == 0
}

func validateSecurityContext(c *core.SecurityContext) error {
	if c == nil || c.RunAsUser == nil || c.RunAsGroup == nil || c.RunAsNonRoot == nil || c.Privileged == nil || c.AllowPrivilegeEscalation == nil || c.ReadOnlyRootFilesystem == nil || c.Capabilities == nil || c.SeccompProfile == nil {
		return errors.New("required default security fields cannot be null; use explicit overrides")
	}
	if err := validateIDs(c.RunAsUser, c.RunAsGroup, c.RunAsNonRoot); err != nil {
		return err
	}
	if *c.Privileged && !*c.AllowPrivilegeEscalation {
		return errors.New("privileged cannot be combined with allowPrivilegeEscalation=false")
	}
	if c.Capabilities.Drop == nil {
		return errors.New("capabilities.drop cannot be null; use an explicit list")
	}
	// Names are Linux capability constants without the CAP_ prefix.
	const capabilities = " ALL CHOWN DAC_OVERRIDE DAC_READ_SEARCH FOWNER FSETID KILL SETGID SETUID SETPCAP LINUX_IMMUTABLE NET_BIND_SERVICE NET_BROADCAST NET_ADMIN NET_RAW IPC_LOCK IPC_OWNER SYS_MODULE SYS_RAWIO SYS_CHROOT SYS_PTRACE SYS_PACCT SYS_ADMIN SYS_BOOT SYS_NICE SYS_RESOURCE SYS_TIME SYS_TTY_CONFIG MKNOD LEASE AUDIT_WRITE AUDIT_CONTROL SETFCAP MAC_OVERRIDE MAC_ADMIN SYSLOG WAKE_ALARM BLOCK_SUSPEND AUDIT_READ PERFMON BPF CHECKPOINT_RESTORE "
	for _, list := range [][]core.Capability{c.Capabilities.Add, c.Capabilities.Drop} {
		for _, capability := range list {
			if capability == "" || strings.ContainsAny(string(capability), " \t\r\n") || !strings.Contains(capabilities, " "+string(capability)+" ") {
				return errors.New("capabilities must use supported Linux capability names")
			}
		}
	}
	if c.ProcMount != nil && *c.ProcMount != core.DefaultProcMount {
		return errors.New("only the default procMount is supported by this runtime")
	}
	if c.WindowsOptions != nil {
		return errors.New("Windows options are not supported by this Linux runtime")
	}
	return validateSeccomp(c.SeccompProfile)
}

func validateIDs(uid, gid *int64, nonRoot *bool) error {
	if (uid != nil && *uid < 0) || (gid != nil && *gid < 0) {
		return errors.New("runAsUser and runAsGroup must be nonnegative")
	}
	if nonRoot != nil && *nonRoot && uid != nil && *uid == 0 {
		return errors.New("runAsNonRoot cannot be combined with runAsUser=0")
	}
	return nil
}

func validateSeccomp(p *core.SeccompProfile) error {
	switch p.Type {
	case core.SeccompProfileTypeRuntimeDefault, core.SeccompProfileTypeUnconfined:
		if p.LocalhostProfile != nil {
			return errors.New("localhostProfile requires seccomp type Localhost")
		}
	case core.SeccompProfileTypeLocalhost:
		if p.LocalhostProfile == nil || *p.LocalhostProfile == "" || strings.HasPrefix(*p.LocalhostProfile, "/") {
			return errors.New("seccomp Localhost requires a relative localhostProfile path")
		}
		for _, component := range strings.Split(*p.LocalhostProfile, "/") {
			if component == ".." {
				return errors.New("seccomp localhostProfile cannot traverse directories")
			}
		}
	default:
		return errors.New("seccomp type must be RuntimeDefault, Localhost, or Unconfined")
	}
	return nil
}

func (c RuntimeConfig) deepCopy() RuntimeConfig {
	c.WorkloadResources = *c.WorkloadResources.DeepCopy()
	c.BuilderResources = *c.BuilderResources.DeepCopy()
	c.WorkloadReadinessProbe = c.WorkloadReadinessProbe.DeepCopy()
	c.WorkloadLivenessProbe = c.WorkloadLivenessProbe.DeepCopy()
	c.WorkloadStartupProbe = c.WorkloadStartupProbe.DeepCopy()
	c.WorkloadSecurityContext = c.WorkloadSecurityContext.DeepCopy()
	c.WorkloadPodSecurityContext = c.WorkloadPodSecurityContext.DeepCopy()
	c.BuilderSecurityContext = c.BuilderSecurityContext.DeepCopy()
	return c
}

// WithRuntimeConfig accepts a validated policy and snapshots it so callers and
// concurrent reconciles cannot mutate one another's pod specifications.
func WithRuntimeConfig(config RuntimeConfig) func(*app) {
	return func(a *app) { a.runtime = config.deepCopy() }
}
