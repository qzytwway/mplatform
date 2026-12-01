package modelserving

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	"gorm.io/gorm"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// workloadKinds are the custom resources an inference service can be, with
// the CRD that must be installed to use them.
var workloadKinds = []struct {
	crd string
	gvk schema.GroupVersionKind
}{
	{lwsCRD, lwsGVK},
	{disaggregatedSetCRD, disaggregatedSetGVK},
}

func crdInstalled(ctx context.Context, cs *cluster.ClientSet, name string) (bool, error) {
	var crd apiextensionsv1.CustomResourceDefinition
	err := cs.K8sClient.Get(ctx, types.NamespacedName{Name: name}, &crd)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// isService tells inference services from other workloads, including the
// LeaderWorkerSets a DisaggregatedSet creates for its roles.
func isService(workload *unstructured.Unstructured) bool {
	labels := workload.GetLabels()
	return labels[managedByLabel] == managedByValue && labels[disaggregatedSetNameLabel] == ""
}

func (h *Handler) ListServices(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	items, err := ListInferenceServices(c.Request.Context(), cs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// ListInferenceServices describes every inference service in the cluster,
// sorted by namespace and name.
func ListInferenceServices(ctx context.Context, cs *cluster.ClientSet) ([]inferenceService, error) {
	workloads, err := listWorkloads(ctx, cs, "")
	if err != nil {
		return nil, err
	}
	items := make([]inferenceService, 0, len(workloads))
	for i := range workloads {
		service, err := describeWorkload(ctx, cs, &workloads[i])
		if err != nil {
			return nil, err
		}
		items = append(items, service)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Namespace != items[j].Namespace {
			return items[i].Namespace < items[j].Namespace
		}
		return items[i].Name < items[j].Name
	})
	return items, nil
}

// listWorkloads returns the workloads of every inference service in
// namespace, or in the cluster when namespace is "", skipping kinds whose CRD
// is not installed.
func listWorkloads(ctx context.Context, cs *cluster.ClientSet, namespace string) ([]unstructured.Unstructured, error) {
	items := []unstructured.Unstructured{}
	for _, kind := range workloadKinds {
		installed, err := crdInstalled(ctx, cs, kind.crd)
		if err != nil {
			return nil, err
		}
		if !installed {
			continue
		}
		workloads := &unstructured.UnstructuredList{}
		workloads.SetGroupVersionKind(kind.gvk)
		if err := cs.K8sClient.List(ctx, workloads, client.InNamespace(namespace),
			client.MatchingLabels{managedByLabel: managedByValue}); err != nil {
			return nil, err
		}
		for i := range workloads.Items {
			if isService(&workloads.Items[i]) {
				items = append(items, workloads.Items[i])
			}
		}
	}
	return items, nil
}

// findWorkload returns the workload of an inference service and the name of
// its CRD, or nil when there is no such service.
func findWorkload(ctx context.Context, cs *cluster.ClientSet, namespace, name string) (*unstructured.Unstructured, string, error) {
	for _, kind := range workloadKinds {
		installed, err := crdInstalled(ctx, cs, kind.crd)
		if err != nil {
			return nil, "", err
		}
		if !installed {
			continue
		}
		workload := &unstructured.Unstructured{}
		workload.SetGroupVersionKind(kind.gvk)
		err = cs.K8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, workload)
		if apierrors.IsNotFound(err) {
			continue
		} else if err != nil {
			return nil, "", err
		}
		if isService(workload) {
			return workload, kind.crd, nil
		}
	}
	return nil, "", nil
}

// loadService resolves the cluster and the service named in the route,
// writing the error response when either is missing.
func (h *Handler) loadService(c *gin.Context) (*cluster.ClientSet, *unstructured.Unstructured, string, bool) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, nil, "", false
	}
	workload, crd, err := findWorkload(c.Request.Context(), cs, c.Param("namespace"), c.Param("name"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return nil, nil, "", false
	}
	if workload == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "inference service not found"})
		return nil, nil, "", false
	}
	return cs, workload, crd, true
}

func (h *Handler) GetService(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	detail, err := GetServiceDetail(c.Request.Context(), cs, c.Param("namespace"), c.Param("name"))
	if errors.Is(err, ErrServiceNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	} else if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, detail)
}

// ErrServiceNotFound reports that there is no inference service of a name.
var ErrServiceNotFound = errors.New("inference service not found")

