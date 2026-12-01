package modelserving

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// roleReplicas reads the engine Roles of a workload as name and replicas, in
// order.
func roleReplicas(workload *unstructured.Unstructured) []any {
	var roles []any
	for _, role := range engineRoles(workload) {
		roles = append(roles, role.name, role.replicas())
	}
	return roles
}

// What a workload was built with is what its engine Roles read back, for
// every Deployment Mode.
func TestEngineRolesReadWhatAWorkloadWasBuiltWith(t *testing.T) {
	multi := multiBody()
	multi.Replicas = 3
	pd := pdBody()
	pd.PD.Prefill.Replicas, pd.PD.Decode.Replicas = 2, 4
	tests := []struct {
		name      string
		body      serviceRequest
		want      []any
		groupSize int64
	}{
		{name: modeSingle, body: singleBody(), want: []any{roleDefault, int32(1)}, groupSize: 1},
		{name: modeMulti, body: multi, want: []any{roleDefault, int32(3)}, groupSize: 2},
		{name: modePD, body: pd, want: []any{rolePrefill, int32(2), roleDecode, int32(4)}, groupSize: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := parseTestRequest(t, tt.body)
			_, workload, err := buildServiceObjects(&req, chatModel(), nil)
			require.NoError(t, err)

			assert.Equal(t, tt.want, roleReplicas(workload))
			for _, role := range engineRoles(workload) {
				assert.Equal(t, tt.groupSize, role.template()["size"], role.name)
			}
		})
	}
}

func TestEngineRolesOfAWorkloadThatLacksOne(t *testing.T) {
	_, pd := builtWorkloads(t)
	roles, _, _ := unstructured.NestedSlice(pd.Object, "spec", "roles")
	require.NoError(t, unstructured.SetNestedSlice(pd.Object, roles[1:], "spec", "roles"))

	assert.Equal(t, []any{rolePrefill, int32(0), roleDecode, int32(1)}, roleReplicas(pd))
}

func TestSetRoleReplicas(t *testing.T) {
	lws, pd := builtWorkloads(t)

	require.NoError(t, setRoleReplicas(lws, map[string]int32{roleDefault: 5}))
	require.NoError(t, setRoleReplicas(pd, map[string]int32{rolePrefill: 2, roleDecode: 3}))

	assert.Equal(t, []any{roleDefault, int32(5)}, roleReplicas(lws))
	assert.Equal(t, []any{rolePrefill, int32(2), roleDecode, int32(3)}, roleReplicas(pd))
}

func TestChildWorkloads(t *testing.T) {
	lws, pd := builtWorkloads(t)
	child := func(name, owner string) *unstructured.Unstructured {
		object := &unstructured.Unstructured{}
		object.SetGroupVersionKind(lwsGVK)
		object.SetNamespace(pd.GetNamespace())
		object.SetName(name)
		object.SetLabels(map[string]string{disaggregatedSetNameLabel: owner})
		return object
	}
	lists := 0
	cs := newFakeClientSet(t, interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			lists++
			return c.List(ctx, list, opts...)
		},
	}, child("qwen-pd-prefill", pd.GetName()), child("qwen-pd-decode", pd.GetName()), child("other-prefill", "other"))

	ofPD, err := childWorkloads(context.Background(), cs, pd)
	require.NoError(t, err)
	ofLWS, err := childWorkloads(context.Background(), cs, lws)
	require.NoError(t, err)

	names := []string{}
	for _, item := range ofPD {
		names = append(names, item.GetName())
	}
	assert.ElementsMatch(t, []string{"qwen-pd-prefill", "qwen-pd-decode"}, names)
	assert.Empty(t, ofLWS)
	assert.Equal(t, 1, lists, "a LeaderWorkerSet has no children to ask the cluster for")
}
