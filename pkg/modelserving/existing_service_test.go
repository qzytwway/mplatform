package modelserving

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const pdServicePath = "/clusters/test/services/default/qwen-pd"

func TestServiceRoutesNeedTheirService(t *testing.T) {
	routes := []struct {
		name, method, suffix, body string
		handle                     func(*Handler, *gin.Context)
	}{
		{"request", http.MethodGet, "/request", "", (*Handler).GetServiceRequest},
		{"update", http.MethodPut, "", "{}", (*Handler).UpdateService},
		{"scale", http.MethodPut, "/scale", "{}", (*Handler).ScaleService},
		{"publish", http.MethodPut, "/publish", `{"published":true}`, (*Handler).PublishService},
		{"delete", http.MethodDelete, "", "", (*Handler).DeleteService},
	}
	for _, route := range routes {
		t.Run(route.name+" of a missing service", func(t *testing.T) {
			cs := fakeClientSet(t, crdObject(lwsCRD), crdObject(disaggregatedSetCRD))

			code, body := callRoute(t, cs, route.method, serviceRoute+route.suffix, pdServicePath+route.suffix, route.body, route.handle)

			assertResponse(t, http.StatusNotFound, `{"error":"inference service not found"}`, code, body)
		})
		t.Run(route.name+" in an unknown cluster", func(t *testing.T) {
			cs := fakeClientSet(t)

			code, body := callRoute(t, cs, route.method, serviceRoute+route.suffix, "/clusters/other/services/default/qwen-pd"+route.suffix, route.body, route.handle)

			assertResponse(t, http.StatusBadRequest, `{"error":"cluster not found: other"}`, code, body)
		})
	}
}

// The edit form still opens for a service whose router is missing; saving
// it is what gets refused.
func TestGetServiceRequestOfAServiceWithoutItsRouter(t *testing.T) {
	created := parseTestRequest(t, pdBody())
	workload, _ := scaledPDService(t, &created)
	cs := fakeClientSet(t, crdObject(lwsCRD), crdObject(disaggregatedSetCRD), workload)

	code, body := callRoute(t, cs, http.MethodGet, serviceRoute+"/request", pdServicePath+"/request", "", (*Handler).GetServiceRequest)

	require.Equal(t, http.StatusOK, code, body)
	var got serviceRequest
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	assert.Equal(t, int32(2), got.PD.Prefill.Replicas)
	// As recorded: there is no router to read the scaled count from.
	assert.Equal(t, int32(1), got.PD.RouterReplicas)
}

func TestGetServiceRequestOfAServiceFromBeforeRequestsWereRecorded(t *testing.T) {
	created := parseTestRequest(t, pdBody())
	workload, router := scaledPDService(t, &created)
	annotations := workload.GetAnnotations()
	delete(annotations, "model-serving.mplatform.io/request")
	workload.SetAnnotations(annotations)
	cs := fakeClientSet(t, crdObject(lwsCRD), crdObject(disaggregatedSetCRD), workload, router)

	code, body := callRoute(t, cs, http.MethodGet, serviceRoute+"/request", pdServicePath+"/request", "", (*Handler).GetServiceRequest)

	assertResponse(t, http.StatusConflict, `{"error":"this service was created before services could be edited; delete and recreate it to change it"}`, code, body)
}

func TestUpdateServiceNeedsItsRouter(t *testing.T) {
	setupHistoryDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.ServedModel{}))
	served := chatModel()
	require.NoError(t, model.DB.Create(served).Error)
	body := pdBody()
	body.ModelID = served.ID
	created := parseTestRequest(t, body)
	workload, _ := scaledPDService(t, &created)
	cs := fakeClientSet(t, crdObject(lwsCRD), crdObject(disaggregatedSetCRD), workload)
	edited := parseTestRequest(t, body)
	edited.Image = "my/sglang:next"
	raw, err := json.Marshal(edited)
	require.NoError(t, err)

	code, response := callRoute(t, cs, http.MethodPut, serviceRoute, pdServicePath, string(raw), (*Handler).UpdateService)

	assertResponse(t, http.StatusBadRequest, `{"error":"the router of this service is missing"}`, code, response)
	assert.Empty(t, historyResults(t), "nothing was changed")
}

// Only a service that runs a router has one: a Deployment that happens to be
// named and labelled like it is not reported as a Role.
func TestServiceWithoutARouterIgnoresADeploymentNamedLikeOne(t *testing.T) {
	workload, _ := builtWorkloads(t)
	lookalike := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
		Namespace: "default", Name: "qwen-router", Labels: map[string]string{"model-serving.mplatform.io/service": "qwen"},
	}}
	cs := fakeClientSet(t, crdObject(lwsCRD), workload, lookalike)

	code, body := callRoute(t, cs, http.MethodGet, serviceRoute, "/clusters/test/services/default/qwen", "", (*Handler).GetService)

	require.Equal(t, http.StatusOK, code, body)
	var got struct {
		Roles []struct {
			Name string `json:"name"`
		} `json:"roles"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	require.Len(t, got.Roles, 1)
	assert.Equal(t, "default", got.Roles[0].Name)
}