// GetServiceDetail describes an inference service as its detail page shows
// it, returning ErrServiceNotFound when there is no such service.
func GetServiceDetail(ctx context.Context, cs *cluster.ClientSet, namespace, name string) (*ServiceDetail, error) {
	workload, _, err := findWorkload(ctx, cs, namespace, name)
	if err != nil {
		return nil, err
	}
	if workload == nil {
		return nil, ErrServiceNotFound
	}
	var router *appsv1.Deployment
	if hasRouter(workload) {
		if router, err = getRouter(ctx, cs, workload); err != nil {
			return nil, err
		}
	}
	service, err := describeService(ctx, cs, workload, router)
	if err != nil {
		return nil, err
	}
	pods, err := listServicePods(ctx, cs, namespace, name)
	if err != nil {
		return nil, err
	}
	config, err := readDeploymentConfig(workload, router)
	if err != nil {
		return nil, err
	}
	return &ServiceDetail{
		inferenceService: service,
		Pods:             pods,
		Deployment:       config,
		SharedSubdomain:  sharedSubdomain(workload),
		Editable:         workload.GetAnnotations()[requestAnnotation] != "",
	}, nil
}

func (h *Handler) CreateService(c *gin.Context) {
	req, served, storage, status, err := parseCreate(c)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	crd, status, err := admitService(ctx, cs, &req, served)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	objects, workload, err := buildServiceObjects(&req, served, storage)
	if err == nil {
		objects, err = withPodMonitor(ctx, cs, &req, objects)
	}
	if err != nil {
		c.JSON(createErrorStatus(err), gin.H{"error": err.Error()})
		return
	}

	err = createObjects(ctx, cs, objects)
	recordHistory(c, cs, crd, "create", nil, workload, err)
	if err != nil {
		c.JSON(createErrorStatus(err), gin.H{"error": err.Error()})
		return
	}
	service, err := describeWorkload(ctx, cs, workload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, service)
}

// parseCreate reads the request of a new service with the model it serves,
// returning the response status for errors.
func parseCreate(c *gin.Context) (serviceRequest, *model.ServedModel, *model.ModelStorage, int, error) {
	var body serviceRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		return serviceRequest{}, nil, nil, http.StatusBadRequest, err
	}
	req, err := parseServiceRequest(&body)
	if err != nil {
		return req, nil, nil, http.StatusBadRequest, err
	}
	served, storage, err := loadModelSource(req.ModelID)
	if err == nil {
		err = validateModelMode(&req, served)
	}
	if errors.Is(err, errLookupFailed) {
		return req, nil, nil, http.StatusInternalServerError, err
	} else if err != nil {
		return req, nil, nil, http.StatusBadRequest, err
	}
	return req, served, storage, http.StatusOK, nil
}

var errLookupFailed = errors.New("failed to load model source")

// loadModelSource returns the model and, for s3 models, the object storage it
// is downloaded from. Errors other than errLookupFailed are invalid requests.
func loadModelSource(modelID uint) (*model.ServedModel, *model.ModelStorage, error) {
	served, err := loadModel(modelID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, fmt.Errorf("model %d not found", modelID)
	} else if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errLookupFailed, err)
	}
	if served.SourceType != sourceTypeS3 {
		return served, nil, nil
	}
	storage, err := loadStorage()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, fmt.Errorf("configure object storage before serving s3 models")
	} else if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errLookupFailed, err)
	}
	return served, storage, nil
}

// admitService checks that the cluster can take a new service, returning the
// CRD it deploys through, or the response status and error when it cannot.
// Preview runs the same checks, so a service that previews also creates.
func admitService(ctx context.Context, cs *cluster.ClientSet, req *serviceRequest, served *model.ServedModel) (string, int, error) {
	crd, status, err := requireWorkloadCRD(ctx, cs, req.Mode)
	if err != nil {
		return "", status, err
	}
	if status, err := requireLLMD(ctx, cs, req); err != nil {
		return "", status, err
	}
	workloads, err := listWorkloads(ctx, cs, req.Namespace)
	if err != nil {
		return "", http.StatusInternalServerError, err
	}
	if other := groupNameConflict(req, workloads); other != "" {
		return "", http.StatusConflict, fmt.Errorf("name %s clashes with inference service %s in this namespace: the pods and Services of each group are named <service>-<group index>", req.Name, other)
	}
	if other := routerNameConflict(req, workloads); other != "" {
		return "", http.StatusConflict, fmt.Errorf("name %s clashes with inference service %s in this namespace: the router Service of a service routed by llm-d is named <service>-router", req.Name, other)
	}
	if status, err := requireServiceResources(ctx, cs, req, served); err != nil {
		return "", status, err
	}
	return crd, http.StatusOK, nil
}

// requireServiceResources checks that what the pods of a service use exists
// in the cluster: the vGPU components, the PriorityClass and the model's claim.
func requireServiceResources(ctx context.Context, cs *cluster.ClientSet, req *serviceRequest, served *model.ServedModel) (int, error) {
	if req.VGPU != nil {
		if status, err := requireModeComponents(cs, gpuModeVGPU); err != nil {
			return status, err
		}
	}
	if status, err := requirePriorityClass(ctx, cs, req.PriorityClassName); err != nil {
		return status, err
	}
	return requireModelClaim(ctx, cs, req.Namespace, served)
}

