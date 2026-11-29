package charttest

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func TestHelmControllerBindingsAndInformerPermissions(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("Helm is required to validate rendered chart permissions")
	}
	chart, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "charts", "components"))
	if err != nil {
		t.Fatal(err)
	}
	for _, namespace := range []string{"iot-system", "review-workspace"} {
		t.Run(namespace, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, "helm", "template", "review", chart, "--namespace", namespace, "--show-only", "charts/controller/templates/rbac.yaml", "--show-only", "charts/controller/templates/serviceaccount.yaml").CombinedOutput()
			if err != nil {
				t.Fatalf("could not render RBAC: %v\n%s", err, out)
			}
			roles := map[string][]rbacv1.PolicyRule{}
			var bindings []rbacv1.RoleBinding
			serviceAccount := ""
			for _, doc := range strings.Split(string(out), "\n---") {
				data, err := yaml.YAMLToJSON([]byte(doc))
				if err != nil {
					t.Fatal(err)
				}
				var kind metav1.TypeMeta
				if err := json.Unmarshal(data, &kind); err != nil {
					t.Fatal(err)
				}
				switch kind.Kind {
				case "ServiceAccount":
					var account struct {
						Metadata metav1.ObjectMeta `json:"metadata"`
					}
					if err := json.Unmarshal(data, &account); err != nil {
						t.Fatal(err)
					}
					serviceAccount = account.Metadata.Name
				case "Role", "ClusterRole":
					var role rbacv1.Role
					if err := json.Unmarshal(data, &role); err != nil {
						t.Fatal(err)
					}
					if kind.Kind == "ClusterRole" && role.Namespace != "" {
						t.Fatalf("cluster-scoped role has namespace: %s", role.Name)
					}
					if kind.Kind == "Role" && role.Namespace != namespace {
						t.Fatalf("role %s is not in release namespace", role.Name)
					}
					roles[kind.Kind+":"+role.Name] = role.Rules
				case "RoleBinding", "ClusterRoleBinding":
					var binding rbacv1.RoleBinding
					if err := json.Unmarshal(data, &binding); err != nil {
						t.Fatal(err)
					}
					if kind.Kind == "ClusterRoleBinding" && binding.Namespace != "" {
						t.Fatal("cluster role binding has namespace")
					}
					if kind.Kind == "RoleBinding" && binding.Namespace != namespace {
						t.Fatal("role binding is outside release namespace")
					}
					for _, subject := range binding.Subjects {
						if subject.Kind == "ServiceAccount" && subject.Namespace != namespace {
							t.Fatalf("binding %s references wrong service-account namespace %q", binding.Name, subject.Namespace)
						}
					}
					bindings = append(bindings, binding)
				}
			}
			var clusterRules, allRules []rbacv1.PolicyRule
			if serviceAccount == "" {
				t.Fatal("controller service account was not rendered")
			}
			for _, binding := range bindings {
				for _, subject := range binding.Subjects {
					if subject.Kind == "ServiceAccount" && subject.Name != serviceAccount {
						t.Fatalf("binding %s references another service account", binding.Name)
					}
				}
				rules := roles[binding.RoleRef.Kind+":"+binding.RoleRef.Name]
				if len(rules) == 0 {
					t.Fatalf("binding %s refers to missing role", binding.Name)
				}
				allRules = append(allRules, rules...)
				if binding.Kind == "ClusterRoleBinding" {
					clusterRules = append(clusterRules, rules...)
				}
			}
			for group, resources := range map[string][]string{"": {"pods", "configmaps", "services"}, "apps": {"deployments"}} {
				for _, resource := range resources {
					for _, verb := range []string{"get", "list", "watch"} {
						if !allows(clusterRules, group, resource, verb) {
							t.Errorf("missing cluster-wide %s permission for informer %s/%s", verb, group, resource)
						}
					}
					for _, verb := range []string{"create", "update", "patch", "delete"} {
						if !allows(allRules, group, resource, verb) {
							t.Errorf("missing release-namespace %s for child %s/%s", verb, group, resource)
						}
					}
				}
			}
		})
	}
}

func allows(rules []rbacv1.PolicyRule, group, resource, verb string) bool {
	contains := func(values []string, want string) bool {
		for _, value := range values {
			if value == want || value == "*" {
				return true
			}
		}
		return false
	}
	for _, rule := range rules {
		if len(rule.ResourceNames) == 0 && contains(rule.APIGroups, group) && contains(rule.Resources, resource) && contains(rule.Verbs, verb) {
			return true
		}
	}
	return false
}
