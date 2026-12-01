package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/common"
	"github.com/qzytwway/mplatform/pkg/kube"
	pkgmodel "github.com/qzytwway/mplatform/pkg/model"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"k8s.io/kubectl/pkg/describe"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

func objectToYAML(obj *unstructured.Unstructured) string {
	if obj == nil {
		return ""
	}
	obj.SetManagedFields(nil)
	yamlBytes, err := yaml.Marshal(obj)
	if err != nil {
		return ""
	}
	return string(yamlBytes)
}

// resourceToolTarget is what the Tools that read resources of any kind are
// called on: the kind as the cluster knows it, and the namespace asked for.
type resourceToolTarget struct {
	resource  resourceInfo
	namespace string
}

// prepareResourceTool prepares a Tool that reads resources of a kind. The
// kind is looked up in the cluster once, for the permission and for the read.
func prepareResourceTool(execute func(ctx context.Context, cs *cluster.ClientSet, target resourceToolTarget, args map[string]interface{}) (string, bool)) func(context.Context, *cluster.ClientSet, map[string]interface{}) (toolCall, error) {
	return func(ctx context.Context, cs *cluster.ClientSet, args map[string]interface{}) (toolCall, error) {
		kind, err := getRequiredString(args, "kind")
		if err != nil {
			return toolCall{}, err
		}
		namespace, _ := args["namespace"].(string)
		target := resourceToolTarget{resource: resolveResourceInfo(ctx, cs, kind), namespace: strings.TrimSpace(namespace)}
		return toolCall{
			permissions: []toolPermission{{
				Resource:  common.HistoryResourceType(target.resource.Resource, target.resource.Group),
				Verb:      string(common.VerbGet),
				Namespace: permissionNamespace(target.resource, target.namespace),
			}},
			run: func(ctx context.Context, _ pkgmodel.User) (string, bool) {
				return execute(ctx, cs, target, args)
			},
		}, nil
	}
}

func executeGetResource(ctx context.Context, cs *cluster.ClientSet, target resourceToolTarget, args map[string]interface{}) (string, bool) {
	name, err := getRequiredString(args, "name")
	if err != nil {
		return "Error: " + err.Error(), true
	}
	resource, namespace := target.resource, target.namespace
	obj := buildObjectForResource(resource)
	key := k8stypes.NamespacedName{
		Name:      name,
		Namespace: normalizeNamespace(resource, namespace),
	}
	if err := cs.K8sClient.Get(ctx, key, obj); err != nil {
		return fmt.Sprintf("Error getting %s/%s: %v", resource.Kind, name, err), true
	}

	// Clean up managed fields
	obj.SetManagedFields(nil)
	annotations := obj.GetAnnotations()
	if annotations != nil {
		delete(annotations, "kubectl.kubernetes.io/last-applied-configuration")
		obj.SetAnnotations(annotations)
	}
	redactSensitiveResourceData(resource, obj)

	yamlBytes, err := yaml.Marshal(obj.Object)
	if err != nil {
		return fmt.Sprintf("Error marshaling resource: %v", err), true
	}

	return string(yamlBytes), false
}

func executeDescribeResource(_ context.Context, cs *cluster.ClientSet, target resourceToolTarget, args map[string]interface{}) (string, bool) {
	name, err := getRequiredString(args, "name")
	if err != nil {
		return "Error: " + err.Error(), true
	}
	resource, namespace := target.resource, target.namespace
	describer, ok := describe.DescriberFor(resource.GVK().GroupKind(), cs.K8sClient.Configuration)
	if !ok {
		return fmt.Sprintf("Error: no describer found for %s", resource.Kind), true
	}
	result, err := describer.Describe(normalizeNamespace(resource, namespace), name, describe.DescriberSettings{ShowEvents: true})
	if err != nil {
		return fmt.Sprintf("Error describing %s/%s: %v", resource.Kind, name, err), true
	}
	return result, false
}

func redactSensitiveResourceData(resource resourceInfo, obj *unstructured.Unstructured) {
	kind := strings.ToLower(strings.TrimSpace(resource.Kind))
	switch kind {
	case "secret", "configmap":
		redactObjectMapValues(obj.Object, "data")
		redactObjectMapValues(obj.Object, "stringData")
		redactObjectMapValues(obj.Object, "binaryData")
	}
}

