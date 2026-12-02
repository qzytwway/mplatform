package modelserving

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// refusal is why a request for an Inference Service was not admitted, with
// the response status its handler answers.
// shortcut: carries an HTTP status, as the checks it wraps return one; give
// it kinds like gatewayError once those checks stop returning statuses.
type refusal struct {
	status int
	err    error
}

func (r *refusal) Error() string { return r.err.Error() }
func (r *refusal) Unwrap() error { return r.err }

// refuse makes err a refusal answered with status; nil stays nil.
func refuse(status int, err error) error {
	if err == nil {
		return nil
	}
	return &refusal{status, err}
}

// serviceStatus is the response status of an error from admitting or writing
// an Inference Service.
func serviceStatus(err error) int {
	var refused *refusal
	if errors.As(err, &refused) {
		return refused.status
	}
	return createErrorStatus(err)
}

// admitService turns the request decode reads into what create, preview and
// edit make of it in a cluster, with the CRD its changes are audited under.
// existing is nil for a new service. It writes nothing; what it refuses is
// answered with serviceStatus.
//
// An edit is checked like a new service except where it says otherwise: it
// keeps the service's name, network and replicas, may not change the engine,
// mode, model or routing, and is not checked for its workload's CRD, llm-d or
// a clash of names, which the service had when it was created.
func admitService(ctx context.Context, cs *cluster.ClientSet, existing *existingService, decode func(any) error) (*composedService, string, error) {
	body, stored, err := decodeRequest(ctx, cs, existing, decode)
	if err != nil {
		return nil, "", err
	}
	req, err := parseServiceRequest(body)
	if err != nil {
		return nil, "", refuse(http.StatusBadRequest, err)
	}
	if existing != nil {
		if err := requireSameService(&req, stored); err != nil {
			return nil, "", err
		}
	}
	served, storage, err := loadModelSource(req.ModelID)
	if errors.Is(err, errLookupFailed) {
		return nil, "", refuse(http.StatusInternalServerError, err)
	} else if err != nil {
		return nil, "", refuse(http.StatusBadRequest, err)
	}
	if existing != nil {
		if err := requireSameModel(existing.workload, served); err != nil {
			return nil, "", err
		}
	}
	if err := validateModelMode(&req, served); err != nil {
		return nil, "", refuse(http.StatusBadRequest, err)
	}
	crd, err := requireCluster(ctx, cs, existing, &req, served)
	if err != nil {
		return nil, "", err
	}
	if existing != nil {
		// Scaling changes replicas without editing the recorded request.
		if err := keepReplicas(&req, existing.workload); err != nil {
			return nil, "", refuse(http.StatusInternalServerError, err)
		}
	}
	composed, err := composeService(ctx, cs, &req, served, storage)
	return composed, crd, err
}

// decodeRequest reads a request as it is parsed: a new one with the cluster's
// RDMA, an edit with what it keeps of the service, whose recorded request is
// returned with it. A service that cannot be edited is refused before its
// request is read.
func decodeRequest(ctx context.Context, cs *cluster.ClientSet, existing *existingService, decode func(any) error) (*serviceRequest, *serviceRequest, error) {
	body := &serviceRequest{}
	if existing == nil {
		if err := decode(body); err != nil {
			return nil, nil, refuse(http.StatusBadRequest, err)
		}
		return body, nil, refuse(http.StatusInternalServerError, useClusterRDMA(ctx, cs, body))
	}
	workload := existing.workload
	stored, err := storedRequest(workload)
	if err != nil {
		return nil, nil, refuse(http.StatusInternalServerError, err)
	}
	if stored == nil {
		return nil, nil, refuse(http.StatusConflict, errors.New(notEditable))
	}
	if err := decode(body); err != nil {
		return nil, nil, refuse(http.StatusBadRequest, err)
	}
	body.Name, body.Namespace = workload.GetName(), workload.GetNamespace()
	keepNetwork(body, stored)
	// Replicas stay as scaled, which admitService sets after parsing; any
	// count passes here, even when the service is scaled to zero.
	body.Replicas = 1
	if body.PD != nil {
		body.PD.Prefill.Replicas, body.PD.Decode.Replicas = 1, 1
	}
	return body, stored, nil
}

// requireSameService refuses an edit that changes what a service keeps for
// life.
func requireSameService(req, stored *serviceRequest) error {
	if req.Runtime != stored.Runtime || req.Mode != stored.Mode || req.ModelID != stored.ModelID {
		return refuse(http.StatusBadRequest, errors.New("runtime, mode and model cannot be changed; create another service instead"))
	}
	// Each routing creates objects the other does not have.
	if req.Routing != stored.Routing {
		return refuse(http.StatusBadRequest, errors.New("routing cannot be changed; create another service instead"))
	}
	return nil
}

// requireSameModel refuses an edit of a service whose model changed under it:
// clients and the gateway reach the service by the model's name, and the
// storage Secret only exists for models that were in object storage.
func requireSameModel(workload *unstructured.Unstructured, served *model.ServedModel) error {
	annotations := workload.GetAnnotations()
	if served.Name != annotations[modelAnnotation] || served.Type != annotations[modelTypeAnnotation] || served.SourceType != annotations[sourceTypeAnnotation] {
		return refuse(http.StatusConflict, fmt.Errorf("model %d was renamed, retyped or moved to another source since this service was created; create another service for it", served.ID))
	}
	return nil
}

// requireCluster checks that the cluster has what a service needs, returning
// the CRD it deploys through: for a new service everything it is created
// with, for an edit what its pods use and the router it already runs.
func requireCluster(ctx context.Context, cs *cluster.ClientSet, existing *existingService, req *serviceRequest, served *model.ServedModel) (string, error) {
	crd := ""
	if existing != nil {
		crd = existing.crd
	} else {
		var err error
		if crd, err = requireNewService(ctx, cs, req); err != nil {
			return "", err
		}
	}
	if status, err := requireServiceResources(ctx, cs, req, served); err != nil {
		return "", refuse(status, err)
	}
	// A missing router fails before anything changes.
	if existing != nil && req.routedByLLMD() && existing.router == nil {
		return "", refuse(http.StatusBadRequest, errors.New("the router of this service is missing"))
	}
	return crd, nil
}

// requireNewService checks what only a service that does not exist yet needs:
// the CRD it deploys through, which is returned, llm-d, and names that no
// other service in its namespace takes.
func requireNewService(ctx context.Context, cs *cluster.ClientSet, req *serviceRequest) (string, error) {
	crd, status, err := requireWorkloadCRD(ctx, cs, req.Mode)
	if err != nil {
		return "", refuse(status, err)
	}
	if status, err := requireLLMD(ctx, cs, req); err != nil {
		return "", refuse(status, err)
	}
	workloads, err := listWorkloads(ctx, cs, req.Namespace)
	if err != nil {
		return "", refuse(http.StatusInternalServerError, err)
	}
	if other := groupNameConflict(req, workloads); other != "" {
		return "", refuse(http.StatusConflict, fmt.Errorf("name %s clashes with inference service %s in this namespace: the pods and Services of each group are named <service>-<group index>", req.Name, other))
	}
	if other := routerNameConflict(req, workloads); other != "" {
		return "", refuse(http.StatusConflict, fmt.Errorf("name %s clashes with inference service %s in this namespace: the router Service of a service routed by llm-d is named <service>-router", req.Name, other))
	}
	return crd, nil
}
