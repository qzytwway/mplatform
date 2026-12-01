package modelserving

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/helmutil"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// llmdService is the workload of the Inference Service "qwen" routed by
// llm-d, in a cluster that has what llm-d routes through. A published one has
// its gateway route.
func llmdService(published bool) []client.Object {
	workload := existingWorkload(lwsGVK, "default", "qwen")
	annotations := map[string]string{modelAnnotation: "qwen-7b", routingAnnotation: routingLLMD}
	if published {
		annotations[publishedAnnotation] = "true"
	}
	workload.SetAnnotations(annotations)
	objects := []client.Object{&workload, crdObject(lwsCRD), crdObject(httpRouteCRD), crdObject(inferencePoolCRD)}
	if published {
		objects = append(objects, buildHTTPRoute(&workload))
	}
	return objects
}

// withoutCRD leaves a definition out of the cluster's objects.
func withoutCRD(objects []client.Object, name string) []client.Object {
	return slices.DeleteFunc(objects, func(object client.Object) bool {
		_, isCRD := object.(*apiextensionsv1.CustomResourceDefinition)
		return isCRD && object.GetName() == name
	})
}

// installGatewayReleaseWith installs the gateway's release with values, which
// needs useMemoryHelm and the database of setupGateway.
func installGatewayReleaseWith(t *testing.T, values map[string]any) {
	t.Helper()
	cfg, err := newActionConfig(nil, gatewayNamespace)
	require.NoError(t, err)
	require.NoError(t, helmutil.InstallPlatformRelease(context.Background(), cfg, "test", 1, addonChart(gatewayChartName, addonChartVersion, ""), values,
		helmutil.InstallReleaseOptions{ReleaseName: gatewayReleaseName, Namespace: gatewayNamespace}))
}

// getObject reads an object of the kind, nil when there is none.
func getObject(t *testing.T, cs *cluster.ClientSet, gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	t.Helper()
	object := &unstructured.Unstructured{}
	object.SetGroupVersionKind(gvk)
	err := cs.K8sClient.Get(context.Background(), client.ObjectKey{Namespace: namespace, Name: name}, object)
	if apierrors.IsNotFound(err) {
		return nil
	}
	require.NoError(t, err)
	return object
}

func TestPublishedLLMDServiceIsRoutedToItsInferencePool(t *testing.T) {
	useMemoryHelm(t)
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, llmdService(false)...)
	installGatewayReleaseWith(t, gatewayValues(&model.ModelGateway{}, nil, "standard"))
	saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true, AllowAll: true, APIKey: "sk-a"})

	published, err := clusterGateway{cs}.setPublished(context.Background(), addonOperator, lwsCRD, qwenWorkload(t, cs), true)

	require.NoError(t, err)
	assert.True(t, isPublished(published))
	assert.False(t, qwenHasRoute(t, cs), "an llm-d service gets no Ingress")
	route := getObject(t, cs, httpRouteGVK, "default", "qwen-gateway")
	require.NotNil(t, route)
	assert.Equal(t, map[string]any{
		"parentRefs": []any{map[string]any{"namespace": "higress-system", "name": "mplatform"}},
		"rules": []any{map[string]any{
			"matches": []any{map[string]any{
				"path":    map[string]any{"type": "PathPrefix", "value": "/"},
				"headers": []any{map[string]any{"type": "Exact", "name": "x-higress-llm-model", "value": "qwen-7b"}},
			}},
			"backendRefs": []any{map[string]any{"group": "inference.networking.k8s.io", "kind": "InferencePool", "name": "qwen"}},
		}},
	}, route.Object["spec"])
	gateway := getObject(t, cs, gatewayGVK, "higress-system", "mplatform")
	require.NotNil(t, gateway, "the routes attach to the platform's Gateway")
	assert.Equal(t, map[string]any{
		"gatewayClassName": "higress",
		"listeners": []any{map[string]any{
			"name": "http", "port": int64(80), "protocol": "HTTP",
			"allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "All"}},
		}},
	}, gateway.Object["spec"])
	// The gateway names the route as it names an Ingress, so the rule is the same.
	assert.Equal(t, []any{"team-a"}, allowedCallers(t, cs)["default/qwen-gateway"])
}