func redactObjectMapValues(object map[string]interface{}, key string) {
	raw, ok := object[key]
	if !ok {
		return
	}
	valueMap, ok := raw.(map[string]interface{})
	if !ok {
		return
	}
	if len(valueMap) == 0 {
		return
	}
	for k := range valueMap {
		valueMap[k] = "***"
	}
	object[key] = valueMap
}

func executeListResources(ctx context.Context, cs *cluster.ClientSet, target resourceToolTarget, args map[string]interface{}) (string, bool) {
	labelSelector, _ := args["label_selector"].(string)

	resource := target.resource
	namespace := normalizeNamespace(resource, target.namespace)
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(resource.ListGVK())

	var listOpts []client.ListOption
	if namespace != "" {
		listOpts = append(listOpts, client.InNamespace(namespace))
	}
	if labelSelector != "" {
		selector, err := labels.Parse(labelSelector)
		if err != nil {
			return fmt.Sprintf("Error parsing label_selector: %v", err), true
		}
		listOpts = append(listOpts, client.MatchingLabelsSelector{Selector: selector})
	}

	if err := cs.K8sClient.List(ctx, list, listOpts...); err != nil {
		return fmt.Sprintf("Error listing %s: %v", resource.Kind, err), true
	}

	// Build a summary
	var sb strings.Builder
	kindLower := strings.ToLower(resource.Kind)
	fmt.Fprintf(&sb, "Found %d %s(s)", len(list.Items), resource.Kind)
	if namespace != "" {
		fmt.Fprintf(&sb, " in namespace %s", namespace)
	}
	if labelSelector != "" {
		fmt.Fprintf(&sb, " (label_selector: %s)", labelSelector)
	}
	sb.WriteString(":\n\n")

	for _, item := range list.Items {
		name := item.GetName()
		ns := item.GetNamespace()
		creationTime := item.GetCreationTimestamp().Format("2006-01-02 15:04:05")

		if ns != "" {
			fmt.Fprintf(&sb, "- %s/%s (created: %s)", ns, name, creationTime)
		} else {
			fmt.Fprintf(&sb, "- %s (created: %s)", name, creationTime)
		}

		for _, detail := range resourceSummaryDetails(kindLower, item) {
			fmt.Fprintf(&sb, " | %s", detail)
		}
		sb.WriteString("\n")
	}

	return sb.String(), false
}

func resourceSummaryDetails(kindLower string, item unstructured.Unstructured) []string {
	details := make([]string, 0, 8)

	if phase, ok, _ := unstructured.NestedString(item.Object, "status", "phase"); ok && phase != "" {
		details = append(details, "phase="+phase)
	}

	details = append(details, kindSpecificResourceSummaryDetails(kindLower, item)...)

	if len(details) == 0 {
		if labels := item.GetLabels(); len(labels) > 0 {
			labelKeys := make([]string, 0, len(labels))
			for k := range labels {
				labelKeys = append(labelKeys, k)
			}
			sort.Strings(labelKeys)
			labelsSummary := make([]string, 0, 3)
			for i, k := range labelKeys {
				if i == 3 {
					break
				}
				v := labels[k]
				labelsSummary = append(labelsSummary, k+"="+v)
			}
			details = append(details, "labels="+strings.Join(labelsSummary, ","))
		}
	}

	return details
}

func kindSpecificResourceSummaryDetails(kindLower string, item unstructured.Unstructured) []string {
	m := common.LookupResource(kindLower)
	if m == nil {
		return nil
	}
	switch m.Plural {
	case common.Pods:
		return podSummaryDetails(item)
	case common.Deployments:
		return deploymentSummaryDetails(item)
	case common.StatefulSets, common.ReplicaSets:
		return replicaSummaryDetails(item)
	case common.DaemonSets:
		return daemonSetSummaryDetails(item)
	case common.Services:
		return serviceSummaryDetails(item)
	case common.Nodes:
		return nodeSummaryDetails(item)
	case common.Namespaces:
		return namespaceSummaryDetails(item)
	case common.Jobs:
		return jobSummaryDetails(item)
	case common.PersistentVolumeClaims:
		return pvcSummaryDetails(item)
	default:
		return nil
	}
}

