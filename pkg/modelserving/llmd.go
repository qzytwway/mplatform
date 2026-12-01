package modelserving

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/qzytwway/mplatform/pkg/cluster"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	utilversion "k8s.io/apimachinery/pkg/util/version"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// An Inference Service routed by llm-d runs the llm-d Router in standalone
// mode, as llm-d v1.0.0 deploys it by default: its endpoint picker and an
// Envoy proxy in one pod, in front of an InferencePool of the service's
// serving pods. The objects follow the templates of the llm-d-router-standalone
// chart v1.0.0 with its default values, without TLS between the proxy and
// model servers, except where noted: the proxy fails closed where the chart
// fails open, as a pd decode pod cannot serve a request alone; the endpoint
// picker serves metrics without authentication, which would need cluster-wide
// RBAC, and so without pprof; the configuration is passed in flags, not a
// ConfigMap, so only those who may change the router change how it routes.
const (
	routingLLMD       = "llm-d"
	routingAnnotation = "model-serving.mplatform.io/routing"

	inferencePoolCRD = "inferencepools.inference.networking.k8s.io"

	defaultEPPImage     = "ghcr.io/llm-d/llm-d-router-endpoint-picker:v1.0.0"
	defaultProxyImage   = "docker.io/envoyproxy/envoy:distroless-v1.33.2"
	defaultSidecarImage = "ghcr.io/llm-d/llm-d-router-disagg-sidecar:v1.0.0"

	// The endpoint picker labels llm-d reads off serving pods: the engine,
	// whose metric names it maps, and the pd role, which its prefill and
	// decode filters select by.
	llmdEngineLabel = "llm-d.ai/engine-type"
	llmdRoleLabel   = "llm-d.ai/role"

	eppGRPCPort    = 9002
	eppHealthPort  = 9003
	eppMetricsPort = 9090
	proxyReadyPort = 19001
	// decodeEnginePort is where a decode engine serves behind the routing
	// proxy, which takes servingPort; it is the proxy's default.
	decodeEnginePort = 8200
	routingProxyName = "routing-proxy"
)

var (
	inferencePoolGVK = schema.GroupVersionKind{Group: "inference.networking.k8s.io", Version: "v1", Kind: "InferencePool"}

	// sidecarsVersion runs init containers with restartPolicy Always as
	// sidecars by default; older clusters never finish initializing them.
	sidecarsVersion = utilversion.MustParseGeneric("1.29")

	// keepAliveEnv keeps a vLLM prefill server's connections open longer
	// than the routing proxy keeps idle ones, whose reuse vLLM's default of 5
	// seconds would reset.
	keepAliveEnv = corev1.EnvVar{Name: "VLLM_HTTP_TIMEOUT_KEEP_ALIVE", Value: "120"}

	routerRequests = corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse("100m"),
		corev1.ResourceMemory: resource.MustParse("256Mi"),
	}
)

// llmdRequest holds the images of the llm-d Router; parsing defaults them,
// and the routing proxy's only under pd disaggregation.
type llmdRequest struct {
	EPPImage     string `json:"eppImage,omitempty"`
	ProxyImage   string `json:"proxyImage,omitempty"`
	SidecarImage string `json:"sidecarImage,omitempty"`
}

// llmdDefaults are the images a request that names none runs, which the
// service form shows.
var llmdDefaults = llmdRequest{EPPImage: defaultEPPImage, ProxyImage: defaultProxyImage, SidecarImage: defaultSidecarImage}

func (req *serviceRequest) routedByLLMD() bool {
	return req.Routing == routingLLMD
}

func isRoutedByLLMD(workload *unstructured.Unstructured) bool {
	return workload.GetAnnotations()[routingAnnotation] == routingLLMD
}

// hasRouter reports whether an Inference Service's workload comes with a
// router, which is looked up as <name>-router. Every pd service has one,
// also one from before llm-d routed them all.
func hasRouter(workload *unstructured.Unstructured) bool {
	return isDisaggregated(workload) || isRoutedByLLMD(workload)
}

