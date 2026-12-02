package modelserving

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

const (
	stopRoute  = "/clusters/:cluster/services/:namespace/:name/stop"
	startRoute = "/clusters/:cluster/services/:namespace/:name/start"
)

func stopService(t *testing.T, cs *cluster.ClientSet, name string) (int, inferenceService) {
	t.Helper()
	return serveAction(t, cs, stopRoute, "/clusters/test/services/default/"+name+"/stop",
		func(h *Handler, c *gin.Context) { h.StopService(c) })
}

func startService(t *testing.T, cs *cluster.ClientSet, name string) (int, inferenceService) {
	t.Helper()
	return serveAction(t, cs, startRoute, "/clusters/test/services/default/"+name+"/start",
		func(h *Handler, c *gin.Context) { h.StartService(c) })
}

func serveAction(t *testing.T, cs *cluster.ClientSet, route, path string, handle func(*Handler, *gin.Context)) (int, inferenceService) {
	t.Helper()
	recorder := serveHandler(t, cs, http.MethodPut, route, path, "", handle)
	var service inferenceService
	if recorder.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &service))
	}
	return recorder.Code, service
}

// engineReplicas reports each engine Role's replicas and restore count.
func engineReplicas(service inferenceService) map[string][2]int32 {
	replicas := map[string][2]int32{}
	for _, role := range service.Roles {
		if role.Name != roleRouter {
			replicas[role.Name] = [2]int32{role.Replicas, role.RestoreReplicas}
		}
	}
	return replicas
}

func TestStopAndStartService(t *testing.T) {
	setupHistoryDB(t)

	t.Run("a single-Role service stops to zero and starts with its count", func(t *testing.T) {
		body := singleBody()
		body.Replicas = 2
		req := parseTestRequest(t, body)
		cs := llmdCluster(t, &req)

		code, service := stopService(t, cs, "qwen")

		require.Equal(t, http.StatusOK, code)
		assert.True(t, service.Stopped)
		assert.False(t, service.Ready)
		assert.Equal(t, map[string][2]int32{roleDefault: {0, 2}}, engineReplicas(service))
		// The CRDs default an omitted count to 1.
		existing, err := findService(context.Background(), cs, "default", "qwen")
		require.NoError(t, err)
		replicas, found, _ := unstructured.NestedInt64(existing.workload.Object, "spec", "replicas")
		assert.True(t, found)
		assert.Zero(t, replicas)

		code, service = startService(t, cs, "qwen")

		require.Equal(t, http.StatusOK, code)
		assert.False(t, service.Stopped)
		assert.Equal(t, map[string][2]int32{roleDefault: {2, 0}}, engineReplicas(service))
	})
	t.Run("a PD service starts each Role with its own count", func(t *testing.T) {
		body := pdBody()
		body.PD.Prefill.Replicas, body.PD.Decode.Replicas = 1, 3
		req := parseTestRequest(t, body)
		cs := llmdCluster(t, &req)

		code, service := stopService(t, cs, "qwen-pd")

		require.Equal(t, http.StatusOK, code)
		assert.True(t, service.Stopped)
		assert.Equal(t, map[string][2]int32{rolePrefill: {0, 1}, roleDecode: {0, 3}}, engineReplicas(service))
		existing, err := findService(context.Background(), cs, "default", "qwen-pd")
		require.NoError(t, err)
		for name, spec := range pdRoleSpecs(existing.workload) {
			replicas, found, _ := unstructured.NestedInt64(spec, "replicas")
			assert.True(t, found, name)
			assert.Zero(t, replicas, name)
		}

		code, service = startService(t, cs, "qwen-pd")

		require.Equal(t, http.StatusOK, code)
		assert.False(t, service.Stopped)
		assert.Equal(t, map[string][2]int32{rolePrefill: {1, 0}, roleDecode: {3, 0}}, engineReplicas(service))
	})
	t.Run("stopping a stopped service keeps the counts to restore", func(t *testing.T) {
		body := singleBody()
		body.Replicas = 2
		req := parseTestRequest(t, body)
		cs := llmdCluster(t, &req)
		code, _ := stopService(t, cs, "qwen")
		require.Equal(t, http.StatusOK, code)

		code, service := stopService(t, cs, "qwen")

		require.Equal(t, http.StatusOK, code)
		assert.True(t, service.Stopped)
		assert.Equal(t, map[string][2]int32{roleDefault: {0, 2}}, engineReplicas(service))
	})
	t.Run("starting a running service is refused", func(t *testing.T) {
		req := parseTestRequest(t, singleBody())
		cs := llmdCluster(t, &req)

		code, _ := startService(t, cs, "qwen")

		assert.Equal(t, http.StatusConflict, code)
	})
	t.Run("a Published service stays Published", func(t *testing.T) {
		req := parseTestRequest(t, singleBody())
		cs := llmdCluster(t, &req)
		existing, err := findService(context.Background(), cs, "default", "qwen")
		require.NoError(t, err)
		_, err = markPublished(context.Background(), cs, existing.workload, true)
		require.NoError(t, err)

		_, stopped := stopService(t, cs, "qwen")
		_, started := startService(t, cs, "qwen")

		assert.True(t, stopped.Published)
		assert.True(t, started.Published)
	})
	t.Run("the Router of a service routed by llm-d is left alone", func(t *testing.T) {
		req := parseTestRequest(t, llmdPDBody())
		cs := llmdCluster(t, &req)
		router := func() appsv1.Deployment {
			var router appsv1.Deployment
			require.NoError(t, cs.K8sClient.Get(context.Background(), types.NamespacedName{Namespace: "default", Name: "qwen-pd-router"}, &router))
			return router
		}
		before := router()

		code, service := stopService(t, cs, "qwen-pd")
		require.Equal(t, http.StatusOK, code)
		code, _ = startService(t, cs, "qwen-pd")
		require.Equal(t, http.StatusOK, code)

		assert.Equal(t, before.ResourceVersion, router().ResourceVersion)
		assert.Contains(t, service.Roles, serviceRole{Name: roleRouter, Replicas: 1})
	})
	t.Run("stop and start are recorded in the history", func(t *testing.T) {
		require.NoError(t, model.DB.Where("1 = 1").Delete(&model.ResourceHistory{}).Error)
		req := parseTestRequest(t, singleBody())
		cs := llmdCluster(t, &req)

		stopService(t, cs, "qwen")
		startService(t, cs, "qwen")

		var histories []model.ResourceHistory
		require.NoError(t, model.DB.Order("id").Find(&histories).Error)
		require.Len(t, histories, 2)
		for _, history := range histories {
			assert.Equal(t, "update", history.OperationType)
			assert.True(t, history.Success)
		}
	})
}

