package function

import (
	"context"
	"fmt"
	opv1alpha1 "github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	apiv1 "k8s.io/api/core/v1"
	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sort"
)

type app struct {
	k8sClient client.Client
	// imagePrefix is prepended to the per-widget image tag, e.g.
	// "alextargov/iot-". Workload tags identify the run and spec generation.
	imagePrefix string
	runtime     RuntimeConfig
}

const BUILD_IMAGE = DefaultBuilderImage
const CONFIGMAP_DOCKERFILE = "dockerfile-config"
const CONFIGMAP_PACKAGE_JSON = "packagejson-config"
const SECRET_DOCKER_AUTH = "docker-secret"

// DefaultImagePrefix is used when no image prefix is configured.
const DefaultImagePrefix = "alextargov/iot-"

var log = ctrl.Log.WithName("application_code")

func NewFunctionBuilder(k8sClient client.Client, imagePrefix string, options ...func(*app)) *app {
	if imagePrefix == "" {
		imagePrefix = DefaultImagePrefix
	}
	builder := &app{
		k8sClient:   k8sClient,
		imagePrefix: imagePrefix,
		runtime:     DefaultRuntimeConfig(),
	}
	for _, option := range options {
		option(builder)
	}
	return builder
}

// executionImage identifies both the logical run and the submitted spec generation.
func (c *app) executionImage(application *opv1alpha1.Application) string {
	return fmt.Sprintf("%s%s:%s", c.imagePrefix, application.Name, opv1alpha1.ArtifactKey(application))
}

// newOwnerReference creates an owner reference to the Application CR for garbage collection
func newOwnerReference(app *opv1alpha1.Application) metav1.OwnerReference {
	return *metav1.NewControllerRef(app, opv1alpha1.GroupVersion.WithKind("Application"))
}

func (c *app) DeployCodeConfigmapWithOwner(ctx context.Context, application *opv1alpha1.Application, contents string) error {
	cmData := make(map[string]string, 0)
	cmData["server.js"] = contents

	newConfigMap := &apiv1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:            opv1alpha1.CodeName(application),
			Namespace:       application.Namespace,
			Labels:          opv1alpha1.ExecutionLabels(application, "source"),
			OwnerReferences: []metav1.OwnerReference{newOwnerReference(application)},
		},
		Data: cmData,
	}

	_, err := controllerutil.CreateOrUpdate(ctx, c.k8sClient, newConfigMap, func() error {
		newConfigMap.Data = cmData
		newConfigMap.Labels = opv1alpha1.ExecutionLabels(application, "source")
		return controllerutil.SetControllerReference(application, newConfigMap, c.k8sClient.Scheme())
	})
	if err != nil {
		return err
	}
	return c.pruneSources(ctx, application)
}