// parseRouting checks how requests reach the serving pods, after the mode
// is parsed. Only the llm-d Router pairs the prefill and decode servers of a
// pd service, which is therefore routed by it whatever the request says.
func parseRouting(req serviceRequest) (serviceRequest, error) {
	if req.Mode == modePD {
		req.Routing = routingLLMD
	}
	switch req.Routing {
	case "":
		req.LLMD = nil
		return req, nil
	case routingLLMD:
	default:
		return req, fmt.Errorf("routing must be empty or %s", routingLLMD)
	}
	// The routing proxy sends each prefill to the address a request header
	// names. In the node network anyone who reaches the node could use it.
	if req.Mode == modePD && req.RDMA != nil && req.RDMA.Mode == rdmaModeHost {
		return req, fmt.Errorf("%s routing of %s services cannot use the %s RDMA mode; use %s", routingLLMD, modePD, rdmaModeHost, rdmaModeDevicePlugin)
	}
	body := llmdRequest{}
	if req.LLMD != nil {
		body = *req.LLMD
	}
	llmd := llmdRequest{
		EPPImage:   defaultIfEmpty(body.EPPImage, defaultEPPImage),
		ProxyImage: defaultIfEmpty(body.ProxyImage, defaultProxyImage),
	}
	images := map[string]string{"llmd.eppImage": llmd.EPPImage, "llmd.proxyImage": llmd.ProxyImage}
	if req.Mode == modePD {
		llmd.SidecarImage = defaultIfEmpty(body.SidecarImage, defaultSidecarImage)
		images["llmd.sidecarImage"] = llmd.SidecarImage
	}
	// In field order, so that the first invalid field is the one reported.
	for _, field := range []string{"llmd.eppImage", "llmd.proxyImage", "llmd.sidecarImage"} {
		if image, ok := images[field]; ok {
			if err := validateImage(field, image); err != nil {
				return req, err
			}
		}
	}
	req.LLMD = &llmd
	return req, nil
}

func defaultIfEmpty(value, fallback string) string {
	if trimmed := strings.TrimSpace(value); trimmed != "" {
		return trimmed
	}
	return fallback
}

// recordedLLMD is the llm-d part of the request recorded on a workload: a
// defaulted image is recorded as unset, so that an edit follows the default.
func recordedLLMD(llmd *llmdRequest) *llmdRequest {
	if llmd == nil {
		return nil
	}
	unlessDefault := func(image, fallback string) string {
		if image == fallback {
			return ""
		}
		return image
	}
	return &llmdRequest{
		EPPImage:     unlessDefault(llmd.EPPImage, defaultEPPImage),
		ProxyImage:   unlessDefault(llmd.ProxyImage, defaultProxyImage),
		SidecarImage: unlessDefault(llmd.SidecarImage, defaultSidecarImage),
	}
}

// requireLLMD checks that the cluster can run the llm-d Router of a service:
// it has the InferencePool CRD and, for a pd service, whose decode pods run
// the routing proxy as a sidecar container, Kubernetes 1.29 or later.
func requireLLMD(ctx context.Context, cs *cluster.ClientSet, req *serviceRequest) (int, error) {
	if !req.routedByLLMD() {
		return http.StatusOK, nil
	}
	installed, err := crdInstalled(ctx, cs, inferencePoolCRD)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if !installed {
		return http.StatusBadRequest, errors.New("llm-d routing needs llm-d installed in this cluster first")
	}
	if req.Mode == modePD && !runsSidecars(cs.Version) {
		return http.StatusBadRequest, fmt.Errorf("llm-d routing of %s services needs Kubernetes %s or later, which runs sidecar containers; this cluster runs %q", modePD, "1.29", cs.Version)
	}
	return http.StatusOK, nil
}

// routerNameConflict returns the inference service among workloads whose
// OpenAI Service takes the name of the llm-d Router's Service,
// <service>-router, either way round; "" when there is none.
func routerNameConflict(req *serviceRequest, workloads []unstructured.Unstructured) string {
	for i := range workloads {
		workload := &workloads[i]
		if workload.GetNamespace() != req.Namespace {
			continue
		}
		name := workload.GetName()
		if req.routedByLLMD() && name == req.Name+routerSuffix || isRoutedByLLMD(workload) && req.Name == name+routerSuffix {
			return name
		}
	}
	return ""
}

