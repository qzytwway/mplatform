package modelserving

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/helmutil"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v4/pkg/action"
	chartcommon "helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	chartutil "helm.sh/helm/v4/pkg/chart/v2/util"
	kubefake "helm.sh/helm/v4/pkg/kube/fake"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgofake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// addonOperator is the user the add-on requests run as.
const addonOperator = 7

// useMemoryHelm keeps the releases add-on code installs in memory until the
// test ends, the way the cluster keeps them: encoded in Secrets, so their
// values read back with JSON's types, with one Helm configuration per
// namespace. Tests using it must not run in parallel.
func useMemoryHelm(t *testing.T) {
	t.Helper()
	secrets := clientgofake.NewClientset().CoreV1()
	configs := map[string]*action.Configuration{}
	previous := newActionConfig
	newActionConfig = func(_ *rest.Config, namespace string) (*action.Configuration, error) {
		if configs[namespace] == nil {
			configs[namespace] = &action.Configuration{
				Releases:     storage.Init(driver.NewSecrets(secrets.Secrets(namespace))),
				KubeClient:   &kubefake.PrintingKubeClient{Out: io.Discard},
				Capabilities: chartcommon.DefaultCapabilities,
			}
		}
		return configs[namespace], nil
	}
	t.Cleanup(func() { newActionConfig = previous })
}

// setupAddonDB adds to the history database the cluster "test", the gateway
// table and a local chart repository holding charts.
func setupAddonDB(t *testing.T, charts ...*chart.Chart) {
	t.Helper()
	setupHistoryDB(t)
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	// Every connection to an in-memory database opens an empty one.
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, model.DB.AutoMigrate(&model.Cluster{}, &model.HelmRepository{}, &model.ModelGateway{}))
	require.NoError(t, model.DB.Create(&model.Cluster{Name: "test"}).Error)
	dir := t.TempDir()
	for _, localChart := range charts {
		_, err := chartutil.Save(localChart, dir)
		require.NoError(t, err)
	}
	require.NoError(t, model.DB.Create(&model.HelmRepository{
		Name: helmutil.LocalRepositoryName,
		Type: model.HelmRepositoryTypeLocal,
		URL:  (&url.URL{Scheme: "file", Path: filepath.ToSlash(dir)}).String(),
	}).Error)
}

// addonChart deploys the image <name>:<version>, with valuesYAML as its
// values.yaml: saving a chart writes that file, not the chart's Values.
func addonChart(name, version, valuesYAML string) *chart.Chart {
	return &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: name, Version: version},
		Raw:      []*chartcommon.File{{Name: chartutil.ValuesfileName, Data: []byte(valuesYAML)}},
		Templates: []*chartcommon.File{{Name: "templates/deployment.yaml", Data: fmt.Appendf(nil, `apiVersion: apps/v1
kind: Deployment
metadata:
  name: %[1]s
spec:
  template:
    spec:
      containers:
        - name: %[1]s
          image: %[1]s:%[2]s
`, name, version)}},
	}
}

// addonChartVersion keeps the test charts apart from the real chart packages,
// whose images helmutil caches by chart name and version.
const addonChartVersion = "0.0.1-test"

// chartStatusJSON is the status of the chart addonChart builds at
// addonChartVersion for an add-on verified with testedVersion.
func chartStatusJSON(name, testedVersion string) string {
	return fmt.Sprintf(`{"name":%q,"version":%q,"testedVersion":%q,"images":[%q]}`,
		name, addonChartVersion, testedVersion, name+":"+addonChartVersion)
}

// callAddon serves one request on route in the cluster "test" as
// addonOperator and returns the response status and body.
func callAddon(t *testing.T, cs *cluster.ClientSet, method, route, body string, handle func(*Handler, *gin.Context)) (int, string) {
	t.Helper()
	return callRoute(t, cs, method, route, strings.Replace(route, ":cluster", "test", 1), body, handle)
}

// callRoute serves one request for path on route as addonOperator and
// returns the response status and body.
func callRoute(t *testing.T, cs *cluster.ClientSet, method, route, path, body string, handle func(*Handler, *gin.Context)) (int, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	handler := &Handler{cm: testClusters{"test": cs}}
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("user", model.User{Model: model.Model{ID: addonOperator}, Username: "admin"})
	})
	engine.Handle(method, route, func(c *gin.Context) { handle(handler, c) })
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
	return recorder.Code, recorder.Body.String()
}