// Prune independently of successful builder creation: quota/RBAC failures must
// not leave an unbounded source ConfigMap for every explicit retry.
func (c *app) pruneSources(ctx context.Context, application *opv1alpha1.Application) error {
	items := &apiv1.ConfigMapList{}
	if err := c.k8sClient.List(ctx, items, client.InNamespace(application.Namespace), client.MatchingLabels{opv1alpha1.WidgetLabel: application.Spec.WidgetID, opv1alpha1.TenantLabel: application.Spec.TenantID, opv1alpha1.ComponentLabel: "source"}); err != nil {
		return err
	}
	sort.Slice(items.Items, func(i, j int) bool {
		if items.Items[i].Name == opv1alpha1.CodeName(application) {
			return false
		}
		if items.Items[j].Name == opv1alpha1.CodeName(application) {
			return true
		}
		if items.Items[i].CreationTimestamp.Equal(&items.Items[j].CreationTimestamp) {
			return items.Items[i].Name < items.Items[j].Name
		}
		return items.Items[i].CreationTimestamp.Before(&items.Items[j].CreationTimestamp)
	})
	for i := 0; i < len(items.Items)-5; i++ {
		cm := &items.Items[i]
		if !metav1.IsControlledBy(cm, application) {
			continue
		}
		if err := c.k8sClient.Delete(ctx, cm); err != nil && !kubeerrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// DeployImageBuilderWithOwner creates the image builder pod with an owner reference
func (c *app) DeployImageBuilderWithOwner(ctx context.Context, application *opv1alpha1.Application) error {
	automountToken := false
	podName := opv1alpha1.BuilderName(application)
	pod := &apiv1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            podName,
			Namespace:       application.Namespace,
			Labels:          opv1alpha1.ExecutionLabels(application, "builder"),
			OwnerReferences: []metav1.OwnerReference{newOwnerReference(application)},
		},
		Spec: apiv1.PodSpec{
			AutomountServiceAccountToken: &automountToken,
			ActiveDeadlineSeconds:        ptr(BuilderDeadlineSeconds),
			ImagePullSecrets:             []apiv1.LocalObjectReference{{Name: c.runtime.RegistrySecret}},
			Containers: []apiv1.Container{
				{
					Name:            "builder",
					Image:           c.runtime.BuilderImage,
					Resources:       *c.runtime.BuilderResources.DeepCopy(),
					SecurityContext: c.runtime.BuilderSecurityContext.DeepCopy(),
					Args: []string{
						"--dockerfile=/workspace/Dockerfile",
						"--context=dir://workspace",
						fmt.Sprintf("--destination=%s", c.executionImage(application)),
					},
					VolumeMounts: []apiv1.VolumeMount{
						{
							Name:      "dockerfile-storage",
							MountPath: "/workspace/Dockerfile",
							SubPath:   "Dockerfile",
							ReadOnly:  true,
						},
						{
							Name:      "packagejson-storage",
							MountPath: "/workspace/package.json",
							SubPath:   "package.json",
							ReadOnly:  true,
						},
						{
							Name:      "docker-secret",
							MountPath: "/kaniko/.docker/config.json",
							SubPath:   "config.json",
							ReadOnly:  true,
						},
						{
							Name:      application.Name,
							MountPath: "/workspace/server.js",
							SubPath:   "server.js",
							ReadOnly:  true,
						},
					},
					ImagePullPolicy: apiv1.PullIfNotPresent},
			},
			RestartPolicy: apiv1.RestartPolicyNever,
			Volumes: []apiv1.Volume{
				{
					Name: "dockerfile-storage",
					VolumeSource: apiv1.VolumeSource{
						ConfigMap: &apiv1.ConfigMapVolumeSource{
							LocalObjectReference: apiv1.LocalObjectReference{
								Name: CONFIGMAP_DOCKERFILE,
							},
						},
					},
				},
				{
					Name: "packagejson-storage",
					VolumeSource: apiv1.VolumeSource{
						ConfigMap: &apiv1.ConfigMapVolumeSource{
							LocalObjectReference: apiv1.LocalObjectReference{
								Name: CONFIGMAP_PACKAGE_JSON,
							},
						},
					},
				},
				{
					Name: "docker-secret",
					VolumeSource: apiv1.VolumeSource{
						Secret: &apiv1.SecretVolumeSource{
							SecretName: c.runtime.RegistrySecret,
							Items:      []apiv1.KeyToPath{{Key: c.runtime.RegistrySecretKey, Path: "config.json"}},
						},
					},
				},
				{
					Name: application.Name,
					VolumeSource: apiv1.VolumeSource{
						ConfigMap: &apiv1.ConfigMapVolumeSource{
							LocalObjectReference: apiv1.LocalObjectReference{
								Name: opv1alpha1.CodeName(application),
							},
						},
					},
				},
			},
		},
		Status: apiv1.PodStatus{},
	}

	existing := &apiv1.Pod{}
	if err := c.k8sClient.Get(ctx, types.NamespacedName{Name: podName, Namespace: application.Namespace}, existing); err == nil {
		if !metav1.IsControlledBy(existing, application) {
			return fmt.Errorf("builder is owned by another application")
		}
		return nil // Already created for this run/generation (including retries).
	} else if !kubeerrors.IsNotFound(err) {
		return err
	}
	if err := c.k8sClient.Create(ctx, pod); err != nil && !kubeerrors.IsAlreadyExists(err) {
		return err
	}
	return c.pruneBuilders(ctx, application)
}

