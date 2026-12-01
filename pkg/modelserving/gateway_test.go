package modelserving

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const (
	testQuotaKey = "admin-key"
	// quotaProxyPath is where the API server proxies to the quota
	// administration of the gateway.
	quotaProxyPath = "/api/v1/namespaces/higress-system/services/http:higress-gateway:80/proxy/v1/chat/completions/quota"

	callersRoute = "/clusters/:cluster/callers"
	callerRoute  = "/clusters/:cluster/callers/:id"
	publishRoute = "/clusters/:cluster/services/:namespace/:name/publish"
	serviceRoute = "/clusters/:cluster/services/:namespace/:name"

	notSyncedPrefix = "the change was saved, but syncing it to the gateway failed; resync the gateway: "
)

// quotaAdminServer plays the API server proxying to the quota administration
// of the gateway's ai-quota plugin, and keeps the quota of each caller.
type quotaAdminServer struct {
	mu     sync.Mutex
	quotas map[string]int64
	fail   bool
}

func (s *quotaAdminServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail || r.Header.Get("x-mplatform-quota-admin-key") != testQuotaKey {
		http.Error(w, "quota administration is down", http.StatusInternalServerError)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	caller := r.Form.Get("consumer")
	switch r.Method + " " + strings.TrimPrefix(r.URL.Path, quotaProxyPath) {
	case "GET ":
		_, _ = fmt.Fprintf(w, `{"quota":%d}`, s.quotas[caller])
	case "POST /refresh":
		s.quotas[caller], _ = strconv.ParseInt(r.PostForm.Get("quota"), 10, 64)
	case "POST /delta":
		delta, _ := strconv.ParseInt(r.PostForm.Get("value"), 10, 64)
		s.quotas[caller] += delta
	default:
		http.NotFound(w, r)
	}
}

// quota returns what the caller has left, and whether it was ever given a
// quota.
func (s *quotaAdminServer) quota(caller string) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tokens, ok := s.quotas[caller]
	return tokens, ok
}

func (s *quotaAdminServer) setFail(fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = fail
}

// setupCallerDB adds the callers table to the database of setupAddonDB.
func setupCallerDB(t *testing.T) {
	t.Helper()
	setupAddonDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.ModelCaller{}))
}

// setupGateway saves the gateway of the cluster "test" with quotaKey, which
// is empty for a gateway that cannot hold quotas yet, and returns the cluster
// with the quota administration its gateway answers with.
func setupGateway(t *testing.T, quotaKey model.SecretString, funcs interceptor.Funcs, objects ...client.Object) (*cluster.ClientSet, *quotaAdminServer) {
	t.Helper()
	setupCallerDB(t)
	require.NoError(t, model.DB.Create(&model.ModelGateway{
		ClusterName: "test", NodeHost: "10.0.0.1", NodePort: defaultGatewayPort, QuotaAdminKey: quotaKey,
	}).Error)
	return quotaClientSet(t, funcs, objects...)
}

func quotaClientSet(t *testing.T, funcs interceptor.Funcs, objects ...client.Object) (*cluster.ClientSet, *quotaAdminServer) {
	t.Helper()
	quotas := &quotaAdminServer{quotas: map[string]int64{}}
	server := httptest.NewServer(quotas)
	t.Cleanup(server.Close)
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	cs := newFakeClientSet(t, funcs, objects...)
	cs.K8sClient.ClientSet = clientset
	return cs, quotas
}

// failingPlugins makes every sync of the gateway fail.
func failingPlugins() interceptor.Funcs {
	return interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if obj.GetObjectKind().GroupVersionKind().Kind == "WasmPlugin" {
			return errors.New("plugins are down")
		}
		return c.Create(ctx, obj, opts...)
	}}
}

func saveCaller(t *testing.T, caller model.ModelCaller) model.ModelCaller {
	t.Helper()
	caller.ClusterName = "test"
	require.NoError(t, model.DB.Create(&caller).Error)
	return caller
}