func TestEditAndScaleStoppedService(t *testing.T) {
	setupHistoryDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.ServedModel{}))
	served := chatModel()
	require.NoError(t, model.DB.Create(served).Error)
	const route = "/clusters/:cluster/services/:namespace/:name"
	const path = "/clusters/test/services/default/qwen-pd"
	// A PD service of 1 prefill and 3 decode replicas, stopped.
	stoppedPD := func(t *testing.T) *cluster.ClientSet {
		t.Helper()
		body := vllmPDBody()
		body.ModelID = served.ID
		body.PD.Prefill.Replicas, body.PD.Decode.Replicas = 1, 3
		req := parseTestRequest(t, body)
		cs := llmdCluster(t, &req)
		code, _ := stopService(t, cs, "qwen-pd")
		require.Equal(t, http.StatusOK, code)
		return cs
	}
	editRequest := func(t *testing.T, cs *cluster.ClientSet) serviceRequest {
		t.Helper()
		recorder := serveHandler(t, cs, http.MethodGet, route+"/request", path+"/request", "",
			func(h *Handler, c *gin.Context) { h.GetServiceRequest(c) })
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var req serviceRequest
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &req))
		return req
	}

	t.Run("scaling a stopped service is refused", func(t *testing.T) {
		cs := stoppedPD(t)

		recorder := serveHandler(t, cs, http.MethodPut, route+"/scale", path+"/scale", `{"prefillReplicas":2,"decodeReplicas":2}`,
			func(h *Handler, c *gin.Context) { h.ScaleService(c) })

		assert.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
		existing, err := findService(context.Background(), cs, "default", "qwen-pd")
		require.NoError(t, err)
		assert.True(t, isStopped(existing.workload))
	})
	t.Run("the edit request of a stopped service carries the counts Start restores", func(t *testing.T) {
		cs := stoppedPD(t)

		req := editRequest(t, cs)

		assert.Equal(t, int32(1), req.PD.Prefill.Replicas)
		assert.Equal(t, int32(3), req.PD.Decode.Replicas)
	})
	t.Run("an edited stopped service stays stopped and starts with the edit", func(t *testing.T) {
		cs := stoppedPD(t)
		edited := editRequest(t, cs)
		edited.Image = "vllm/vllm-openai:v0.34.0"
		raw, err := json.Marshal(edited)
		require.NoError(t, err)

		recorder := serveHandler(t, cs, http.MethodPut, route, path, string(raw),
			func(h *Handler, c *gin.Context) { h.UpdateService(c) })

		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var service inferenceService
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &service))
		assert.True(t, service.Stopped)
		assert.Equal(t, map[string][2]int32{rolePrefill: {0, 1}, roleDecode: {0, 3}}, engineReplicas(service))

		code, service := startService(t, cs, "qwen-pd")

		require.Equal(t, http.StatusOK, code)
		assert.False(t, service.Stopped)
		assert.Equal(t, "vllm/vllm-openai:v0.34.0", service.Image)
		assert.Equal(t, map[string][2]int32{rolePrefill: {1, 0}, roleDecode: {3, 0}}, engineReplicas(service))
	})
}
