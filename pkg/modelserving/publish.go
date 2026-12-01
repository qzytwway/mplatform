package modelserving

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	publishedAnnotation = "model-serving.mplatform.io/published"
	ingressClass        = "higress"
	// Higress routes on a request header when an Ingress carries this
	// annotation prefix followed by the header name.
	exactHeaderAnnotation = "higress.io/exact-match-header-"
)

var (
	errIngressNameTaken = errors.New("an Ingress with the gateway route's name already exists")

	httpRouteGVK = schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"}
	gatewayGVK   = schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "Gateway"}
)

// platformGatewayName names the Gateway the HTTPRoutes of Published services
// attach to, which tells Higress to serve them on its HTTP port.
const platformGatewayName = "mplatform"

type publishRequest struct {
	Published *bool `json:"published"`
}

type publishedService struct {
	Namespace string
	Name      string
	Model     string
}

func isPublished(workload *unstructured.Unstructured) bool {
	return workload.GetAnnotations()[publishedAnnotation] == "true"
}

func listPublished(ctx context.Context, cs *cluster.ClientSet) ([]publishedService, error) {
	workloads, err := listWorkloads(ctx, cs, "")
	if err != nil {
		return nil, err
	}
	published := []publishedService{}
	for i := range workloads {
		if isPublished(&workloads[i]) {
			published = append(published, publishedService{
				Namespace: workloads[i].GetNamespace(),
				Name:      workloads[i].GetName(),
				Model:     workloads[i].GetAnnotations()[modelAnnotation],
			})
		}
	}
	return published, nil
}

func (h *Handler) PublishService(c *gin.Context) {
	var req publishRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Published == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "published is required"})
		return
	}
	cs, existing, ok := h.loadService(c)
	if !ok {
		return
	}
	workload, crd := existing.workload, existing.crd
	ctx := c.Request.Context()
	updated, err := clusterGateway{cs}.setPublished(ctx, c.MustGet("user").(model.User).ID, crd, workload, *req.Published)
	if err != nil {
		writeGatewayError(c, err)
		return
	}
	service, err := describeWorkload(ctx, cs, updated)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, service)
}

// publishService creates the service's gateway route, marks the workload and
// syncs the gateway. Until the sync lands the route is only covered by the
// gateway-wide key check, so any failure takes the route down again.
func publishService(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	if err := applyRoute(ctx, cs, workload); err != nil {
		return nil, err
	}
	marked, err := markPublished(ctx, cs, workload, true)
	if err == nil {
		err = syncInstalledGateway(ctx, cs)
	}
	if err == nil {
		return marked, nil
	}
	if rollbackErr := rollbackPublish(context.WithoutCancel(ctx), cs, workload, marked); rollbackErr != nil {
		klog.Errorf("Failed to roll back publishing %s/%s in cluster %s: %v", workload.GetNamespace(), workload.GetName(), cs.Name, rollbackErr)
		return nil, fmt.Errorf("publishing failed: %w; rolling it back also failed, unpublish the service to clean up: %w", err, rollbackErr)
	}
	return nil, fmt.Errorf("the service was not published: %w", err)
}

// rollbackPublish removes the route first, so nothing stays reachable even
// if a later step fails. marked is nil when the workload was never marked.
func rollbackPublish(ctx context.Context, cs *cluster.ClientSet, workload, marked *unstructured.Unstructured) error {
	if err := deleteCompanion(ctx, cs, workload, routeCompanion(workload)); err != nil {
		return err
	}
	if marked != nil {
		if _, err := markPublished(ctx, cs, marked, false); err != nil {
			return err
		}
	}
	// The route is gone either way; a stale rule for it is harmless.
	if err := syncInstalledGateway(ctx, cs); err != nil {
		klog.Warningf("Failed to resync model gateway in cluster %s after a failed publish: %v", cs.Name, err)
	}
	return nil
}

// unpublishService removes the route before the mark, so a failure never
// leaves a route that is reachable but not marked as published.
func unpublishService(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	if err := deleteCompanion(ctx, cs, workload, routeCompanion(workload)); err != nil {
		return nil, err
	}
	return markPublished(ctx, cs, workload, false)
}

// markPublished returns the workload updated with or without the published
// annotation.
func markPublished(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured, published bool) (*unstructured.Unstructured, error) {
	updated := workload.DeepCopy()
	annotations := updated.GetAnnotations()
	if published {
		annotations[publishedAnnotation] = "true"
	} else {
		delete(annotations, publishedAnnotation)
	}
	updated.SetAnnotations(annotations)
	if err := cs.K8sClient.Update(ctx, updated); err != nil {
		return nil, err
	}
	return updated, nil
}