// assertResponse checks the status and JSON body of a response.
func assertResponse(t *testing.T, wantCode int, wantBody string, code int, body string) {
	t.Helper()
	assert.Equal(t, wantCode, code, body)
	assert.JSONEq(t, wantBody, body)
}

// releaseHistory lists the release history as "<operation> <release> by <operator>".
func releaseHistory(t *testing.T) []string {
	t.Helper()
	var history []model.ResourceHistory
	require.NoError(t, model.DB.Order("id").Find(&history).Error)
	recorded := make([]string, 0, len(history))
	for _, entry := range history {
		recorded = append(recorded, fmt.Sprintf("%s %s by %d", entry.OperationType, entry.ResourceName, entry.OperatorID))
	}
	return recorded
}

// helmRelease returns the release name of namespace, nil when there is none.
func helmRelease(t *testing.T, namespace, name string) *release.Release {
	t.Helper()
	cfg, err := newActionConfig(nil, namespace)
	require.NoError(t, err)
	rel, err := helmutil.GetRelease(cfg, name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil
	}
	require.NoError(t, err)
	return rel
}

// installedVersionJSON is the chart version an installed Add-on's status
// reports of its release, apart from the local chart's.
func installedVersionJSON(installed bool) string {
	if !installed {
		return ""
	}
	return fmt.Sprintf(`"version":%q,`, addonChartVersion)
}

func TestLWSAddonRoutes(t *testing.T) {
	setupAddonDB(t, addonChart(lwsChartName, addonChartVersion, ""))
	useMemoryHelm(t)
	ctx := context.Background()
	cs := fakeClientSet(t, crdObject(lwsCRD))
	service, _ := builtWorkloads(t)
	const route = "/clusters/:cluster/lws"
	const statusRoute = "/clusters/:cluster/status"
	statusJSON := func(installed bool) string {
		return fmt.Sprintf(`{"lws":true,"disaggregatedSet":false,"installed":%t,%s"chart":%s,"inferencePool":false,"rdmaResource":""}`,
			installed, installedVersionJSON(installed), chartStatusJSON(lwsChartName, testedLWSVersion))
	}

	code, body := callAddon(t, cs, http.MethodGet, statusRoute, "", (*Handler).GetStatus)
	assertResponse(t, http.StatusOK, statusJSON(false), code, body)
	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallLWS)
	assertResponse(t, http.StatusNotFound, `{"error":"LeaderWorkerSet is not installed by this platform"}`, code, body)

	code, body = callAddon(t, cs, http.MethodPost, route, "", (*Handler).InstallLWS)
	assertResponse(t, http.StatusCreated, `{"message":"LeaderWorkerSet installed"}`, code, body)
	assert.Equal(t, map[string]any{"enableDisaggregatedSet": true}, helmRelease(t, lwsNamespace, lwsReleaseName).Config)
	code, body = callAddon(t, cs, http.MethodPost, route, "", (*Handler).InstallLWS)
	assertResponse(t, http.StatusConflict, `{"error":"lws is already installed"}`, code, body)
	code, body = callAddon(t, cs, http.MethodGet, statusRoute, "", (*Handler).GetStatus)
	assertResponse(t, http.StatusOK, statusJSON(true), code, body)

	require.NoError(t, cs.K8sClient.Create(ctx, service))
	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallLWS)
	assertResponse(t, http.StatusConflict, `{"error":"delete the inference services in this cluster first"}`, code, body)
	require.NoError(t, cs.K8sClient.Delete(ctx, service))
	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallLWS)
	assertResponse(t, http.StatusOK, `{"message":"LeaderWorkerSet uninstalled"}`, code, body)

	assert.Nil(t, helmRelease(t, lwsNamespace, lwsReleaseName))
	assert.Equal(t, []string{"install lws by 7", "delete lws by 7"}, releaseHistory(t))
}

