package modelserving

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

// The GPU Operator provides the driver, container toolkit, GPU Feature
// Discovery and DCGM on every GPU node; HAMi shares the GPUs of the nodes in
// vGPU mode. Both are installed from the local chart directory.
var (
	errGPUOperatorMissing = errors.New("install the GPU Operator first")
	errHAMiMissing        = errors.New("install HAMi first")
)

func (h *Handler) GetGPUComponents(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	gpuOperator, err := gpuOperatorAddon.status(c.Request.Context(), cs)
	hami := addonStatus{}
	if err == nil {
		hami, err = hamiAddon.status(c.Request.Context(), cs)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"gpuOperator": gpuOperator, "hami": hami})
}