// buildIngress routes requests whose body names the service's model to the
// service; the gateway's model-router plugin copies the name into the header.
func buildIngress(workload *unstructured.Unstructured) *networkingv1.Ingress {
	name := workload.GetName()
	return &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name + ingressSuffix,
			Namespace:   workload.GetNamespace(),
			Labels:      serviceLabels(name),
			Annotations: map[string]string{exactHeaderAnnotation + modelHeader: workload.GetAnnotations()[modelAnnotation]},
		},
		Spec: networkingv1.IngressSpec{
			IngressClassName: new(ingressClass),
			Rules: []networkingv1.IngressRule{{IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{
				Paths: []networkingv1.HTTPIngressPath{{
					Path:     "/",
					PathType: new(networkingv1.PathTypePrefix),
					Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
						Name: name,
						Port: networkingv1.ServiceBackendPort{Number: servingPort},
					}},
				}},
			}}}},
		},
	}
}

func applyIngress(ctx context.Context, cs *cluster.ClientSet, ingress *networkingv1.Ingress) error {
	err := cs.K8sClient.Create(ctx, ingress)
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	var existing networkingv1.Ingress
	if err := cs.K8sClient.Get(ctx, client.ObjectKeyFromObject(ingress), &existing); err != nil {
		return err
	}
	if existing.Labels[serviceLabel] != ingress.Labels[serviceLabel] {
		return errIngressNameTaken
	}
	existing.Annotations = ingress.Annotations
	existing.Spec = ingress.Spec
	return cs.K8sClient.Update(ctx, &existing)
}

// applyRoute creates the service's Gateway route: an Ingress to its OpenAI
// Service, or for a service llm-d routes an HTTPRoute to its InferencePool,
// so the Gateway asks the service's endpoint picker for the pod itself.
func applyRoute(ctx context.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured) error {
	if !isRoutedByLLMD(workload) {
		return applyIngress(ctx, cs, buildIngress(workload))
	}
	// The gateway names an Ingress and an HTTPRoute of one name as the same
	// route, so nobody else's Ingress may have it either.
	route := buildHTTPRoute(workload)
	err := cs.K8sClient.Get(ctx, client.ObjectKeyFromObject(route), &networkingv1.Ingress{})
	if err == nil {
		return errIngressNameTaken
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	if err := cs.K8sClient.Create(ctx, buildPlatformGateway()); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	err = cs.K8sClient.Create(ctx, route)
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(httpRouteGVK)
	if err := cs.K8sClient.Get(ctx, client.ObjectKeyFromObject(route), existing); err != nil {
		return err
	}
	if existing.GetLabels()[serviceLabel] != workload.GetName() {
		return &gatewayError{conflicting, "an HTTPRoute with the gateway route's name already exists"}
	}
	existing.Object["spec"] = route.Object["spec"]
	return cs.K8sClient.Update(ctx, existing)
}

// buildHTTPRoute routes requests whose body names the service's model to the
// service's InferencePool, the way buildIngress routes them to its Service.
func buildHTTPRoute(workload *unstructured.Unstructured) *unstructured.Unstructured {
	name := workload.GetName()
	route := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"parentRefs": []any{map[string]any{"namespace": gatewayNamespace, "name": platformGatewayName}},
			"rules": []any{map[string]any{
				"matches": []any{map[string]any{
					"path":    map[string]any{"type": "PathPrefix", "value": "/"},
					"headers": []any{map[string]any{"type": "Exact", "name": modelHeader, "value": workload.GetAnnotations()[modelAnnotation]}},
				}},
				"backendRefs": []any{map[string]any{"group": inferencePoolGVK.Group, "kind": inferencePoolGVK.Kind, "name": name}},
			}},
		},
	}}
	route.SetGroupVersionKind(httpRouteGVK)
	route.SetNamespace(workload.GetNamespace())
	route.SetName(name + ingressSuffix)
	route.SetLabels(serviceLabels(name))
	return route
}

// buildPlatformGateway has Higress serve the HTTPRoutes of every namespace
// on its HTTP port, next to the Ingresses it serves there.
func buildPlatformGateway() *unstructured.Unstructured {
	gateway := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"gatewayClassName": ingressClass,
			"listeners": []any{map[string]any{
				"name": "http", "port": int64(80), "protocol": "HTTP",
				"allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "All"}},
			}},
		},
	}}
	gateway.SetGroupVersionKind(gatewayGVK)
	gateway.SetNamespace(gatewayNamespace)
	gateway.SetName(platformGatewayName)
	gateway.SetLabels(map[string]string{managedByLabel: managedByValue})
	return gateway
}