func TestFluidAddonRoutes(t *testing.T) {
	setupAddonDB(t, addonChart(fluidChartName, addonChartVersion, ""))
	useMemoryHelm(t)
	ctx := context.Background()
	dataset := &unstructured.Unstructured{}
	dataset.SetGroupVersionKind(datasetGVK)
	dataset.SetNamespace("models")
	dataset.SetName("qwen")
	cs := fakeClientSet(t, crdObject(fluidDatasetCRD), dataset)
	const route = "/clusters/:cluster/fluid"
	statusJSON := func(installed bool) string {
		return fmt.Sprintf(`{"crd":true,"installed":%t,%s"chart":%s}`, installed, installedVersionJSON(installed), chartStatusJSON(fluidChartName, testedFluidVersion))
	}

	code, body := callAddon(t, cs, http.MethodGet, route, "", (*Handler).GetFluid)
	assertResponse(t, http.StatusOK, statusJSON(false), code, body)
	code, body = callAddon(t, cs, http.MethodPost, route, "", (*Handler).InstallFluid)
	assertResponse(t, http.StatusCreated, `{"message":"Fluid installed"}`, code, body)
	code, body = callAddon(t, cs, http.MethodPost, route, "", (*Handler).InstallFluid)
	assertResponse(t, http.StatusConflict, `{"error":"fluid is already installed"}`, code, body)
	code, body = callAddon(t, cs, http.MethodGet, route, "", (*Handler).GetFluid)
	assertResponse(t, http.StatusOK, statusJSON(true), code, body)

	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallFluid)
	assertResponse(t, http.StatusConflict,
		`{"error":"delete the Fluid Datasets in this cluster first, including those inference services reference models through"}`, code, body)
	require.NoError(t, cs.K8sClient.Delete(ctx, dataset))
	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallFluid)
	assertResponse(t, http.StatusOK, `{"message":"Fluid uninstalled"}`, code, body)
	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallFluid)
	assertResponse(t, http.StatusNotFound, `{"error":"Fluid is not installed by this platform"}`, code, body)

	assert.Equal(t, []string{"install fluid by 7", "delete fluid by 7"}, releaseHistory(t))
}

// definition is a CRD of one of the sets the llm-d add-on installs, as the
// add-on's release or something else installed it.
func definition(name, group, kind string, byAddon bool) *apiextensionsv1.CustomResourceDefinition {
	crd := crdObject(name)
	crd.Spec.Group = group
	crd.Spec.Names.Kind = kind
	crd.Spec.Versions = []apiextensionsv1.CustomResourceDefinitionVersion{{Name: "v1", Storage: true}}
	if byAddon {
		crd.Annotations = map[string]string{"meta.helm.sh/release-name": "llm-d-crds", "meta.helm.sh/release-namespace": "llm-d-system"}
	}
	return crd
}

func inferencePoolDefinition(byAddon bool) *apiextensionsv1.CustomResourceDefinition {
	return definition(inferencePoolCRD, "inference.networking.k8s.io", "InferencePool", byAddon)
}

func httpRouteDefinition(byAddon bool) *apiextensionsv1.CustomResourceDefinition {
	return definition(httpRouteCRD, "gateway.networking.k8s.io", "HTTPRoute", byAddon)
}

