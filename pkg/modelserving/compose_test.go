package modelserving

import (
	"context"
	"testing"

	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// Create, preview and edit all take what a service consists of from
// composeService, which names the parts each of them handles on its own.
func TestComposeServiceNamesItsParts(t *testing.T) {
	s3Model := chatModel()
	s3Model.SourceType, s3Model.Path = sourceTypeS3, "models/qwen"
	storage := &model.ModelStorage{Endpoint: "http://minio:9000", Bucket: "models", AccessKey: "ak", SecretKey: "sk", DownloaderImage: "amazon/aws-cli"}
	withMonitors := metricsClientSet(t, interceptor.Funcs{}, metricsPodMonitorCRD())
	tests := []struct {
		name        string
		body        serviceRequest
		storage     *model.ModelStorage
		monitors    bool
		wantRouter  bool
		wantSecret  bool
		wantMonitor bool
	}{
		{name: "a service on its own", body: singleBody()},
		{name: "llm-d routing, s3 model and PodMonitors", body: llmdBody(), storage: storage, monitors: true, wantRouter: true, wantSecret: true, wantMonitor: true},
		{name: "pd, which llm-d always routes", body: pdBody(), wantRouter: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := parseTestRequest(t, tt.body)
			cs := metricsClientSet(t, interceptor.Funcs{})
			if tt.monitors {
				cs = withMonitors
			}

			served := chatModel()
			if tt.storage != nil {
				served = s3Model
			}

			composed, err := composeService(context.Background(), cs, &req, served, tt.storage)

			require.NoError(t, err)
			assert.Same(t, composed.workload, composed.objects[len(composed.objects)-1], "the workload is created last")
			assert.Equal(t, tt.wantRouter, composed.router != nil)
			assert.Equal(t, tt.wantSecret, composed.storageSecret != nil)
			assert.Equal(t, tt.wantMonitor, composed.podMonitor != nil)
			assert.Nil(t, composed.datasetReference)
			if tt.wantRouter {
				assert.Contains(t, composed.objects, client.Object(composed.router))
			}
			if tt.wantMonitor {
				assert.Contains(t, composed.objects, client.Object(composed.podMonitor))
			}
		})
	}
}

func TestComposeServiceNamesTheDatasetReference(t *testing.T) {
	body := singleBody()
	body.Namespace = "team-a"
	req := parseTestRequest(t, body)

	composed, err := composeService(context.Background(), metricsClientSet(t, interceptor.Funcs{}), &req, datasetModel(), nil)

	require.NoError(t, err)
	require.NotNil(t, composed.datasetReference)
	assert.Equal(t, datasetGVK, composed.datasetReference.GroupVersionKind())
}