func callerNames(t *testing.T) []string {
	t.Helper()
	names := []string{}
	require.NoError(t, model.DB.Model(&model.ModelCaller{}).Order("name").Pluck("name", &names).Error)
	return names
}

func callerPath(caller model.ModelCaller, suffix string) string {
	return fmt.Sprintf("/clusters/test/callers/%d%s", caller.ID, suffix)
}

func responseError(t *testing.T, body string) string {
	t.Helper()
	var response struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &response), body)
	return response.Error
}

// serviceWorkload is the workload of an Inference Service of the model,
// published or not. A published one has its gateway route.
func serviceWorkload(name, modelName string, published bool) []client.Object {
	workload := existingWorkload(lwsGVK, "default", name)
	workload.SetAnnotations(map[string]string{"model-serving.mplatform.io/model": modelName})
	if !published {
		return []client.Object{&workload}
	}
	workload.SetAnnotations(map[string]string{
		"model-serving.mplatform.io/model":     modelName,
		"model-serving.mplatform.io/published": "true",
	})
	return []client.Object{&workload, buildIngress(&workload)}
}

// qwenWorkload reads the workload of the service "qwen".
func qwenWorkload(t *testing.T, cs *cluster.ClientSet) *unstructured.Unstructured {
	t.Helper()
	workload := &unstructured.Unstructured{}
	workload.SetGroupVersionKind(lwsGVK)
	require.NoError(t, cs.K8sClient.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: "qwen"}, workload))
	return workload
}

// qwenHasRoute tells whether the service "qwen" has its gateway route.
func qwenHasRoute(t *testing.T, cs *cluster.ClientSet) bool {
	t.Helper()
	err := cs.K8sClient.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: "qwen-gateway"}, &networkingv1.Ingress{})
	require.NoError(t, client.IgnoreNotFound(err))
	return err == nil
}

func historyResults(t *testing.T) []bool {
	t.Helper()
	results := []bool{}
	require.NoError(t, model.DB.Model(&model.ResourceHistory{}).Order("id").Pluck("success", &results).Error)
	return results
}

