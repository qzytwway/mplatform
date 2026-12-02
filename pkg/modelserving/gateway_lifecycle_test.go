package modelserving

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/helmutil"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	kubefake "helm.sh/helm/v4/pkg/kube/fake"
	releasecommon "helm.sh/helm/v4/pkg/release/common"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// These tests install, upgrade and remove a cluster's Gateway through
// clusterGateway and read what is left of its three parts: the Helm release,
// the saved gateway and the plugins in the cluster.

// setupGatewayLifecycle is a cluster the gateway can be installed in: its
// chart is in the local chart directory, releases are kept in memory and
// Redis has a volume of StorageClass "standard" to name.
func setupGatewayLifecycle(t *testing.T, funcs interceptor.Funcs, objects ...client.Object) *cluster.ClientSet {
	t.Helper()
	setupAddonDB(t, addonChart(gatewayChartName, addonChartVersion, ""))
	// A sync configures the plugins for the callers.
	require.NoError(t, model.DB.AutoMigrate(&model.ModelCaller{}))
	useMemoryHelm(t)
	return newFakeClientSet(t, funcs, append(objects, &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: redisClaimName},
		Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: new("standard")},
	})...)
}

func savedGateways(t *testing.T) int64 {
	t.Helper()
	var rows int64
	require.NoError(t, model.DB.Model(&model.ModelGateway{}).Count(&rows).Error)
	return rows
}

func keyAuthApplied(t *testing.T, cs *cluster.ClientSet) bool {
	t.Helper()
	_, applied := pluginConfig(t, cs, "key-auth")
	return applied
}

func TestInstallGateway(t *testing.T) {
	cs := setupGatewayLifecycle(t, interceptor.Funcs{})

	err := clusterGateway{cs}.install(context.Background(), addonOperator, &installGatewayRequest{NodeHost: " 10.0.0.1 ", Hub: " registry.example.com/higress "})

	require.NoError(t, err)
	gateway, err := loadGateway("test")
	require.NoError(t, err)
	assert.Equal(t, "10.0.0.1", gateway.NodeHost)
	assert.Equal(t, 30080, gateway.NodePort)
	assert.Equal(t, "registry.example.com/higress", gateway.Hub)
	assert.NotEmpty(t, gateway.QuotaAdminKey)
	assert.NotEmpty(t, gateway.RedisPassword)
	assert.NotEqual(t, gateway.QuotaAdminKey, gateway.RedisPassword)
	rel := helmRelease(t, gatewayNamespace, gatewayReleaseName)
	require.NotNil(t, rel)
	assert.Equal(t, releasecommon.StatusDeployed, rel.Info.Status)
	assert.Equal(t, string(gateway.RedisPassword), redisPasswordValue(t), "Redis gets the password saved for the plugins")
	assert.True(t, keyAuthApplied(t, cs), "the plugins are configured")
	assert.Equal(t, []string{"install higress by 7"}, releaseHistory(t))
}

func TestInstallGatewayRefuses(t *testing.T) {
	tests := []struct {
		name      string
		req       installGatewayRequest
		saved     bool
		status    int
		wantError string
	}{
		{name: "an address that is none", req: installGatewayRequest{NodeHost: "not a host"}, status: http.StatusBadRequest, wantError: "node address must be an IP address or host name"},
		{name: "a port nodes do not serve", req: installGatewayRequest{NodeHost: "10.0.0.1", NodePort: 80}, status: http.StatusBadRequest, wantError: "node port must be between"},
		{name: "a hub that is no registry", req: installGatewayRequest{NodeHost: "10.0.0.1", Hub: "not a registry"}, status: http.StatusBadRequest, wantError: "hub must be a registry host"},
		{name: "a second gateway", req: installGatewayRequest{NodeHost: "10.0.0.1"}, saved: true, status: http.StatusConflict, wantError: "the gateway is already installed in this cluster"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs := setupGatewayLifecycle(t, interceptor.Funcs{})
			if tt.saved {
				require.NoError(t, model.DB.Create(&model.ModelGateway{ClusterName: "test", NodeHost: "10.0.0.2", NodePort: defaultGatewayPort}).Error)
			}

			err := clusterGateway{cs}.install(context.Background(), addonOperator, &tt.req)

			require.ErrorContains(t, err, tt.wantError)
			assert.Equal(t, tt.status, gatewayStatus(err))
			assert.Nil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName), "a refused install releases nothing")
		})
	}
}

