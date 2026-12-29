package modelserving

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/qzytwway/mplatform/pkg/cluster"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// serviceRole sets GroupSize and GPUCount only on pd roles, which size their
// groups apart.
type serviceRole struct {
	Name          string `json:"name"`
	Replicas      int32  `json:"replicas"`
	ReadyReplicas int32  `json:"readyReplicas"`
	// Ready is whether the role serves with as many replicas as it asks
	// for; scaling down and rollouts leave more ready for a while.
	Ready     bool  `json:"ready"`
	GroupSize int64 `json:"groupSize,omitempty"`
	GPUCount  int64 `json:"gpuCount,omitempty"`
	// RestoreReplicas is set on the engine Roles of a stopped service: the
	// replicas Start brings them back to.
	RestoreReplicas int32 `json:"restoreReplicas,omitempty"`
}

type inferenceService struct {
	Name       string        `json:"name"`
	Namespace  string        `json:"namespace"`
	Model      string        `json:"model"`
	ModelType  string        `json:"modelType"`
	Runtime    string        `json:"runtime"`
	SourceType string        `json:"sourceType"`
	Mode       string        `json:"mode"`
	Image      string        `json:"image"`
	GPUCount   int64         `json:"gpuCount"`
	VGPU       *vgpuRequest  `json:"vgpu,omitempty"`
	GroupSize  int64         `json:"groupSize"`
	Roles      []serviceRole `json:"roles"`
	Ready      bool          `json:"ready"`
	// Stopped on purpose by an administrator; a stopped service is not ready.
	Stopped   bool      `json:"stopped"`
	Published bool      `json:"published"`
	Endpoint  string    `json:"endpoint"`
	CreatedAt time.Time `json:"createdAt"`
}

type servicePod struct {
	Name       string    `json:"name"`
	Role       string    `json:"role"`
	GroupIndex int       `json:"groupIndex"`
	Node       string    `json:"node"`
	Phase      string    `json:"phase"`
	Ready      bool      `json:"ready"`
	Restarts   int32     `json:"restarts"`
	CreatedAt  time.Time `json:"createdAt"`
	// GPUs counts the whole GPUs or vGPUs, following GPUMode, that the pod
	// holds or waits for. Both are unset on pods that request none and on
	// finished ones.
	GPUs    int64  `json:"gpus,omitempty"`
	GPUMode string `json:"gpuMode,omitempty"`
}

// ServiceDetail is an inference service with its pods and deployment settings.
type ServiceDetail struct {
	inferenceService
	Pods            []servicePod      `json:"pods"`
	Deployment      *deploymentConfig `json:"deployment"`
	SharedSubdomain bool              `json:"sharedSubdomain,omitempty"`
	// Editable is false for services created before their request was
	// recorded.
	Editable bool `json:"editable"`
}

// describeWorkload reports a LeaderWorkerSet or DisaggregatedSet as an
// inference service, reading the pd roles' state from the cluster.
func describeWorkload(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured) (inferenceService, error) {
	router, err := getRouter(ctx, cs, workload)
	if err != nil {
		return inferenceService{}, err
	}
	return describeService(ctx, cs, workload, router)
}

// describeService is describeWorkload with the router read already; router
// is nil for services without one or when it is missing.
func describeService(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured, router *appsv1.Deployment) (inferenceService, error) {
	annotations := workload.GetAnnotations()
	service := inferenceService{
		Name:       workload.GetName(),
		Namespace:  workload.GetNamespace(),
		Model:      annotations[modelAnnotation],
		ModelType:  annotations[modelTypeAnnotation],
		Runtime:    annotations[runtimeAnnotation],
		SourceType: annotations[sourceTypeAnnotation],
		Mode:       annotations[modeAnnotation],
		Published:  isPublished(workload),
		Endpoint:   fmt.Sprintf("http://%s.%s.svc:%d/v1", workload.GetName(), workload.GetNamespace(), servingPort),
		CreatedAt:  workload.GetCreationTimestamp().Time,
	}
	roles := engineRoles(workload)
	if isDisaggregated(workload) {
		pd, err := pdRoles(ctx, cs, workload, roles)
		if err != nil {
			return service, err
		}
		service.Roles = pd
	} else {
		ready, _, _ := unstructured.NestedInt64(workload.Object, "status", "readyReplicas")
		service.Roles = []serviceRole{{Name: roleDefault, Replicas: roles[0].replicas(), ReadyReplicas: int32(ready)}}
	}
	// A record that cannot be read shows no counts here; Start reports it.
	restore, _ := recordedReplicas(workload)
	service.Stopped = isStopped(workload)
	for i := range service.Roles {
		service.Roles[i].RestoreReplicas = restore[service.Roles[i].Name]
	}
	if hasRouter(workload) {
		service.Roles = append(service.Roles, routerRole(router))
	}
	// The service is shown with the groups of its first Role.
	service.GroupSize, service.Image, service.GPUCount, service.VGPU = readGroupTemplate(roles[0].template())
	service.Ready = true
	for i := range service.Roles {
		role := &service.Roles[i]
		role.Ready = role.Replicas > 0 && role.ReadyReplicas >= role.Replicas
		service.Ready = service.Ready && role.Ready
	}
	return service, nil
}