func TestCreateCallerReturnsItsKey(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{})

	code, body := callAddon(t, cs, http.MethodPost, callersRoute, `{"name":"team-a","allowAll":true}`, (*Handler).CreateCaller)

	require.Equal(t, http.StatusCreated, code, body)
	var created struct {
		Name   string `json:"name"`
		APIKey string `json:"apiKey"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	assert.Equal(t, "team-a", created.Name)
	assert.True(t, strings.HasPrefix(created.APIKey, "sk-"), created.APIKey)
}

func TestCreateCallerWithoutGateway(t *testing.T) {
	setupCallerDB(t)
	cs, _ := quotaClientSet(t, failingPlugins())

	code, body := callAddon(t, cs, http.MethodPost, callersRoute, `{"name":"team-a"}`, (*Handler).CreateCaller)

	assert.Equal(t, http.StatusCreated, code, body)
	assert.Equal(t, []string{"team-a"}, callerNames(t))
}

func TestCreateCallerSavesNothingWhenItsQuotaFails(t *testing.T) {
	cs, quotas := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	quotas.setFail(true)

	code, body := callAddon(t, cs, http.MethodPost, callersRoute, `{"name":"team-a","quotaLimited":true,"quota":100}`, (*Handler).CreateCaller)

	assert.Equal(t, http.StatusBadGateway, code, body)
	assert.True(t, strings.HasPrefix(responseError(t, body), "nothing was saved, because setting the caller's quota failed: the gateway's quota administration failed: "), body)
	assert.Empty(t, callerNames(t))
}

func TestCreateCallerIsSavedWhenTheSyncFails(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, failingPlugins())

	code, body := callAddon(t, cs, http.MethodPost, callersRoute, `{"name":"team-a"}`, (*Handler).CreateCaller)

	assert.Equal(t, http.StatusInternalServerError, code, body)
	assert.Equal(t, notSyncedPrefix+"failed to apply gateway plugin model-router: plugins are down", responseError(t, body))
	assert.Equal(t, []string{"team-a"}, callerNames(t))
}

// A sync also applies the quota administration route. When that name is
// taken the sync has failed like any other: the taken name is not the
// caller's conflict.
func TestCreateCallerIsSavedWhenTheQuotaRouteNameIsTaken(t *testing.T) {
	foreign := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{
		Namespace: "higress-system", Name: "mplatform-quota-admin", Labels: map[string]string{serviceLabel: "someone-else"},
	}}
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, foreign)

	code, body := callAddon(t, cs, http.MethodPost, callersRoute, `{"name":"team-a"}`, (*Handler).CreateCaller)

	assert.Equal(t, http.StatusInternalServerError, code, body)
	assert.Equal(t, notSyncedPrefix+"failed to apply the quota administration route: an Ingress with the gateway route's name already exists", responseError(t, body))
	assert.Equal(t, []string{"team-a"}, callerNames(t))
}

func TestCreateCallerRejects(t *testing.T) {
	tests := []struct {
		name     string
		quotaKey model.SecretString
		body     string
		status   int
		message  string
	}{
		{"a name that is no DNS label", testQuotaKey, `{"name":"Team A"}`, http.StatusBadRequest, "name must be lowercase letters, digits or '-', and at most 63 characters"},
		{"an invalid model name", testQuotaKey, `{"name":"team-b","models":["no spaces"]}`, http.StatusBadRequest, "models must contain valid model names"},
		{"a quota without a quota limit", testQuotaKey, `{"name":"team-b","quota":5}`, http.StatusBadRequest, "quota needs quotaLimited to be set"},
		{"a taken name", testQuotaKey, `{"name":"team-a"}`, http.StatusConflict, "caller team-a already exists"},
		{"limits the gateway cannot enforce, before the taken name", "", `{"name":"team-a","tokensPerMinute":10}`, http.StatusBadRequest, "install or upgrade the gateway first: it cannot enforce rate limits or quotas yet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs, _ := setupGateway(t, tt.quotaKey, interceptor.Funcs{})
			saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true})

			code, body := callAddon(t, cs, http.MethodPost, callersRoute, tt.body, (*Handler).CreateCaller)

			assert.Equal(t, tt.status, code, body)
			assert.Equal(t, tt.message, responseError(t, body))
			assert.Equal(t, []string{"team-a"}, callerNames(t))
		})
	}
}

func TestUpdateCallerRejects(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		message string
	}{
		{"a request that does not say whether the caller is enabled", `{}`, "enabled is required"},
		{"a quota", `{"enabled":true,"quotaLimited":true,"quota":5}`, "quota can only be set when creating a caller; adjust the quota instead"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{})
			caller := saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true})

			code, body := callRoute(t, cs, http.MethodPut, callerRoute, callerPath(caller, ""), tt.body, (*Handler).UpdateCaller)

			assert.Equal(t, http.StatusBadRequest, code, body)
			assert.Equal(t, tt.message, responseError(t, body))
		})
	}
}

func TestResetCallerKeyReturnsANewKey(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	caller := saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true, APIKey: "sk-old"})

	code, body := callRoute(t, cs, http.MethodPost, callerRoute+"/reset-key", callerPath(caller, "/reset-key"), "", (*Handler).ResetCallerKey)

	require.Equal(t, http.StatusOK, code, body)
	var reset struct {
		APIKey string `json:"apiKey"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &reset))
	assert.True(t, strings.HasPrefix(reset.APIKey, "sk-"), reset.APIKey)
	assert.NotEqual(t, "sk-old", reset.APIKey)
}

