package modelserving

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/helmutil"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	chartcommon "helm.sh/helm/v4/pkg/chart/common"
	kubefake "helm.sh/helm/v4/pkg/kube/fake"
	releasecommon "helm.sh/helm/v4/pkg/release/common"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const gatewayUpgradeRoute = "/clusters/:cluster/gateway/upgrade"

var redisPodKey = client.ObjectKey{Namespace: gatewayNamespace, Name: redisService + "-0"}

// setupGatewayUpgrade saves the cluster's gateway with the given keys and
// installs its release, as operator 1, without the values gateways are
// installed with now. Its Redis runs on a volume of StorageClass "standard".
func setupGatewayUpgrade(t *testing.T, quotaAdminKey, redisPassword model.SecretString) *cluster.ClientSet {
	t.Helper()
	gatewayChart := addonChart(gatewayChartName, addonChartVersion, "")
	setupAddonDB(t, gatewayChart)
	// The sync after an upgrade configures the plugins for the callers.
	require.NoError(t, model.DB.AutoMigrate(&model.ModelCaller{}))
	require.NoError(t, model.DB.Create(&model.ModelGateway{
		ClusterName:   "test",
		NodeHost:      "10.0.0.1",
		NodePort:      defaultGatewayPort,
		QuotaAdminKey: quotaAdminKey,
		RedisPassword: redisPassword,
	}).Error)
	useMemoryHelm(t)
	cfg, err := newActionConfig(nil, gatewayNamespace)
	require.NoError(t, err)
	require.NoError(t, helmutil.InstallPlatformRelease(context.Background(), cfg, "test", 1, gatewayChart, nil,
		helmutil.InstallReleaseOptions{ReleaseName: gatewayReleaseName, Namespace: gatewayNamespace}))
	return fakeClientSet(t,
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: redisClaimName},
			Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: new("standard")},
		},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: redisPodKey.Namespace, Name: redisPodKey.Name}},
	)
}

// redisPasswordValue is the password the gateway release gives Redis.
func redisPasswordValue(t *testing.T) any {
	t.Helper()
	rel := helmRelease(t, gatewayNamespace, gatewayReleaseName)
	require.NotNil(t, rel)
	password, err := chartcommon.Values(rel.Config).PathValue("redis.redis.password")
	require.NoError(t, err)
	return password
}

