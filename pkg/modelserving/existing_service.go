package modelserving

import (
	"context"

	"github.com/qzytwway/mplatform/pkg/cluster"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// existingService is an Inference Service as it stands in a cluster: its
// workload, the name of the workload's CRD, which its changes are audited
// under, and its router. router is nil for a service that runs none, and for
// one whose router is missing.
type existingService struct {
	workload *unstructured.Unstructured
	crd      string
	router   *appsv1.Deployment
}

// findService loads the Inference Service of a name, and fails with
// ErrServiceNotFound when there is none.
func findService(ctx context.Context, cs *cluster.ClientSet, namespace, name string) (*existingService, error) {
	workload, crd, err := findWorkload(ctx, cs, namespace, name)
	if err != nil {
		return nil, err
	}
	if workload == nil {
		return nil, ErrServiceNotFound
	}
	router, err := getRouter(ctx, cs, workload)
	if err != nil {
		return nil, err
	}
	return &existingService{workload: workload, crd: crd, router: router}, nil
}