// Preserve recent build output, but avoid accumulating unbounded pod/source objects.
func (c *app) pruneBuilders(ctx context.Context, application *opv1alpha1.Application) error {
	pods := &apiv1.PodList{}
	if err := c.k8sClient.List(ctx, pods, client.InNamespace(application.Namespace), client.MatchingLabels{opv1alpha1.WidgetLabel: application.Spec.WidgetID, opv1alpha1.ComponentLabel: "builder"}); err != nil {
		return err
	}
	sort.Slice(pods.Items, func(i, j int) bool {
		if pods.Items[i].Name == opv1alpha1.BuilderName(application) {
			return false
		}
		if pods.Items[j].Name == opv1alpha1.BuilderName(application) {
			return true
		}
		if pods.Items[i].CreationTimestamp.Equal(&pods.Items[j].CreationTimestamp) {
			return pods.Items[i].Name < pods.Items[j].Name
		}
		return pods.Items[i].CreationTimestamp.Before(&pods.Items[j].CreationTimestamp)
	})
	for i := 0; i < len(pods.Items)-5; i++ {
		p := &pods.Items[i]
		if !metav1.IsControlledBy(p, application) || p.Name == opv1alpha1.BuilderName(application) {
			continue
		}
		if err := c.k8sClient.Delete(ctx, p); err != nil && !kubeerrors.IsNotFound(err) {
			return err
		}
		// Follow the mounted source rather than reconstructing a name from the
		// logical run label: several retained generations can share that label.
		for _, volume := range p.Spec.Volumes {
			if volume.Name != application.Name || volume.ConfigMap == nil {
				continue
			}
			cm := &apiv1.ConfigMap{}
			key := types.NamespacedName{Name: volume.ConfigMap.Name, Namespace: application.Namespace}
			if err := c.k8sClient.Get(ctx, key, cm); err == nil && metav1.IsControlledBy(cm, application) {
				if err := c.k8sClient.Delete(ctx, cm); err != nil && !kubeerrors.IsNotFound(err) {
					return err
				}
			} else if err != nil && !kubeerrors.IsNotFound(err) {
				return err
			}
		}
	}
	return nil
}

func (c *app) DeleteImageBuilder(ctx context.Context, name, namespace string) error {
	podName := fmt.Sprintf("%s-builder", name)
	pod := &apiv1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      podName,
			Namespace: namespace,
		},
	}

	log.Info(fmt.Sprintf("Delete image builder pod with name \"%s\"", podName))
	if err := c.k8sClient.Delete(ctx, pod); err != nil {
		if !kubeerrors.IsNotFound(err) {
			return err
		}

		log.Info("Image builder pod not found")
	}

	return nil
}

