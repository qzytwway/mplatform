package modelserving

import (
	"context"
	"slices"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// An Inference Service is its workload and the companions created next to
// it, each named <Inference Service name><suffix> and labelled with that name.
const (
	routerSuffix        = "-router"
	ingressSuffix       = "-gateway"
	storageSecretSuffix = "-model-storage"
	datasetSuffix       = "-model"
)

type companion struct {
	gvk    schema.GroupVersionKind
	suffix string
}

// A Published service has one Gateway route: an HTTPRoute to its
// InferencePool when llm-d routes it, an Ingress to its OpenAI Service
// otherwise. Both carry the same name, which the Gateway's rules go by.
var (
	ingressCompanion   = companion{networkingv1.SchemeGroupVersion.WithKind("Ingress"), ingressSuffix}
	httpRouteCompanion = companion{httpRouteGVK, ingressSuffix}
)

func routeCompanion(workload *unstructured.Unstructured) companion {
	if isRoutedByLLMD(workload) {
		return httpRouteCompanion
	}
	return ingressCompanion
}

// serviceCompanions are every companion an Inference Service may have, in
// the order they are deleted, the reverse of creation:
//   - the llm-d Router with its RBAC objects, under llm-d routing;
//   - the Gateway route, only once Published;
//   - the OpenAI Service, always;
//   - the object storage Secret, only for s3 models;
//   - the reference to a Fluid Dataset, only for dataset models in another
//     namespace;
//   - the PodMonitor, only when the cluster has its CRD.
var serviceCompanions = []companion{
	{appsv1.SchemeGroupVersion.WithKind("Deployment"), routerSuffix},
	{rbacv1.SchemeGroupVersion.WithKind("RoleBinding"), routerSuffix},
	{rbacv1.SchemeGroupVersion.WithKind("Role"), routerSuffix},
	{corev1.SchemeGroupVersion.WithKind("ServiceAccount"), routerSuffix},
	ingressCompanion,
	{corev1.SchemeGroupVersion.WithKind("Service"), ""},
	{corev1.SchemeGroupVersion.WithKind("Secret"), storageSecretSuffix},
	{datasetGVK, datasetSuffix},
	{podMonitorGVK, ""},
}

// llmdCompanions are the companions only a service routed by llm-d has,
// deleted before the others: its Gateway route once Published, its
// InferencePool and the Service of its endpoint picker. Other services are
// not looked up for them, so deleting one needs no access to these kinds.
var llmdCompanions = []companion{
	httpRouteCompanion,
	{inferencePoolGVK, ""},
	{corev1.SchemeGroupVersion.WithKind("Service"), routerSuffix},
}

// isDisaggregated reports whether an Inference Service's workload runs it
// under PD disaggregation. A request says so in its Deployment Mode instead.
func isDisaggregated(workload *unstructured.Unstructured) bool {
	return workload.GetKind() == disaggregatedSetGVK.Kind
}

// buildServiceObjects returns everything a service consists of in creation
// order, the workload last so its pods find their Secret and Service.
func buildServiceObjects(req *serviceRequest, served *model.ServedModel, storage *model.ModelStorage) ([]client.Object, *unstructured.Unstructured, error) {
	objects := []client.Object{}
	if storage != nil {
		objects = append(objects, buildStorageSecret(req, storage))
	}
	if reference := buildDatasetReference(req, served); reference != nil {
		objects = append(objects, reference)
	}
	objects = append(objects, buildService(req))
	if req.routedByLLMD() {
		objects = append(objects, llmdRouterObjects(req)...)
	}
	build := buildLeaderWorkerSet
	if req.Mode == modePD {
		build = buildDisaggregatedSet
	}
	workload, err := build(req, served, storage)
	if err != nil {
		return nil, nil, err
	}
	return append(objects, workload), workload, nil
}

// composedService is everything a request makes of an Inference Service in a
// cluster, with the parts that are handled on their own named.
type composedService struct {
	// objects are in creation order, the workload last.
	objects  []client.Object
	workload *unstructured.Unstructured
	// The rest are nil for a service that has none.
	router           *appsv1.Deployment
	storageSecret    *corev1.Secret
	datasetReference *unstructured.Unstructured
	podMonitor       *unstructured.Unstructured
}

// composeService builds what create, preview and edit make of a request in a
// cluster: its objects, with a PodMonitor where the cluster takes one.
func composeService(ctx context.Context, cs *cluster.ClientSet, req *serviceRequest, served *model.ServedModel, storage *model.ModelStorage) (*composedService, error) {
	objects, workload, err := buildServiceObjects(req, served, storage)
	if err == nil {
		objects, err = withPodMonitor(ctx, cs, req, objects)
	}
	if err != nil {
		return nil, err
	}
	composed := &composedService{objects: objects, workload: workload}
	for _, object := range objects {
		switch part := object.(type) {
		case *appsv1.Deployment:
			composed.router = part
		case *corev1.Secret:
			composed.storageSecret = part
		case *unstructured.Unstructured:
			switch part.GroupVersionKind() {
			case datasetGVK:
				composed.datasetReference = part
			case podMonitorGVK:
				composed.podMonitor = part
			}
		}
	}
	return composed, nil
}

// buildDatasetReference returns the Dataset through which a service reads a
// dataset model kept in another namespace, as pods only mount the claims of
// their own; nil when it needs none. Fluid creates its claim, of the same name.
func buildDatasetReference(req *serviceRequest, served *model.ServedModel) *unstructured.Unstructured {
	namespace, _, _ := splitDataset(served.Dataset)
	if served.SourceType != sourceTypeDataset || namespace == req.Namespace {
		return nil
	}
	reference := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"mounts": []any{map[string]any{"mountPoint": datasetMountPrefix + served.Dataset}}},
	}}
	reference.SetGroupVersionKind(datasetGVK)
	reference.SetNamespace(req.Namespace)
	reference.SetName(datasetClaim(req, served))
	reference.SetLabels(serviceLabels(req.Name))
	return reference
}

// deleteServiceObjects deletes the workload with its companions. The workload
// goes last so a delete that failed halfway can be retried.
func deleteServiceObjects(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured) error {
	companions := serviceCompanions
	if isRoutedByLLMD(workload) {
		companions = append(slices.Clone(llmdCompanions), serviceCompanions...)
	}
	for _, companion := range companions {
		if err := deleteCompanion(ctx, cs, workload, companion); err != nil {
			return err
		}
	}
	if err := cs.K8sClient.Delete(ctx, workload); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// deleteCompanion deletes a companion of the Inference Service whose workload
// is given. A same-named object without its label is not ours and stays.
func deleteCompanion(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured, companion companion) error {
	name := workload.GetName()
	// Unstructured reads skip the informer cache, which may not have seen a
	// companion that was only just created.
	object := &unstructured.Unstructured{}
	object.SetGroupVersionKind(companion.gvk)
	err := cs.K8sClient.Get(ctx, types.NamespacedName{Namespace: workload.GetNamespace(), Name: name + companion.suffix}, object)
	// Only the PodMonitor, Dataset, InferencePool and HTTPRoute kinds may be
	// missing, in clusters without their CRDs.
	optional := companion.gvk == podMonitorGVK || companion.gvk == datasetGVK || companion.gvk == inferencePoolGVK || companion.gvk == httpRouteGVK
	if apierrors.IsNotFound(err) || (optional && apimeta.IsNoMatchError(err)) {
		return nil
	} else if err != nil {
		return err
	}
	if object.GetLabels()[serviceLabel] != name {
		return nil
	}
	return client.IgnoreNotFound(cs.K8sClient.Delete(ctx, object))
}