func TestLLMDAddonRoutes(t *testing.T) {
	setupAddonDB(t, addonChart(llmdChartName, addonChartVersion, ""))
	useMemoryHelm(t)
	ctx := context.Background()
	cs := fakeClientSet(t)
	const route = "/clusters/:cluster/llmd"
	statusJSON := func(defined, installed bool) string {
		return fmt.Sprintf(`{"gatewayAPI":false,"inferencePool":%t,"installed":%t,%s"chart":%s}`, defined, installed, installedVersionJSON(installed), chartStatusJSON(llmdChartName, testedLLMDVersion))
	}
	everySet := map[string]any{"gatewayAPI": map[string]any{"install": true}, "inferencePool": map[string]any{"install": true}}

	code, body := callAddon(t, cs, http.MethodGet, route, "", (*Handler).GetLLMD)
	assertResponse(t, http.StatusOK, statusJSON(false, false), code, body)
	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallLLMD)
	assertResponse(t, http.StatusNotFound, `{"error":"llm-d is not installed by this platform"}`, code, body)

	code, body = callAddon(t, cs, http.MethodPost, route, "", (*Handler).InstallLLMD)
	assertResponse(t, http.StatusCreated, `{"message":"llm-d installed"}`, code, body)
	assert.Equal(t, everySet, helmRelease(t, llmdNamespace, llmdReleaseName).Config)

	// What the release defines, and a pool made of it.
	pool := &unstructured.Unstructured{}
	pool.SetGroupVersionKind(inferencePoolGVK)
	pool.SetNamespace("default")
	pool.SetName("qwen")
	require.NoError(t, cs.K8sClient.Create(ctx, inferencePoolDefinition(true)))
	require.NoError(t, cs.K8sClient.Create(ctx, pool))
	code, body = callAddon(t, cs, http.MethodGet, route, "", (*Handler).GetLLMD)
	assertResponse(t, http.StatusOK, statusJSON(true, true), code, body)
	// Its own definitions do not make a second install something else.
	code, body = callAddon(t, cs, http.MethodPost, route, "", (*Handler).InstallLLMD)
	assertResponse(t, http.StatusConflict, `{"error":"llm-d-crds is already installed"}`, code, body)

	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallLLMD)
	assertResponse(t, http.StatusConflict,
		`{"error":"delete every InferencePool in this cluster first, including those of inference services routed by llm-d: uninstalling removes them"}`, code, body)
	require.NoError(t, cs.K8sClient.Delete(ctx, pool))
	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallLLMD)
	assertResponse(t, http.StatusOK, `{"message":"llm-d uninstalled"}`, code, body)

	assert.Nil(t, helmRelease(t, llmdNamespace, llmdReleaseName))
	assert.Equal(t, []string{"install llm-d-crds by 7", "delete llm-d-crds by 7"}, releaseHistory(t))
}