func podSummaryDetails(item unstructured.Unstructured) []string {
	details := make([]string, 0, 4)
	ready := int64(0)
	total := int64(0)
	restarts := int64(0)
	if statuses, found, _ := unstructured.NestedSlice(item.Object, "status", "containerStatuses"); found {
		for _, s := range statuses {
			statusMap, ok := s.(map[string]interface{})
			if !ok {
				continue
			}
			total++
			if isReady, ok := statusMap["ready"].(bool); ok && isReady {
				ready++
			}
			if restartValue, ok := asInt64(statusMap["restartCount"]); ok {
				restarts += restartValue
			}
		}
	}
	details = append(details, fmt.Sprintf("ready=%d/%d", ready, total))
	details = append(details, fmt.Sprintf("restarts=%d", restarts))
	if podIP, ok, _ := unstructured.NestedString(item.Object, "status", "podIP"); ok && podIP != "" {
		details = append(details, "podIP="+podIP)
	}
	if nodeName, ok, _ := unstructured.NestedString(item.Object, "spec", "nodeName"); ok && nodeName != "" {
		details = append(details, "node="+nodeName)
	}
	return details
}

func deploymentSummaryDetails(item unstructured.Unstructured) []string {
	details := make([]string, 0, 3)
	ready, _, _ := unstructured.NestedInt64(item.Object, "status", "readyReplicas")
	desired, hasDesired, _ := unstructured.NestedInt64(item.Object, "spec", "replicas")
	if !hasDesired {
		desired = 1
	}
	details = append(details, fmt.Sprintf("ready=%d/%d", ready, desired))
	if updated, ok, _ := unstructured.NestedInt64(item.Object, "status", "updatedReplicas"); ok {
		details = append(details, fmt.Sprintf("updated=%d", updated))
	}
	if available, ok, _ := unstructured.NestedInt64(item.Object, "status", "availableReplicas"); ok {
		details = append(details, fmt.Sprintf("available=%d", available))
	}
	return details
}

func replicaSummaryDetails(item unstructured.Unstructured) []string {
	details := make([]string, 0, 1)
	ready, _, _ := unstructured.NestedInt64(item.Object, "status", "readyReplicas")
	desired, hasDesired, _ := unstructured.NestedInt64(item.Object, "spec", "replicas")
	if !hasDesired {
		desired = 1
	}
	details = append(details, fmt.Sprintf("ready=%d/%d", ready, desired))
	return details
}

func daemonSetSummaryDetails(item unstructured.Unstructured) []string {
	ready, _, _ := unstructured.NestedInt64(item.Object, "status", "numberReady")
	desired, _, _ := unstructured.NestedInt64(item.Object, "status", "desiredNumberScheduled")
	return []string{fmt.Sprintf("ready=%d/%d", ready, desired)}
}

func serviceSummaryDetails(item unstructured.Unstructured) []string {
	details := make([]string, 0, 3)
	if serviceType, ok, _ := unstructured.NestedString(item.Object, "spec", "type"); ok && serviceType != "" {
		details = append(details, "type="+serviceType)
	}
	if clusterIP, ok, _ := unstructured.NestedString(item.Object, "spec", "clusterIP"); ok && clusterIP != "" {
		details = append(details, "clusterIP="+clusterIP)
	}
	if ingress, found, _ := unstructured.NestedSlice(item.Object, "status", "loadBalancer", "ingress"); found && len(ingress) > 0 {
		external := serviceExternalAddresses(ingress)
		if len(external) > 0 {
			details = append(details, "external="+strings.Join(external, ","))
		}
	}
	return details
}

func serviceExternalAddresses(ingress []interface{}) []string {
	external := make([]string, 0, len(ingress))
	for _, entry := range ingress {
		ingressMap, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		if ip, ok := ingressMap["ip"].(string); ok && ip != "" {
			external = append(external, ip)
			continue
		}
		if hostname, ok := ingressMap["hostname"].(string); ok && hostname != "" {
			external = append(external, hostname)
		}
	}
	sort.Strings(external)
	return external
}

func nodeSummaryDetails(item unstructured.Unstructured) []string {
	details := make([]string, 0, 3)
	if ready := nodeReadyStatus(item.Object); ready != "" {
		details = append(details, "ready="+ready)
	}
	if version, ok, _ := unstructured.NestedString(item.Object, "status", "nodeInfo", "kubeletVersion"); ok && version != "" {
		details = append(details, "kubelet="+version)
	}
	roles := nodeRoles(item.GetLabels())
	if len(roles) > 0 {
		details = append(details, "roles="+strings.Join(roles, ","))
	}
	return details
}

