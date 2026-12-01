package modelserving

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// rdmaNode is a GPU node whose RDMA device plugin serves the given resources.
func rdmaNode(name string, rdma map[corev1.ResourceName]int64) *corev1.Node {
	node := gpuTestNode(name, nil, gpuResource, 8)
	for resourceName, count := range rdma {
		node.Status.Allocatable[resourceName] = *resource.NewQuantity(count, resource.DecimalSI)
	}
	return node
}

func TestClusterRDMA(t *testing.T) {
	hca := map[corev1.ResourceName]int64{"rdma/hca": 100}
	tests := []struct {
		name  string
		nodes []client.Object
		want  string
	}{
		{name: "no nodes"},
		{name: "GPU nodes without RDMA", nodes: []client.Object{rdmaNode("gpu-1", nil), rdmaNode("gpu-2", nil)}},
		{name: "every GPU node serves it", nodes: []client.Object{rdmaNode("gpu-1", hca), rdmaNode("gpu-2", hca)}, want: "rdma/hca"},
		{
			// Pods asking for it would only fit the nodes that have it.
			name:  "only some GPU nodes serve it",
			nodes: []client.Object{rdmaNode("gpu-1", hca), rdmaNode("gpu-2", nil)},
		},
		{
			name:  "a node without GPUs does not count",
			nodes: []client.Object{rdmaNode("gpu-1", hca), gpuTestNode("cpu-1", nil, corev1.ResourceCPU, 8)},
			want:  "rdma/hca",
		},
		{
			name:  "a node with none left to allocate does not serve it",
			nodes: []client.Object{rdmaNode("gpu-1", hca), rdmaNode("gpu-2", map[corev1.ResourceName]int64{"rdma/hca": 0})},
		},
		{
			name: "the first of several that every GPU node serves",
			nodes: []client.Object{
				rdmaNode("gpu-1", map[corev1.ResourceName]int64{"rdma/b": 1, "rdma/a": 1, "rdma/only-here": 1}),
				rdmaNode("gpu-2", map[corev1.ResourceName]int64{"rdma/b": 1, "rdma/a": 1}),
			},
			want: "rdma/a",
		},
		{
			name:  "another device plugin's resource is not RDMA",
			nodes: []client.Object{rdmaNode("gpu-1", map[corev1.ResourceName]int64{"example.com/fpga": 1})},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := clusterRDMA(context.Background(), fakeClientSet(t, tt.nodes...))

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// A service that spans nodes uses the cluster's RDMA without being asked to,
// and the plain network where there is none.
func TestServicesUseTheClustersRDMA(t *testing.T) {
	gin.SetMode(gin.TestMode)
	served := chatModel()
	setupModelDB(t, served)
	sglangPD := pdBody()
	sglangPD.RDMA = nil
	sglangPD.PD.TransferBackend = ""
	withRDMA := []client.Object{rdmaNode("gpu-1", map[corev1.ResourceName]int64{"rdma/hca": 100})}
	tests := []struct {
		name         string
		body         serviceRequest
		nodes        []client.Object
		wantRDMA     string
		wantTransfer string
	}{
		{name: "multi-node with RDMA", body: multiBody(), nodes: withRDMA, wantRDMA: rdmaModeDevicePlugin},
		{name: "multi-node without RDMA", body: multiBody(), wantRDMA: rdmaModeNone},
		{name: "single-node with RDMA", body: singleBody(), nodes: withRDMA, wantRDMA: rdmaModeNone},
		{name: "pd with RDMA", body: sglangPD, nodes: withRDMA, wantRDMA: rdmaModeDevicePlugin, wantTransfer: transferMooncake},
		{name: "pd without RDMA", body: sglangPD, wantRDMA: rdmaModeNone, wantTransfer: transferMooncakeTCP},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.body.ModelID = served.ID
			var previewCreated, created []string

			paths, preview := previewPaths(t, postService(t, previewCluster(t, &previewCreated, tt.nodes...), "/clusters/test/services/preview", tt.body))
			recorder := postService(t, previewCluster(t, &created, tt.nodes...), "/clusters/test/services", tt.body)

			require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
			assert.Equal(t, created, paths)
			require.NotNil(t, preview.Deployment)
			assert.Equal(t, tt.wantRDMA, preview.Deployment.RDMA)
			assert.Equal(t, tt.wantTransfer, preview.Deployment.TransferBackend)
			if tt.wantRDMA == rdmaModeDevicePlugin {
				assert.Contains(t, preview.Resources[len(preview.Resources)-1].Content, "rdma/hca")
			}
		})
	}
}