// A set of definitions the cluster has from elsewhere is used, not replaced.
func TestInstallLLMDInstallsTheSetsTheClusterLacks(t *testing.T) {
	tests := []struct {
		name    string
		defined []client.Object
		status  int
		body    string
		values  map[string]any
	}{
		{
			name:    "an InferencePool definition applied by hand",
			defined: []client.Object{inferencePoolDefinition(false)},
			status:  http.StatusCreated,
			body:    `{"message":"llm-d installed"}`,
			values:  map[string]any{"gatewayAPI": map[string]any{"install": true}, "inferencePool": map[string]any{"install": false}},
		},
		{
			name:    "the Gateway API of another gateway",
			defined: []client.Object{httpRouteDefinition(false)},
			status:  http.StatusCreated,
			body:    `{"message":"llm-d installed"}`,
			values:  map[string]any{"gatewayAPI": map[string]any{"install": false}, "inferencePool": map[string]any{"install": true}},
		},
		{
			name:    "both, which leaves nothing to install",
			defined: []client.Object{httpRouteDefinition(false), inferencePoolDefinition(false)},
			status:  http.StatusConflict,
			body:    `{"error":"the Gateway API and the InferencePool are already defined in this cluster, not by this platform; llm-d routing uses them as they are"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupAddonDB(t, addonChart(llmdChartName, addonChartVersion, ""))
			useMemoryHelm(t)
			cs := fakeClientSet(t, tt.defined...)

			code, body := callAddon(t, cs, http.MethodPost, "/clusters/:cluster/llmd", "", (*Handler).InstallLLMD)

			assertResponse(t, tt.status, tt.body, code, body)
			rel := helmRelease(t, llmdNamespace, llmdReleaseName)
			if tt.values == nil {
				assert.Nil(t, rel)
				return
			}
			assert.Equal(t, tt.values, rel.Config)
		})
	}
}

// Uninstalling only removes what the add-on installed, so only that keeps it.
func TestUninstallLLMDIgnoresDefinitionsItDidNotInstall(t *testing.T) {
	setupAddonDB(t, addonChart(llmdChartName, addonChartVersion, ""))
	useMemoryHelm(t)
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	route.SetNamespace("default")
	route.SetName("someone-elses")
	class := &unstructured.Unstructured{}
	class.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "GatewayClass"})
	class.SetName("higress")
	cs := fakeClientSet(t, httpRouteDefinition(false), route)
	code, body := callAddon(t, cs, http.MethodPost, "/clusters/:cluster/llmd", "", (*Handler).InstallLLMD)
	assertResponse(t, http.StatusCreated, `{"message":"llm-d installed"}`, code, body)
	// The add-on's own definitions hold nothing but a class a gateway made.
	require.NoError(t, cs.K8sClient.Create(context.Background(), inferencePoolDefinition(true)))
	require.NoError(t, cs.K8sClient.Create(context.Background(), definition("gatewayclasses.gateway.networking.k8s.io", "gateway.networking.k8s.io", "GatewayClass", true)))
	require.NoError(t, cs.K8sClient.Create(context.Background(), class))

	code, body = callAddon(t, cs, http.MethodDelete, "/clusters/:cluster/llmd", "", (*Handler).UninstallLLMD)

	assertResponse(t, http.StatusOK, `{"message":"llm-d uninstalled"}`, code, body)
}

func TestGPUAddonRoutes(t *testing.T) {
	setupAddonDB(t,
		addonChart(gpuOperatorChartName, addonChartVersion, ""),
		addonChart(hamiChartName, addonChartVersion, "devices:\n  nvidia:\n    resourceCountName: nvidia.com/gpu\n"))
	useMemoryHelm(t)
	ctx := context.Background()
	vgpuNode := gpuTestNode("gpu-b", map[string]string{gpuModeLabel: gpuModeVGPU}, vgpuResource, 40)
	service, _ := builtWorkloads(t)
	cs := fakeClientSet(t, crdObject(lwsCRD), vgpuNode, service)
	const operatorRoute = "/clusters/:cluster/gpu-operator"
	const hamiRoute = "/clusters/:cluster/hami"
	componentsJSON := func(installed bool) string {
		component := func(name, testedVersion string) string {
			if !installed {
				return fmt.Sprintf(`{"installed":false,"chart":%s}`, chartStatusJSON(name, testedVersion))
			}
			return fmt.Sprintf(`{"installed":true,"version":%q,"chart":%s}`, addonChartVersion, chartStatusJSON(name, testedVersion))
		}
		return fmt.Sprintf(`{"gpuOperator":%s,"hami":%s}`,
			component(gpuOperatorChartName, testedGPUOperatorVersion), component(hamiChartName, testedHAMiVersion))
	}

	code, body := callAddon(t, cs, http.MethodGet, "/clusters/:cluster/gpu-components", "", (*Handler).GetGPUComponents)
	assertResponse(t, http.StatusOK, componentsJSON(false), code, body)
	code, body = callAddon(t, cs, http.MethodPost, hamiRoute, "", (*Handler).InstallHAMi)
	assertResponse(t, http.StatusBadRequest, `{"error":"install the GPU Operator first"}`, code, body)

	code, body = callAddon(t, cs, http.MethodPost, operatorRoute, `{"driverPreinstalled":true}`, (*Handler).InstallGPUOperator)
	assertResponse(t, http.StatusCreated, `{"message":"GPU Operator installed"}`, code, body)
	assert.Equal(t, map[string]any{"driver": map[string]any{"enabled": false}}, helmRelease(t, gpuOperatorNamespace, gpuOperatorReleaseName).Config)
	code, body = callAddon(t, cs, http.MethodPost, operatorRoute, `{}`, (*Handler).InstallGPUOperator)
	assertResponse(t, http.StatusConflict, `{"error":"gpu-operator is already installed"}`, code, body)
	code, body = callAddon(t, cs, http.MethodPost, hamiRoute, "", (*Handler).InstallHAMi)
	assertResponse(t, http.StatusCreated, `{"message":"HAMi installed"}`, code, body)
	code, body = callAddon(t, cs, http.MethodGet, "/clusters/:cluster/gpu-components", "", (*Handler).GetGPUComponents)
	assertResponse(t, http.StatusOK, componentsJSON(true), code, body)

	code, body = callAddon(t, cs, http.MethodDelete, operatorRoute, "", (*Handler).UninstallGPUOperator)
	assertResponse(t, http.StatusConflict, `{"error":"uninstall HAMi first"}`, code, body)
	code, body = callAddon(t, cs, http.MethodDelete, hamiRoute, "", (*Handler).UninstallHAMi)
	assertResponse(t, http.StatusConflict, `{"error":"switch the nodes in vGPU mode back to whole-GPU mode first"}`, code, body)
	require.NoError(t, cs.K8sClient.Delete(ctx, vgpuNode))
	code, body = callAddon(t, cs, http.MethodDelete, hamiRoute, "", (*Handler).UninstallHAMi)
	assertResponse(t, http.StatusOK, `{"message":"HAMi uninstalled"}`, code, body)
	code, body = callAddon(t, cs, http.MethodDelete, hamiRoute, "", (*Handler).UninstallHAMi)
	assertResponse(t, http.StatusNotFound, `{"error":"HAMi is not installed by this platform"}`, code, body)

	code, body = callAddon(t, cs, http.MethodDelete, operatorRoute, "", (*Handler).UninstallGPUOperator)
	assertResponse(t, http.StatusConflict, `{"error":"delete the inference services in this cluster first"}`, code, body)
	require.NoError(t, cs.K8sClient.Delete(ctx, service))
	code, body = callAddon(t, cs, http.MethodDelete, operatorRoute, "", (*Handler).UninstallGPUOperator)
	assertResponse(t, http.StatusOK, `{"message":"GPU Operator uninstalled"}`, code, body)
	code, body = callAddon(t, cs, http.MethodDelete, operatorRoute, "", (*Handler).UninstallGPUOperator)
	assertResponse(t, http.StatusNotFound, `{"error":"the GPU Operator is not installed by this platform"}`, code, body)

	assert.Equal(t, []string{
		"install gpu-operator by 7", "install hami by 7", "delete hami by 7", "delete gpu-operator by 7",
	}, releaseHistory(t))
}

// A chart too old for the vGPU settings is refused before the GPU Operator
// is looked for.
func TestInstallHAMiRefusesOldChartFirst(t *testing.T) {
	setupAddonDB(t, addonChart(hamiChartName, "0.0.1-old", ""))
	useMemoryHelm(t)

	code, body := callAddon(t, fakeClientSet(t), http.MethodPost, "/clusters/:cluster/hami", "", (*Handler).InstallHAMi)

	assertResponse(t, http.StatusBadRequest, `{"error":"chart hami 0.0.1-old is too old: use a version configured under devices.nvidia"}`, code, body)
}

func TestGatewayAddonRoutes(t *testing.T) {
	setupAddonDB(t, addonChart(gatewayChartName, addonChartVersion, ""))
	useMemoryHelm(t)
	ctx := context.Background()
	redisClaim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: redisClaimName},
		Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: new("standard")},
	}
	// The plugins and the quota Ingress were never created.
	notFound := interceptor.Funcs{Delete: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.DeleteOption) error {
		return apierrors.NewNotFound(schema.GroupResource{}, obj.GetName())
	}}
	cs := newFakeClientSet(t, notFound, redisClaim)
	const route = "/clusters/:cluster/gateway"
	cfg, err := newActionConfig(nil, gatewayNamespace)
	require.NoError(t, err)
	require.NoError(t, helmutil.InstallPlatformRelease(ctx, cfg, "test", 1, addonChart(gatewayChartName, addonChartVersion, ""), nil,
		helmutil.InstallReleaseOptions{ReleaseName: gatewayReleaseName, Namespace: gatewayNamespace}))

	code, body := callAddon(t, cs, http.MethodPost, route, `{"nodeHost":"10.0.0.1"}`, (*Handler).InstallGateway)
	assertResponse(t, http.StatusConflict, `{"error":"higress is already installed"}`, code, body)
	var rows int64
	require.NoError(t, model.DB.Model(&model.ModelGateway{}).Count(&rows).Error)
	assert.Zero(t, rows, "a refused install saves no gateway")

	require.NoError(t, model.DB.Create(&model.ModelGateway{ClusterName: "test", NodeHost: "10.0.0.1", NodePort: defaultGatewayPort}).Error)
	code, body = callAddon(t, cs, http.MethodGet, route, "", (*Handler).GetGateway)
	require.Equal(t, http.StatusOK, code, body)
	var gateway struct {
		Installed       bool `json:"installed"`
		UpgradeRequired bool `json:"upgradeRequired"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &gateway))
	assert.True(t, gateway.Installed)
	assert.True(t, gateway.UpgradeRequired, "the release lacks the values gateways are installed with now")

	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallGateway)
	assertResponse(t, http.StatusOK, `{"message":"gateway uninstalled"}`, code, body)
	assert.Nil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName))
	require.NoError(t, model.DB.Model(&model.ModelGateway{}).Count(&rows).Error)
	assert.Zero(t, rows)

	code, body = callAddon(t, cs, http.MethodDelete, route, "", (*Handler).UninstallGateway)
	assertResponse(t, http.StatusNotFound, `{"error":"the gateway is not installed by this platform"}`, code, body)
	code, body = callAddon(t, cs, http.MethodPost, route+"/upgrade", "", (*Handler).UpgradeGateway)
	assertResponse(t, http.StatusBadRequest, `{"error":"the gateway is not installed by this platform"}`, code, body)
	assert.Equal(t, []string{"install higress by 1", "delete higress by 7"}, releaseHistory(t))
}

