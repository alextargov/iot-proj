package k8s

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/alextargov/iot-proj/components/controller/api/v1alpha1"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
)

type ExecutionLogReader struct {
	client    kubernetes.Interface
	namespace string
}

func NewExecutionLogReader(client kubernetes.Interface, namespace string) *ExecutionLogReader {
	return &ExecutionLogReader{client: client, namespace: namespace}
}

// ReadLogs only reads specifically labelled builder/workload containers in the
// configured namespace. It never follows logs, reads Secrets, or accepts pod names.
// The execution service must validate DB widget/run ownership before calling.
func (r *ExecutionLogReader) ReadLogs(ctx context.Context, tnt, widgetID, runID string, tail int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	currentTenant, err := tenant.LoadFromContext(ctx)
	if err != nil {
		return "", err
	}
	if currentTenant != tnt || uuid.Validate(tnt) != nil || uuid.Validate(widgetID) != nil || uuid.Validate(runID) != nil {
		return "", fmt.Errorf("invalid execution scope")
	}
	if tail < 1 || tail > 1000 {
		return "", fmt.Errorf("invalid tailLines")
	}
	selector := labels.Set{v1alpha1.TenantLabel: tnt, v1alpha1.WidgetLabel: widgetID, v1alpha1.RunLabel: runID}.AsSelector().String()
	pods, err := r.client.CoreV1().Pods(r.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector, Limit: 6})
	if err != nil {
		return "", err
	}
	const maxBytes = 64 * 1024
	// Share the byte budget across available build/workload/previous streams so
	// a noisy successful builder cannot hide all current workload output.
	streamCount := 0
	for _, pod := range pods.Items {
		if pod.Labels[v1alpha1.TenantLabel] != tnt || pod.Labels[v1alpha1.WidgetLabel] != widgetID || pod.Labels[v1alpha1.RunLabel] != runID {
			continue
		}
		for _, container := range pod.Spec.Containers {
			if container.Name == "builder" || container.Name == widgetID {
				streamCount++
				if hasRestart(pod.Status.ContainerStatuses, container.Name) {
					streamCount++
				}
			}
		}
	}
	if streamCount == 0 {
		return "", nil
	}
	perStream := int64((maxBytes - 256*streamCount) / streamCount)
	var output strings.Builder
	var readErr error
	for _, pod := range pods.Items {
		if pod.Labels[v1alpha1.TenantLabel] != tnt || pod.Labels[v1alpha1.WidgetLabel] != widgetID || pod.Labels[v1alpha1.RunLabel] != runID {
			continue
		}
		for _, container := range pod.Spec.Containers {
			if container.Name != "builder" && container.Name != widgetID {
				continue
			} // no mesh/sidecar logs
			for _, previous := range []bool{true, false} {
				if previous && !hasRestart(pod.Status.ContainerStatuses, container.Name) {
					continue
				}
				remaining := int64(maxBytes - output.Len() - 256)
				if remaining > perStream {
					remaining = perStream
				}
				if remaining <= 0 {
					return output.String(), nil
				}
				lines := int64(tail)
				stream, err := r.client.CoreV1().Pods(r.namespace).GetLogs(pod.Name, &corev1.PodLogOptions{Container: container.Name, TailLines: &lines, LimitBytes: &remaining, Previous: previous}).Stream(ctx)
				if err != nil {
					readErr = err
					continue
				}
				data, err := io.ReadAll(io.LimitReader(stream, remaining))
				stream.Close()
				if err != nil {
					readErr = err
					continue
				}
				text := string(data)
				// Explicit env literals are known secret candidates; redact them even
				// when a program prints only the value without a key or token prefix.
				for _, env := range container.Env {
					if len(env.Value) >= 4 {
						text = strings.ReplaceAll(text, env.Value, "[REDACTED ENV]")
					}
				}
				fmt.Fprintf(&output, "[%s/%s previous=%t]\n%s\n", pod.Name, container.Name, previous, text)
				if output.Len() >= maxBytes {
					return output.String()[:maxBytes], nil
				}
			}
		}
	}
	if output.Len() == 0 && readErr != nil {
		return "", readErr
	}
	return output.String(), nil
}

func hasRestart(statuses []corev1.ContainerStatus, name string) bool {
	for _, s := range statuses {
		if s.Name == name && s.RestartCount > 0 {
			return true
		}
	}
	return false
}
