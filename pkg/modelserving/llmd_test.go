package modelserving

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"
)

func llmdBody() serviceRequest {
	body := singleBody()
	body.Routing = routingLLMD
	return body
}

// llmdPDBody is a vLLM pd service routed by llm-d.
func llmdPDBody() serviceRequest {
	body := vllmPDBody()
	body.Routing = routingLLMD
	return body
}

// objectNames lists objects as Kind/name, in order.
func objectNames(objects []client.Object) []string {
	names := make([]string, 0, len(objects))
	for _, object := range objects {
		kind := reflect.TypeOf(object).Elem().Name()
		if u, ok := object.(*unstructured.Unstructured); ok {
			kind = u.GetKind()
		}
		names = append(names, kind+"/"+object.GetName())
	}
	return names
}

// findObject returns the object of type T named name among objects.
func findObject[T client.Object](t *testing.T, objects []client.Object, name string) T {
	t.Helper()
	for _, object := range objects {
		if typed, ok := object.(T); ok && object.GetName() == name {
			return typed
		}
	}
	var zero T
	require.Failf(t, "object not found", "%T %s", zero, name)
	return zero
}

// findUnstructured returns the object of kind named name among objects.
func findUnstructured(t *testing.T, objects []client.Object, kind, name string) *unstructured.Unstructured {
	t.Helper()
	for _, object := range objects {
		if u, ok := object.(*unstructured.Unstructured); ok && u.GetKind() == kind && u.GetName() == name {
			return u
		}
	}
	require.Failf(t, "object not found", "%s %s", kind, name)
	return nil
}

// dig walks parsed YAML by map keys and list indexes.
func dig(t *testing.T, value any, path ...any) any {
	t.Helper()
	for _, step := range path {
		switch key := step.(type) {
		case string:
			m, ok := value.(map[string]any)
			require.Truef(t, ok, "%v is not a map at %q", value, key)
			value, ok = m[key]
			require.Truef(t, ok, "no %q in %v", key, m)
		case int:
			list, ok := value.([]any)
			require.Truef(t, ok, "%v is not a list at %d", value, key)
			require.Less(t, key, len(list))
			value = list[key]
		}
	}
	return value
}

func parseYAML(t *testing.T, data string) map[string]any {
	t.Helper()
	parsed := map[string]any{}
	require.NoError(t, yaml.Unmarshal([]byte(data), &parsed))
	return parsed
}

// pluginTypes lists the plugin types of an EndpointPickerConfig.
func pluginTypes(t *testing.T, config map[string]any) []string {
	t.Helper()
	var types []string
	for _, plugin := range dig(t, config, "plugins").([]any) {
		types = append(types, dig(t, plugin, "type").(string))
	}
	return types
}

