package modelserving

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
)

// Higress is installed without its console: chart higress-core, under the
// release name and namespace its documentation uses.
const (
	gatewayChartName   = "higress-core"
	gatewayReleaseName = "higress"
	gatewayNamespace   = "higress-system"
	defaultGatewayPort = 30080

	redisClaimName                = "redis-stack-server"
	defaultStorageClassAnnotation = "storageclass.kubernetes.io/is-default-class"

	gatewaySyncTimeout  = 30 * time.Second
	gatewaySyncInterval = 2 * time.Second

	podMonitorCRD = "podmonitors.monitoring.coreos.com"
)

var (
	gatewayRelease = addonRelease{gatewayChartName, gatewayReleaseName, gatewayNamespace}

	prometheusListGVK = schema.GroupVersionKind{Group: "monitoring.coreos.com", Version: "v1", Kind: "PrometheusList"}

	errNoDefaultStorageClass = errors.New("the cluster has no default StorageClass, which the gateway's Redis needs to keep quotas")
)

type installGatewayRequest struct {
	NodeHost string `json:"nodeHost"`
	NodePort int    `json:"nodePort"`
	Hub      string `json:"hub"`
}

// gatewayValues exposes the gateway's HTTP port on a fixed NodePort, adds the
// chart's Redis with a persistent volume for rate limits and quotas and, when
// hub is set, pulls the Higress images from it. metrics is nil in a cluster without PodMonitors.
func gatewayValues(gateway *model.ModelGateway, metrics map[string]any, storageClass string) map[string]any {
	global := map[string]any{
		"enableRedis": true,
		// The plugins reach Redis by its Service name, which the gateway
		// only resolves when it is given every Service of the cluster.
		"onlyPushRouteCluster": false,
		// Lets routes send to an InferencePool, which llm-d routing
		// publishes through. It changes nothing for the routes of a cluster
		// without the definitions, and needs no restart once they come.
		"enableInferenceExtension": true,
	}
	if gateway.Hub != "" {
		global["hub"] = gateway.Hub
	}
	proxy := map[string]any{
		"service": map[string]any{
			"type": "NodePort",
			"ports": []any{
				map[string]any{"name": "http2", "port": 80, "protocol": "TCP", "targetPort": 80, "nodePort": gateway.NodePort},
				map[string]any{"name": "https", "port": 443, "protocol": "TCP", "targetPort": 443},
			},
		},
	}
	if metrics != nil {
		proxy["metrics"] = metrics
	}
	// Quotas only live in Redis, so they have to survive a Redis restart.
	redis := map[string]any{
		"password":    string(gateway.RedisPassword),
		"persistence": map[string]any{"enabled": true, "storageClass": storageClass},
		"aof":         map[string]any{"enabled": true},
	}
	return map[string]any{"global": global, "gateway": proxy, "redis": map[string]any{"redis": redis}}
}

// gatewayReleaseValues returns the values of the gateway's release in its
// cluster, whose PodMonitors and StorageClasses they depend on. It fails with
// errNoDefaultStorageClass when Redis would have no StorageClass.
func gatewayReleaseValues(ctx context.Context, cs *cluster.ClientSet, gateway *model.ModelGateway) (map[string]any, error) {
	metrics, err := gatewayMetricsValues(ctx, cs)
	if err != nil {
		return nil, err
	}
	storageClass, err := redisStorageClass(ctx, cs)
	if err != nil {
		return nil, err
	}
	return gatewayValues(gateway, metrics, storageClass), nil
}

// redisStorageClass names the StorageClass of the Redis volume. Left to the
// chart, the claim is rendered with an empty class, which a later upgrade
// cannot apply to the bound claim.
func redisStorageClass(ctx context.Context, cs *cluster.ClientSet) (string, error) {
	var claim corev1.PersistentVolumeClaim
	err := cs.K8sClient.Get(ctx, types.NamespacedName{Namespace: gatewayNamespace, Name: redisClaimName}, &claim)
	if err == nil && claim.Spec.StorageClassName != nil {
		return *claim.Spec.StorageClassName, nil
	} else if err != nil && !apierrors.IsNotFound(err) {
		return "", err
	}
	var classes storagev1.StorageClassList
	if err := cs.K8sClient.List(ctx, &classes); err != nil {
		return "", err
	}
	for _, class := range classes.Items {
		if class.Annotations[defaultStorageClassAnnotation] == "true" {
			return class.Name, nil
		}
	}
	return "", errNoDefaultStorageClass
}

// gatewayMetricsValues has the chart create a PodMonitor for the gateway,
// labelled the way the cluster's Prometheus selects them. It returns nil when
// the cluster has no PodMonitor CRD, which the chart would fail on.
func gatewayMetricsValues(ctx context.Context, cs *cluster.ClientSet) (map[string]any, error) {
	installed, err := crdInstalled(ctx, cs, podMonitorCRD)
	if err != nil || !installed {
		return nil, err
	}
	metrics := map[string]any{"enabled": true}
	prometheuses := &unstructured.UnstructuredList{}
	prometheuses.SetGroupVersionKind(prometheusListGVK)
	if err := cs.K8sClient.List(ctx, prometheuses); err != nil {
		if apimeta.IsNoMatchError(err) {
			return metrics, nil
		}
		return nil, err
	}
	for _, prometheus := range prometheuses.Items {
		labels, _, _ := unstructured.NestedMap(prometheus.Object, "spec", "podMonitorSelector", "matchLabels")
		if len(labels) > 0 {
			metrics["podMonitorSelector"] = labels
			break
		}
	}
	return metrics, nil
}

func (h *Handler) InstallGateway(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var req installGatewayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := (clusterGateway{cs}).install(c.Request.Context(), c.MustGet("user").(model.User).ID, &req); err != nil {
		writeGatewayError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "gateway installed"})
}

// syncNewGateway retries the first sync, because the WasmPlugin CRD the
// chart has just installed may not be served yet.
func syncNewGateway(ctx context.Context, cs *cluster.ClientSet) error {
	var syncErr error
	err := wait.PollUntilContextTimeout(ctx, gatewaySyncInterval, gatewaySyncTimeout, true, func(ctx context.Context) (bool, error) {
		syncErr = syncGateway(ctx, cs)
		return syncErr == nil, nil
	})
	if syncErr != nil {
		return syncErr
	}
	return err
}

func (h *Handler) UninstallGateway(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := (clusterGateway{cs}).uninstall(c.Request.Context(), c.MustGet("user").(model.User).ID); err != nil {
		writeGatewayError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "gateway uninstalled"})
}
