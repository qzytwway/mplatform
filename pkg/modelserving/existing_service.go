package modelserving

import (
	"context"

	"github.com/qzytwway/mplatform/pkg/cluster"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// existingService is an Inference Service as it stands in a cluster: its
// workload, the name of the workload's CRD, which its changes are audited
// under, and its router. router is nil for a service that runs none, and for
// one whose router is missing.
type existingService struct {
	workload *unstructured.Unstructured
	crd      string
	router   *appsv1.Deployment
}

// findService loads the Inference Service of a name, and fails with
// ErrServiceNotFound when there is none.
func findService(ctx context.Context, cs *cluster.ClientSet, namespace, name string) (*existingService, error) {
	workload, crd, err := findWorkload(ctx, cs, namespace, name)
	if err != nil {
		return nil, err
	}
	if workload == nil {
		return nil, ErrServiceNotFound
	}
	router, err := getRouter(ctx, cs, workload)
	if err != nil {
		return nil, err
	}
	return &existingService{workload: workload, crd: crd, router: router}, nil
}

// How a workload lays out its engine Roles is known here: a LeaderWorkerSet is
// its one default Role, a DisaggregatedSet holds prefill and decode in
// spec.roles and runs each as LeaderWorkerSets of its own. The functions take
// a bare workload, since one that was just built, listed or written did not
// come from findService.

// engineRole is a Role that runs the Engine, with the part of the workload
// that holds its replicas and leaderWorkerTemplate.
type engineRole struct {
	name string
	spec map[string]any
}

// engineRoles returns the engine Roles of a workload in the order they are
// shown: the default Role, or prefill then decode. A Role the workload lacks
// comes with an empty spec.
func engineRoles(workload *unstructured.Unstructured) []engineRole {
	if !isDisaggregated(workload) {
		spec, _, _ := unstructured.NestedMap(workload.Object, "spec")
		return []engineRole{{roleDefault, spec}}
	}
	specs := pdRoleSpecs(workload)
	return []engineRole{{rolePrefill, specs[rolePrefill]}, {roleDecode, specs[roleDecode]}}
}

func (r engineRole) replicas() int32 {
	replicas, _, _ := unstructured.NestedInt64(r.spec, "replicas")
	return int32(replicas)
}

func (r engineRole) template() map[string]any {
	template, _, _ := unstructured.NestedMap(r.spec, "leaderWorkerTemplate")
	return template
}

// pdRoleSpecs returns the spec of each DisaggregatedSet role by role name.
func pdRoleSpecs(workload *unstructured.Unstructured) map[string]map[string]any {
	specs := map[string]map[string]any{}
	roles, _, _ := unstructured.NestedSlice(workload.Object, "spec", "roles")
	for _, item := range roles {
		role, _ := item.(map[string]any)
		name, _, _ := unstructured.NestedString(role, "name")
		specs[name], _, _ = unstructured.NestedMap(role, "spec")
	}
	return specs
}

// setRoleReplicas sets the replicas of a workload's engine Roles by name.
func setRoleReplicas(workload *unstructured.Unstructured, replicas map[string]int32) error {
	if !isDisaggregated(workload) {
		return unstructured.SetNestedField(workload.Object, int64(replicas[roleDefault]), "spec", "replicas")
	}
	roles, _, _ := unstructured.NestedSlice(workload.Object, "spec", "roles")
	for _, item := range roles {
		role, _ := item.(map[string]any)
		name, _, _ := unstructured.NestedString(role, "name")
		if err := unstructured.SetNestedField(role, int64(replicas[name]), "spec", "replicas"); err != nil {
			return err
		}
	}
	return unstructured.SetNestedSlice(workload.Object, roles, "spec", "roles")
}

// childWorkloads lists the LeaderWorkerSets the Roles of a PD workload run
// as, of which a Role has one per revision during a rollout. Another workload
// has none, which takes no request to the cluster.
func childWorkloads(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured) ([]unstructured.Unstructured, error) {
	if !isDisaggregated(workload) {
		return nil, nil
	}
	children := &unstructured.UnstructuredList{}
	children.SetGroupVersionKind(lwsGVK)
	err := cs.K8sClient.List(ctx, children, client.InNamespace(workload.GetNamespace()),
		client.MatchingLabels{disaggregatedSetNameLabel: workload.GetName()})
	return children.Items, err
}