func TestParseRouting(t *testing.T) {
	t.Run("default routing carries no llm-d settings", func(t *testing.T) {
		body := singleBody()
		body.LLMD = &llmdRequest{EPPImage: "my/epp:1"}

		req := parseTestRequest(t, body)

		assert.Empty(t, req.Routing)
		assert.Nil(t, req.LLMD)
	})
	t.Run("llm-d defaults its images", func(t *testing.T) {
		req := parseTestRequest(t, llmdBody())

		// Only pd decode pods run the routing proxy.
		assert.Equal(t, &llmdRequest{EPPImage: defaultEPPImage, ProxyImage: defaultProxyImage}, req.LLMD)
	})
	t.Run("llm-d keeps the images it is given", func(t *testing.T) {
		body := llmdPDBody()
		body.LLMD = &llmdRequest{EPPImage: " registry.local/epp:1 ", ProxyImage: "registry.local/envoy:1", SidecarImage: "registry.local/sidecar:1"}

		req := parseTestRequest(t, body)

		assert.Equal(t, &llmdRequest{EPPImage: "registry.local/epp:1", ProxyImage: "registry.local/envoy:1", SidecarImage: "registry.local/sidecar:1"}, req.LLMD)
	})
	t.Run("pd routed by llm-d runs no engine router", func(t *testing.T) {
		body := llmdPDBody()
		body.PD.RouterReplicas, body.PD.RouterPolicy = 3, "round_robin"

		req := parseTestRequest(t, body)

		assert.Equal(t, &llmdRequest{EPPImage: defaultEPPImage, ProxyImage: defaultProxyImage, SidecarImage: defaultSidecarImage}, req.LLMD)
		assert.Empty(t, req.PD.RouterImage)
		assert.Zero(t, req.PD.RouterReplicas)
		assert.Empty(t, req.PD.RouterPolicy)
	})
	for _, tt := range []struct {
		name string
		body serviceRequest
		edit func(*serviceRequest)
		want string
	}{
		{name: "unknown routing", body: llmdBody(), edit: func(r *serviceRequest) { r.Routing = "istio" }, want: "routing must be empty or llm-d"},
		{name: "invalid endpoint picker image", body: llmdBody(), edit: func(r *serviceRequest) { r.LLMD = &llmdRequest{EPPImage: "llm-d/Epp"} }, want: "llmd.eppImage must be a valid image reference"},
		{name: "invalid proxy image", body: llmdBody(), edit: func(r *serviceRequest) { r.LLMD = &llmdRequest{ProxyImage: "bad image"} }, want: "llmd.proxyImage must be a valid image reference"},
		{name: "invalid sidecar image", body: llmdPDBody(), edit: func(r *serviceRequest) { r.LLMD = &llmdRequest{SidecarImage: "bad image"} }, want: "llmd.sidecarImage must be a valid image reference"},
	} {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			body := tt.body
			tt.edit(&body)

			_, err := parseServiceRequest(&body)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestLLMDServesChatModelsOnly(t *testing.T) {
	req := parseTestRequest(t, llmdBody())
	embedding := chatModel()
	embedding.Type = modelTypeEmbedding

	require.NoError(t, validateModelMode(&req, chatModel()))
	err := validateModelMode(&req, embedding)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "llm-d routing only supports chat models")
}

// TestDefaultRoutingRecordsNothingNew keeps services that do not use llm-d
// byte for byte as they were.
func TestDefaultRoutingRecordsNothingNew(t *testing.T) {
	for _, body := range []serviceRequest{singleBody(), vllmPDBody()} {
		req := parseTestRequest(t, body)
		objects, workload, err := buildServiceObjects(&req, chatModel(), nil)
		require.NoError(t, err)

		assert.NotContains(t, workload.GetAnnotations()[requestAnnotation], `"routing"`)
		assert.NotContains(t, workload.GetAnnotations()[requestAnnotation], `"llmd"`)
		assert.NotContains(t, workload.GetAnnotations(), routingAnnotation)
		for _, name := range objectNames(objects) {
			assert.NotContains(t, name, "InferencePool")
			assert.NotContains(t, name, "ConfigMap")
		}
	}
}

func TestLLMDWorkloadRecordsItsRouting(t *testing.T) {
	body := llmdBody()
	body.LLMD = &llmdRequest{ProxyImage: "registry.local/envoy:1"}
	req := parseTestRequest(t, body)

	workload, err := buildLeaderWorkerSet(&req, chatModel(), nil)
	require.NoError(t, err)

	assert.Equal(t, routingLLMD, workload.GetAnnotations()[routingAnnotation])
	recorded, err := storedRequest(workload)
	require.NoError(t, err)
	assert.Equal(t, routingLLMD, recorded.Routing)
	// Defaulted images are recorded as unset, so that an edit follows the
	// default of the platform that makes it.
	assert.Equal(t, &llmdRequest{ProxyImage: "registry.local/envoy:1"}, recorded.LLMD)
}

func TestLLMDServiceObjects(t *testing.T) {
	req := parseTestRequest(t, llmdBody())

	objects, workload, err := buildServiceObjects(&req, chatModel(), nil)

	require.NoError(t, err)
	assert.Equal(t, []string{
		"Service/qwen",
		"ServiceAccount/qwen-router", "Role/qwen-router", "RoleBinding/qwen-router",
		"Service/qwen-router", "InferencePool/qwen", "Deployment/qwen-router",
		"LeaderWorkerSet/qwen",
	}, objectNames(objects))
	for _, object := range objects {
		assert.Equal(t, "default", object.GetNamespace(), object.GetName())
		assert.Equal(t, "qwen", object.GetLabels()[serviceLabel], object.GetName())
	}

	t.Run("the OpenAI Service reaches the router", func(t *testing.T) {
		service := findObject[*corev1.Service](t, objects, "qwen")
		assert.Equal(t, roleRouter, service.Spec.Selector[roleLabel])
		assert.NotContains(t, service.Spec.Selector, lwsWorkerIndexLabel)
	})
	t.Run("the endpoint picker reads pods and pools of its namespace", func(t *testing.T) {
		role := findObject[*rbacv1.Role](t, objects, "qwen-router")
		assert.Equal(t, []rbacv1.PolicyRule{
			{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "watch"}},
			{APIGroups: []string{inferencePoolGVK.Group}, Resources: []string{"inferencepools"}, Verbs: []string{"get", "list", "watch"}},
			{APIGroups: []string{"llm-d.ai"}, Resources: []string{"inferenceobjectives", "inferencemodelrewrites"}, Verbs: []string{"get", "list", "watch"}},
		}, role.Rules)
		binding := findObject[*rbacv1.RoleBinding](t, objects, "qwen-router")
		assert.Equal(t, rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "qwen-router"}, binding.RoleRef)
		assert.Equal(t, []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "qwen-router", Namespace: "default"}}, binding.Subjects)
	})
	t.Run("the pool holds the group leaders", func(t *testing.T) {
		pool := findUnstructured(t, objects, "InferencePool", "qwen")
		assert.Equal(t, inferencePoolGVK, pool.GroupVersionKind())
		assert.Equal(t, map[string]any{
			"targetPorts": []any{map[string]any{"number": int64(servingPort)}},
			"selector": map[string]any{"matchLabels": map[string]any{
				managedByLabel: managedByValue, serviceLabel: "qwen", lwsWorkerIndexLabel: "0",
			}},
			"endpointPickerRef": map[string]any{
				"name":        "qwen-router",
				"port":        map[string]any{"number": int64(eppGRPCPort)},
				"failureMode": "FailClose",
			},
		}, pool.Object["spec"])
	})
	t.Run("the endpoint picker Service serves gRPC and metrics", func(t *testing.T) {
		service := findObject[*corev1.Service](t, objects, "qwen-router")
		assert.Equal(t, map[string]string{managedByLabel: managedByValue, serviceLabel: "qwen", roleLabel: roleRouter}, service.Spec.Selector)
		assert.Equal(t, []corev1.ServicePort{
			{Name: "grpc-ext-proc", Port: eppGRPCPort, TargetPort: intstr.FromInt32(eppGRPCPort), AppProtocol: new("kubernetes.io/h2c")},
			{Name: "http-metrics", Port: eppMetricsPort, TargetPort: intstr.FromInt32(eppMetricsPort)},
		}, service.Spec.Ports)
	})
	t.Run("the router runs the endpoint picker and Envoy", func(t *testing.T) {
		router := findObject[*appsv1.Deployment](t, objects, "qwen-router")
		assertLLMDRouter(t, router, &req)
	})
	t.Run("serving pods name their engine", func(t *testing.T) {
		_, pod := groupPods(t, lwsTemplate(t, workload))
		assert.Equal(t, runtimeVLLM, pod.Labels[llmdEngineLabel])
		assert.NotContains(t, pod.Labels, llmdRoleLabel)
		assertArgs(t, pod.Spec.Containers[0].Args, []string{"--port", "8000"})
	})
}