// requireModelDataset checks that the Fluid Dataset of a dataset model is in
// this cluster and serves its data, which references to it then share.
func requireModelDataset(ctx context.Context, cs *cluster.ClientSet, served *model.ServedModel) (int, error) {
	installed, err := crdInstalled(ctx, cs, fluidDatasetCRD)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if !installed {
		return http.StatusBadRequest, fmt.Errorf("model %s is in Fluid Dataset %s; install Fluid in this cluster first", served.Name, served.Dataset)
	}
	namespace, name, _ := splitDataset(served.Dataset)
	dataset := &unstructured.Unstructured{}
	dataset.SetGroupVersionKind(datasetGVK)
	err = cs.K8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, dataset)
	switch {
	case apierrors.IsNotFound(err):
		return http.StatusBadRequest, fmt.Errorf("the Fluid Dataset %s that model %s is kept in does not exist in this cluster", served.Dataset, served.Name)
	case err != nil:
		return http.StatusInternalServerError, err
	}
	if phase, _, _ := unstructured.NestedString(dataset.Object, "status", "phase"); phase != datasetBound {
		return http.StatusBadRequest, fmt.Errorf("the Fluid Dataset %s is not ready (phase %q); wait until it is Bound", served.Dataset, phase)
	}
	return http.StatusOK, nil
}

// requireModelClaim checks that the claim of a pvc model exists in the
// namespace of the service, as pods only mount claims of their own namespace.
func requireModelClaim(ctx context.Context, cs *cluster.ClientSet, namespace string, served *model.ServedModel) (int, error) {
	if served.SourceType == sourceTypeDataset {
		return requireModelDataset(ctx, cs, served)
	}
	if served.SourceType != sourceTypePVC {
		return http.StatusOK, nil
	}
	err := cs.K8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: served.Claim}, &corev1.PersistentVolumeClaim{})
	switch {
	case apierrors.IsNotFound(err):
		return http.StatusBadRequest, fmt.Errorf("PersistentVolumeClaim %s does not exist in namespace %s; create it there before serving model %s", served.Claim, namespace, served.Name)
	case err != nil:
		return http.StatusInternalServerError, err
	}
	return http.StatusOK, nil
}

// requireWorkloadCRD returns the CRD a mode deploys through, or the response
// status and error when it cannot be used.
func requireWorkloadCRD(ctx context.Context, cs *cluster.ClientSet, mode string) (string, int, error) {
	crd, missing := lwsCRD, "LeaderWorkerSet is not installed in this cluster; install LWS first"
	if mode == modePD {
		crd, missing = disaggregatedSetCRD, "DisaggregatedSet is not installed in this cluster; install LWS with DisaggregatedSet enabled first"
	}
	installed, err := crdInstalled(ctx, cs, crd)
	if err != nil {
		return "", http.StatusInternalServerError, err
	}
	if !installed {
		return "", http.StatusBadRequest, errors.New(missing)
	}
	return crd, http.StatusOK, nil
}

// requirePriorityClass checks that the PriorityClass pods are given exists,
// since pods naming a missing one are rejected only once the workload
// controller creates them. An empty name needs none.
func requirePriorityClass(ctx context.Context, cs *cluster.ClientSet, name string) (int, error) {
	if name == "" {
		return http.StatusOK, nil
	}
	err := cs.K8sClient.Get(ctx, types.NamespacedName{Name: name}, &schedulingv1.PriorityClass{})
	switch {
	case apierrors.IsNotFound(err):
		return http.StatusBadRequest, fmt.Errorf("PriorityClass %s does not exist in this cluster", name)
	case err != nil:
		return http.StatusInternalServerError, err
	}
	return http.StatusOK, nil
}

// groupNameConflict returns the inference service among workloads whose
// objects would take the names of req's, or "" when there is none.
// LeaderWorkerSet names the leader pod, worker StatefulSet and headless
// Service of each group <name>-<group index>, and every inference service
// has an OpenAI Service of its own name.
func groupNameConflict(req *serviceRequest, workloads []unstructured.Unstructured) string {
	for i := range workloads {
		workload := &workloads[i]
		if workload.GetNamespace() != req.Namespace {
			continue
		}
		name := workload.GetName()
		// A DisaggregatedSet names nothing <name>-<index>, but its OpenAI
		// Service still takes a group name of a new LeaderWorkerSet.
		if workload.GetKind() == lwsGVK.Kind && isGroupName(req.Name, name) ||
			req.Mode != modePD && isGroupName(name, req.Name) {
			return name
		}
	}
	return ""
}