// runsSidecars reports whether a cluster of the given version runs sidecar
// containers. A version that does not parse is taken as too old.
func runsSidecars(version string) bool {
	parsed, err := utilversion.ParseGeneric(version)
	return err == nil && parsed.AtLeast(sidecarsVersion)
}

// llmdRouterObjects returns the llm-d Router of a service with what it
// needs, in creation order: its RBAC objects, the Service its endpoint picker
// is reached at, the InferencePool it schedules over, and the router
// Deployment.
func llmdRouterObjects(req *serviceRequest) []client.Object {
	meta := metav1.ObjectMeta{Name: req.Name + routerSuffix, Namespace: req.Namespace, Labels: serviceLabels(req.Name)}
	return []client.Object{
		&corev1.ServiceAccount{ObjectMeta: meta},
		&rbacv1.Role{
			ObjectMeta: meta,
			Rules: []rbacv1.PolicyRule{
				{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "watch"}},
				{APIGroups: []string{inferencePoolGVK.Group}, Resources: []string{"inferencepools"}, Verbs: []string{"get", "list", "watch"}},
				// Optional CRDs the endpoint picker reads when a cluster has them.
				{APIGroups: []string{"llm-d.ai"}, Resources: []string{"inferenceobjectives", "inferencemodelrewrites"}, Verbs: []string{"get", "list", "watch"}},
			},
		},
		&rbacv1.RoleBinding{
			ObjectMeta: meta,
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: meta.Name},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: meta.Name, Namespace: req.Namespace}},
		},
		buildEPPService(meta),
		buildInferencePool(req),
		buildLLMDRouter(req, meta),
	}
}

func routerPodLabels(name string) map[string]string {
	labels := serviceLabels(name)
	labels[roleLabel] = roleRouter
	return labels
}

// buildEPPService is where Gateways reach the endpoint picker, as the
// InferencePool names it. The router's own proxy reaches it in its pod.
func buildEPPService(meta metav1.ObjectMeta) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: meta,
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: routerPodLabels(meta.Labels[serviceLabel]),
			Ports: []corev1.ServicePort{
				{Name: "grpc-ext-proc", Port: eppGRPCPort, TargetPort: intstr.FromInt32(eppGRPCPort), AppProtocol: new("kubernetes.io/h2c")},
				{Name: "http-metrics", Port: eppMetricsPort, TargetPort: intstr.FromInt32(eppMetricsPort)},
			},
		},
	}
}

// buildInferencePool pools the pods that serve HTTP: the leader of every
// group, which are prefill and decode leaders under pd disaggregation. Like
// the proxy, and unlike llm-d's default, it tells Gateways to fail closed;
// the endpoint picker itself does not read it.
func buildInferencePool(req *serviceRequest) *unstructured.Unstructured {
	selector := map[string]any{lwsWorkerIndexLabel: "0"}
	for key, value := range serviceLabels(req.Name) {
		selector[key] = value
	}
	pool := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"targetPorts": []any{map[string]any{"number": int64(servingPort)}},
			"selector":    map[string]any{"matchLabels": selector},
			"endpointPickerRef": map[string]any{
				"name":        req.Name + routerSuffix,
				"port":        map[string]any{"number": int64(eppGRPCPort)},
				"failureMode": "FailClose",
			},
		},
	}}
	pool.SetGroupVersionKind(inferencePoolGVK)
	pool.SetNamespace(req.Namespace)
	pool.SetName(req.Name)
	pool.SetLabels(serviceLabels(req.Name))
	return pool
}