// assertLLMDRouter checks the llm-d router of req, whose configuration is
// in its pod template, so that a changed one rolls it out.
func assertLLMDRouter(t *testing.T, router *appsv1.Deployment, req *serviceRequest) {
	t.Helper()
	pool := req.Name
	labels := map[string]string{managedByLabel: managedByValue, serviceLabel: pool, roleLabel: roleRouter}
	assert.Equal(t, int32(1), *router.Spec.Replicas)
	assert.Equal(t, appsv1.RecreateDeploymentStrategyType, router.Spec.Strategy.Type)
	assert.Equal(t, labels, router.Spec.Selector.MatchLabels)
	assert.Equal(t, labels, router.Spec.Template.Labels)
	spec := router.Spec.Template.Spec
	assert.Equal(t, pool+routerSuffix, spec.ServiceAccountName)
	assert.Equal(t, int64(130), *spec.TerminationGracePeriodSeconds)
	assert.Empty(t, spec.Volumes)
	require.Len(t, spec.Containers, 2)
	requests := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("256Mi")}

	// The endpoint picker comes first, so the service detail shows its image.
	epp := spec.Containers[0]
	assert.Equal(t, "epp", epp.Name)
	assert.Equal(t, defaultEPPImage, epp.Image)
	assert.Equal(t, []string{
		"--pool-name", pool, "--pool-namespace", "default", "--pool-group", "inference.networking.k8s.io",
		"--zap-encoder", "json", "--config-text", eppConfig(req), "--grpc-health-port", "9003",
		"--v=2", "--tracing=false", "--metrics-endpoint-auth=false",
		// pprof shares the unauthenticated metrics port.
		"--enable-pprof=false",
		// Answers the proxy's health checks of it.
		"--health-checking=true",
	}, epp.Args)
	assert.Equal(t, []corev1.ContainerPort{
		{Name: "grpc", ContainerPort: eppGRPCPort},
		{Name: "grpc-health", ContainerPort: eppHealthPort},
		{Name: "metrics", ContainerPort: eppMetricsPort},
	}, epp.Ports)
	assert.Equal(t, &corev1.GRPCAction{Port: eppHealthPort, Service: new("liveness")}, epp.LivenessProbe.GRPC)
	assert.Equal(t, &corev1.GRPCAction{Port: eppHealthPort, Service: new("readiness")}, epp.ReadinessProbe.GRPC)
	assert.Equal(t, []corev1.EnvVar{
		{Name: "NAMESPACE", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.namespace"}}},
		{Name: "POD_NAME", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.name"}}},
	}, epp.Env)
	assert.Empty(t, epp.VolumeMounts)
	assert.Equal(t, requests, epp.Resources.Requests)

	envoy := spec.Containers[1]
	assert.Equal(t, "envoy", envoy.Name)
	assert.Equal(t, defaultProxyImage, envoy.Image)
	assert.Equal(t, []string{"envoy"}, envoy.Command)
	assert.Equal(t, []string{
		"--service-node", "envoy-proxy", "--log-level", "warn", "--concurrency", "2",
		"--drain-strategy", "immediate", "--drain-time-s", "60", "--config-yaml", envoyConfig,
	}, envoy.Args)
	assert.Equal(t, []corev1.ContainerPort{
		{Name: "http", ContainerPort: servingPort},
		{Name: "ready", ContainerPort: proxyReadyPort},
	}, envoy.Ports)
	assert.Equal(t, &corev1.HTTPGetAction{Path: "/ready", Port: intstr.FromInt32(proxyReadyPort)}, envoy.ReadinessProbe.HTTPGet)
	assert.Empty(t, envoy.VolumeMounts)
	assert.Equal(t, requests, envoy.Resources.Requests)
}

func TestEnvoyConfig(t *testing.T) {
	config := parseYAML(t, envoyConfig)
	listeners := dig(t, config, "static_resources", "listeners").([]any)
	require.Len(t, listeners, 2)

	ready := listeners[0]
	assert.EqualValues(t, proxyReadyPort, dig(t, ready, "address", "socket_address", "port_value"))
	assert.Equal(t, "/ready", dig(t, ready, "filter_chains", 0, "filters", 0, "typed_config", "http_filters", 0, "typed_config", "headers", 0, "string_match", "exact"))
	// It routes nothing, so no path reaches the admin interface through it.
	assert.NotContains(t, dig(t, ready, "filter_chains", 0, "filters", 0, "typed_config", "route_config"), "virtual_hosts")

	inference := listeners[1]
	assert.Equal(t, "0.0.0.0", dig(t, inference, "address", "socket_address", "address"))
	assert.EqualValues(t, servingPort, dig(t, inference, "address", "socket_address", "port_value"))
	manager := dig(t, inference, "filter_chains", 0, "filters", 0, "typed_config")
	// Only the endpoint picker may choose the backend, and clients may not
	// rename the model the Gateway allowed them.
	var removed []any
	for _, mutation := range dig(t, manager, "early_header_mutation_extensions", 0, "typed_config", "mutations").([]any) {
		removed = append(removed, dig(t, mutation, "remove"))
	}
	assert.Equal(t, []any{
		"x-gateway-destination-endpoint",
		"x-llm-d-model-name-rewrite", "x-gateway-model-name-rewrite",
		"x-llm-d-inference-objective", "x-gateway-inference-objective",
	}, removed)
	assert.Equal(t, "original_destination_cluster", dig(t, manager, "route_config", "virtual_hosts", 0, "routes", 0, "route", "cluster"))
	extProc := dig(t, manager, "http_filters", 0)
	assert.Equal(t, "envoy.filters.http.ext_proc", dig(t, extProc, "name"))
	// Fails closed, unlike llm-d's default: a request the endpoint picker did
	// not schedule has no backend, and a pd decode pod cannot serve it alone.
	assert.Equal(t, false, dig(t, extProc, "typed_config", "failure_mode_allow"))
	assert.Equal(t, "ext_proc", dig(t, extProc, "typed_config", "grpc_service", "envoy_grpc", "cluster_name"))
	assert.Equal(t, "FULL_DUPLEX_STREAMED", dig(t, extProc, "typed_config", "processing_mode", "request_body_mode"))
	assert.Equal(t, "FULL_DUPLEX_STREAMED", dig(t, extProc, "typed_config", "processing_mode", "response_body_mode"))
	assert.Equal(t, "envoy.filters.http.router", dig(t, manager, "http_filters", 1, "name"))

	clusters := map[string]any{}
	for _, item := range dig(t, config, "static_resources", "clusters").([]any) {
		clusters[dig(t, item, "name").(string)] = item
	}
	// The admin interface is reached on 127.0.0.1 from inside the pod only.
	assert.Len(t, clusters, 2)
	destination := clusters["original_destination_cluster"]
	assert.Equal(t, "ORIGINAL_DST", dig(t, destination, "type"))
	assert.Equal(t, "x-gateway-destination-endpoint", dig(t, destination, "original_dst_lb_config", "http_header_name"))
	extProcCluster := clusters["ext_proc"]
	assert.Equal(t, "STATIC", dig(t, extProcCluster, "type"))
	endpoint := dig(t, extProcCluster, "load_assignment", "endpoints", 0, "lb_endpoints", 0, "endpoint", "address", "socket_address")
	assert.Equal(t, "127.0.0.1", dig(t, endpoint, "address"))
	assert.EqualValues(t, eppGRPCPort, dig(t, endpoint, "port_value"))
	// The endpoint picker serves gRPC over TLS with a certificate of its own.
	assert.Equal(t, "envoy.transport_sockets.tls", dig(t, extProcCluster, "transport_socket", "name"))
	assert.Equal(t, []any{"h2"}, dig(t, extProcCluster, "health_checks", 0, "tls_options", "alpn_protocols"))
}

func TestEPPConfig(t *testing.T) {
	t.Run("aggregated vLLM", func(t *testing.T) {
		req := parseTestRequest(t, llmdBody())
		config := parseYAML(t, eppConfig(&req))
		assert.Equal(t, "EndpointPickerConfig", config["kind"])
		assert.Equal(t, []string{"queue-scorer", "kv-cache-utilization-scorer", "prefix-cache-scorer", "metrics-data-source", "core-metrics-extractor"}, pluginTypes(t, config))
		// vLLM is the endpoint picker's default engine.
		assert.NotContains(t, dig(t, config, "plugins", 4), "parameters")
		profile := dig(t, config, "schedulingProfiles", 0)
		assert.Equal(t, "default", dig(t, profile, "name"))
		assert.Equal(t, []any{
			map[string]any{"pluginRef": "queue-scorer", "weight": float64(2)},
			map[string]any{"pluginRef": "kv-cache-utilization-scorer", "weight": float64(2)},
			map[string]any{"pluginRef": "prefix-cache-scorer", "weight": float64(3)},
		}, dig(t, profile, "plugins"))
	})
	t.Run("aggregated SGLang reads SGLang metrics", func(t *testing.T) {
		body := llmdBody()
		body.Runtime, body.Image = runtimeSGLang, "lmsysorg/sglang:latest"
		req := parseTestRequest(t, body)
		config := parseYAML(t, eppConfig(&req))
		assert.Equal(t, "sglang", dig(t, config, "plugins", 4, "parameters", "defaultEngine"))
	})
	t.Run("pd always disaggregates", func(t *testing.T) {
		req := parseTestRequest(t, llmdPDBody())
		config := parseYAML(t, eppConfig(&req))
		assert.Equal(t, []string{
			"always-disagg-pd-decider", "disagg-profile-handler", "prefill-filter", "decode-filter",
			"approx-prefix-cache-producer", "inflight-load-producer", "prefix-cache-affinity-filter",
			"token-load-scorer", "active-request-scorer", "max-score-picker",
		}, pluginTypes(t, config))
		assert.Equal(t, "always-disagg-pd-decider", dig(t, config, "plugins", 1, "parameters", "deciders", "prefill"))
		profiles := map[string][]any{}
		for _, profile := range dig(t, config, "schedulingProfiles").([]any) {
			profiles[dig(t, profile, "name").(string)] = dig(t, profile, "plugins").([]any)
		}
		refs := func(plugins []any) []string {
			var names []string
			for _, plugin := range plugins {
				names = append(names, dig(t, plugin, "pluginRef").(string))
			}
			return names
		}
		assert.Equal(t, []string{"prefill-filter", "prefix-cache-affinity-filter", "token-load-scorer", "max-score-picker"}, refs(profiles[rolePrefill]))
		assert.Equal(t, []string{"decode-filter", "active-request-scorer", "max-score-picker"}, refs(profiles[roleDecode]))
	})
}

func TestLLMDPDDecodeRunsTheRoutingProxy(t *testing.T) {
	req := parseTestRequest(t, llmdPDBody())

	objects, workload, err := buildServiceObjects(&req, chatModel(), nil)

	require.NoError(t, err)
	// llm-d replaces vllm-router.
	assert.Equal(t, []string{
		"Service/qwen-pd",
		"ServiceAccount/qwen-pd-router", "Role/qwen-pd-router", "RoleBinding/qwen-pd-router",
		"Service/qwen-pd-router", "InferencePool/qwen-pd", "Deployment/qwen-pd-router",
		"DisaggregatedSet/qwen-pd",
	}, objectNames(objects))
	router := findObject[*appsv1.Deployment](t, objects, "qwen-pd-router")
	assertLLMDRouter(t, router, &req)

	_, decodeTemplate := pdRoleTemplate(t, workload, roleDecode)
	leader, decode := groupPods(t, decodeTemplate)
	require.Nil(t, leader)
	assert.Equal(t, roleDecode, decode.Labels[llmdRoleLabel])
	assert.Equal(t, runtimeVLLM, decode.Labels[llmdEngineLabel])
	require.Len(t, decode.Spec.InitContainers, 1)
	proxy := decode.Spec.InitContainers[0]
	assert.Equal(t, corev1.Container{
		Name:          routingProxyName,
		Image:         defaultSidecarImage,
		Args:          []string{"--port=8000", "--model-server-port=8200", "--kv-connector=nixlv2", "--secure-serving=false", "--zap-log-level=1"},
		Ports:         []corev1.ContainerPort{{Name: "sidecar", ContainerPort: servingPort}},
		RestartPolicy: new(corev1.ContainerRestartPolicyAlways),
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: new(false),
			RunAsNonRoot:             new(true),
		},
	}, proxy)
	// The engine moves behind the proxy, which takes the serving port.
	engine := decode.Spec.Containers[0]
	assertArgs(t, engine.Args, []string{"--port", "8200"})
	assert.NotContains(t, engine.Args, "8000")
	assert.Equal(t, []corev1.ContainerPort{{Name: "http", ContainerPort: decodeEnginePort}, {Name: "nixl", ContainerPort: nixlSideChannelPort}}, engine.Ports)
	for _, probe := range []*corev1.Probe{engine.ReadinessProbe, engine.StartupProbe, engine.LivenessProbe} {
		assert.Equal(t, intstr.FromInt32(decodeEnginePort), probe.HTTPGet.Port)
	}
	assert.NotContains(t, engine.Env, keepAliveEnv)

	_, prefillTemplate := pdRoleTemplate(t, workload, rolePrefill)
	_, prefill := groupPods(t, prefillTemplate)
	assert.Equal(t, rolePrefill, prefill.Labels[llmdRoleLabel])
	assert.Empty(t, prefill.Spec.InitContainers)
	assertArgs(t, prefill.Spec.Containers[0].Args, []string{"--port", "8000"})
	assert.Equal(t, intstr.FromInt32(servingPort), prefill.Spec.Containers[0].ReadinessProbe.HTTPGet.Port)
	// The routing proxy keeps connections to prefill servers open longer
	// than vLLM's default keep-alive.
	assert.Contains(t, prefill.Spec.Containers[0].Env, keepAliveEnv)
}

