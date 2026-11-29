package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	op "github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestExecutionLogsAreScopedBoundedAndExcludeSidecars(t *testing.T) {
	tnt := "11111111-1111-4111-8111-111111111111"
	widget := "22222222-2222-4222-8222-222222222222"
	run := "33333333-3333-4333-8333-333333333333"
	var mu sync.Mutex
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.URL.Path)
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/log") {
			if r.URL.Query().Get("tailLines") != "200" || r.URL.Query().Get("limitBytes") == "" || r.URL.Query().Get("follow") == "true" {
				t.Error("unbounded log request")
			}
			if r.URL.Query().Get("container") != "builder" && r.URL.Query().Get("container") != widget {
				t.Error("sidecar log read")
			}
			if r.URL.Query().Get("container") == widget {
				_, _ = fmt.Fprint(w, "current-workload-output\n")
				return
			}
			_, _ = fmt.Fprint(w, "explicit-env-secret\n"+strings.Repeat("build-error-output\n", 10000))
			return
		}
		if r.URL.Query().Get("limit") != "6" || !strings.Contains(r.URL.Query().Get("labelSelector"), op.TenantLabel+"="+tnt) {
			t.Error("pod list lacks limits/tenant selector")
		}
		pod := core.Pod{ObjectMeta: metav1.ObjectMeta{Name: "builder-pod", Namespace: "test", Labels: map[string]string{op.TenantLabel: tnt, op.WidgetLabel: widget, op.RunLabel: run}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "builder", Env: []core.EnvVar{{Name: "SECRET", Value: "explicit-env-secret"}}}, {Name: "istio-proxy"}}}}
		foreign := pod.DeepCopy()
		foreign.Name = "foreign"
		foreign.Labels[op.TenantLabel] = "other"
		workload := pod.DeepCopy()
		workload.Name = "workload-pod"
		workload.Spec.Containers = []core.Container{{Name: widget}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(core.PodList{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"}, Items: []core.Pod{*foreign, pod, *workload}})
	}))
	defer server.Close()
	cli, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	reader := NewExecutionLogReader(cli, "test")
	ctx := tenant.SaveToContext(context.Background(), tnt)
	output, err := reader.ReadLogs(ctx, tnt, widget, run, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(output) > 64*1024 || strings.Contains(output, "explicit-env-secret") || !strings.Contains(output, "build-error-output") || !strings.Contains(output, "current-workload-output") {
		t.Fatal("logs not bounded/redacted or build output missing")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 3 || strings.Contains(strings.Join(requests, " "), "foreign") {
		t.Fatalf("unexpected pod logs requests: %v", requests)
	}
}