// isGroupName reports whether name is a group name of service.
func isGroupName(name, service string) bool {
	index, ok := strings.CutPrefix(name, service+"-")
	return ok && index != "" && strings.Trim(index, "0123456789") == ""
}

// createObjects creates objects in order and removes the ones already created
// when a later one fails, so a failed service leaves nothing behind.
func createObjects(ctx context.Context, cs *cluster.ClientSet, objects []client.Object) error {
	for i, object := range objects {
		err := cs.K8sClient.Create(ctx, object)
		if err == nil {
			continue
		}
		for _, created := range objects[:i] {
			// Clean up even when the request was cancelled mid-create.
			if deleteErr := cs.K8sClient.Delete(context.WithoutCancel(ctx), created); deleteErr != nil && !apierrors.IsNotFound(deleteErr) {
				klog.Warningf("Failed to clean up %T %s/%s in cluster %s: %v", created, created.GetNamespace(), created.GetName(), cs.Name, deleteErr)
			}
		}
		return err
	}
	return nil
}

func createErrorStatus(err error) int {
	switch {
	case apierrors.IsAlreadyExists(err), apierrors.IsConflict(err), errors.Is(err, errDatasetMoved):
		return http.StatusConflict
	case apierrors.IsNotFound(err), apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func (h *Handler) ScaleService(c *gin.Context) {
	cs, workload, crd, ok := h.loadService(c)
	if !ok {
		return
	}
	var req scaleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.RouterReplicas != nil && isRoutedByLLMD(workload) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the llm-d router runs a single replica, which keeps the whole picture of its pool"})
		return
	}
	scaled, err := scaleWorkload(workload, &req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	// Look the router up first so a missing one fails before anything changes.
	var router *appsv1.Deployment
	if req.RouterReplicas != nil && isDisaggregated(workload) {
		if router, err = getRouter(ctx, cs, workload); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if router == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "the router of this service is missing"})
			return
		}
	}
	err = cs.K8sClient.Update(ctx, scaled)
	recordHistory(c, cs, crd, "update", workload, scaled, err)
	if err != nil {
		c.JSON(createErrorStatus(err), gin.H{"error": err.Error()})
		return
	}
	var service inferenceService
	if router == nil {
		service, err = describeWorkload(ctx, cs, scaled)
	} else {
		if router, err = scaleRouter(ctx, cs, router, *req.RouterReplicas); err != nil {
			c.JSON(createErrorStatus(err), gin.H{"error": fmt.Sprintf("prefill and decode were scaled, but scaling the router failed: %v", err)})
			return
		}
		// The patched router, since the informer cache may not have it yet.
		service, err = describeService(ctx, cs, scaled, router)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, service)
}

// scaleWorkload returns a copy of workload with the requested replica counts.
// The router of a pd service is scaled apart.
func scaleWorkload(workload *unstructured.Unstructured, req *scaleRequest) (*unstructured.Unstructured, error) {
	scaled := workload.DeepCopy()
	if !isDisaggregated(workload) {
		if req.Replicas < 1 {
			return nil, fmt.Errorf("replicas must be at least 1")
		}
		return scaled, unstructured.SetNestedField(scaled.Object, int64(req.Replicas), "spec", "replicas")
	}
	if req.PrefillReplicas < 1 || req.DecodeReplicas < 1 {
		return nil, fmt.Errorf("prefillReplicas and decodeReplicas must be at least 1")
	}
	if req.PrefillReplicas > maxPDRoleReplicas || req.DecodeReplicas > maxPDRoleReplicas {
		return nil, fmt.Errorf("prefillReplicas and decodeReplicas must be at most %d", maxPDRoleReplicas)
	}
	if req.RouterReplicas != nil && *req.RouterReplicas < 1 {
		return nil, fmt.Errorf("routerReplicas must be at least 1")
	}
	replicas := map[string]int32{rolePrefill: req.PrefillReplicas, roleDecode: req.DecodeReplicas}
	roles, _, _ := unstructured.NestedSlice(scaled.Object, "spec", "roles")
	for _, item := range roles {
		role, _ := item.(map[string]any)
		name, _, _ := unstructured.NestedString(role, "name")
		if err := unstructured.SetNestedField(role, int64(replicas[name]), "spec", "replicas"); err != nil {
			return nil, err
		}
	}
	return scaled, unstructured.SetNestedSlice(scaled.Object, roles, "spec", "roles")
}

func (h *Handler) DeleteService(c *gin.Context) {
	cs, workload, crd, ok := h.loadService(c)
	if !ok {
		return
	}
	err := deleteServiceObjects(c.Request.Context(), cs, workload)
	recordHistory(c, cs, crd, "delete", workload, nil, err)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if isPublished(workload) {
		if err := (clusterGateway{cs}).sync(c.Request.Context()); err != nil {
			writeGatewayError(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"message": "inference service deleted"})
}