func TestUnpublishedLLMDServiceLosesItsRoute(t *testing.T) {
	useMemoryHelm(t)
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, llmdService(true)...)

	unpublished, err := clusterGateway{cs}.setPublished(context.Background(), addonOperator, lwsCRD, qwenWorkload(t, cs), false)

	require.NoError(t, err)
	assert.False(t, isPublished(unpublished))
	assert.Nil(t, getObject(t, cs, httpRouteGVK, "default", "qwen-gateway"))
}

func TestPublishLLMDServiceTakesTheRouteDownWhenTheSyncFails(t *testing.T) {
	useMemoryHelm(t)
	cs, _ := setupGateway(t, testQuotaKey, failingPlugins(), llmdService(false)...)

	_, err := clusterGateway{cs}.setPublished(context.Background(), addonOperator, lwsCRD, qwenWorkload(t, cs), true)

	require.Error(t, err)
	assert.Nil(t, getObject(t, cs, httpRouteGVK, "default", "qwen-gateway"))
	assert.NotContains(t, qwenWorkload(t, cs).GetAnnotations(), publishedAnnotation)
}

func TestDeletedLLMDServiceLosesItsRoute(t *testing.T) {
	cs := newFakeClientSet(t, interceptor.Funcs{}, llmdService(true)...)

	require.NoError(t, deleteServiceObjects(context.Background(), cs, qwenWorkload(t, cs)))

	assert.Nil(t, getObject(t, cs, httpRouteGVK, "default", "qwen-gateway"))
}

func TestPublishLLMDServiceRefusesBeforeChangingAnything(t *testing.T) {
	const path = "/clusters/test/services/default/qwen/publish"
	publish := func(t *testing.T, cs *cluster.ClientSet) (int, string) {
		t.Helper()
		return callRoute(t, cs, http.MethodPut, publishRoute, path, `{"published":true}`, (*Handler).PublishService)
	}
	t.Run("without what llm-d routes through", func(t *testing.T) {
		useMemoryHelm(t)
		cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, withoutCRD(llmdService(false), inferencePoolCRD)...)

		code, body := publish(t, cs)

		assertResponse(t, http.StatusBadRequest, `{"error":"install llm-d in this cluster first: publishing a service it routes needs the Gateway API and the InferencePool"}`, code, body)
		assert.Nil(t, getObject(t, cs, httpRouteGVK, "default", "qwen-gateway"))
	})
	t.Run("without the Gateway API", func(t *testing.T) {
		useMemoryHelm(t)
		cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, withoutCRD(llmdService(false), httpRouteCRD)...)

		code, body := publish(t, cs)

		assertResponse(t, http.StatusBadRequest, `{"error":"install llm-d in this cluster first: publishing a service it routes needs the Gateway API and the InferencePool"}`, code, body)
	})
	t.Run("someone else's HTTPRoute of the route's name", func(t *testing.T) {
		useMemoryHelm(t)
		foreign := buildPlatformGateway()
		foreign.SetGroupVersionKind(httpRouteGVK)
		foreign.SetNamespace("default")
		foreign.SetName("qwen-gateway")
		cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(llmdService(false), foreign)...)

		code, body := publish(t, cs)

		assertResponse(t, http.StatusConflict, `{"error":"an HTTPRoute with the gateway route's name already exists"}`, code, body)
		assert.NotContains(t, qwenWorkload(t, cs).GetAnnotations(), publishedAnnotation)
	})
	t.Run("a gateway installed before it could route to an InferencePool", func(t *testing.T) {
		useMemoryHelm(t)
		cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, llmdService(false)...)
		installGatewayReleaseWith(t, nil)

		code, body := publish(t, cs)

		assertResponse(t, http.StatusBadRequest, `{"error":"upgrade the gateway in this cluster first: it was installed before it could route to an InferencePool"}`, code, body)
		assert.Nil(t, getObject(t, cs, httpRouteGVK, "default", "qwen-gateway"))
	})
	t.Run("an Ingress of the route's name, which the gateway would take for the same route", func(t *testing.T) {
		useMemoryHelm(t)
		foreign := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "qwen-gateway"}}
		cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(llmdService(false), foreign)...)

		code, body := publish(t, cs)

		assertResponse(t, http.StatusConflict, `{"error":"an Ingress with the gateway route's name already exists"}`, code, body)
		assert.Nil(t, getObject(t, cs, httpRouteGVK, "default", "qwen-gateway"))
	})
}