func TestLLMDPDOfSGLang(t *testing.T) {
	body := pdBody()
	body.Routing = routingLLMD
	body.PD.Decode.GroupSize = 2
	req := parseTestRequest(t, body)

	_, workload, err := buildServiceObjects(&req, chatModel(), nil)

	require.NoError(t, err)
	_, decodeTemplate := pdRoleTemplate(t, workload, roleDecode)
	leader, worker := groupPods(t, decodeTemplate)
	require.NotNil(t, leader)
	require.Len(t, leader.Spec.InitContainers, 1)
	assert.Contains(t, leader.Spec.InitContainers[0].Args, "--kv-connector=sglang")
	assert.Equal(t, runtimeSGLang, leader.Labels[llmdEngineLabel])
	assertArgs(t, leader.Spec.Containers[0].Args, []string{"--port", "8200"})
	// Workers serve no requests and need no proxy.
	assert.Empty(t, worker.Spec.InitContainers)
	_, prefillTemplate := pdRoleTemplate(t, workload, rolePrefill)
	_, prefill := groupPods(t, prefillTemplate)
	assert.NotContains(t, prefill.Spec.Containers[0].Env, keepAliveEnv)
}

func TestLLMDDecodeDownloadsBeforeTheProxyStarts(t *testing.T) {
	req := parseTestRequest(t, llmdPDBody())
	served := chatModel()
	served.SourceType, served.Path = sourceTypeS3, "models/qwen"
	storage := &model.ModelStorage{Endpoint: "http://minio:9000", Bucket: "models", AccessKey: "ak", SecretKey: "sk", DownloaderImage: "amazon/aws-cli"}

	_, workload, err := buildServiceObjects(&req, served, storage)

	require.NoError(t, err)
	_, decodeTemplate := pdRoleTemplate(t, workload, roleDecode)
	_, decode := groupPods(t, decodeTemplate)
	var names []string
	for _, container := range decode.Spec.InitContainers {
		names = append(names, container.Name)
	}
	assert.Equal(t, []string{"model-downloader", routingProxyName}, names)
}

