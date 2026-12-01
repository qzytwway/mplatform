package modelserving

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// sends decodes body as a request's JSON would arrive, so fixtures that share
// pointers are not changed by the admission.
func sends(t *testing.T, body serviceRequest) func(any) error {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	return func(into any) error { return json.Unmarshal(raw, into) }
}

func TestAdmitServiceComposesANewService(t *testing.T) {
	served := chatModel()
	setupModelDB(t, served)
	body := singleBody()
	body.ModelID = served.ID
	var created []string

	composed, crd, err := admitService(context.Background(), previewCluster(t, &created), nil, sends(t, body))

	require.NoError(t, err)
	assert.Equal(t, lwsCRD, crd)
	assert.Equal(t, body.Name, composed.workload.GetName())
	assert.NotEmpty(t, composed.objects)
	assert.Empty(t, created, "admission created objects")
}

func TestAdmitServiceRefusesWhatTheClusterCannotTake(t *testing.T) {
	served := chatModel()
	setupModelDB(t, served)
	body := singleBody()
	body.ModelID = served.ID

	_, _, err := admitService(context.Background(), newFakeClientSet(t, interceptor.Funcs{}), nil, sends(t, body))

	require.ErrorContains(t, err, "LeaderWorkerSet is not installed")
	assert.Equal(t, http.StatusBadRequest, serviceStatus(err))
}

func TestAdmitServiceKeepsWhatAnEditMayNotChange(t *testing.T) {
	served := chatModel()
	setupModelDB(t, served)
	body := pdBody()
	body.ModelID = served.ID
	body.RDMA.Networks, body.PD.IBDevices = "default/rdma-net", "mlx5_0"
	created := parseTestRequest(t, body)
	workload, router := scaledPDService(t, &created)
	existing := &existingService{workload: workload, crd: disaggregatedSetCRD, router: router}
	// The form sends no network back, and replicas the edit must not take.
	edited := parseTestRequest(t, body)
	edited.Name, edited.RDMA, edited.PD.IBDevices = "ignored", nil, ""
	edited.PD.Prefill.Replicas = 9

	composed, crd, err := admitService(context.Background(), newFakeClientSet(t, interceptor.Funcs{}), existing, sends(t, edited))

	require.NoError(t, err)
	assert.Equal(t, disaggregatedSetCRD, crd)
	assert.Equal(t, "qwen-pd", composed.workload.GetName())
	recorded, err := storedRequest(composed.workload)
	require.NoError(t, err)
	assert.Equal(t, "default/rdma-net", recorded.RDMA.Networks)
	assert.Equal(t, "mlx5_0", recorded.PD.IBDevices)
	replicas := map[string]int32{}
	for _, role := range engineRoles(composed.workload) {
		replicas[role.name] = role.replicas()
	}
	assert.Equal(t, int32(2), replicas[rolePrefill])
}

func TestAdmitServiceRefusesAnEdit(t *testing.T) {
	served := chatModel()
	setupModelDB(t, served)
	body := pdBody()
	body.ModelID = served.ID
	created := parseTestRequest(t, body)
	unreadable := func(any) error { return errors.New("unreadable body") }
	tests := []struct {
		name      string
		existing  func(*existingService)
		decode    func(any) error
		status    int
		wantError string
	}{
		{
			// Before the body is read: an unreadable one changes nothing.
			name: "of a service that cannot be edited, whatever was sent",
			existing: func(e *existingService) {
				annotations := e.workload.GetAnnotations()
				delete(annotations, requestAnnotation)
				e.workload.SetAnnotations(annotations)
			},
			decode:    unreadable,
			status:    http.StatusConflict,
			wantError: "delete and recreate it",
		},
		{
			name:      "that cannot be read",
			decode:    unreadable,
			status:    http.StatusBadRequest,
			wantError: "unreadable body",
		},
		{
			name:      "whose router is missing",
			existing:  func(e *existingService) { e.router = nil },
			status:    http.StatusBadRequest,
			wantError: "the router of this service is missing",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workload, router := scaledPDService(t, &created)
			existing := &existingService{workload: workload, crd: disaggregatedSetCRD, router: router}
			if tt.existing != nil {
				tt.existing(existing)
			}
			decode := tt.decode
			if decode == nil {
				decode = sends(t, parseTestRequest(t, body))
			}

			_, _, err := admitService(context.Background(), newFakeClientSet(t, interceptor.Funcs{}), existing, decode)

			require.ErrorContains(t, err, tt.wantError)
			assert.Equal(t, tt.status, serviceStatus(err))
		})
	}
}

// A failure of the cluster is not the request's fault, even when the API
// server words it as a missing object.
func TestAdmitServiceReportsClusterFailures(t *testing.T) {
	served := chatModel()
	setupModelDB(t, served)
	created := parseTestRequest(t, pdBody())
	unlistable := interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return apierrors.NewNotFound(schema.GroupResource{Resource: "lists"}, "all")
		},
	}
	tests := []struct {
		name     string
		body     serviceRequest
		existing func(*existingService)
	}{
		{name: "listing the namespace's services", body: singleBody()},
		{name: "looking for the cluster's RDMA", body: multiBody()},
		{
			name: "a recorded request that cannot be read",
			body: pdBody(),
			existing: func(e *existingService) {
				annotations := e.workload.GetAnnotations()
				annotations[requestAnnotation] = "{"
				e.workload.SetAnnotations(annotations)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var existing *existingService
			if tt.existing != nil {
				workload, router := scaledPDService(t, &created)
				existing = &existingService{workload: workload, crd: disaggregatedSetCRD, router: router}
				tt.existing(existing)
			}
			tt.body.ModelID = served.ID
			cs := newFakeClientSet(t, unlistable, crdObject(lwsCRD))

			_, _, err := admitService(context.Background(), cs, existing, sends(t, tt.body))

			require.Error(t, err)
			assert.Equal(t, http.StatusInternalServerError, serviceStatus(err))
		})
	}
}

func TestServiceStatus(t *testing.T) {
	notFound := apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, "qwen")

	// A refusal answers with its own status, whatever it wraps.
	assert.Equal(t, http.StatusInternalServerError, serviceStatus(refuse(http.StatusInternalServerError, notFound)))
	assert.Equal(t, notFound.Error(), refuse(http.StatusInternalServerError, notFound).Error())
	assert.NoError(t, refuse(http.StatusBadRequest, nil))
	// Anything else answers as a failed write does.
	assert.Equal(t, http.StatusBadRequest, serviceStatus(notFound))
	assert.Equal(t, http.StatusConflict, serviceStatus(errDatasetMoved))
}
