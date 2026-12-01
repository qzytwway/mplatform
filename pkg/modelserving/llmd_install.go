package modelserving

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// llm-d routes through two sets of definitions the cluster has to know: the
// Gateway API, which the cluster's Gateway reads routes from, and the
// InferencePool of the Gateway API Inference Extension. They are installed
// as chart llm-d-crds, which the platform builds from the upstream manifests
// (make llm-d-crds-chart), so that they install offline like the other
// add-ons. Its release only holds definitions and needs a namespace to live in.
// The chart installs each set unless told not to.
const (
	llmdChartName     = "llm-d-crds"
	llmdReleaseName   = "llm-d-crds"
	llmdNamespace     = "llm-d-system"
	testedLLMDVersion = "1.6.2-mplatform.1"

	httpRouteCRD = "httproutes.gateway.networking.k8s.io"
)

var (
	llmdRelease = addonRelease{llmdChartName, llmdReleaseName, llmdNamespace}
	llmdAddon   = addon{release: llmdRelease, title: "llm-d", values: llmdValues, clusterValues: llmdClusterValues, admit: admitLLMD, inUse: llmdInUse}

	// llmdSets are the sets of definitions the chart installs, by the API
	// group of each and the value that installs it.
	llmdSets = map[string]string{
		"gateway.networking.k8s.io": "gatewayAPI",
		inferencePoolGVK.Group:      "inferencePool",
	}
)

// llmdValues installs both sets, which is what the chart is listed with.
func llmdValues(*chart.Chart) map[string]any {
	return llmdInstallValues(map[string]bool{})
}

func llmdInstallValues(defined map[string]bool) map[string]any {
	values := map[string]any{}
	for _, set := range llmdSets {
		values[set] = map[string]any{"install": !defined[set]}
	}
	return values
}

// llmdDefinitions returns the CRDs of the groups the add-on defines that the
// cluster has, whoever installed them.
func llmdDefinitions(ctx context.Context, cs *cluster.ClientSet) ([]apiextensionsv1.CustomResourceDefinition, error) {
	var crds apiextensionsv1.CustomResourceDefinitionList
	if err := cs.K8sClient.List(ctx, &crds); err != nil {
		return nil, err
	}
	definitions := []apiextensionsv1.CustomResourceDefinition{}
	for i := range crds.Items {
		if llmdSets[crds.Items[i].Spec.Group] != "" {
			definitions = append(definitions, crds.Items[i])
		}
	}
	return definitions, nil
}

// definedSets tells which sets the cluster has a definition of.
func definedSets(definitions []apiextensionsv1.CustomResourceDefinition) map[string]bool {
	defined := map[string]bool{}
	for i := range definitions {
		defined[llmdSets[definitions[i].Spec.Group]] = true
	}
	return defined
}

// llmdClusterValues installs the sets the cluster lacks. One it has from
// elsewhere, such as the Gateway API of another gateway or an InferencePool
// definition applied by hand, is used as it is: replacing it is not the
// platform's call, and Helm would not adopt it.
func llmdClusterValues(ctx context.Context, cs *cluster.ClientSet, _ *chart.Chart) (map[string]any, error) {
	definitions, err := llmdDefinitions(ctx, cs)
	if err != nil {
		return nil, err
	}
	return llmdInstallValues(definedSets(definitions)), nil
}

// admitLLMD refuses to install when the cluster has both sets already. An
// installed add-on is left to the install to refuse, as its definitions are
// its own.
func admitLLMD(ctx context.Context, cs *cluster.ClientSet, _ *chart.Chart) (int, error) {
	installed, err := llmdRelease.installed(cs)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if installed {
		return http.StatusOK, nil
	}
	definitions, err := llmdDefinitions(ctx, cs)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if len(definedSets(definitions)) == len(llmdSets) {
		return http.StatusConflict, errors.New("the Gateway API and the InferencePool are already defined in this cluster, not by this platform; llm-d routing uses them as they are")
	}
	return http.StatusOK, nil
}

// ownedByLLMD reports whether the add-on's release installed a definition,
// which Helm records on what it installs.
func ownedByLLMD(crd *apiextensionsv1.CustomResourceDefinition) bool {
	return crd.Annotations["meta.helm.sh/release-name"] == llmdReleaseName &&
		crd.Annotations["meta.helm.sh/release-namespace"] == llmdNamespace
}

// llmdInUse keeps the add-on while anything is made of a definition it
// installed: uninstalling deletes every such object in the cluster. A
// GatewayClass does not count: gateways make their own and make it again.
// Nor does the platform's Gateway, which publishing makes again.
func llmdInUse(ctx context.Context, cs *cluster.ClientSet) (string, error) {
	definitions, err := llmdDefinitions(ctx, cs)
	if err != nil {
		return "", err
	}
	for i := range definitions {
		crd := &definitions[i]
		if !ownedByLLMD(crd) || crd.Spec.Names.Kind == "GatewayClass" {
			continue
		}
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(schema.GroupVersionKind{Group: crd.Spec.Group, Version: storedVersion(crd), Kind: crd.Spec.Names.Kind + "List"})
		if err := cs.K8sClient.List(ctx, list); err != nil {
			return "", err
		}
		if slices.ContainsFunc(list.Items, func(item unstructured.Unstructured) bool {
			return item.GetKind() != gatewayGVK.Kind || item.GetNamespace() != gatewayNamespace || item.GetName() != platformGatewayName
		}) {
			return fmt.Sprintf("delete every %s in this cluster first, including those of inference services routed by llm-d: uninstalling removes them", crd.Spec.Names.Kind), nil
		}
	}
	return "", nil
}

// storedVersion is the version a definition's objects are kept in.
func storedVersion(crd *apiextensionsv1.CustomResourceDefinition) string {
	for _, version := range crd.Spec.Versions {
		if version.Storage {
			return version.Name
		}
	}
	return ""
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
	installed, err := installedComponent(cs, llmdRelease)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	chart, err := componentChartStatus(ctx, llmdChartName, llmdReleaseName, llmdNamespace, testedLLMDVersion, cs.Version, llmdValues)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, withRelease(gin.H{"gatewayAPI": gatewayAPI, "inferencePool": inferencePool, "chart": chart}, installed))
}

func (h *Handler) InstallLLMD(c *gin.Context) { h.install(c, llmdAddon) }

func (h *Handler) UninstallLLMD(c *gin.Context) { h.uninstall(c, llmdAddon) }
