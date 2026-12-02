package modelserving

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// stoppedAnnotation records, as JSON by Role name, the replicas Start brings
// a stopped service back to. Its presence is what makes a service stopped.
const stoppedAnnotation = "model-serving.mplatform.io/stopped-replicas"

func isStopped(workload *unstructured.Unstructured) bool {
	_, ok := workload.GetAnnotations()[stoppedAnnotation]
	return ok
}

// restoreReplicas reads the replicas a stopped service starts with, nil for
// a running one.
func restoreReplicas(workload *unstructured.Unstructured) (map[string]int32, error) {
	value, ok := workload.GetAnnotations()[stoppedAnnotation]
	if !ok {
		return nil, nil
	}
	replicas := map[string]int32{}
	if err := json.Unmarshal([]byte(value), &replicas); err != nil {
		return nil, fmt.Errorf("reading the replicas to start %s with: %w", workload.GetName(), err)
	}
	return replicas, nil
}

// stopWorkload returns a copy of workload with every engine Role at zero
// replicas and their current counts recorded.
func stopWorkload(workload *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	current := map[string]int32{}
	zero := map[string]int32{}
	for _, role := range engineRoles(workload) {
		current[role.name] = role.replicas()
		zero[role.name] = 0
	}
	record, err := json.Marshal(current)
	if err != nil {
		return nil, err
	}
	stopped := workload.DeepCopy()
	// The CRDs default an omitted count to 1, so 0 is written, never dropped.
	if err := setRoleReplicas(stopped, zero); err != nil {
		return nil, err
	}
	annotations := stopped.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[stoppedAnnotation] = string(record)
	stopped.SetAnnotations(annotations)
	return stopped, nil
}

// startWorkload returns a copy of a stopped workload with its recorded
// replicas back and the record removed.
func startWorkload(workload *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	replicas, err := restoreReplicas(workload)
	if err != nil {
		return nil, err
	}
	started := workload.DeepCopy()
	if err := setRoleReplicas(started, replicas); err != nil {
		return nil, err
	}
	annotations := started.GetAnnotations()
	delete(annotations, stoppedAnnotation)
	started.SetAnnotations(annotations)
	return started, nil
}

// StopService takes every engine Role of a service to zero replicas. A
// stopped service is left as it is, keeping the counts to restore.
func (h *Handler) StopService(c *gin.Context) {
	cs, existing, ok := h.loadService(c)
	if !ok {
		return
	}
	workload := existing.workload
	if isStopped(workload) {
		writeService(c, cs, workload)
		return
	}
	stopped, err := stopWorkload(workload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	replaceWorkload(c, cs, existing.crd, workload, stopped)
}

// StartService brings a stopped service back to its recorded replicas.
func (h *Handler) StartService(c *gin.Context) {
	cs, existing, ok := h.loadService(c)
	if !ok {
		return
	}
	workload := existing.workload
	if !isStopped(workload) {
		c.JSON(http.StatusConflict, gin.H{"error": "the inference service is not stopped"})
		return
	}
	started, err := startWorkload(workload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	replaceWorkload(c, cs, existing.crd, workload, started)
}

// replaceWorkload updates a service's workload, records the change in the
// resource history and responds with the service.
func replaceWorkload(c *gin.Context, cs *cluster.ClientSet, crd string, before, after *unstructured.Unstructured) {
	err := cs.K8sClient.Update(c.Request.Context(), after)
	recordHistory(c, cs, crd, "update", before, after, err)
	if err != nil {
		c.JSON(createErrorStatus(err), gin.H{"error": err.Error()})
		return
	}
	writeService(c, cs, after)
}

func writeService(c *gin.Context, cs *cluster.ClientSet, workload *unstructured.Unstructured) {
	service, err := describeWorkload(c.Request.Context(), cs, workload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, service)
}