// buildLLMDRouter runs one router: the endpoint picker keeps the prefix
// cache index and in-flight load in memory, which a second replica would not
// see. Recreate keeps two from running during a rollout, as llm-d does. Its
// configuration is in its pod template, so that a change rolls it out.
func buildLLMDRouter(req *serviceRequest, meta metav1.ObjectMeta) *appsv1.Deployment {
	labels := routerPodLabels(req.Name)
	return &appsv1.Deployment{
		ObjectMeta: meta,
		Spec: appsv1.DeploymentSpec{
			Replicas: new(int32(1)),
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					ServiceAccountName: meta.Name,
					// It serves every request, so it is not preempted for its
					// own engines and runs where they may.
					PriorityClassName: req.PriorityClassName,
					Tolerations:       req.Tolerations,
					// llm-d's: as long as the model servers take to drain.
					TerminationGracePeriodSeconds: new(int64(130)),
					Containers:                    []corev1.Container{eppContainer(req), proxyContainer(req)},
				},
			},
		},
	}
}

// eppContainer runs the endpoint picker with the flags the chart renders. It
// serves gRPC in plaintext, which is how the cluster's Gateway reaches it for
// a Published service, as it reaches the serving pods; its metrics without
// authentication, which would need cluster-wide RBAC, so pprof, which shares
// their port, is off; the port still serves /debug/plugins/state, which shows
// the prefix cache blocks and in-flight load of each pod. Health checking
// answers the proxy's health checks of it, which otherwise fail and leave the
// proxy routing to it in panic mode.
func eppContainer(req *serviceRequest) corev1.Container {
	fieldEnv := func(name, path string) corev1.EnvVar {
		return corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: path}}}
	}
	healthProbe := func(service string) corev1.ProbeHandler {
		return corev1.ProbeHandler{GRPC: &corev1.GRPCAction{Port: eppHealthPort, Service: new(service)}}
	}
	return corev1.Container{
		Name:  "epp",
		Image: req.LLMD.EPPImage,
		Args: append([]string{
			"--pool-name", req.Name,
			"--pool-namespace", req.Namespace,
			"--pool-group", inferencePoolGVK.Group,
			"--zap-encoder", "json",
			"--config-text", eppConfig(req),
			"--grpc-health-port", fmt.Sprint(eppHealthPort),
			"--v=2",
			"--tracing=false",
			"--metrics-endpoint-auth=false",
			"--enable-pprof=false",
			"--health-checking=true",
			"--secure-serving=false",
		}, eppExperimentalArgs(req)...),
		Env: []corev1.EnvVar{fieldEnv("NAMESPACE", "metadata.namespace"), fieldEnv("POD_NAME", "metadata.name")},
		Ports: []corev1.ContainerPort{
			{Name: "grpc", ContainerPort: eppGRPCPort},
			{Name: "grpc-health", ContainerPort: eppHealthPort},
			{Name: "metrics", ContainerPort: eppMetricsPort},
		},
		LivenessProbe:  &corev1.Probe{ProbeHandler: healthProbe("liveness"), InitialDelaySeconds: 5, PeriodSeconds: 10},
		ReadinessProbe: &corev1.Probe{ProbeHandler: healthProbe("readiness"), PeriodSeconds: 2},
		// Requests keep the router out of the BestEffort class; llm-d
		// sizes it for far more traffic.
		Resources: corev1.ResourceRequirements{Requests: routerRequests.DeepCopy()},
	}
}

// proxyContainer runs Envoy on the serving port, which the OpenAI Service
// targets. Two worker threads match its requests; left alone, Envoy starts
// one per CPU of a GPU node.
func proxyContainer(req *serviceRequest) corev1.Container {
	return corev1.Container{
		Name:    "envoy",
		Image:   req.LLMD.ProxyImage,
		Command: []string{"envoy"},
		Args: []string{
			"--service-node", "envoy-proxy", "--log-level", "warn", "--concurrency", "2",
			"--drain-strategy", "immediate", "--drain-time-s", "60", "--config-yaml", envoyConfig,
		},
		Ports: []corev1.ContainerPort{
			{Name: "http", ContainerPort: servingPort},
			{Name: "ready", ContainerPort: proxyReadyPort},
		},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler:     corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/ready", Port: intstr.FromInt32(proxyReadyPort)}},
			PeriodSeconds:    5,
			TimeoutSeconds:   1,
			FailureThreshold: 1,
		},
		Resources: corev1.ResourceRequirements{Requests: routerRequests.DeepCopy()},
	}
}

