package function

import (
	"context"
	"fmt"
	"testing"

	op "github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRepeatedExecutionUsesNewBuilderImageAndRollout(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = op.AddToScheme(scheme)
	_ = core.AddToScheme(scheme)
	_ = apps.AddToScheme(scheme)
	application := &op.Application{ObjectMeta: metav1.ObjectMeta{Name: "widget", Namespace: "test", UID: types.UID("owner"), Generation: 1}, Spec: op.ApplicationSpec{WidgetID: "widget", TenantID: "tenant", RunID: "run-1", SourceCode: "first", ReplicasCount: 1}}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(application).Build()
	fn := NewFunctionBuilder(cli, "registry/widgets-")
	for run := 1; run <= 7; run++ {
		application.Spec.RunID = fmt.Sprintf("run-%d", run)
		application.Generation = int64(run)
		application.Spec.SourceCode = fmt.Sprintf("source-%d", run)
		for retry := 0; retry < 2; retry++ {
			if err := fn.DeployCodeConfigmapWithOwner(ctx, application, application.Spec.SourceCode); err != nil {
				t.Fatal(err)
			}
			if err := fn.DeployImageBuilderWithOwner(ctx, application); err != nil {
				t.Fatal(err)
			}
			if err := fn.PushFunctionDeploymentWithOwner(ctx, application); err != nil {
				t.Fatal(err)
			}
			if err := fn.PushFunctionServiceWithOwner(ctx, application); err != nil {
				t.Fatal(err)
			}
		}
		pod := &core.Pod{}
		if err := cli.Get(ctx, client.ObjectKey{Namespace: "test", Name: op.BuilderName(application)}, pod); err != nil {
			t.Fatal(err)
		}
		if got := pod.Spec.Containers[0].Args[2]; got != "--destination=registry/widgets-widget:"+op.ArtifactKey(application) {
			t.Fatal(got)
		}
		deployment := &apps.Deployment{}
		if err := cli.Get(ctx, client.ObjectKey{Namespace: "test", Name: "widget"}, deployment); err != nil {
			t.Fatal(err)
		}
		if deployment.Spec.Template.Labels[op.RunLabel] != application.Spec.RunID || deployment.Spec.Template.Spec.Containers[0].Image != "registry/widgets-widget:"+op.ArtifactKey(application) {
			t.Fatal("stale workload used for new execution")
		}
		if deployment.Spec.Template.Spec.Containers[0].ImagePullPolicy != core.PullAlways {
			t.Fatal("image pull must not use a stale cache")
		}
		service := &core.Service{}
		if err := cli.Get(ctx, client.ObjectKey{Namespace: "test", Name: "widget"}, service); err != nil {
			t.Fatal(err)
		}
		if run == 1 {
			service.Spec.ClusterIP = "10.0.0.1"
			if err := cli.Update(ctx, service); err != nil {
				t.Fatal(err)
			}
		} else if service.Spec.ClusterIP != "10.0.0.1" {
			t.Fatal("service cluster IP lost during upsert")
		}
	}
	pods := &core.PodList{}
	if err := cli.List(ctx, pods, client.InNamespace("test")); err != nil {
		t.Fatal(err)
	}
	if len(pods.Items) != 5 {
		t.Fatalf("retained %d builders, want 5", len(pods.Items))
	}
	configmaps := &core.ConfigMapList{}
	if err := cli.List(ctx, configmaps, client.InNamespace("test")); err != nil {
		t.Fatal(err)
	}
	if len(configmaps.Items) != 5 {
		t.Fatalf("retained %d source maps, want 5", len(configmaps.Items))
	}
}

func TestSourcesRemainBoundedWhenNoBuilderCanStart(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = op.AddToScheme(scheme)
	_ = core.AddToScheme(scheme)
	application := &op.Application{ObjectMeta: metav1.ObjectMeta{Name: "widget", Namespace: "test", UID: types.UID("owner")}, Spec: op.ApplicationSpec{WidgetID: "widget", TenantID: "tenant"}}
	cli := fake.NewClientBuilder().WithScheme(scheme).Build()
	fn := NewFunctionBuilder(cli, "")
	for i := 0; i < 8; i++ {
		application.Spec.RunID = fmt.Sprintf("run-%d", i)
		if err := fn.DeployCodeConfigmapWithOwner(ctx, application, "source"); err != nil {
			t.Fatal(err)
		}
	}
	items := &core.ConfigMapList{}
	if err := cli.List(ctx, items, client.InNamespace("test")); err != nil {
		t.Fatal(err)
	}
	if len(items.Items) != 5 {
		t.Fatalf("failed builder retries retained %d source maps", len(items.Items))
	}
}

