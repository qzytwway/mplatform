package modelserving

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/helmutil"
	chart "helm.sh/helm/v4/pkg/chart/v2"
)

// LeaderWorkerSet is installed the way its documentation does: release lws of
// chart lws in namespace lws-system.
const (
	lwsChartName   = "lws"
	lwsReleaseName = "lws"
	lwsNamespace   = "lws-system"
)

var (
	lwsRelease = addonRelease{lwsChartName, lwsReleaseName, lwsNamespace}
	lwsAddon   = addon{release: lwsRelease, title: "LeaderWorkerSet", values: lwsValues, inUse: inferenceServicesInUse}
)

// The chart versions the platform is verified with; the README lists them
// too.
const (
	testedLWSVersion         = "v1.0.0"
	testedGPUOperatorVersion = "v26.7.2-mplatform.1"
	testedHAMiVersion        = "2.11.0"
	testedGatewayVersion     = "2.2.6"
)

// chartStatus reports whether a chart model serving installs is in the local
// chart repository, the version the platform is verified with, and the images
// an offline registry must provide for it before the cluster image registry
// rewrite is applied, or why they cannot be listed.
type chartStatus struct {
	Name          string   `json:"name"`
	Version       string   `json:"version,omitempty"`
	TestedVersion string   `json:"testedVersion,omitempty"`
	Images        []string `json:"images,omitempty"`
	Error         string   `json:"error,omitempty"`
}

// componentChartStatus lists the images a chart deploys in a cluster of
// kubeVersion, rendered with the values the platform installs it with.
func componentChartStatus(ctx context.Context, name, release, namespace, testedVersion, kubeVersion string, values func(*chart.Chart) map[string]any) (chartStatus, error) {
	status := chartStatus{Name: name, TestedVersion: testedVersion}
	loadedChart, err := helmutil.LoadLocalChart(name)
	if errors.Is(err, helmutil.ErrLocalChartNotFound) {
		return status, nil
	} else if err != nil {
		return status, err
	}
	status.Version = loadedChart.Metadata.Version
	status.Images, err = helmutil.ChartImages(ctx, loadedChart, values(loadedChart), helmutil.ChartImagesOptions{ReleaseName: release, Namespace: namespace, KubeVersion: kubeVersion})
	if err != nil {
		status.Error = err.Error()
	}
	return status, nil
}

// lwsValues adds the validating webhook of DisaggregatedSet, whose CRD and
// controller always ship with the chart.
func lwsValues(*chart.Chart) map[string]any {
	return map[string]any{"enableDisaggregatedSet": true}
}

func lwsChartStatus(ctx context.Context, kubeVersion string) (chartStatus, error) {
	return componentChartStatus(ctx, lwsChartName, lwsReleaseName, lwsNamespace, testedLWSVersion, kubeVersion, lwsValues)
}

func (h *Handler) GetStatus(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	lws, err := crdInstalled(c.Request.Context(), cs, lwsCRD)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	disaggregatedSet, err := crdInstalled(c.Request.Context(), cs, disaggregatedSetCRD)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	// llm-d routing needs the InferencePool CRD, which the llm-d add-on
	// installs.
	inferencePool, err := crdInstalled(c.Request.Context(), cs, inferencePoolCRD)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	installed, err := installedComponent(cs, lwsRelease)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	chart, err := lwsChartStatus(c.Request.Context(), cs.Version)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	rdma, err := clusterRDMA(c.Request.Context(), cs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, withRelease(gin.H{
		"lws": lws, "disaggregatedSet": disaggregatedSet, "chart": chart,
		"inferencePool": inferencePool,
		// The RDMA resource services that span nodes get, empty for none.
		"rdmaResource": rdma,
	}, installed))
}

func (h *Handler) InstallLWS(c *gin.Context) { h.install(c, lwsAddon) }

func (h *Handler) UninstallLWS(c *gin.Context) { h.uninstall(c, lwsAddon) }

// inferenceServicesInUse keeps the add-ons inference services run on.
func inferenceServicesInUse(ctx context.Context, cs *cluster.ClientSet) (string, error) {
	services, err := ListInferenceServices(ctx, cs)
	if err != nil || len(services) == 0 {
		return "", err
	}
	return "delete the inference services in this cluster first", nil
}