func TestDeleteCallerReportsAQuotaItCouldNotClear(t *testing.T) {
	cs, quotas := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	caller := saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true})
	quotas.setFail(true)

	code, body := callRoute(t, cs, http.MethodDelete, callerRoute, callerPath(caller, ""), "", (*Handler).DeleteCaller)

	assert.Equal(t, http.StatusInternalServerError, code, body)
	assert.True(t, strings.HasPrefix(responseError(t, body), "the caller was deleted, but clearing its quota on the gateway failed: the gateway's quota administration failed: "), body)
	assert.Empty(t, callerNames(t))
}

func TestAdjustCallerQuota(t *testing.T) {
	const route = callerRoute + "/quota"
	t.Run("adds to what the caller has left", func(t *testing.T) {
		cs, quotas := setupGateway(t, testQuotaKey, interceptor.Funcs{})
		caller := saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true, QuotaLimited: true})
		quotas.quotas["team-a"] = 40

		code, body := callRoute(t, cs, http.MethodPost, route, callerPath(caller, "/quota"), `{"action":"add","tokens":60}`, (*Handler).AdjustCallerQuota)

		assertResponse(t, http.StatusOK, `{"remaining":100}`, code, body)
	})
	t.Run("answers 502 with the gateway's error", func(t *testing.T) {
		cs, quotas := setupGateway(t, testQuotaKey, interceptor.Funcs{})
		caller := saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true, QuotaLimited: true})
		quotas.setFail(true)

		code, body := callRoute(t, cs, http.MethodPost, route, callerPath(caller, "/quota"), `{"action":"set","tokens":60}`, (*Handler).AdjustCallerQuota)

		assert.Equal(t, http.StatusBadGateway, code, body)
		assert.True(t, strings.HasPrefix(responseError(t, body), "the gateway's quota administration failed: "), body)
	})
	rejected := []struct {
		name    string
		limited bool
		body    string
		message string
	}{
		{"rejects an unknown action", true, `{"action":"drain","tokens":1}`, "action must be set or add"},
		{"rejects a negative amount", true, `{"action":"set","tokens":-1}`, "tokens must be between 0 and 1000000000000000"},
		{"rejects a caller that is not quota-limited", false, `{"action":"set","tokens":1}`, "the caller is not quota-limited"},
	}
	for _, tt := range rejected {
		t.Run(tt.name, func(t *testing.T) {
			cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{})
			caller := saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true, QuotaLimited: tt.limited})

			code, body := callRoute(t, cs, http.MethodPost, route, callerPath(caller, "/quota"), tt.body, (*Handler).AdjustCallerQuota)

			assert.Equal(t, http.StatusBadRequest, code, body)
			assert.Equal(t, tt.message, responseError(t, body))
		})
	}
}

func TestPublishServiceRefusesBeforeChangingAnything(t *testing.T) {
	const path = "/clusters/test/services/default/qwen/publish"
	t.Run("without a gateway", func(t *testing.T) {
		setupCallerDB(t)
		cs, _ := quotaClientSet(t, interceptor.Funcs{}, append(serviceWorkload("qwen", "qwen", false), crdObject(lwsCRD))...)

		code, body := callRoute(t, cs, http.MethodPut, publishRoute, path, `{"published":true}`, (*Handler).PublishService)

		assertResponse(t, http.StatusBadRequest, `{"error":"install the gateway in this cluster first"}`, code, body)
		assert.Empty(t, historyResults(t))
	})
	t.Run("a model another service publishes", func(t *testing.T) {
		objects := append(serviceWorkload("qwen", "qwen-7b", false), serviceWorkload("qwen-old", "qwen-7b", true)...)
		cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(objects, crdObject(lwsCRD))...)

		code, body := callRoute(t, cs, http.MethodPut, publishRoute, path, `{"published":true}`, (*Handler).PublishService)

		assertResponse(t, http.StatusConflict, `{"error":"model qwen-7b is already published by service default/qwen-old"}`, code, body)
		assert.Empty(t, historyResults(t))
		assert.False(t, qwenHasRoute(t, cs))
	})
}