func namespaceSummaryDetails(item unstructured.Unstructured) []string {
	if phase, ok, _ := unstructured.NestedString(item.Object, "status", "phase"); ok && phase != "" {
		return []string{"status=" + phase}
	}
	return nil
}

func jobSummaryDetails(item unstructured.Unstructured) []string {
	succeeded, _, _ := unstructured.NestedInt64(item.Object, "status", "succeeded")
	failed, _, _ := unstructured.NestedInt64(item.Object, "status", "failed")
	active, _, _ := unstructured.NestedInt64(item.Object, "status", "active")
	return []string{
		fmt.Sprintf("active=%d", active),
		fmt.Sprintf("succeeded=%d", succeeded),
		fmt.Sprintf("failed=%d", failed),
	}
}

func pvcSummaryDetails(item unstructured.Unstructured) []string {
	details := make([]string, 0, 3)
	if phase, ok, _ := unstructured.NestedString(item.Object, "status", "phase"); ok && phase != "" {
		details = append(details, "status="+phase)
	}
	if storageClass, ok, _ := unstructured.NestedString(item.Object, "spec", "storageClassName"); ok && storageClass != "" {
		details = append(details, "storageClass="+storageClass)
	}
	if capacity, ok, _ := unstructured.NestedString(item.Object, "status", "capacity", "storage"); ok && capacity != "" {
		details = append(details, "capacity="+capacity)
	}
	return details
}

func nodeReadyStatus(obj map[string]interface{}) string {
	conditions, found, _ := unstructured.NestedSlice(obj, "status", "conditions")
	if !found {
		return ""
	}
	for _, c := range conditions {
		conditionMap, ok := c.(map[string]interface{})
		if !ok {
			continue
		}
		typeValue, _ := conditionMap["type"].(string)
		if typeValue != "Ready" {
			continue
		}
		if statusValue, ok := conditionMap["status"].(string); ok {
			return statusValue
		}
		return fmt.Sprintf("%v", conditionMap["status"])
	}
	return ""
}

func nodeRoles(labels map[string]string) []string {
	roles := make([]string, 0, 3)
	for key := range labels {
		if strings.HasPrefix(key, "node-role.kubernetes.io/") {
			role := strings.TrimPrefix(key, "node-role.kubernetes.io/")
			if role == "" {
				role = "worker"
			}
			roles = append(roles, role)
		}
	}
	sort.Strings(roles)
	return roles
}

func asInt64(v interface{}) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case uint:
		return int64(n), true
	case uint8:
		return int64(n), true
	case uint16:
		return int64(n), true
	case uint32:
		return int64(n), true
	case uint64:
		if n > ^uint64(0)>>1 {
			return 0, false
		}
		return int64(n), true
	case float64:
		return int64(n), true
	case float32:
		return int64(n), true
	default:
		return 0, false
	}
}

// prepareGetPodLogs reads the Pod's name and namespace once, for the
// permission and for the read.
func prepareGetPodLogs(_ context.Context, cs *cluster.ClientSet, args map[string]interface{}) (toolCall, error) {
	name, err := getRequiredString(args, "name")
	if err != nil {
		return toolCall{}, err
	}
	namespace, err := getRequiredString(args, "namespace")
	if err != nil {
		return toolCall{}, err
	}
	return toolCall{
		permissions: []toolPermission{{Resource: string(common.Pods), Verb: string(common.VerbLog), Namespace: namespace}},
		run: func(ctx context.Context, _ pkgmodel.User) (string, bool) {
			return executeGetPodLogs(ctx, cs, name, namespace, args)
		},
	}, nil
}

