package modelserving

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// llm-d routes through two sets of definitions the cluster has to know: the
// Gateway API, which the cluster's Gateway reads routes from, and the
// InferencePool of the Gateway API Inference Extension. They are installed
// as chart llm-d-crds, which the platform builds from the upstream manifests
// (make llm-d-crds-chart), so that they install offline like the other
// add-ons. Its release only holds definitions and needs a namespace to live in.
const (
	llmdChartName     = "llm-d-crds"
	llmdReleaseName   = "llm-d-crds"
	llmdNamespace     = "llm-d-system"
	testedLLMDVersion = "1.6.2-mplatform.1"

	httpRouteCRD = "httproutes.gateway.networking.k8s.io"
	gatewayCRD   = "gateways.gateway.networking.k8s.io"
)

var (
	llmdRelease = addonRelease{llmdChartName, llmdReleaseName, llmdNamespace}
	llmdAddon   = addon{release: llmdRelease, title: "llm-d", values: llmdValues, admit: admitLLMD, inUse: llmdInUse}

	// llmdDefinitions are the kinds whose objects stop existing when the
	// add-on is uninstalled, by the CRD that defines each.
	llmdDefinitions = []struct {
		crd string
		gvk schema.GroupVersionKind
	}{
		{inferencePoolCRD, inferencePoolGVK},
		{httpRouteCRD, schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"}},
		{gatewayCRD, schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "Gateway"}},
	}
)

func llmdValues(*chart.Chart) map[string]any {
	return map[string]any{}
}

// admitLLMD refuses to install over definitions something else installed:
// Helm would not adopt them, and replacing a Gateway API another gateway
// runs on is not the platform's call.
//
// shortcut: a cluster that only has the InferencePool CRD, applied by hand as
// the platform used to ask, has to remove it first; adopt it with Helm's
// TakeOwnership when that turns out to be common.
func admitLLMD(ctx context.Context, cs *cluster.ClientSet, _ *chart.Chart) (int, error) {
	for _, definition := range llmdDefinitions {
		installed, err := crdInstalled(ctx, cs, definition.crd)
		if err != nil {
			return http.StatusInternalServerError, err
		}
		if installed {
			return http.StatusConflict, fmt.Errorf("%s is already defined in this cluster, not by this platform; remove its definition to install llm-d from here", definition.gvk.Kind)
		}
	}
	return http.StatusOK, nil
}

// llmdInUse keeps the definitions while anything is made of them:
// uninstalling deletes every such object in the cluster.
func llmdInUse(ctx context.Context, cs *cluster.ClientSet) (string, error) {
	for _, definition := range llmdDefinitions {
		installed, err := crdInstalled(ctx, cs, definition.crd)
		if err != nil {
			return "", err
		}
		if !installed {
			continue
		}
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(definition.gvk.GroupVersion().WithKind(definition.gvk.Kind + "List"))
		if err := cs.K8sClient.List(ctx, list); err != nil {
			return "", err
		}
		if len(list.Items) > 0 {
			return fmt.Sprintf("delete the inference services routed by llm-d and every other %s in this cluster first: uninstalling removes them", definition.gvk.Kind), nil
		}
	}
	return "", nil
}

// GetLLMD reports whether the cluster knows the definitions llm-d routes
// through, whoever installed them, and whether the platform did.
func (h *Handler) GetLLMD(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	gatewayAPI, err := crdInstalled(ctx, cs, httpRouteCRD)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	inferencePool, err := crdInstalled(ctx, cs, inferencePoolCRD)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	installed, err := llmdRelease.installed(cs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	chart, err := componentChartStatus(ctx, llmdChartName, llmdReleaseName, llmdNamespace, testedLLMDVersion, cs.Version, llmdValues)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"gatewayAPI": gatewayAPI, "inferencePool": inferencePool, "installed": installed, "chart": chart})
}

func (h *Handler) InstallLLMD(c *gin.Context) { h.install(c, llmdAddon) }

func (h *Handler) UninstallLLMD(c *gin.Context) { h.uninstall(c, llmdAddon) }