func TestPublishServiceTakesTheRouteDownWhenTheSyncFails(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, failingPlugins(), append(serviceWorkload("qwen", "qwen", false), crdObject(lwsCRD))...)

	code, body := callRoute(t, cs, http.MethodPut, publishRoute, "/clusters/test/services/default/qwen/publish", `{"published":true}`, (*Handler).PublishService)

	assertResponse(t, http.StatusInternalServerError, `{"error":"the service was not published: failed to apply gateway plugin model-router: plugins are down"}`, code, body)
	assert.False(t, qwenHasRoute(t, cs))
	assert.NotContains(t, qwenWorkload(t, cs).GetAnnotations(), "model-serving.mplatform.io/published")
	assert.Equal(t, []bool{false}, historyResults(t))
}

func TestPublishServiceRefusesATakenRouteName(t *testing.T) {
	foreign := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{
		Namespace: "default", Name: "qwen-gateway", Labels: map[string]string{serviceLabel: "someone-else"},
	}}
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(serviceWorkload("qwen", "qwen", false), crdObject(lwsCRD), foreign)...)

	code, body := callRoute(t, cs, http.MethodPut, publishRoute, "/clusters/test/services/default/qwen/publish", `{"published":true}`, (*Handler).PublishService)

	assertResponse(t, http.StatusConflict, `{"error":"an Ingress with the gateway route's name already exists"}`, code, body)
	assert.NotContains(t, qwenWorkload(t, cs).GetAnnotations(), "model-serving.mplatform.io/published")
	assert.Equal(t, []bool{false}, historyResults(t))
}

// The quota administration route is the gateway's, not the service's: when
// its name is taken the sync failed, and the service's own route is free.
func TestPublishServiceFailsWhenTheQuotaRouteNameIsTaken(t *testing.T) {
	foreign := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{
		Namespace: "higress-system", Name: "mplatform-quota-admin", Labels: map[string]string{serviceLabel: "someone-else"},
	}}
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(serviceWorkload("qwen", "qwen", false), crdObject(lwsCRD), foreign)...)

	code, body := callRoute(t, cs, http.MethodPut, publishRoute, "/clusters/test/services/default/qwen/publish", `{"published":true}`, (*Handler).PublishService)

	assertResponse(t, http.StatusInternalServerError, `{"error":"the service was not published: failed to apply the quota administration route: an Ingress with the gateway route's name already exists"}`, code, body)
	assert.False(t, qwenHasRoute(t, cs))
	assert.Equal(t, []bool{false}, historyResults(t))
}

func TestUnpublishServiceIsSavedWhenTheSyncFails(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, failingPlugins(), append(serviceWorkload("qwen", "qwen", true), crdObject(lwsCRD))...)

	code, body := callRoute(t, cs, http.MethodPut, publishRoute, "/clusters/test/services/default/qwen/publish", `{"published":false}`, (*Handler).PublishService)

	assert.Equal(t, http.StatusInternalServerError, code, body)
	assert.Equal(t, notSyncedPrefix+"failed to apply gateway plugin model-router: plugins are down", responseError(t, body))
	assert.False(t, qwenHasRoute(t, cs))
	assert.NotContains(t, qwenWorkload(t, cs).GetAnnotations(), "model-serving.mplatform.io/published")
	assert.Equal(t, []bool{true}, historyResults(t))
}

func TestDeletePublishedServiceIsDeletedWhenTheSyncFails(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, failingPlugins(), append(serviceWorkload("qwen", "qwen", true), crdObject(lwsCRD))...)

	code, body := callRoute(t, cs, http.MethodDelete, serviceRoute, "/clusters/test/services/default/qwen", "", (*Handler).DeleteService)

	assert.Equal(t, http.StatusInternalServerError, code, body)
	assert.Equal(t, notSyncedPrefix+"failed to apply gateway plugin model-router: plugins are down", responseError(t, body))
	workload, _, err := findWorkload(context.Background(), cs, "default", "qwen")
	require.NoError(t, err)
	assert.Nil(t, workload)
	assert.Equal(t, []bool{true}, historyResults(t))
}