// Every install answers 400 when the chart is missing from the local chart
// directory.
func TestAddonInstallWithoutChart(t *testing.T) {
	tests := []struct {
		route, body string
		handle      func(*Handler, *gin.Context)
		chart       string
	}{
		{"/clusters/:cluster/lws", "", (*Handler).InstallLWS, lwsChartName},
		{"/clusters/:cluster/fluid", "", (*Handler).InstallFluid, fluidChartName},
		{"/clusters/:cluster/llmd", "", (*Handler).InstallLLMD, llmdChartName},
		{"/clusters/:cluster/gpu-operator", `{}`, (*Handler).InstallGPUOperator, gpuOperatorChartName},
		{"/clusters/:cluster/hami", "", (*Handler).InstallHAMi, hamiChartName},
		{"/clusters/:cluster/gateway", `{"nodeHost":"10.0.0.1"}`, (*Handler).InstallGateway, gatewayChartName},
	}
	for _, tt := range tests {
		t.Run(tt.chart, func(t *testing.T) {
			setupAddonDB(t)
			useMemoryHelm(t)

			code, body := callAddon(t, fakeClientSet(t), http.MethodPost, tt.route, tt.body, tt.handle)

			assertResponse(t, http.StatusBadRequest, fmt.Sprintf(`{"error":"%s: chart is not in the local chart directory"}`, tt.chart), code, body)
		})
	}
}