// PushFunctionDeploymentWithOwner creates the deployment with an owner reference
func (c *app) PushFunctionDeploymentWithOwner(ctx context.Context, application *opv1alpha1.Application) error {
	automountToken := false
	replicaPtr := int32(application.Spec.ReplicasCount)
	workloadLabels := opv1alpha1.ExecutionLabels(application, "workload")
	workloadLabels["app"] = application.Name
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:            application.Name,
			Namespace:       application.Namespace,
			OwnerReferences: []metav1.OwnerReference{newOwnerReference(application)},
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicaPtr,
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app": application.Name,
				},
			},
			Template: apiv1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: workloadLabels,
				},
				Spec: apiv1.PodSpec{
					AutomountServiceAccountToken: &automountToken,
					SecurityContext:              c.runtime.WorkloadPodSecurityContext.DeepCopy(),
					ImagePullSecrets:             []apiv1.LocalObjectReference{{Name: c.runtime.RegistrySecret}},
					Volumes:                      []apiv1.Volume{{Name: "tmp", VolumeSource: apiv1.VolumeSource{EmptyDir: &apiv1.EmptyDirVolumeSource{SizeLimit: ptr(resource.MustParse("128Mi"))}}}},
					Containers: []apiv1.Container{
						{
							Name:            application.Name,
							Image:           c.executionImage(application),
							ImagePullPolicy: apiv1.PullAlways,
							Resources:       *c.runtime.WorkloadResources.DeepCopy(),
							ReadinessProbe:  c.runtime.WorkloadReadinessProbe.DeepCopy(),
							LivenessProbe:   c.runtime.WorkloadLivenessProbe.DeepCopy(),
							StartupProbe:    c.runtime.WorkloadStartupProbe.DeepCopy(),
							SecurityContext: c.runtime.WorkloadSecurityContext.DeepCopy(),
							VolumeMounts:    []apiv1.VolumeMount{{Name: "tmp", MountPath: "/tmp"}},
							Ports: []apiv1.ContainerPort{
								{
									Name:          "http",
									Protocol:      apiv1.ProtocolTCP,
									ContainerPort: 3000,
								},
							},
						},
					},
				},
			},
		},
	}

	desired := deployment.Spec.DeepCopy()
	_, err := controllerutil.CreateOrUpdate(ctx, c.k8sClient, deployment, func() error {
		deployment.Spec = *desired
		return controllerutil.SetControllerReference(application, deployment, c.k8sClient.Scheme())
	})
	return err
}

// PushFunctionServiceWithOwner creates the service with an owner reference
func (c *app) PushFunctionServiceWithOwner(ctx context.Context, application *opv1alpha1.Application) error {
	svc := &apiv1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:            application.Name,
			Namespace:       application.Namespace,
			OwnerReferences: []metav1.OwnerReference{newOwnerReference(application)},
		},
		Spec: apiv1.ServiceSpec{
			Selector: map[string]string{
				"app": application.Name,
			},
			Ports: []apiv1.ServicePort{{
				Name:     "http",
				Protocol: apiv1.ProtocolTCP,
				Port:     int32(3000),
				TargetPort: intstr.IntOrString{
					Type:   intstr.Int,
					IntVal: int32(3000),
				},
			}},
		},
	}

	desired := svc.Spec.DeepCopy()
	_, err := controllerutil.CreateOrUpdate(ctx, c.k8sClient, svc, func() error {
		// Keep server-assigned ClusterIP/ClusterIPs and networking defaults.
		svc.Spec.Selector = desired.Selector
		svc.Spec.Ports = desired.Ports
		return controllerutil.SetControllerReference(application, svc, c.k8sClient.Scheme())
	})
	return err
}

func (c *app) DeleteFunctionResources(ctx context.Context, name, namespace string) error {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
	}

	svc := &apiv1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
	}

	// The code configmap shares the application's name; the builder pod is
	// "<name>-builder". Owner references GC these once the Application is gone,
	// but delete them explicitly too so cleanup is immediate and also covers
	// resources created before ownership was wired.
	configMap := &apiv1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
	}

	builderPod := &apiv1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("%s-builder", name),
			Namespace: namespace,
		},
	}

	if err := c.k8sClient.Delete(ctx, deployment); err != nil {
		if !kubeerrors.IsNotFound(err) {
			return err
		}

		log.Error(err, fmt.Sprintf("%s deployment resource was not found on API server", name))
	}

	if err := c.k8sClient.Delete(ctx, svc); err != nil {
		if !kubeerrors.IsNotFound(err) {
			return err
		}

		log.Error(err, fmt.Sprintf("%s svc resource was not found on API server", name))
	}

	if err := c.k8sClient.Delete(ctx, configMap); err != nil {
		if !kubeerrors.IsNotFound(err) {
			return err
		}

		log.Error(err, fmt.Sprintf("%s configmap resource was not found on API server", name))
	}

	if err := c.k8sClient.Delete(ctx, builderPod); err != nil {
		if !kubeerrors.IsNotFound(err) {
			return err
		}

		log.Error(err, fmt.Sprintf("%s-builder pod resource was not found on API server", name))
	}

	return nil

}