// routingProxy is the sidecar of a pd decode pod that runs the prefill of
// each request on the prefill pod the endpoint picker chose, then decodes
// on its own engine. It takes the serving port the InferencePool targets.
// Like llm-d's, it does not check that the prefill pod is in the pool.
func routingProxy(req *serviceRequest) corev1.Container {
	return corev1.Container{
		Name:  routingProxyName,
		Image: req.LLMD.SidecarImage,
		Args: []string{
			fmt.Sprintf("--port=%d", servingPort),
			fmt.Sprintf("--model-server-port=%d", decodeEnginePort),
			"--kv-connector=" + req.engine().llmdConnector,
			"--secure-serving=false",
			"--zap-log-level=1",
		},
		Ports:         []corev1.ContainerPort{{Name: "sidecar", ContainerPort: servingPort}},
		RestartPolicy: new(corev1.ContainerRestartPolicyAlways),
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: new(false),
			RunAsNonRoot:             new(true),
		},
	}
}

// enginePort is where a serving pod's engine listens: behind the routing
// proxy on a pd decode pod routed by llm-d, otherwise on the serving port.
func enginePort(req *serviceRequest, pdRole string) int32 {
	if pdRole == roleDecode && req.routedByLLMD() {
		return decodeEnginePort
	}
	return servingPort
}

// llmdPodLabels are the labels llm-d reads off the serving pods of a role.
func llmdPodLabels(req *serviceRequest, pdRole string) map[string]string {
	if !req.routedByLLMD() {
		return nil
	}
	labels := map[string]string{llmdEngineLabel: req.Runtime}
	if pdRole != "" {
		labels[llmdRoleLabel] = pdRole
	}
	return labels
}

// llmdEnv is what the platform sets on a role's engine for llm-d, before the
// user's env.
func llmdEnv(req *serviceRequest, pdRole string) []corev1.EnvVar {
	if req.routedByLLMD() && pdRole == rolePrefill && req.Runtime == runtimeVLLM {
		return []corev1.EnvVar{keepAliveEnv}
	}
	return nil
}

// eppConfig is the endpoint picker's configuration: under pd
// disaggregation, the one of llm-d's pd guide, which always disaggregates,
// as SGLang decode servers must, with the plugins' default parameters instead
// of those measured for its hardware; otherwise the chart's default, which
// scores queue length, KV cache use and prefix cache hits.
func eppConfig(req *serviceRequest) string {
	if req.Mode == modePD {
		return fmt.Sprintf(pdEPPConfig, disaggregatedSetNameLabel+"="+req.Name)
	}
	extractor := "- type: core-metrics-extractor\n"
	// The endpoint picker reads vLLM metric names unless told otherwise.
	if req.Runtime != runtimeVLLM {
		extractor += fmt.Sprintf("  parameters:\n    defaultEngine: %q\n", req.Runtime)
	}
	return strings.Replace(aggregatedEPPConfig, "- type: core-metrics-extractor\n", extractor, 1)
}

const aggregatedEPPConfig = `apiVersion: llm-d.ai/v1
kind: EndpointPickerConfig
plugins:
- type: queue-scorer
- type: kv-cache-utilization-scorer
- type: prefix-cache-scorer
- type: metrics-data-source
  parameters:
    scheme: "http"
    path: "/metrics"
    insecureSkipVerify: true
- type: core-metrics-extractor
schedulingProfiles:
- name: default
  plugins:
  - pluginRef: queue-scorer
    weight: 2
  - pluginRef: kv-cache-utilization-scorer
    weight: 2
  - pluginRef: prefix-cache-scorer
    weight: 3
`

// eppExperimentalArgs lets the endpoint picker of a pd service load the
// rollout screener of pdEPPConfig, which llm-d v1.0.0 ships as experimental.
func eppExperimentalArgs(req *serviceRequest) []string {
	if req.Mode != modePD {
		return nil
	}
	return []string{"--allow-experimental-plugins=true"}
}