func TestRequireLLMD(t *testing.T) {
	tests := []struct {
		name    string
		body    serviceRequest
		version string
		crd     bool
		status  int
		want    string
	}{
		{name: "default routing needs neither", body: singleBody(), version: "v1.28.0", status: http.StatusOK},
		{name: "llm-d needs the InferencePool CRD", body: llmdBody(), version: "v1.30.0", status: http.StatusBadRequest, want: "llm-d routing needs llm-d installed in this cluster first"},
		{name: "aggregated llm-d runs without sidecar containers", body: llmdBody(), version: "v1.28.3", crd: true, status: http.StatusOK},
		{name: "pd llm-d needs sidecar containers", body: llmdPDBody(), version: "v1.28.3", crd: true, status: http.StatusBadRequest, want: "Kubernetes 1.29 or later"},
		{name: "pd llm-d on a 1.29 cluster", body: llmdPDBody(), version: "v1.29.0-gke.1500", crd: true, status: http.StatusOK},
		{name: "pd llm-d on a cluster of unknown version", body: llmdPDBody(), version: "", crd: true, status: http.StatusBadRequest, want: "Kubernetes 1.29 or later"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := parseTestRequest(t, tt.body)
			var objects []client.Object
			if tt.crd {
				objects = append(objects, crdObject(inferencePoolCRD))
			}
			cs := newFakeClientSet(t, interceptor.Funcs{}, objects...)
			cs.Version = tt.version

			status, err := requireLLMD(context.Background(), cs, &req)

			assert.Equal(t, tt.status, status)
			if tt.want == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestDeleteLLMDService(t *testing.T) {
	ctx := context.Background()
	req := parseTestRequest(t, llmdPDBody())
	objects, workload, err := buildServiceObjects(&req, chatModel(), nil)
	require.NoError(t, err)
	cs := newFakeClientSet(t, interceptor.Funcs{})
	require.NoError(t, createObjects(ctx, cs, objects))

	require.NoError(t, deleteServiceObjects(ctx, cs, workload))

	for _, object := range objects {
		current := &unstructured.Unstructured{}
		gvk, err := cs.K8sClient.GroupVersionKindFor(object)
		require.NoError(t, err)
		current.SetGroupVersionKind(gvk)
		err = cs.K8sClient.Get(ctx, types.NamespacedName{Namespace: object.GetNamespace(), Name: object.GetName()}, current)
		assert.Truef(t, apierrors.IsNotFound(err), "%s still exists: %v", objectNames([]client.Object{object})[0], err)
	}
}

func TestDescribeLLMDService(t *testing.T) {
	ctx := context.Background()
	req := parseTestRequest(t, llmdBody())
	objects, workload, err := buildServiceObjects(&req, chatModel(), nil)
	require.NoError(t, err)
	router := findObject[*appsv1.Deployment](t, objects, "qwen-router")
	cs := newFakeClientSet(t, interceptor.Funcs{})

	t.Run("the router is a role of the service", func(t *testing.T) {
		ready := router.DeepCopy()
		ready.Status.ReadyReplicas = 1

		service, err := describeService(ctx, cs, workload, ready)

		require.NoError(t, err)
		require.Len(t, service.Roles, 2)
		assert.Equal(t, roleDefault, service.Roles[0].Name)
		assert.Equal(t, serviceRole{Name: roleRouter, Replicas: 1, ReadyReplicas: 1, Ready: true}, service.Roles[1])
	})
	t.Run("a missing router keeps the service from being ready", func(t *testing.T) {
		service, err := describeService(ctx, cs, workload, nil)

		require.NoError(t, err)
		require.Len(t, service.Roles, 2)
		assert.Equal(t, serviceRole{Name: roleRouter}, service.Roles[1])
		assert.False(t, service.Ready)
	})
	t.Run("the deployment settings show the routing and the router", func(t *testing.T) {
		config, err := readDeploymentConfig(workload, router)

		require.NoError(t, err)
		assert.Equal(t, routingLLMD, config.Routing)
		require.Len(t, config.Roles, 2)
		assert.Equal(t, roleRouter, config.Roles[1].Name)
		assert.Equal(t, int32(1), config.Roles[1].Replicas)
		assert.Equal(t, defaultEPPImage, config.Roles[1].Pods[0].Image)
	})
	t.Run("default routing shows no routing", func(t *testing.T) {
		plain := parseTestRequest(t, singleBody())
		lws, err := buildLeaderWorkerSet(&plain, chatModel(), nil)
		require.NoError(t, err)

		config, err := readDeploymentConfig(lws, nil)

		require.NoError(t, err)
		assert.Empty(t, config.Routing)
		assert.Len(t, config.Roles, 1)
	})
}

func TestPodRestartsIncludeSidecars(t *testing.T) {
	pod := &corev1.Pod{
		Spec: corev1.PodSpec{InitContainers: []corev1.Container{
			{Name: "model-downloader"},
			{Name: routingProxyName, RestartPolicy: new(corev1.ContainerRestartPolicyAlways)},
		}},
		Status: corev1.PodStatus{
			InitContainerStatuses: []corev1.ContainerStatus{
				{Name: "model-downloader", RestartCount: 4},
				{Name: routingProxyName, RestartCount: 2},
			},
			ContainerStatuses: []corev1.ContainerStatus{{Name: runtimeVLLM, RestartCount: 1}},
		},
	}

	// A downloader that retried has not restarted the running pod.
	assert.Equal(t, int32(3), toServicePod(pod).Restarts)
}

// llmdCluster serves a created llm-d service from a fake cluster.
func llmdCluster(t *testing.T, req *serviceRequest) *cluster.ClientSet {
	t.Helper()
	objects, _, err := buildServiceObjects(req, chatModel(), nil)
	require.NoError(t, err)
	cs := newFakeClientSet(t, interceptor.Funcs{}, crdObject(lwsCRD), crdObject(disaggregatedSetCRD), crdObject(inferencePoolCRD))
	require.NoError(t, createObjects(context.Background(), cs, objects))
	return cs
}

func serveHandler(t *testing.T, cs *cluster.ClientSet, method, route, path, body string, handle func(*Handler, *gin.Context)) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	handler := &Handler{cm: testClusters{"test": cs}}
	engine := gin.New()
	engine.Use(func(c *gin.Context) { c.Set("user", model.User{Username: "admin"}) })
	engine.Handle(method, route, func(c *gin.Context) { handle(handler, c) })
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
	return recorder
}

func TestScaleLLMDService(t *testing.T) {
	setupHistoryDB(t)
	const route = "/clusters/:cluster/services/:namespace/:name/scale"
	scale := func(h *Handler, c *gin.Context) { h.ScaleService(c) }

	t.Run("the llm-d router keeps its one replica", func(t *testing.T) {
		req := parseTestRequest(t, llmdPDBody())
		cs := llmdCluster(t, &req)

		recorder := serveHandler(t, cs, http.MethodPut, route, "/clusters/test/services/default/qwen-pd/scale",
			`{"prefillReplicas":2,"decodeReplicas":2,"routerReplicas":2}`, scale)

		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), "the llm-d router runs a single replica")
	})
	t.Run("prefill and decode scale as without llm-d", func(t *testing.T) {
		req := parseTestRequest(t, llmdPDBody())
		cs := llmdCluster(t, &req)

		recorder := serveHandler(t, cs, http.MethodPut, route, "/clusters/test/services/default/qwen-pd/scale",
			`{"prefillReplicas":2,"decodeReplicas":3}`, scale)

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var service inferenceService
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &service))
		replicas := map[string]int32{}
		for _, role := range service.Roles {
			replicas[role.Name] = role.Replicas
		}
		assert.Equal(t, map[string]int32{rolePrefill: 2, roleDecode: 3, roleRouter: 1}, replicas)
	})
	t.Run("a single-node service scales and shows its router", func(t *testing.T) {
		req := parseTestRequest(t, llmdBody())
		cs := llmdCluster(t, &req)

		recorder := serveHandler(t, cs, http.MethodPut, route, "/clusters/test/services/default/qwen/scale",
			`{"replicas":3}`, scale)

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var service inferenceService
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &service))
		require.Len(t, service.Roles, 2)
		assert.Equal(t, int32(3), service.Roles[0].Replicas)
		assert.Equal(t, roleRouter, service.Roles[1].Name)
		assert.Equal(t, int32(1), service.Roles[1].Replicas)
	})
}