// The release is in, the plugins are not: the gateway stays saved, so a
// resync can finish it and an uninstall can remove it.
func TestInstallGatewayKeepsAGatewayItCouldNotConfigure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs := setupGatewayLifecycle(t, interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if obj.GetObjectKind().GroupVersionKind().Kind == "WasmPlugin" {
			// The first sync is retried until the request ends.
			cancel()
			return errors.New("plugins are down")
		}
		return c.Create(ctx, obj, opts...)
	}})

	err := clusterGateway{cs}.install(ctx, addonOperator, &installGatewayRequest{NodeHost: "10.0.0.1"})

	require.ErrorContains(t, err, "the gateway is installed, but configuring its plugins failed; resync the gateway: ")
	require.ErrorContains(t, err, "plugins are down")
	assert.Equal(t, http.StatusInternalServerError, gatewayStatus(err))
	assert.EqualValues(t, 1, savedGateways(t))
	assert.NotNil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName))
}

// A gateway that could not be saved takes its release back out, so the
// install can be tried again: a release without a saved gateway is one
// neither route gets past.
func TestInstallGatewayThatCannotBeSavedRemovesItsRelease(t *testing.T) {
	cs := setupGatewayLifecycle(t, interceptor.Funcs{})
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("gateways_down", func(db *gorm.DB) {
		if db.Statement.Schema != nil && db.Statement.Schema.Name == "ModelGateway" {
			_ = db.AddError(errors.New("database is down"))
		}
	}))
	gateway := clusterGateway{cs}
	ctx := context.Background()

	err := gateway.install(ctx, addonOperator, &installGatewayRequest{NodeHost: "10.0.0.1"})

	require.EqualError(t, err, "database is down")
	assert.Equal(t, http.StatusInternalServerError, gatewayStatus(err))
	assert.Zero(t, savedGateways(t))
	assert.Nil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName))
	assert.Equal(t, []string{"install higress by 7", "delete higress by 7"}, releaseHistory(t))

	require.NoError(t, model.DB.Callback().Create().Remove("gateways_down"))
	require.NoError(t, gateway.install(ctx, addonOperator, &installGatewayRequest{NodeHost: "10.0.0.1"}))
	assert.EqualValues(t, 1, savedGateways(t))
}

// When the release cannot be taken back out either, the error says what is
// left and how to remove it.
func TestInstallGatewayThatCannotBeSavedNorRemoved(t *testing.T) {
	cs := setupGatewayLifecycle(t, interceptor.Funcs{})
	cfg, err := newActionConfig(nil, gatewayNamespace)
	require.NoError(t, err)
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("gateways_down", func(db *gorm.DB) {
		if db.Statement.Schema != nil && db.Statement.Schema.Name == "ModelGateway" {
			// The cluster goes away between the install and its undoing.
			cfg.KubeClient = &kubefake.FailingKubeClient{
				PrintingKubeClient: kubefake.PrintingKubeClient{Out: io.Discard},
				ConnectionError:    errors.New("cluster is unreachable"),
			}
			_ = db.AddError(errors.New("database is down"))
		}
	}))

	err = clusterGateway{cs}.install(context.Background(), addonOperator, &installGatewayRequest{NodeHost: "10.0.0.1"})

	require.ErrorContains(t, err, "database is down")
	require.ErrorContains(t, err, "its release higress in namespace higress-system could not be removed either")
	require.ErrorContains(t, err, "cluster is unreachable")
	assert.Equal(t, http.StatusInternalServerError, gatewayStatus(err))
	assert.Zero(t, savedGateways(t))
	// The release is still there, as the error says.
	cfg.KubeClient = &kubefake.PrintingKubeClient{Out: io.Discard}
	assert.NotNil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName))
}

