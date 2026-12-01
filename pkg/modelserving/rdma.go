package modelserving

import (
	"context"
	"slices"
	"strings"

	"github.com/qzytwway/mplatform/pkg/cluster"
	corev1 "k8s.io/api/core/v1"
)

// rdmaResourcePrefix is the domain RDMA device plugins serve their devices
// under, such as rdma/hca or rdma/rdma_shared_device_a.
const rdmaResourcePrefix = "rdma/"

// clusterRDMA returns the RDMA resource every GPU node of a cluster has to
// give, or "" when there is none: pods that ask for a resource only fit the
// nodes that serve it, so RDMA on some GPU nodes would keep services off the
// others. With several such resources it is the first by name.
// shortcut: a device plugin serving RDMA under another domain is not seen,
// and a Multus network is never attached; make it a cluster setting when a
// cluster needs either.
func clusterRDMA(ctx context.Context, cs *cluster.ClientSet) (string, error) {
	var nodes corev1.NodeList
	if err := cs.K8sClient.List(ctx, &nodes); err != nil {
		return "", err
	}
	var shared []string
	gpuNodes := 0
	for i := range nodes.Items {
		node := &nodes.Items[i]
		if !isGPUNode(node) {
			continue
		}
		gpuNodes++
		var served []string
		for name, quantity := range node.Status.Allocatable {
			if strings.HasPrefix(string(name), rdmaResourcePrefix) && quantity.Value() > 0 {
				served = append(served, string(name))
			}
		}
		if gpuNodes == 1 {
			shared = served
			continue
		}
		shared = slices.DeleteFunc(shared, func(name string) bool { return !slices.Contains(served, name) })
	}
	if len(shared) == 0 {
		return "", nil
	}
	return slices.Min(shared), nil
}

// useClusterRDMA gives a new request that spans nodes and names no RDMA the
// cluster's. A request does not choose its network: it runs over RDMA where
// the cluster has it and over the plain network elsewhere.
func useClusterRDMA(ctx context.Context, cs *cluster.ClientSet, body *serviceRequest) error {
	if body.Mode == modeSingle || body.RDMA != nil {
		return nil
	}
	name, err := clusterRDMA(ctx, cs)
	if err != nil || name == "" {
		return err
	}
	body.RDMA = &rdmaRequest{Mode: rdmaModeDevicePlugin, Resource: name, ResourceCount: 1}
	return nil
}