func TestUpdateLLMDService(t *testing.T) {
	setupHistoryDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.ServedModel{}))
	served := chatModel()
	require.NoError(t, model.DB.Create(served).Error)
	const route = "/clusters/:cluster/services/:namespace/:name"
	update := func(h *Handler, c *gin.Context) { h.UpdateService(c) }
	body := llmdBody()
	body.ModelID = served.ID

	t.Run("rolls the router onto the current configuration", func(t *testing.T) {
		created := parseTestRequest(t, body)
		cs := llmdCluster(t, &created)
		// A router a former platform configured otherwise.
		ctx := context.Background()
		var current appsv1.Deployment
		require.NoError(t, cs.K8sClient.Get(ctx, types.NamespacedName{Namespace: "default", Name: "qwen-router"}, &current))
		args := current.Spec.Template.Spec.Containers[0].Args
		for i := range args {
			if args[i] == "--config-text" {
				args[i+1] = "stale"
			}
		}
		require.NoError(t, cs.K8sClient.Update(ctx, &current))
		edited := body
		edited.LLMD = &llmdRequest{EPPImage: "registry.local/epp:2"}
		raw, err := json.Marshal(edited)
		require.NoError(t, err)

		recorder := serveHandler(t, cs, http.MethodPut, route, "/clusters/test/services/default/qwen", string(raw), update)

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var router appsv1.Deployment
		require.NoError(t, cs.K8sClient.Get(ctx, types.NamespacedName{Namespace: "default", Name: "qwen-router"}, &router))
		epp := router.Spec.Template.Spec.Containers[0]
		assert.Equal(t, "registry.local/epp:2", epp.Image)
		assertArgs(t, epp.Args, []string{"--config-text", eppConfig(&created)})
		assert.Equal(t, int32(1), *router.Spec.Replicas)
	})
	t.Run("routing cannot change", func(t *testing.T) {
		created := parseTestRequest(t, body)
		cs := llmdCluster(t, &created)
		edited := body
		edited.Routing = ""
		raw, err := json.Marshal(edited)
		require.NoError(t, err)

		recorder := serveHandler(t, cs, http.MethodPut, route, "/clusters/test/services/default/qwen", string(raw), update)

		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), "routing cannot be changed")
	})
	t.Run("the edit form starts from the recorded request", func(t *testing.T) {
		created := parseTestRequest(t, body)
		cs := llmdCluster(t, &created)

		recorder := serveHandler(t, cs, http.MethodGet, route, "/clusters/test/services/default/qwen", "",
			func(h *Handler, c *gin.Context) { h.GetServiceRequest(c) })

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var recorded serviceRequest
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &recorded))
		assert.Equal(t, routingLLMD, recorded.Routing)
		assert.Equal(t, int32(1), recorded.Replicas)
	})
}