// pdEPPConfig takes the label selector of the service's pods. An edit rolls
// both roles out to a new revision; the screener sends each request to the
// pods of one revision, and to none of a revision before both its roles are
// ready, so prefill and decode servers of different revisions never pair. It
// fails closed: with no such revision the endpoint picker answers 503.
const pdEPPConfig = `apiVersion: llm-d.ai/v1
kind: EndpointPickerConfig
plugins:
- type: disaggregatedset-rollout-screener
  parameters:
    scope:
      labelSelector: %q
    revisionGating:
      mode: max-role
      requiredRoles: [prefill, decode]
- type: always-disagg-pd-decider
- type: disagg-profile-handler
  parameters:
    deciders:
      prefill: always-disagg-pd-decider
- type: prefill-filter
- type: decode-filter
- type: approx-prefix-cache-producer
- type: inflight-load-producer
- type: prefix-cache-affinity-filter
- type: token-load-scorer
- type: active-request-scorer
- type: max-score-picker
schedulingProfiles:
- name: prefill
  plugins:
  - pluginRef: prefill-filter
  - pluginRef: prefix-cache-affinity-filter
  - pluginRef: token-load-scorer
  - pluginRef: max-score-picker
- name: decode
  plugins:
  - pluginRef: decode-filter
  - pluginRef: active-request-scorer
  - pluginRef: max-score-picker
`

// routerOnlyHeaders are the request headers only the endpoint picker may set:
// they pick the backend, rewrite the model after the Gateway allowed the
// Caller the one requested, or choose a priority. envoyConfig below removes
// them from what clients send, and so does the Gateway's transformer plugin,
// as a Published service's route does not pass the service's own proxy. An
// HTTPRoute filter would be too late: the endpoint picker reads them first.
var routerOnlyHeaders = []string{
	"x-gateway-destination-endpoint",
	"x-llm-d-model-name-rewrite",
	"x-gateway-model-name-rewrite",
	"x-llm-d-inference-objective",
	"x-gateway-inference-objective",
}

