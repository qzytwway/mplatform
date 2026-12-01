package modelserving

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
)

// The GPU Operator provides the driver, container toolkit, GPU Feature
// Discovery and DCGM on every GPU node; HAMi shares the GPUs of the nodes in
// vGPU mode. Both are installed from the local chart directory.
var (
	errGPUOperatorMissing = errors.New("install the GPU Operator first")
	errHAMiMissing        = errors.New("install HAMi first")
)

type gpuComponent struct {
	Installed bool `json:"installed"`
	// Version is the chart version of the installed release, which differs
	// from the local chart's when either was updated since the install.
	Version string      `json:"version,omitempty"`
	Chart   chartStatus `json:"chart"`
}

func installedComponent(cs *cluster.ClientSet, r addonRelease) (gpuComponent, error) {
	rel, err := r.find(cs)
	if err != nil || rel == nil {
		return gpuComponent{}, err
	}
	component := gpuComponent{Installed: true}
	if rel.Chart != nil && rel.Chart.Metadata != nil {
		component.Version = rel.Chart.Metadata.Version
	}
	return component, nil
}

// withRelease adds to an Add-on's status whether the platform installed it,
// and the chart version of that release.
func withRelease(status gin.H, component gpuComponent) gin.H {
	status["installed"] = component.Installed
	if component.Version != "" {
		status["version"] = component.Version
	}
	return status
}

func (h *Handler) GetGPUComponents(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	gpuOperator, err := installedComponent(cs, gpuOperatorRelease)
	if err == nil {
		gpuOperator.Chart, err = gpuOperatorChartStatus(c.Request.Context(), cs.Version)
	}
	hami := gpuComponent{}
	if err == nil {
		hami, err = installedComponent(cs, hamiRelease)
	}
	if err == nil {
		hami.Chart, err = hamiChartStatus(c.Request.Context(), cs.Version)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"gpuOperator": gpuOperator, "hami": hami})
}