func TestRouterNameConflict(t *testing.T) {
	routed := func(name string) unstructured.Unstructured {
		workload := existingWorkload(lwsGVK, "default", name)
		workload.SetAnnotations(map[string]string{routingAnnotation: routingLLMD})
		return workload
	}
	tests := []struct {
		name     string
		body     serviceRequest
		existing unstructured.Unstructured
		want     string
	}{
		{name: "an llm-d router Service takes another service's name", body: llmdBody(), existing: existingWorkload(lwsGVK, "default", "qwen-router"), want: "qwen-router"},
		{name: "a service takes an llm-d router Service's name", body: func() serviceRequest { b := singleBody(); b.Name = "qwen-router"; return b }(), existing: routed("qwen"), want: "qwen"},
		{name: "services that are not routed by llm-d share no router Service", body: singleBody(), existing: existingWorkload(lwsGVK, "default", "qwen-router")},
		{name: "other namespaces do not clash", body: llmdBody(), existing: existingWorkload(lwsGVK, "models", "qwen-router")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := parseTestRequest(t, tt.body)

			assert.Equal(t, tt.want, routerNameConflict(&req, []unstructured.Unstructured{tt.existing}))
		})
	}
}

// TestDeletingADefaultServiceSkipsTheLLMDKinds keeps deleting services that
// are not routed by llm-d within the access it needed before.
func TestDeletingADefaultServiceSkipsTheLLMDKinds(t *testing.T) {
	ctx := context.Background()
	req := parseTestRequest(t, singleBody())
	objects, workload, err := buildServiceObjects(&req, chatModel(), nil)
	require.NoError(t, err)
	forbidden := map[string]bool{inferencePoolGVK.Kind: true}
	cs := newFakeClientSet(t, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if u, ok := obj.(*unstructured.Unstructured); ok && forbidden[u.GetKind()] {
				return apierrors.NewForbidden(schema.GroupResource{Resource: u.GetKind()}, key.Name, errors.New("no access"))
			}
			return c.Get(ctx, key, obj, opts...)
		},
	})
	require.NoError(t, createObjects(ctx, cs, objects))

	assert.NoError(t, deleteServiceObjects(ctx, cs, workload))
}