func TestSourceChangesWithSameRunRebuildAndPruneGenerations(t *testing.T) {
	for _, oldPhase := range []core.PodPhase{core.PodSucceeded, core.PodFailed} {
		t.Run(string(oldPhase), func(t *testing.T) {
			ctx := context.Background()
			scheme := runtime.NewScheme()
			for _, register := range []func(*runtime.Scheme) error{op.AddToScheme, core.AddToScheme, apps.AddToScheme} {
				if err := register(scheme); err != nil {
					t.Fatal(err)
				}
			}
			application := &op.Application{ObjectMeta: metav1.ObjectMeta{Name: "widget", Namespace: "test", UID: "owner"}, Spec: op.ApplicationSpec{WidgetID: "widget", TenantID: "tenant", RunID: "same-run", ReplicasCount: 1}}
			cli := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&core.Pod{}).Build()
			fn := NewFunctionBuilder(cli, "registry/widgets-")
			var previousImage, previousSource, previousSourceName string
			for generation := int64(1); generation <= 7; generation++ {
				application.Generation = generation
				application.Spec.SourceCode = fmt.Sprintf("source-%d", generation)
				for retry := 0; retry < 2; retry++ {
					if err := fn.DeployCodeConfigmapWithOwner(ctx, application, application.Spec.SourceCode); err != nil {
						t.Fatal(err)
					}
					if err := fn.DeployImageBuilderWithOwner(ctx, application); err != nil {
						t.Fatal(err)
					}
					if err := fn.PushFunctionDeploymentWithOwner(ctx, application); err != nil {
						t.Fatal(err)
					}
				}
				pod := &core.Pod{}
				if err := cli.Get(ctx, client.ObjectKey{Namespace: "test", Name: op.BuilderName(application)}, pod); err != nil {
					t.Fatal(err)
				}
				if pod.Status.Phase != "" {
					t.Fatalf("generation %d reused a %s builder", generation, pod.Status.Phase)
				}
				deployment := &apps.Deployment{}
				if err := cli.Get(ctx, client.ObjectKeyFromObject(application), deployment); err != nil {
					t.Fatal(err)
				}
				image := deployment.Spec.Template.Spec.Containers[0].Image
				if image == previousImage || pod.Spec.Containers[0].Args[2] != "--destination="+image {
					t.Fatal("generation did not build and roll out a fresh image")
				}
				if pod.Labels[op.RunLabel] != "same-run" || deployment.Spec.Template.Labels[op.RunLabel] != "same-run" {
					t.Fatal("logical run labels must remain stable for execution log lookup")
				}
				if previousSourceName != "" {
					oldSource := &core.ConfigMap{}
					if err := cli.Get(ctx, client.ObjectKey{Namespace: "test", Name: previousSourceName}, oldSource); err != nil {
						t.Fatal(err)
					}
					if oldSource.Data["server.js"] != previousSource {
						t.Fatal("new source changed a previous generation's build context")
					}
				}
				pod.Status.Phase = oldPhase
				if err := cli.Status().Update(ctx, pod); err != nil {
					t.Fatal(err)
				}
				previousImage, previousSource, previousSourceName = image, application.Spec.SourceCode, op.CodeName(application)
			}
			pods, sources := &core.PodList{}, &core.ConfigMapList{}
			if err := cli.List(ctx, pods); err != nil {
				t.Fatal(err)
			}
			if err := cli.List(ctx, sources); err != nil {
				t.Fatal(err)
			}
			if len(pods.Items) != 5 || len(sources.Items) != 5 {
				t.Fatalf("retained %d builders and %d sources; want 5 each", len(pods.Items), len(sources.Items))
			}
		})
	}
}