func TestUninstallGateway(t *testing.T) {
	ctx := context.Background()
	t.Run("removes the plugins, the release and the gateway", func(t *testing.T) {
		cs := setupGatewayLifecycle(t, interceptor.Funcs{})
		gateway := clusterGateway{cs}
		require.NoError(t, gateway.install(ctx, addonOperator, &installGatewayRequest{NodeHost: "10.0.0.1"}))

		require.NoError(t, gateway.uninstall(ctx, addonOperator))

		assert.False(t, keyAuthApplied(t, cs))
		assert.Nil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName))
		assert.Zero(t, savedGateways(t))
	})
	t.Run("refuses while a service is published, before it removes anything", func(t *testing.T) {
		req := parseTestRequest(t, pdBody())
		published, _ := scaledPDService(t, &req)
		cs := setupGatewayLifecycle(t, interceptor.Funcs{}, published, crdObject(disaggregatedSetCRD))
		gateway := clusterGateway{cs}
		require.NoError(t, gateway.install(ctx, addonOperator, &installGatewayRequest{NodeHost: "10.0.0.1"}))

		err := gateway.uninstall(ctx, addonOperator)

		require.ErrorContains(t, err, "unpublish the inference services in this cluster first")
		assert.Equal(t, http.StatusConflict, gatewayStatus(err))
		assert.True(t, keyAuthApplied(t, cs))
		assert.NotNil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName))
		assert.EqualValues(t, 1, savedGateways(t))
	})
	t.Run("keeps the gateway when its release cannot be removed, to try again", func(t *testing.T) {
		cs := setupGatewayLifecycle(t, interceptor.Funcs{})
		gateway := clusterGateway{cs}
		require.NoError(t, gateway.install(ctx, addonOperator, &installGatewayRequest{NodeHost: "10.0.0.1"}))
		cfg, err := newActionConfig(nil, gatewayNamespace)
		require.NoError(t, err)
		cfg.KubeClient = &kubefake.FailingKubeClient{
			PrintingKubeClient: kubefake.PrintingKubeClient{Out: io.Discard},
			ConnectionError:    errors.New("cluster is unreachable"),
		}

		err = gateway.uninstall(ctx, addonOperator)

		require.ErrorContains(t, err, "cluster is unreachable")
		assert.Equal(t, http.StatusInternalServerError, gatewayStatus(err))
		assert.EqualValues(t, 1, savedGateways(t))
	})
	t.Run("removes a gateway whose release is already gone", func(t *testing.T) {
		cs := setupGatewayLifecycle(t, interceptor.Funcs{})
		require.NoError(t, model.DB.Create(&model.ModelGateway{ClusterName: "test", NodeHost: "10.0.0.1", NodePort: defaultGatewayPort}).Error)

		require.NoError(t, clusterGateway{cs}.uninstall(ctx, addonOperator))

		assert.Zero(t, savedGateways(t))
		assert.Empty(t, releaseHistory(t), "there was no release to remove")
	})
	t.Run("keeps the gateway and its release when its plugins cannot be removed", func(t *testing.T) {
		stuck := false
		cs := setupGatewayLifecycle(t, interceptor.Funcs{Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			if stuck && obj.GetObjectKind().GroupVersionKind().Kind == "WasmPlugin" {
				return errors.New("plugins are stuck")
			}
			return c.Delete(ctx, obj, opts...)
		}})
		gateway := clusterGateway{cs}
		require.NoError(t, gateway.install(ctx, addonOperator, &installGatewayRequest{NodeHost: "10.0.0.1"}))
		stuck = true

		err := gateway.uninstall(ctx, addonOperator)

		require.ErrorContains(t, err, "plugins are stuck")
		assert.Equal(t, http.StatusInternalServerError, gatewayStatus(err))
		assert.NotNil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName))
		assert.EqualValues(t, 1, savedGateways(t))
	})
	t.Run("answers that there is none", func(t *testing.T) {
		cs := setupGatewayLifecycle(t, interceptor.Funcs{})

		err := clusterGateway{cs}.uninstall(ctx, addonOperator)

		require.EqualError(t, err, "the gateway is not installed by this platform")
		assert.Equal(t, http.StatusNotFound, gatewayStatus(err))
	})
}

// The routes answer what clusterGateway did: 201 for a new gateway, and a
// resync that refuses a cluster without one.
func TestGatewayLifecycleRoutes(t *testing.T) {
	cs := setupGatewayLifecycle(t, interceptor.Funcs{})
	const route = "/clusters/:cluster/gateway"

	code, body := callAddon(t, cs, http.MethodPost, route+"/sync", "", (*Handler).SyncGateway)
	assertResponse(t, http.StatusBadRequest, `{"error":"the gateway is not installed by this platform"}`, code, body)

	code, body = callAddon(t, cs, http.MethodPost, route, `{"nodeHost":"10.0.0.1"}`, (*Handler).InstallGateway)
	assertResponse(t, http.StatusCreated, `{"message":"gateway installed"}`, code, body)

	code, body = callAddon(t, cs, http.MethodPost, route+"/sync", "", (*Handler).SyncGateway)
	assertResponse(t, http.StatusOK, `{"message":"gateway synced"}`, code, body)
}