func TestLLMDInTheNodeNetwork(t *testing.T) {
	t.Run("pd is refused: anyone who reaches the node could use the routing proxy", func(t *testing.T) {
		body := llmdPDBody()
		body.RDMA = &rdmaRequest{Mode: rdmaModeHost}

		_, err := parseServiceRequest(&body)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "llm-d routing of pd services cannot use the host RDMA mode; use device-plugin")
	})
	t.Run("multi-node runs no routing proxy", func(t *testing.T) {
		body := llmdBody()
		body.Mode, body.GroupSize = modeMulti, 2
		body.RDMA = &rdmaRequest{Mode: rdmaModeHost}

		req := parseTestRequest(t, body)

		assert.Equal(t, routingLLMD, req.Routing)
	})
	t.Run("pd over a device plugin", func(t *testing.T) {
		body := llmdPDBody()
		body.RDMA = &rdmaRequest{Mode: rdmaModeDevicePlugin, Resource: "rdma/hca", ResourceCount: 1}

		req := parseTestRequest(t, body)

		assert.Equal(t, rdmaModeDevicePlugin, req.RDMA.Mode)
	})
}

func TestServiceObjectsOfAnLLMDService(t *testing.T) {
	ctx := context.Background()
	req := parseTestRequest(t, llmdBody())
	cs := llmdCluster(t, &req)

	objects, err := ServiceObjects(ctx, cs, "default", "qwen")

	require.NoError(t, err)
	assert.Contains(t, objects, ServiceObject{Kind: "Deployment", Name: "qwen-router"})
}
