package modelserving

import (
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"net/http"
)

// clusterProvider is what the handlers use of the cluster manager; tests
// provide fake clusters through it.
type clusterProvider interface {
	GetClientSet(clusterName string) (*cluster.ClientSet, error)
}

type Handler struct {
	cm clusterProvider
}

func NewHandler(cm *cluster.ClusterManager) *Handler {
	return &Handler{cm: cm}
}

func (h *Handler) RegisterAdminRoutes(group *gin.RouterGroup) {
	g := group.Group("/model-serving")
	g.GET("/storage", h.GetStorage)
	g.PUT("/storage", h.UpdateStorage)
	g.DELETE("/storage", h.DeleteStorage)

	g.GET("/models", h.ListModels)
	g.POST("/models", h.CreateModel)
	g.PUT("/models/:id", h.UpdateModel)
	g.GET("/service-options", h.ListServiceOptions)
	g.DELETE("/models/:id", h.DeleteModel)

	g.GET("/clusters/:cluster/status", h.GetStatus)
	g.POST("/clusters/:cluster/lws", h.InstallLWS)
	g.DELETE("/clusters/:cluster/lws", h.UninstallLWS)
	g.GET("/clusters/:cluster/llmd", h.GetLLMD)
	g.POST("/clusters/:cluster/llmd", h.InstallLLMD)
	g.DELETE("/clusters/:cluster/llmd", h.UninstallLLMD)
	g.GET("/clusters/:cluster/fluid", h.GetFluid)
	g.POST("/clusters/:cluster/fluid", h.InstallFluid)
	g.DELETE("/clusters/:cluster/fluid", h.UninstallFluid)
	g.GET("/clusters/:cluster/datasets", h.ListDatasets)
	g.GET("/clusters/:cluster/services", h.ListServices)
	g.POST("/clusters/:cluster/services", h.CreateService)
	g.POST("/clusters/:cluster/services/preview", h.PreviewService)
	g.GET("/clusters/:cluster/services/:namespace/:name", h.GetService)
	g.PUT("/clusters/:cluster/services/:namespace/:name", h.UpdateService)
	g.GET("/clusters/:cluster/services/:namespace/:name/request", h.GetServiceRequest)
	g.PUT("/clusters/:cluster/services/:namespace/:name/scale", h.ScaleService)
	g.PUT("/clusters/:cluster/services/:namespace/:name/stop", h.StopService)
	g.PUT("/clusters/:cluster/services/:namespace/:name/start", h.StartService)
	g.DELETE("/clusters/:cluster/services/:namespace/:name", h.DeleteService)
	g.PUT("/clusters/:cluster/services/:namespace/:name/publish", h.PublishService)
	g.GET("/clusters/:cluster/gpus", h.ListGPUNodes)
	g.PUT("/clusters/:cluster/gpus/:node/mode", h.SetGPUNodeMode)
	g.GET("/clusters/:cluster/gpu-components", h.GetGPUComponents)
	g.POST("/clusters/:cluster/gpu-operator", h.InstallGPUOperator)
	g.DELETE("/clusters/:cluster/gpu-operator", h.UninstallGPUOperator)
	g.POST("/clusters/:cluster/hami", h.InstallHAMi)
	g.DELETE("/clusters/:cluster/hami", h.UninstallHAMi)

	g.GET("/clusters/:cluster/gateway", h.GetGateway)
	g.POST("/clusters/:cluster/gateway", h.InstallGateway)
	g.DELETE("/clusters/:cluster/gateway", h.UninstallGateway)
	g.POST("/clusters/:cluster/gateway/sync", h.SyncGateway)
	g.POST("/clusters/:cluster/gateway/upgrade", h.UpgradeGateway)
	g.GET("/clusters/:cluster/callers", h.ListCallers)
	g.GET("/clusters/:cluster/callers/quotas", h.ListCallerQuotas)
	g.POST("/clusters/:cluster/callers", h.CreateCaller)
	g.PUT("/clusters/:cluster/callers/:id", h.UpdateCaller)
	g.GET("/clusters/:cluster/callers/:id/key", h.GetCallerKey)
	g.POST("/clusters/:cluster/callers/:id/reset-key", h.ResetCallerKey)
	g.DELETE("/clusters/:cluster/callers/:id", h.DeleteCaller)
	g.POST("/clusters/:cluster/callers/:id/quota", h.AdjustCallerQuota)
	g.GET("/clusters/:cluster/usage", h.GetUsage)
	g.GET("/clusters/:cluster/usage/series", h.GetUsageSeries)
}

// gatewayStatus is the response status of a clusterGateway method's error.
// A taken Ingress name is a conflict only for the route of the service being
// published: a sync never returns errIngressNameTaken.
func gatewayStatus(err error) int {
	var failure *gatewayError
	if errors.As(err, &failure) {
		switch failure.kind {
		case invalidRequest:
			return http.StatusBadRequest
		case conflicting:
			return http.StatusConflict
		case quotaAdminFailed:
			return http.StatusBadGateway
		case notSynced:
			return http.StatusInternalServerError
		case missing:
			return http.StatusNotFound
		}
	}
	switch {
	case errors.Is(err, errQuotaUnavailable):
		return http.StatusBadRequest
	case errors.Is(err, errIngressNameTaken):
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

func writeGatewayError(c *gin.Context, err error) {
	c.JSON(gatewayStatus(err), gin.H{"error": err.Error()})
}