func executeGetPodLogs(ctx context.Context, cs *cluster.ClientSet, name, namespace string, args map[string]interface{}) (string, bool) {
	container, _ := args["container"].(string)

	tailLines := int64(100)
	if tl, ok := args["tail_lines"].(float64); ok {
		tailLines = int64(tl)
	}
	previous, _ := args["previous"].(bool)

	logOpts := &corev1.PodLogOptions{
		TailLines: &tailLines,
		Previous:  previous,
	}
	if container != "" {
		logOpts.Container = container
	}

	req := cs.K8sClient.ClientSet.CoreV1().Pods(namespace).GetLogs(name, logOpts)
	stream, err := req.Stream(ctx)
	if err != nil {
		return fmt.Sprintf("Error getting logs for pod %s/%s: %v", namespace, name, err), true
	}
	defer func() {
		if err := stream.Close(); err != nil {
			klog.Warningf("Failed to close pod log stream for %s/%s: %v", namespace, name, err)
		}
	}()

	logBytes, err := io.ReadAll(io.LimitReader(stream, 32*1024)) // 32KB limit
	if err != nil {
		return fmt.Sprintf("Error reading logs: %v", err), true
	}

	if len(logBytes) == 0 {
		return fmt.Sprintf("No logs available for pod %s/%s", namespace, name), false
	}

	return fmt.Sprintf("Logs for pod %s/%s:\n\n```\n%s\n```", namespace, name, string(logBytes)), false
}

type execInPodOptions struct {
	Name      string
	Namespace string
	Container string
	Command   []string
	Timeout   time.Duration
}

const maxExecInPodOutputBytes = 1 * 1024 * 1024

type execOutputLimit struct {
	mu        sync.Mutex
	remaining int
	truncated bool
}

type execOutputWriter struct {
	limit  *execOutputLimit
	buffer bytes.Buffer
}

func (w *execOutputWriter) Write(p []byte) (int, error) {
	w.limit.mu.Lock()
	defer w.limit.mu.Unlock()

	written := len(p)
	if len(p) > w.limit.remaining {
		p = p[:w.limit.remaining]
		w.limit.truncated = true
	}
	if len(p) > 0 {
		_, _ = w.buffer.Write(p)
		w.limit.remaining -= len(p)
	}
	return written, nil
}

func parseExecInPodOptions(args map[string]interface{}) (execInPodOptions, error) {
	name, err := getRequiredString(args, "name")
	if err != nil {
		return execInPodOptions{}, err
	}
	namespace, err := getRequiredString(args, "namespace")
	if err != nil {
		return execInPodOptions{}, err
	}
	container, _ := args["container"].(string)
	container = strings.TrimSpace(container)

	var command []string
	switch values := args["command"].(type) {
	case []string:
		command = values
	case []interface{}:
		command = make([]string, 0, len(values))
		for _, value := range values {
			argument, ok := value.(string)
			if !ok {
				return execInPodOptions{}, fmt.Errorf("every command argument must be a string")
			}
			command = append(command, argument)
		}
	}
	if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return execInPodOptions{}, fmt.Errorf("command is required")
	}
	rawTimeout := args["timeout_seconds"]
	timeoutSeconds, ok := asInt64(rawTimeout)
	if !ok || timeoutSeconds <= 0 {
		return execInPodOptions{}, fmt.Errorf("timeout_seconds must be a positive integer")
	}
	if value, ok := rawTimeout.(float64); ok && value != float64(timeoutSeconds) {
		return execInPodOptions{}, fmt.Errorf("timeout_seconds must be a positive integer")
	}
	timeout := time.Duration(timeoutSeconds) * time.Second
	if timeout/time.Second != time.Duration(timeoutSeconds) {
		return execInPodOptions{}, fmt.Errorf("timeout_seconds is too large")
	}
	return execInPodOptions{
		Name:      name,
		Namespace: namespace,
		Container: container,
		Command:   command,
		Timeout:   timeout,
	}, nil
}

// prepareExecInPod reads the command once, for the permission and for the
// run.
func prepareExecInPod(_ context.Context, cs *cluster.ClientSet, args map[string]interface{}) (toolCall, error) {
	options, err := parseExecInPodOptions(args)
	if err != nil {
		return toolCall{}, err
	}
	return toolCall{
		permissions: []toolPermission{{Resource: string(common.Pods), Verb: string(common.VerbExec), Namespace: options.Namespace}},
		run: func(ctx context.Context, user pkgmodel.User) (string, bool) {
			return executeExecInPod(ctx, cs, user, options)
		},
	}, nil
}

