package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/common"
	"github.com/qzytwway/mplatform/pkg/kube"
	pkgmodel "github.com/qzytwway/mplatform/pkg/model"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// A Tool either asks the user or reads its arguments into a call; one that
// does neither could be offered to the model and never run.
func TestEveryToolIsComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range registeredTools {
		if tool.Name == "" || tool.Description == "" {
			t.Errorf("tool %q lacks a name or a description", tool.Name)
		}
		if seen[tool.Name] {
			t.Errorf("tool %q is registered twice", tool.Name)
		}
		seen[tool.Name] = true

		if tool.asksUser == (tool.prepare != nil) {
			t.Errorf("tool %q must either ask the user or prepare a call, not both and not neither", tool.Name)
		}
		if tool.asksUser && (tool.adminOnly) {
			t.Errorf("tool %q asks the user, so it is not admin-only", tool.Name)
		}
	}
}

// A tool nobody wrote a permission for must not run for anyone, an admin
// included: a permission forgotten on a new tool refuses the tool instead of
// opening it to everyone.
func TestToolWithoutPermissionsIsRefused(t *testing.T) {
	ran := false
	forgotten := tool{
		agentToolDefinition: agentToolDefinition{Name: "forgotten"},
		prepare: func(context.Context, *cluster.ClientSet, map[string]interface{}) (toolCall, error) {
			return toolCall{run: func(context.Context) (string, bool) {
				ran = true
				return "ran", false
			}}, nil
		},
	}
	user := pkgmodel.User{Username: "alice", Roles: []common.Role{allPermissionsRole}}

	_, result, isError := prepareAuthorized(context.Background(), user, &cluster.ClientSet{Name: "test"}, forgotten, nil)

	if !isError || result != "Unknown tool: forgotten" || ran {
		t.Fatalf("prepareAuthorized() = (%q, %v), ran = %v, want the tool refused as unknown", result, isError, ran)
	}
}

// Every Tool the cluster answers prepares a run, and asks for a permission
// unless it is admin-only: one that asks for none would be offered to the
// model and refused on every call. No permission is for more than reading;
// the admin-only Tools, which prepare none, are not covered by that.
func TestEveryToolPreparesARunAndItsPermissions(t *testing.T) {
	// Arguments that satisfy every Tool; each reads the ones it knows.
	args := map[string]interface{}{
		"kind":      "pods",
		"name":      "api",
		"namespace": "default",
		"query":     "up",
	}
	for _, tool := range registeredTools {
		if tool.asksUser {
			continue
		}

		call, err := tool.prepare(context.Background(), &cluster.ClientSet{Name: "test"}, args)

		if err != nil || call.run == nil {
			t.Errorf("tool %q prepared no run (err: %v)", tool.Name, err)
		}
		if len(call.permissions) == 0 && !tool.adminOnly {
			t.Errorf("tool %q asks for no permission and is not admin-only", tool.Name)
		}
		for _, permission := range call.permissions {
			if permission.Verb != string(common.VerbGet) && permission.Verb != string(common.VerbLog) {
				t.Errorf("tool %q needs the verb %q; the AI Assistant only reads", tool.Name, permission.Verb)
			}
		}
	}
}

// The namespace a resource Tool checks the permission for is the one it
// reads: both use the argument without the blanks around it.
func TestResourceToolsReadTheNamespaceTheyAuthorize(t *testing.T) {
	configMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "app-config", Namespace: "default"}}
	other := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "other-config", Namespace: "kube-system"}}
	cs := &cluster.ClientSet{Name: "test", K8sClient: &kube.K8sClient{Client: fake.NewClientBuilder().WithObjects(configMap, other).Build()}}
	defaultOnly := common.Role{Name: "reader", Clusters: []string{"*"}, Namespaces: []string{"default"}, Resources: []string{"configmaps"}, Verbs: []string{"get"}}
	tests := []struct {
		toolName string
		args     map[string]interface{}
	}{
		{toolName: "get_resource", args: map[string]interface{}{"kind": "ConfigMap", "name": "app-config", "namespace": " default "}},
		{toolName: "list_resources", args: map[string]interface{}{"kind": "ConfigMap", "namespace": " default "}},
	}
	for _, tc := range tests {
		t.Run(tc.toolName, func(t *testing.T) {
			result, isError := ExecuteTool(context.Background(), newToolTestContext(defaultOnly), cs, tc.toolName, tc.args)

			if isError || !strings.Contains(result, "app-config") || strings.Contains(result, "other-config") {
				t.Fatalf("ExecuteTool() = (%q, %v), want the config map of the default namespace only", result, isError)
			}
		})
	}
}
