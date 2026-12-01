package modelserving

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

func buildDisaggregatedSet(req *serviceRequest, served *model.ServedModel, storage *model.ModelStorage) (*unstructured.Unstructured, error) {
	roles := []any{}
	for _, role := range []struct {
		name string
		spec pdRoleRequest
	}{{rolePrefill, req.PD.Prefill}, {roleDecode, req.PD.Decode}} {
		roleReq := *req
		roleReq.GroupSize, roleReq.GPUCount = role.spec.GroupSize, role.spec.GPUCount
		roleReq.ExtraArgs = append(slices.Clone(req.ExtraArgs), role.spec.ExtraArgs...)
		roleReq.Env = append(slices.Clone(req.Env), role.spec.Env...)
		roleReq.Image = cmp.Or(role.spec.Image, req.Image)
		roleReq.CPU = cmp.Or(role.spec.CPU, req.CPU)
		roleReq.Memory = cmp.Or(role.spec.Memory, req.Memory)
		roleReq.NodeSelector = map[string]string{}
		maps.Copy(roleReq.NodeSelector, req.NodeSelector)
		maps.Copy(roleReq.NodeSelector, role.spec.NodeSelector)
		roleReq.Tolerations = append(slices.Clone(req.Tolerations), role.spec.Tolerations...)
		template, err := groupTemplate(&roleReq, served, storage, role.name)
		if err != nil {
			return nil, err
		}
		roles = append(roles, map[string]any{
			"name": role.name,
			"spec": map[string]any{
				"replicas":             int64(role.spec.Replicas),
				"rolloutStrategy":      noSurgeRollout(),
				"leaderWorkerTemplate": template,
			},
		})
	}
	meta, err := workloadMeta(req, served)
	if err != nil {
		return nil, err
	}
	return newWorkload(disaggregatedSetGVK, meta, map[string]any{"roles": roles})
}

// getRouter returns the router of an Inference Service: nil for a service
// that runs none, and for one whose router is missing.
func getRouter(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured) (*appsv1.Deployment, error) {
	if !hasRouter(workload) {
		return nil, nil
	}
	var router appsv1.Deployment
	key := types.NamespacedName{Namespace: workload.GetNamespace(), Name: workload.GetName() + routerSuffix}
	if err := cs.K8sClient.Get(ctx, key, &router); apierrors.IsNotFound(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	// A same-named Deployment without the service label is not ours.
	if router.Labels[serviceLabel] != workload.GetName() {
		return nil, nil
	}
	return &router, nil
}
