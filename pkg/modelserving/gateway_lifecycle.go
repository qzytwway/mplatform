package modelserving

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/qzytwway/mplatform/pkg/helmutil"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/qzytwway/mplatform/pkg/utils"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A cluster's Gateway is a Helm release, a saved gateway and the plugins the
// platform configures it with. The saved gateway says whether the platform
// installed it, so the methods here write it after its release is in and
// delete it after its release is out. A saved gateway whose plugins or
// release then fail can be resynced or uninstalled, and a release whose
// gateway could not be saved is taken back out.

const gatewayNotInstalled = "the gateway is not installed by this platform"

// releaseRefusal makes the error a release helper returned with a response
// status a gatewayError of that kind. Other statuses are internal failures.
func releaseRefusal(status int, err error) error {
	switch status {
	case http.StatusBadRequest:
		return &gatewayError{invalidRequest, err.Error()}
	case http.StatusConflict:
		return &gatewayError{conflicting, err.Error()}
	}
	return err
}

// install installs the gateway's release, saves the gateway and configures
// its plugins.
func (g clusterGateway) install(ctx context.Context, operator uint, req *installGatewayRequest) error {
	gateway := model.ModelGateway{
		ClusterName: g.cs.Name,
		NodeHost:    strings.TrimSpace(req.NodeHost),
		NodePort:    req.NodePort,
		Hub:         strings.TrimSpace(req.Hub),
	}
	if gateway.NodePort == 0 {
		gateway.NodePort = defaultGatewayPort
	}
	if _, err := utils.NodeEndpoint(gateway.NodeHost, gateway.NodePort); err != nil {
		return &gatewayError{invalidRequest, err.Error()}
	}
	if helmutil.ValidateImageRegistry(gateway.Hub) != nil {
		return invalid("hub must be a registry host with an optional path, e.g. higress-registry.ap-southeast-7.cr.aliyuncs.com")
	}
	if _, err := loadGateway(g.cs.Name); err == nil {
		return &gatewayError{conflicting, "the gateway is already installed in this cluster"}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if err := generateMissingKeys(&gateway); err != nil {
		return err
	}
	if err := g.installRelease(ctx, operator, &gateway); err != nil {
		return err
	}
	if err := model.DB.Create(&gateway).Error; err != nil {
		return g.undoRelease(operator, err)
	}
	return g.configureNew(ctx, "installed")
}

// generateMissingKeys gives a gateway the quota administration key and the
// Redis password it does not have yet, in that order.
func generateMissingKeys(gateway *model.ModelGateway) error {
	for _, secret := range []*model.SecretString{&gateway.QuotaAdminKey, &gateway.RedisPassword} {
		if *secret != "" {
			continue
		}
		generated, err := newAPIKey()
		if err != nil {
			return err
		}
		*secret = model.SecretString(generated)
	}
	return nil
}

// undoRelease takes the release of a gateway that could not be saved back
// out and returns why it could not. A release without a saved gateway is one
// neither route gets past: install finds it installed, uninstall finds no
// gateway.
func (g clusterGateway) undoRelease(operator uint, saveErr error) error {
	if err := gatewayRelease.uninstall(g.cs, operator); err != nil {
		klog.Errorf("Failed to remove the release of the model gateway that could not be saved in cluster %s: %v", g.cs.Name, err)
		return fmt.Errorf("%w; its release %s in namespace %s could not be removed either, uninstall it with helm before installing the gateway again: %w",
			saveErr, gatewayReleaseName, gatewayNamespace, err)
	}
	return saveErr
}

func (g clusterGateway) installRelease(ctx context.Context, operator uint, gateway *model.ModelGateway) error {
	loaded, status, err := gatewayRelease.loadChart()
	if err != nil {
		return releaseRefusal(status, err)
	}
	values, err := gatewayReleaseValues(ctx, g.cs, gateway)
	if errors.Is(err, errNoDefaultStorageClass) {
		return &gatewayError{invalidRequest, err.Error()}
	} else if err != nil {
		return err
	}
	status, err = gatewayRelease.installChart(ctx, g.cs, operator, loaded, values)
	return releaseRefusal(status, err)
}

// configureNew syncs a gateway whose release was just installed or upgraded,
// which done names in the error of a sync that failed.
func (g clusterGateway) configureNew(ctx context.Context, done string) error {
	if err := syncNewGateway(ctx, g.cs); err != nil {
		klog.Errorf("Failed to configure the %s model gateway in cluster %s: %v", done, g.cs.Name, err)
		return &gatewayError{notSynced, "the gateway is " + done + ", but configuring its plugins failed; resync the gateway: " + err.Error()}
	}
	return nil
}

// upgrade brings an installed gateway to the values new gateways are
// installed with, keeping its address and hub.
func (g clusterGateway) upgrade(ctx context.Context, operator uint) error {
	gateway, err := loadGateway(g.cs.Name)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return invalid(gatewayNotInstalled)
	} else if err != nil {
		return err
	}
	loaded, err := helmutil.LoadLocalChart(gatewayChartName)
	if errors.Is(err, helmutil.ErrLocalChartNotFound) {
		return &gatewayError{invalidRequest, err.Error()}
	} else if err != nil {
		return err
	}
	// Saving the gateway below fills in its password, so note this first.
	hadRedisPassword := gateway.RedisPassword != ""
	upgraded := *gateway
	if err := generateMissingKeys(&upgraded); err != nil {
		return err
	}
	values, err := gatewayReleaseValues(ctx, g.cs, &upgraded)
	if errors.Is(err, errNoDefaultStorageClass) {
		return &gatewayError{invalidRequest, err.Error()}
	} else if err != nil {
		return err
	}
	cfg, err := newActionConfig(g.cs.K8sClient.Configuration, gatewayNamespace)
	if err != nil {
		return err
	}
	err = helmutil.UpgradePlatformRelease(ctx, cfg, g.cs.Name, operator, gatewayReleaseName, loaded, values, helmutil.UpgradeReleaseOptions{
		Namespace:   gatewayNamespace,
		Timeout:     addonActionTimeout,
		Description: "Upgraded by MPlatform model serving",
	})
	if err != nil {
		return err
	}
	// The key marks the gateway as holding quotas, so it is saved only now.
	keys := map[string]any{"quota_admin_key": upgraded.QuotaAdminKey, "redis_password": upgraded.RedisPassword}
	if err := model.DB.Model(gateway).Updates(keys).Error; err != nil {
		return err
	}
	if !hadRedisPassword {
		if err := g.restartRedis(ctx); err != nil {
			return err
		}
	}
	return g.configureNew(ctx, "upgraded")
}

