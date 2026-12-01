package modelserving

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	chart "helm.sh/helm/v4/pkg/chart/v2"
)

// The GPU Operator is installed the way its documentation does: release
// gpu-operator of chart gpu-operator in namespace gpu-operator. Its device
// plugin serves the nodes in whole-GPU mode.
const (
	gpuOperatorChartName   = "gpu-operator"
	gpuOperatorReleaseName = "gpu-operator"
	gpuOperatorNamespace   = "gpu-operator"
)

var (
	gpuOperatorRelease = addonRelease{gpuOperatorChartName, gpuOperatorReleaseName, gpuOperatorNamespace}
	// gpuOperatorAddon takes its values from the install request: see
	// InstallGPUOperator.
	gpuOperatorAddon = addon{release: gpuOperatorRelease, title: "GPU Operator", noun: "the GPU Operator", inUse: gpuOperatorInUse}
)

type installGPUOperatorRequest struct {
	// DriverPreinstalled leaves the driver to the hosts, for operating
	// systems the driver container does not support.
	DriverPreinstalled bool `json:"driverPreinstalled"`
}

func gpuOperatorValues(driverPreinstalled bool) map[string]any {
	return map[string]any{"driver": map[string]any{"enabled": !driverPreinstalled}}
}

// gpuOperatorChartStatus lists the images with the driver container, which
// hosts with a preinstalled driver do not pull.
func gpuOperatorChartStatus(ctx context.Context, kubeVersion string) (chartStatus, error) {
	return componentChartStatus(ctx, gpuOperatorChartName, gpuOperatorReleaseName, gpuOperatorNamespace, testedGPUOperatorVersion, kubeVersion, func(*chart.Chart) map[string]any {
		return gpuOperatorValues(false)
	})
}

func (h *Handler) InstallGPUOperator(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var req installGPUOperatorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	operator := gpuOperatorAddon
	operator.values = func(*chart.Chart) map[string]any { return gpuOperatorValues(req.DriverPreinstalled) }
	installAddon(c, cs, operator)
}

func (h *Handler) UninstallGPUOperator(c *gin.Context) { h.uninstall(c, gpuOperatorAddon) }

// gpuOperatorInUse keeps the GPU Operator while HAMi runs on its driver and
// toolkit or inference services on its GPUs.
func gpuOperatorInUse(ctx context.Context, cs *cluster.ClientSet) (string, error) {
	hami, err := hamiRelease.installed(cs)
	if err != nil {
		return "", err
	}
	if hami {
		return "uninstall HAMi first", nil
	}
	return inferenceServicesInUse(ctx, cs)
}