func TestUpgradeGatewayGeneratesMissingKeys(t *testing.T) {
	cs := setupGatewayUpgrade(t, "", "")
	ctx := context.Background()

	code, body := callAddon(t, cs, http.MethodPost, gatewayUpgradeRoute, "", (*Handler).UpgradeGateway)

	assertResponse(t, http.StatusOK, `{"message":"gateway upgraded"}`, code, body)
	gateway, err := loadGateway("test")
	require.NoError(t, err)
	assert.NotEmpty(t, gateway.QuotaAdminKey)
	assert.NotEmpty(t, gateway.RedisPassword)
	rel := helmRelease(t, gatewayNamespace, gatewayReleaseName)
	require.NotNil(t, rel)
	assert.Equal(t, 2, rel.Version)
	assert.Equal(t, releasecommon.StatusDeployed, rel.Info.Status)
	assert.Equal(t, "Upgraded by MPlatform model serving", rel.Info.Description)
	assert.Equal(t, string(gateway.RedisPassword), redisPasswordValue(t), "Redis gets the password saved for the plugins")
	global, _ := helmRelease(t, gatewayNamespace, gatewayReleaseName).Config["global"].(map[string]any)
	assert.Equal(t, true, global["enableInferenceExtension"], "routes may send to an InferencePool")
	assert.True(t, apierrors.IsNotFound(cs.K8sClient.Get(ctx, redisPodKey, &corev1.Pod{})), "Redis restarts to read its new password")
	quotaRoute := client.ObjectKeyFromObject(buildQuotaAdminIngress())
	assert.NoError(t, cs.K8sClient.Get(ctx, quotaRoute, &networkingv1.Ingress{}), "the plugins are synced with the new quota key")
	assert.Equal(t, []string{"install higress by 1", "upgrade higress by 7"}, releaseHistory(t))

	code, body = callAddon(t, cs, http.MethodGet, "/clusters/:cluster/gateway", "", (*Handler).GetGateway)
	require.Equal(t, http.StatusOK, code, body)
	var status struct {
		UpgradeRequired bool `json:"upgradeRequired"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &status))
	assert.False(t, status.UpgradeRequired)
}

func TestUpgradeGatewayKeepsItsKeys(t *testing.T) {
	cs := setupGatewayUpgrade(t, "admin-key", "redis-password")

	code, body := callAddon(t, cs, http.MethodPost, gatewayUpgradeRoute, "", (*Handler).UpgradeGateway)

	assertResponse(t, http.StatusOK, `{"message":"gateway upgraded"}`, code, body)
	gateway, err := loadGateway("test")
	require.NoError(t, err)
	assert.Equal(t, model.SecretString("admin-key"), gateway.QuotaAdminKey)
	assert.Equal(t, model.SecretString("redis-password"), gateway.RedisPassword)
	assert.Equal(t, "redis-password", redisPasswordValue(t))
	assert.NoError(t, cs.K8sClient.Get(context.Background(), redisPodKey, &corev1.Pod{}), "Redis already runs with its password")
}

// The saved keys mark the gateway as having Redis with that password, so a
// failed upgrade saves none and leaves Redis running.
func TestFailedGatewayUpgradeSavesNoKeys(t *testing.T) {
	cs := setupGatewayUpgrade(t, "", "")
	cfg, err := newActionConfig(nil, gatewayNamespace)
	require.NoError(t, err)
	cfg.KubeClient = &kubefake.FailingKubeClient{
		PrintingKubeClient: kubefake.PrintingKubeClient{Out: io.Discard},
		UpdateError:        errors.New("admission denied"),
	}

	code, body := callAddon(t, cs, http.MethodPost, gatewayUpgradeRoute, "", (*Handler).UpgradeGateway)

	assert.Equal(t, http.StatusInternalServerError, code)
	assert.Contains(t, body, "admission denied")
	gateway, err := loadGateway("test")
	require.NoError(t, err)
	assert.Empty(t, gateway.QuotaAdminKey)
	assert.Empty(t, gateway.RedisPassword)
	assert.NoError(t, cs.K8sClient.Get(context.Background(), redisPodKey, &corev1.Pod{}))
}

// Redis keeps the quotas on a volume, which needs a StorageClass to name.
func TestGatewayNeedsADefaultStorageClass(t *testing.T) {
	const message = `{"error":"the cluster has no default StorageClass, which the gateway's Redis needs to keep quotas"}`
	t.Run("to be installed", func(t *testing.T) {
		setupAddonDB(t, addonChart(gatewayChartName, addonChartVersion, ""))
		useMemoryHelm(t)

		code, body := callAddon(t, fakeClientSet(t), http.MethodPost, "/clusters/:cluster/gateway", `{"nodeHost":"10.0.0.1"}`, (*Handler).InstallGateway)

		assertResponse(t, http.StatusBadRequest, message, code, body)
		assert.Nil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName))
		var rows int64
		require.NoError(t, model.DB.Model(&model.ModelGateway{}).Count(&rows).Error)
		assert.Zero(t, rows)
	})
	t.Run("to be upgraded before it has a Redis volume", func(t *testing.T) {
		cs := setupGatewayUpgrade(t, "", "")
		claim := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: redisClaimName}}
		require.NoError(t, cs.K8sClient.Delete(context.Background(), claim))

		code, body := callAddon(t, cs, http.MethodPost, gatewayUpgradeRoute, "", (*Handler).UpgradeGateway)

		assertResponse(t, http.StatusBadRequest, message, code, body)
		var gateway model.ModelGateway
		require.NoError(t, model.DB.Where("cluster_name = ?", "test").First(&gateway).Error)
		assert.Empty(t, gateway.QuotaAdminKey)
	})
}