// envoyConfig is the proxy of the chart's Envoy preset in sidecar mode, which
// reaches the endpoint picker in its pod in plaintext, rendered with failOpen
// false rather than the chart's true: it has no fallback route, cluster or
// Service. It leaves out the chart's IPv6 listener addresses, which fail to
// bind on nodes without IPv6, its access logs, and its readiness listener's
// route to the admin interface; it strips more headers clients could set.
// The proxy serves on servingPort and reaches the endpoint picker on
// eppGRPCPort.
const envoyConfig = `admin:
  address:
    socket_address:
      address: 127.0.0.1
      port_value: 19000
  access_log:
  - name: envoy.access_loggers.file
    typed_config:
      "@type": type.googleapis.com/envoy.extensions.access_loggers.file.v3.FileAccessLog
      path: /dev/null
static_resources:
  listeners:
  - name: envoy-proxy-ready-0.0.0.0-19001
    address:
      socket_address:
        address: 0.0.0.0
        port_value: 19001
    filter_chains:
    - filters:
      - name: envoy.filters.network.http_connection_manager
        typed_config:
          "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
          stat_prefix: envoy-ready-http
          # Routes nothing: the chart's route of /stats/prometheus to the admin
          # port, which normalizes paths this listener does not, also reaches
          # the admin interface's other handlers, such as /quitquitquit.
          route_config:
            name: local_route
          http_filters:
          - name: envoy.filters.http.health_check
            typed_config:
              "@type": type.googleapis.com/envoy.extensions.filters.http.health_check.v3.HealthCheck
              pass_through_mode: false
              headers:
              - name: ":path"
                string_match:
                  exact: "/ready"
          - name: envoy.filters.http.router
            typed_config:
              "@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router
  - name: inference
    address:
      socket_address:
        address: 0.0.0.0
        port_value: 8000
    per_connection_buffer_limit_bytes: 32768
    filter_chains:
    - name: inference
      filters:
      - name: envoy.filters.network.http_connection_manager
        typed_config:
          "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
          stat_prefix: http-8000
          # Only the endpoint picker may set the destination header: removing
          # a client's before route selection keeps clients from picking the
          # backend themselves. The endpoint picker would also rewrite the
          # model after the Gateway allowed the Caller the one requested, and
          # let clients choose their own priority.
          early_header_mutation_extensions:
          - name: envoy.http.early_header_mutation.header_mutation
            typed_config:
              "@type": type.googleapis.com/envoy.extensions.http.early_header_mutation.header_mutation.v3.HeaderMutation
              mutations:
              - remove: x-gateway-destination-endpoint
              - remove: x-llm-d-model-name-rewrite
              - remove: x-gateway-model-name-rewrite
              - remove: x-llm-d-inference-objective
              - remove: x-gateway-inference-objective
          route_config:
            name: inference
            virtual_hosts:
            - name: inference
              domains: ["*"]
              routes:
              - match:
                  prefix: "/"
                route:
                  cluster: original_destination_cluster
                  timeout: 86400s
                  idle_timeout: 86400s
                  upgrade_configs:
                  - upgrade_type: websocket
                typed_per_filter_config:
                  envoy.filters.http.ext_proc:
                    "@type": type.googleapis.com/envoy.config.route.v3.FilterConfig
                    config: {}
          http_filters:
          - name: envoy.filters.http.ext_proc
            typed_config:
              "@type": type.googleapis.com/envoy.extensions.filters.http.ext_proc.v3.ExternalProcessor
              failure_mode_allow: false
              grpc_service:
                envoy_grpc:
                  cluster_name: ext_proc
                  authority: localhost:9002
                timeout: 10s
              processing_mode:
                request_header_mode: SEND
                response_header_mode: SEND
                request_body_mode: FULL_DUPLEX_STREAMED
                response_body_mode: FULL_DUPLEX_STREAMED
                request_trailer_mode: SEND
                response_trailer_mode: SEND
              message_timeout: 1000s
          - name: envoy.filters.http.router
            typed_config:
              "@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router
              suppress_envoy_headers: true
          http2_protocol_options:
            max_concurrent_streams: 100
            initial_stream_window_size: 65536
            initial_connection_window_size: 1048576
          use_remote_address: true
          normalize_path: true
          merge_slashes: true
          server_header_transformation: PASS_THROUGH
          common_http_protocol_options:
            headers_with_underscores_action: REJECT_REQUEST
          path_with_escaped_slashes_action: UNESCAPE_AND_REDIRECT
  clusters:
  - name: original_destination_cluster
    type: ORIGINAL_DST
    connect_timeout: 1000s
    lb_policy: CLUSTER_PROVIDED
    circuit_breakers:
      thresholds:
      - max_connections: 40000
        max_pending_requests: 40000
        max_requests: 40000
    original_dst_lb_config:
      use_http_header: true
      http_header_name: x-gateway-destination-endpoint
  - name: ext_proc
    type: STATIC
    connect_timeout: 86400s
    lb_policy: LEAST_REQUEST
    circuit_breakers:
      thresholds:
      - max_connections: 40000
        max_pending_requests: 40000
        max_requests: 40000
        max_retries: 1024
    health_checks:
    - timeout: 2s
      interval: 10s
      unhealthy_threshold: 3
      healthy_threshold: 2
      reuse_connection: true
      grpc_health_check:
        service_name: "envoy.service.ext_proc.v3.ExternalProcessor"
    typed_extension_protocol_options:
      envoy.extensions.upstreams.http.v3.HttpProtocolOptions:
        "@type": type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions
        explicit_http_config:
          http2_protocol_options:
            initial_stream_window_size: 65536
            initial_connection_window_size: 1048576
    load_assignment:
      cluster_name: ext_proc
      endpoints:
      - locality:
          region: ext_proc/e2e/0
        lb_endpoints:
        - endpoint:
            address:
              socket_address:
                address: 127.0.0.1
                port_value: 9002
          load_balancing_weight: 1
`
