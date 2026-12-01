package modelserving

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Fluid is installed the way its documentation does: release fluid of chart
// fluid in namespace fluid-system. Its Datasets serve models that inference
// services in other namespaces reach through references to them.
const (
	fluidChartName     = "fluid"
	fluidReleaseName   = "fluid"
	fluidNamespace     = "fluid-system"
	fluidDatasetCRD    = "datasets.data.fluid.io"
	testedFluidVersion = "1.0.8"
	// datasetBound is the phase of a Dataset whose runtime serves its data.
	datasetBound = "Bound"
	// datasetMountPrefix starts the mount point of a reference to a Dataset
	// in another namespace: dataset://<namespace>/<name>.
	datasetMountPrefix = "dataset://"
)

var (
	fluidRelease = addonRelease{fluidChartName, fluidReleaseName, fluidNamespace}
	fluidAddon   = addon{release: fluidRelease, title: "Fluid", values: fluidValues, inUse: datasetsInUse}

	datasetGVK = schema.GroupVersionKind{Group: "data.fluid.io", Version: "v1alpha1", Kind: "Dataset"}
)

// fluidValues installs the chart with its defaults; the runtime images it
// hands its controllers follow the cluster image registry like the others.
func fluidValues(*chart.Chart) map[string]any {
	return map[string]any{}
}

// listDatasets returns the Fluid Datasets of every namespace; none when
// Fluid is not installed.
func listDatasets(ctx context.Context, cs *cluster.ClientSet) ([]unstructured.Unstructured, error) {
	installed, err := crdInstalled(ctx, cs, fluidDatasetCRD)
	if err != nil || !installed {
		return nil, err
	}
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(datasetGVK.GroupVersion().WithKind(datasetGVK.Kind + "List"))
	if err := cs.K8sClient.List(ctx, list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// datasetOption is a Dataset a model can be registered from.
type datasetOption struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Phase     string `json:"phase"`
}

// sourceDatasets returns the Datasets models can be kept in: those holding
// data, not references to another Dataset such as services create.
func sourceDatasets(datasets []unstructured.Unstructured) []datasetOption {
	options := []datasetOption{}
	for i := range datasets {
		mounts, _, _ := unstructured.NestedSlice(datasets[i].Object, "spec", "mounts")
		isReference := false
		for _, mount := range mounts {
			point, _, _ := unstructured.NestedString(mount.(map[string]any), "mountPoint")
			isReference = isReference || strings.HasPrefix(point, datasetMountPrefix)
		}
		if isReference {
			continue
		}
		phase, _, _ := unstructured.NestedString(datasets[i].Object, "status", "phase")
		options = append(options, datasetOption{Namespace: datasets[i].GetNamespace(), Name: datasets[i].GetName(), Phase: phase})
	}
	return options
}

// ListDatasets lists the Datasets of a cluster that models can be kept in.
func (h *Handler) ListDatasets(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	datasets, err := listDatasets(c.Request.Context(), cs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": sourceDatasets(datasets)})
}

func (h *Handler) GetFluid(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	crd, err := crdInstalled(ctx, cs, fluidDatasetCRD)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	installed, err := installedComponent(cs, fluidRelease)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	chart, err := componentChartStatus(ctx, fluidChartName, fluidReleaseName, fluidNamespace, testedFluidVersion, cs.Version, fluidValues)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, withRelease(gin.H{"crd": crd, "chart": chart}, installed))
}

func (h *Handler) InstallFluid(c *gin.Context) { h.install(c, fluidAddon) }

func (h *Handler) UninstallFluid(c *gin.Context) { h.uninstall(c, fluidAddon) }

// datasetsInUse keeps Fluid while Datasets exist: their volumes stop working
// once the controllers that serve them are gone.
func datasetsInUse(ctx context.Context, cs *cluster.ClientSet) (string, error) {
	datasets, err := listDatasets(ctx, cs)
	if err != nil || len(datasets) == 0 {
		return "", err
	}
	return "delete the Fluid Datasets in this cluster first, including those inference services reference models through", nil
}