// An upgrade whose plugins could not be configured says it is upgraded: its
// release and keys are in, and a resync finishes it.
func TestUpgradeGatewayItCouldNotConfigure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs := setupGatewayLifecycle(t, interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if obj.GetObjectKind().GroupVersionKind().Kind == "WasmPlugin" {
			// The first sync is retried until the request ends.
			cancel()
			return errors.New("plugins are down")
		}
		return c.Create(ctx, obj, opts...)
	}})
	require.NoError(t, model.DB.Create(&model.ModelGateway{ClusterName: "test", NodeHost: "10.0.0.1", NodePort: defaultGatewayPort}).Error)
	cfg, err := newActionConfig(nil, gatewayNamespace)
	require.NoError(t, err)
	require.NoError(t, helmutil.InstallPlatformRelease(ctx, cfg, "test", 1, addonChart(gatewayChartName, addonChartVersion, ""), nil,
		helmutil.InstallReleaseOptions{ReleaseName: gatewayReleaseName, Namespace: gatewayNamespace}))

	err = clusterGateway{cs}.upgrade(ctx, addonOperator)

	require.ErrorContains(t, err, "the gateway is upgraded, but configuring its plugins failed; resync the gateway: ")
	assert.Equal(t, http.StatusInternalServerError, gatewayStatus(err))
	gateway, err := loadGateway("test")
	require.NoError(t, err)
	assert.NotEmpty(t, gateway.QuotaAdminKey)
}

// A database that cannot be read is not a cluster without a gateway: nothing
// is installed or configured on the strength of it.
func TestGatewayThatCannotBeRead(t *testing.T) {
	cs := setupGatewayLifecycle(t, interceptor.Funcs{})
	require.NoError(t, model.DB.Migrator().DropTable(&model.ModelGateway{}))
	gateway := clusterGateway{cs}
	ctx := context.Background()

	for name, err := range map[string]error{
		"install":   gateway.install(ctx, addonOperator, &installGatewayRequest{NodeHost: "10.0.0.1"}),
		"upgrade":   gateway.upgrade(ctx, addonOperator),
		"uninstall": gateway.uninstall(ctx, addonOperator),
		"resync":    gateway.resync(ctx),
	} {
		require.Error(t, err, name)
		assert.Equal(t, http.StatusInternalServerError, gatewayStatus(err), name)
	}
	assert.Nil(t, helmRelease(t, gatewayNamespace, gatewayReleaseName))
	assert.Empty(t, releaseHistory(t), "nothing was released, not even to be taken back out")
	assert.False(t, keyAuthApplied(t, cs))
}

func TestUpgradeGatewayWithoutItsChart(t *testing.T) {
	setupAddonDB(t)
	useMemoryHelm(t)
	require.NoError(t, model.DB.Create(&model.ModelGateway{ClusterName: "test", NodeHost: "10.0.0.1", NodePort: defaultGatewayPort}).Error)

	err := clusterGateway{fakeClientSet(t)}.upgrade(context.Background(), addonOperator)

	require.EqualError(t, err, "higress-core: chart is not in the local chart directory")
	assert.Equal(t, http.StatusBadRequest, gatewayStatus(err))
}

func TestUpgradeGatewayThatIsNotInstalled(t *testing.T) {
	cs := setupGatewayLifecycle(t, interceptor.Funcs{})

	err := clusterGateway{cs}.upgrade(context.Background(), addonOperator)

	require.EqualError(t, err, "the gateway is not installed by this platform")
	assert.Equal(t, http.StatusBadRequest, gatewayStatus(err))
}

func TestResyncGateway(t *testing.T) {
	ctx := context.Background()
	t.Run("configures the plugins again", func(t *testing.T) {
		cs := setupGatewayLifecycle(t, interceptor.Funcs{})
		require.NoError(t, model.DB.Create(&model.ModelGateway{ClusterName: "test", NodeHost: "10.0.0.1", NodePort: defaultGatewayPort}).Error)

		require.NoError(t, clusterGateway{cs}.resync(ctx))

		assert.True(t, keyAuthApplied(t, cs))
	})
	t.Run("refuses without a gateway", func(t *testing.T) {
		cs := setupGatewayLifecycle(t, interceptor.Funcs{})

		err := clusterGateway{cs}.resync(ctx)

		require.EqualError(t, err, "the gateway is not installed by this platform")
		assert.Equal(t, http.StatusBadRequest, gatewayStatus(err))
		assert.False(t, keyAuthApplied(t, cs))
	})
	t.Run("answers with what failed", func(t *testing.T) {
		cs := setupGatewayLifecycle(t, failingPlugins())
		require.NoError(t, model.DB.Create(&model.ModelGateway{ClusterName: "test", NodeHost: "10.0.0.1", NodePort: defaultGatewayPort}).Error)

		err := clusterGateway{cs}.resync(ctx)

		require.ErrorContains(t, err, "plugins are down")
		assert.Equal(t, http.StatusInternalServerError, gatewayStatus(err))
	})
}