// Every route answers 400 for an unknown cluster before it reads the request
// body.
func TestAddonRoutesInUnknownCluster(t *testing.T) {
	tests := []struct {
		method, route string
		handle        func(*Handler, *gin.Context)
	}{
		{http.MethodGet, "/clusters/:cluster/status", (*Handler).GetStatus},
		{http.MethodPost, "/clusters/:cluster/lws", (*Handler).InstallLWS},
		{http.MethodDelete, "/clusters/:cluster/lws", (*Handler).UninstallLWS},
		{http.MethodGet, "/clusters/:cluster/llmd", (*Handler).GetLLMD},
		{http.MethodPost, "/clusters/:cluster/llmd", (*Handler).InstallLLMD},
		{http.MethodDelete, "/clusters/:cluster/llmd", (*Handler).UninstallLLMD},
		{http.MethodGet, "/clusters/:cluster/fluid", (*Handler).GetFluid},
		{http.MethodPost, "/clusters/:cluster/fluid", (*Handler).InstallFluid},
		{http.MethodDelete, "/clusters/:cluster/fluid", (*Handler).UninstallFluid},
		{http.MethodGet, "/clusters/:cluster/gpu-components", (*Handler).GetGPUComponents},
		{http.MethodPost, "/clusters/:cluster/gpu-operator", (*Handler).InstallGPUOperator},
		{http.MethodDelete, "/clusters/:cluster/gpu-operator", (*Handler).UninstallGPUOperator},
		{http.MethodPost, "/clusters/:cluster/hami", (*Handler).InstallHAMi},
		{http.MethodDelete, "/clusters/:cluster/hami", (*Handler).UninstallHAMi},
		{http.MethodPost, "/clusters/:cluster/gateway", (*Handler).InstallGateway},
		{http.MethodDelete, "/clusters/:cluster/gateway", (*Handler).UninstallGateway},
		{http.MethodPost, "/clusters/:cluster/gateway/upgrade", (*Handler).UpgradeGateway},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.route, func(t *testing.T) {
			path := strings.Replace(tt.route, ":cluster", "other", 1)

			recorder := serveHandler(t, fakeClientSet(t), tt.method, tt.route, path, "{", tt.handle)

			assertResponse(t, http.StatusBadRequest, `{"error":"cluster not found: other"}`, recorder.Code, recorder.Body.String())
		})
	}
}