// restartRedis has Redis read a password it was just given: it only reads
// one when it starts, and the chart does not restart it.
func (g clusterGateway) restartRedis(ctx context.Context) error {
	redis := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: redisService + "-0"}}
	return client.IgnoreNotFound(g.cs.K8sClient.Delete(ctx, redis))
}

// uninstall removes the gateway once it publishes nothing: its plugins, its
// release and then the saved gateway.
func (g clusterGateway) uninstall(ctx context.Context, operator uint) error {
	gateway, err := loadGateway(g.cs.Name)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &gatewayError{missing, gatewayNotInstalled}
	} else if err != nil {
		return err
	}
	published, err := listPublished(ctx, g.cs)
	if err != nil {
		return err
	}
	if len(published) > 0 {
		return &gatewayError{conflicting, "unpublish the inference services in this cluster first"}
	}
	// The plugins hold the callers' keys and are not part of the release.
	if err := deleteGatewayObjects(ctx, g.cs); err != nil {
		return err
	}
	released, err := gatewayRelease.installed(g.cs)
	if err != nil {
		return err
	}
	if released {
		if err := gatewayRelease.uninstall(g.cs, operator); err != nil {
			return err
		}
	}
	return model.DB.Delete(gateway).Error
}

// resync regenerates the gateway's configuration on demand, to recover from
// a sync that failed after a change was saved. Unlike sync it refuses a
// cluster without a gateway and answers with the failure as it is.
func (g clusterGateway) resync(ctx context.Context) error {
	if _, err := loadGateway(g.cs.Name); errors.Is(err, gorm.ErrRecordNotFound) {
		return invalid(gatewayNotInstalled)
	} else if err != nil {
		return err
	}
	if err := syncGateway(ctx, g.cs); err != nil {
		klog.Errorf("Failed to sync model gateway in cluster %s: %v", g.cs.Name, err)
		// Flattened: whatever kind of failure the sync wraps, a resync that
		// failed is an internal error.
		return errors.New(err.Error())
	}
	return nil
}