func executeExecInPod(ctx context.Context, cs *cluster.ClientSet, user pkgmodel.User, options execInPodOptions) (string, bool) {
	execCtx, cancel := context.WithTimeout(ctx, options.Timeout)
	defer cancel()
	outputLimit := &execOutputLimit{remaining: maxExecInPodOutputBytes}
	stdout := &execOutputWriter{limit: outputLimit}
	stderr := &execOutputWriter{limit: outputLimit}
	execErr := cs.K8sClient.ExecCommand(execCtx, kube.ExecOptions{
		Namespace:     options.Namespace,
		PodName:       options.Name,
		ContainerName: options.Container,
		UserKey:       user.Key(),
		Command:       options.Command,
		Stdout:        stdout,
		Stderr:        stderr,
	})

	commandJSON, err := json.Marshal(options.Command)
	if err != nil {
		return "Error formatting command: " + err.Error(), true
	}
	var result strings.Builder
	fmt.Fprintf(&result, "Command in pod %s/%s", options.Namespace, options.Name)
	if options.Container != "" {
		fmt.Fprintf(&result, " (container: %s)", options.Container)
	}
	fmt.Fprintf(&result, ": %s (timeout: %s)\n", commandJSON, options.Timeout)
	if stdout.buffer.Len() > 0 {
		fmt.Fprintf(&result, "\nstdout:\n%s\n", stdout.buffer.String())
	}
	if stderr.buffer.Len() > 0 {
		fmt.Fprintf(&result, "\nstderr:\n%s\n", stderr.buffer.String())
	}
	if outputLimit.truncated {
		result.WriteString("\nOutput truncated at 1 MiB.\n")
	}
	if execErr != nil {
		fmt.Fprintf(&result, "\nError: %v", execErr)
		return result.String(), true
	}
	if stdout.buffer.Len() == 0 && stderr.buffer.Len() == 0 {
		result.WriteString("\nCommand completed with no output.")
	}
	return result.String(), false
}

var prepareGetClusterOverview = withPermissions([]toolPermission{
	{Resource: string(common.Nodes), Verb: string(common.VerbGet), Namespace: ""},
	{Resource: string(common.Pods), Verb: string(common.VerbGet), Namespace: common.AllNamespaces},
	{Resource: string(common.Namespaces), Verb: string(common.VerbGet), Namespace: ""},
	{Resource: string(common.Services), Verb: string(common.VerbGet), Namespace: common.AllNamespaces},
}, func(ctx context.Context, cs *cluster.ClientSet, _ map[string]interface{}) (string, bool) {
	return executeGetClusterOverview(ctx, cs)
})

func executeGetClusterOverview(ctx context.Context, cs *cluster.ClientSet) (string, bool) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Cluster: %s\n\n", cs.Name)

	// Nodes
	nodes := &corev1.NodeList{}
	if err := cs.K8sClient.List(ctx, nodes); err != nil {
		fmt.Fprintf(&sb, "Error listing nodes: %v\n", err)
	} else {
		ready := 0
		for _, node := range nodes.Items {
			for _, cond := range node.Status.Conditions {
				if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
					ready++
				}
			}
		}
		fmt.Fprintf(&sb, "Nodes: %d total, %d ready\n", len(nodes.Items), ready)
	}

	// Pods
	pods := &corev1.PodList{}
	if err := cs.K8sClient.List(ctx, pods); err != nil {
		fmt.Fprintf(&sb, "Error listing pods: %v\n", err)
	} else {
		running, pending, failed, succeeded := 0, 0, 0, 0
		for _, pod := range pods.Items {
			switch pod.Status.Phase {
			case corev1.PodRunning:
				running++
			case corev1.PodPending:
				pending++
			case corev1.PodFailed:
				failed++
			case corev1.PodSucceeded:
				succeeded++
			}
		}
		fmt.Fprintf(&sb, "Pods: %d total (%d running, %d pending, %d failed, %d succeeded)\n", len(pods.Items), running, pending, failed, succeeded)
	}

	// Namespaces
	namespaces := &corev1.NamespaceList{}
	if err := cs.K8sClient.List(ctx, namespaces); err == nil {
		fmt.Fprintf(&sb, "Namespaces: %d\n", len(namespaces.Items))
	}

	// Services
	services := &corev1.ServiceList{}
	if err := cs.K8sClient.List(ctx, services); err == nil {
		fmt.Fprintf(&sb, "Services: %d\n", len(services.Items))
	}

	return sb.String(), false
}