// readGroupTemplate reads the group size of a leaderWorkerTemplate and the
// image and GPUs of each of its pods.
func readGroupTemplate(template map[string]any) (groupSize int64, image string, gpuCount int64, vgpu *vgpuRequest) {
	groupSize, _, _ = unstructured.NestedInt64(template, "size")
	containers, _, _ := unstructured.NestedSlice(template, "workerTemplate", "spec", "containers")
	if len(containers) == 0 {
		return groupSize, "", 0, nil
	}
	container, _ := containers[0].(map[string]any)
	image, _, _ = unstructured.NestedString(container, "image")
	limits, _, _ := unstructured.NestedStringMap(container, "resources", "limits")
	limit := func(name corev1.ResourceName) int64 {
		quantity, err := resource.ParseQuantity(limits[string(name)])
		if err != nil {
			return 0
		}
		return quantity.Value()
	}
	gpuCount = limit(gpuResource)
	if _, ok := limits[string(vgpuResource)]; ok {
		gpuCount = limit(vgpuResource)
		vgpu = &vgpuRequest{
			Memory:           limit(vgpuMemoryResource),
			MemoryPercentage: limit(vgpuMemoryPercentageResource),
			Cores:            limit(vgpuCoresResource),
		}
	}
	return groupSize, image, gpuCount, vgpu
}

// pdRoles counts ready prefill and decode replicas on the child
// LeaderWorkerSets, of which a role has one per revision during a rollout.
func pdRoles(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured, engine []engineRole) ([]serviceRole, error) {
	children, err := childWorkloads(ctx, cs, workload)
	if err != nil {
		return nil, err
	}
	ready := map[string]int64{}
	for _, child := range children {
		childReady, _, _ := unstructured.NestedInt64(child.Object, "status", "readyReplicas")
		ready[child.GetLabels()[disaggregatedSetRoleLabel]] += childReady
	}
	roles := []serviceRole{}
	for _, item := range engine {
		role := serviceRole{Name: item.name, Replicas: item.replicas(), ReadyReplicas: int32(ready[item.name])}
		role.GroupSize, _, role.GPUCount, _ = readGroupTemplate(item.template())
		roles = append(roles, role)
	}
	return roles, nil
}

// routerRole reports a service's router, which may be missing.
func routerRole(router *appsv1.Deployment) serviceRole {
	role := serviceRole{Name: roleRouter}
	if router != nil {
		role.ReadyReplicas = router.Status.ReadyReplicas
		if router.Spec.Replicas != nil {
			role.Replicas = *router.Spec.Replicas
		}
	}
	return role
}

func listServicePods(ctx context.Context, cs *cluster.ClientSet, namespace, name string) ([]servicePod, error) {
	var pods corev1.PodList
	if err := cs.K8sClient.List(ctx, &pods, client.InNamespace(namespace), client.MatchingLabels{serviceLabel: name}); err != nil {
		return nil, err
	}
	items := make([]servicePod, 0, len(pods.Items))
	for i := range pods.Items {
		items = append(items, toServicePod(&pods.Items[i]))
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].GroupIndex != items[j].GroupIndex {
			return items[i].GroupIndex < items[j].GroupIndex
		}
		return items[i].Name < items[j].Name
	})
	return items, nil
}

func toServicePod(pod *corev1.Pod) servicePod {
	item := servicePod{
		Name:      pod.Name,
		Role:      podRole(pod.Labels),
		Node:      pod.Spec.NodeName,
		Phase:     string(pod.Status.Phase),
		CreatedAt: pod.CreationTimestamp.Time,
	}
	if gpus, ok := gpuPod(pod); ok {
		item.GPUs, item.GPUMode = gpus.GPUs, gpus.Mode
	}
	// Router pods carry no group index and stay at 0.
	item.GroupIndex, _ = strconv.Atoi(pod.Labels[lwsGroupIndexLabel])
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			item.Ready = condition.Status == corev1.ConditionTrue
		}
	}
	for _, status := range pod.Status.ContainerStatuses {
		item.Restarts += status.RestartCount
	}
	// Sidecars, such as llm-d's routing proxy, restart with the running pod;
	// other init containers only retry before it starts.
	for _, status := range pod.Status.InitContainerStatuses {
		if IsSidecar(pod.Spec.InitContainers, status.Name) {
			item.Restarts += status.RestartCount
		}
	}
	return item
}

// IsSidecar reports whether the init container of a pod with the given name
// is a sidecar, which runs, and restarts, along with the pod's containers.
func IsSidecar(initContainers []corev1.Container, name string) bool {
	for _, container := range initContainers {
		if container.Name == name {
			return container.RestartPolicy != nil && *container.RestartPolicy == corev1.ContainerRestartPolicyAlways
		}
	}
	return false
}

// podRole names workers of a multi-node pd group after their role, as in
// prefill-worker. Router pods have no worker index.
func podRole(labels map[string]string) string {
	role, worker := labels[roleLabel], labels[lwsWorkerIndexLabel] != "0"
	switch {
	case role == roleRouter:
		return roleRouter
	case role != "" && worker:
		return role + "-" + roleWorker
	case role != "":
		return role
	case worker:
		return roleWorker
	default:
		return roleLeader
	}
}
