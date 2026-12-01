package modelserving

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// HAMi is installed the way its documentation does: release hami of chart
// hami in namespace kube-system.
const (
	hamiChartName   = "hami"
	hamiReleaseName = "hami"
	hamiNamespace   = "kube-system"
	// nvidiaRuntimeClass is the RuntimeClass the GPU Operator creates.
	nvidiaRuntimeClass = "nvidia"
)

var (
	hamiRelease = addonRelease{hamiChartName, hamiReleaseName, hamiNamespace}
	hamiAddon   = addon{release: hamiRelease, title: "HAMi", values: hamiValues, admit: admitHAMi, inUse: vgpuNodesInUse}
)

// hamiChartStatus lists the images in a cluster of kubeVersion, which the
// chart tags kube-scheduler with.
func hamiChartStatus(ctx context.Context, kubeVersion string) (chartStatus, error) {
	return componentChartStatus(ctx, hamiChartName, hamiReleaseName, hamiNamespace, testedHAMiVersion, kubeVersion, hamiValues)
}

// hamiValues serves the nodes in vGPU mode only and runs on the GPU
// Operator's driver and container toolkit.
func hamiValues(loadedChart *chart.Chart) map[string]any {
	// Helm merges maps into the chart's defaults, so the default node
	// labels, such as gpu=on, are removed with null.
	nodeSelector := map[string]any{gpuModeLabel: gpuModeVGPU}
	defaults, _, _ := unstructured.NestedFieldNoCopy(loadedChart.Values, "devicePlugin", "nvidiaNodeSelector")
	defaultLabels, _ := defaults.(map[string]any)
	for label := range defaultLabels {
		if label != gpuModeLabel {
			nodeSelector[label] = nil
		}
	}
	return map[string]any{
		"devices": map[string]any{
			"nvidia": map[string]any{
				"resourceCountName":  string(vgpuResource),
				"runtimeClassName":   nvidiaRuntimeClass,
				"createRuntimeClass": false,
			},
		},
		"devicePlugin": map[string]any{
			"nvidiaNodeSelector": nodeSelector,
			// Read the driver location from the GPU Operator, and start
			// only once its container toolkit is ready on the node.
			"nvidiaDriverRoot":        "auto",
			"gpuOperatorToolkitReady": map[string]any{"enabled": true},
		},
	}
}

func (h *Handler) InstallHAMi(c *gin.Context) { h.install(c, hamiAddon) }

// admitHAMi refuses a chart too old to keep to the nodes in vGPU mode, then a
// cluster without the GPU Operator.
func admitHAMi(_ context.Context, cs *cluster.ClientSet, loadedChart *chart.Chart) (int, error) {
	// Older charts ignore devices.nvidia and register nvidia.com/gpu, which
	// would take the pods of whole-GPU nodes to the HAMi scheduler.
	if _, found, _ := unstructured.NestedFieldNoCopy(loadedChart.Values, "devices", "nvidia", "resourceCountName"); !found {
		return http.StatusBadRequest, fmt.Errorf("chart %s %s is too old: use a version configured under devices.nvidia", hamiChartName, loadedChart.Metadata.Version)
	}
	// HAMi needs what whole-GPU mode needs: the GPU Operator.
	return requireModeComponents(cs, gpuModeWhole)
}

func (h *Handler) UninstallHAMi(c *gin.Context) { h.uninstall(c, hamiAddon) }

// vgpuNodesInUse keeps HAMi while nodes are in vGPU mode, whose GPUs only it
// shares out.
func vgpuNodesInUse(ctx context.Context, cs *cluster.ClientSet) (string, error) {
	var nodes corev1.NodeList
	if err := cs.K8sClient.List(ctx, &nodes, client.MatchingLabels{gpuModeLabel: gpuModeVGPU}); err != nil {
		return "", err
	}
	if len(nodes.Items) > 0 {
		return "switch the nodes in vGPU mode back to whole-GPU mode first", nil
	}
	return "", nil
}