func TestUninstalledGatewayLosesThePlatformGateway(t *testing.T) {
	cs := newFakeClientSet(t, interceptor.Funcs{}, buildPlatformGateway())

	require.NoError(t, deleteGatewayObjects(context.Background(), cs))

	assert.Nil(t, getObject(t, cs, gatewayGVK, "higress-system", "mplatform"))
}

// Uninstalling llm-d deletes the platform's Gateway with its definition, and
// publishing makes it again, so it does not keep the add-on.
func TestPlatformGatewayDoesNotKeepLLMD(t *testing.T) {
	gateways := definition("gateways.gateway.networking.k8s.io", "gateway.networking.k8s.io", "Gateway", true)
	cs := newFakeClientSet(t, interceptor.Funcs{}, gateways, buildPlatformGateway())
	ctx := context.Background()

	reason, err := llmdInUse(ctx, cs)
	require.NoError(t, err)
	assert.Empty(t, reason)

	foreign := buildPlatformGateway()
	foreign.SetName("someone-elses")
	require.NoError(t, cs.K8sClient.Create(ctx, foreign))
	reason, err = llmdInUse(ctx, cs)
	require.NoError(t, err)
	assert.Contains(t, reason, "delete every Gateway in this cluster first")
}

func TestPublishingAnLLMDServiceAgainKeepsItsRoute(t *testing.T) {
	useMemoryHelm(t)
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, llmdService(true)...)

	published, err := clusterGateway{cs}.setPublished(context.Background(), addonOperator, lwsCRD, qwenWorkload(t, cs), true)

	require.NoError(t, err)
	assert.True(t, isPublished(published))
	assert.NotNil(t, getObject(t, cs, httpRouteGVK, "default", "qwen-gateway"))
}

// A Published llm-d service is reached past its own proxy, so the Gateway
// has to drop what that proxy drops before the endpoint picker reads it.
func TestGatewayDropsTheHeadersThatSteerTheEndpointPicker(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	require.NoError(t, clusterGateway{cs}.sync(context.Background()))

	transformer, ok := pluginConfig(t, cs, "transformer")

	require.True(t, ok)
	assert.Equal(t, []any{
		map[string]any{"key": consumerHeader},
		map[string]any{"key": "x-gateway-destination-endpoint"},
		map[string]any{"key": "x-llm-d-model-name-rewrite"},
		map[string]any{"key": "x-gateway-model-name-rewrite"},
		map[string]any{"key": "x-llm-d-inference-objective"},
		map[string]any{"key": "x-gateway-inference-objective"},
	}, dig(t, transformer, "reqRules", 0, "headers"))
}

// Such a gateway has no transformer plugin.
func TestPublishLLMDServiceRefusesAGatewayThatWasNeverUpgraded(t *testing.T) {
	useMemoryHelm(t)
	cs, _ := setupGateway(t, "", interceptor.Funcs{}, llmdService(false)...)

	_, err := clusterGateway{cs}.setPublished(context.Background(), addonOperator, lwsCRD, qwenWorkload(t, cs), true)

	require.EqualError(t, err, "upgrade the gateway in this cluster first: it was installed before it could route to an InferencePool")
	assert.Nil(t, getObject(t, cs, httpRouteGVK, "default", "qwen-gateway"))
}
