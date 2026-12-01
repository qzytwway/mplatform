package helmutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/kube"
	kubefake "helm.sh/helm/v4/pkg/kube/fake"
	releasecommon "helm.sh/helm/v4/pkg/release/common"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"
)

// setupPlatformReleaseDB points model.DB at an in-memory database with the
// release history and a cluster "test" whose images come from a mirror. Tests
// using it must not run in parallel.
func setupPlatformReleaseDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Cluster{}, &model.ResourceHistory{}))
	require.NoError(t, db.Create(&model.Cluster{Name: "test", ImageRegistry: "harbor.example.com/mirror"}).Error)
	previous := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = previous })
}

// memoryActionConfig keeps the releases of namespace in memory and hands the
// cluster to kubeClient.
func memoryActionConfig(namespace string, kubeClient kube.Interface) *action.Configuration {
	releases := driver.NewMemory()
	releases.SetNamespace(namespace)
	return &action.Configuration{
		Releases:     storage.Init(releases),
		KubeClient:   kubeClient,
		Capabilities: common.DefaultCapabilities,
	}
}

func webChart() *chart.Chart {
	return &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "web", Version: "0.1.0"},
		Templates: []*common.File{{Name: "templates/deployment.yaml", Data: []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec:
  template:
    spec:
      containers:
        - name: web
          image: nginx:1.25
`)}},
	}
}

// recordedHistory lists the release history as "<operation> <release> <success> by <operator>".
func recordedHistory(t *testing.T) []string {
	t.Helper()
	var history []model.ResourceHistory
	require.NoError(t, model.DB.Order("id").Find(&history).Error)
	recorded := make([]string, 0, len(history))
	for _, entry := range history {
		recorded = append(recorded, fmt.Sprintf("%s %s %t by %d", entry.OperationType, entry.ResourceName, entry.Success, entry.OperatorID))
	}
	return recorded
}

func TestPlatformReleaseInstallThenUninstall(t *testing.T) {
	setupPlatformReleaseDB(t)
	cfg := memoryActionConfig("apps", &kubefake.PrintingKubeClient{Out: io.Discard})
	uninstallOpts := UninstallReleaseOptions{Timeout: time.Minute}

	require.NoError(t, ClaimReleaseName(cfg, "test", 7, "web", "apps", uninstallOpts))
	require.NoError(t, InstallPlatformRelease(context.Background(), cfg, "test", 7, webChart(), map[string]any{}, InstallReleaseOptions{
		ReleaseName:     "web",
		Namespace:       "apps",
		Timeout:         time.Minute,
		Description:     "Installed by test",
		CreateNamespace: true,
	}))

	rel, err := GetRelease(cfg, "web")
	require.NoError(t, err)
	assert.Equal(t, releasecommon.StatusDeployed, rel.Info.Status)
	assert.Equal(t, "Installed by test", rel.Info.Description)
	assert.Contains(t, rel.Manifest, "image: harbor.example.com/mirror/nginx:1.25")
	err = ClaimReleaseName(cfg, "test", 7, "web", "apps", uninstallOpts)
	require.ErrorIs(t, err, ErrReleaseAlreadyInstalled)
	assert.EqualError(t, err, "web is already installed")

	require.NoError(t, UninstallPlatformRelease(cfg, "test", 7, "web", "apps", uninstallOpts))
	exists, err := ReleaseExists(cfg, "web")
	require.NoError(t, err)
	assert.False(t, exists)
	assert.Equal(t, []string{"install web true by 7", "delete web true by 7"}, recordedHistory(t))
}

func TestInstallPlatformReleaseRemovesFailedRelease(t *testing.T) {
	setupPlatformReleaseDB(t)
	cfg := memoryActionConfig("apps", &kubefake.FailingKubeClient{
		PrintingKubeClient: kubefake.PrintingKubeClient{Out: io.Discard},
		CreateError:        errors.New("admission denied"),
	})
	// The fake client builds no resources from manifests, so only a hook,
	// which Helm creates unconditionally, fails after the release is stored.
	failing := webChart()
	failing.Templates = append(failing.Templates, &common.File{Name: "templates/migrate.yaml", Data: []byte(`apiVersion: batch/v1
kind: Job
metadata:
  name: migrate
  annotations:
    helm.sh/hook: pre-install
`)})

	err := InstallPlatformRelease(context.Background(), cfg, "test", 7, failing, map[string]any{}, InstallReleaseOptions{
		ReleaseName: "web",
		Namespace:   "apps",
		Timeout:     time.Minute,
	})

	require.ErrorContains(t, err, "failed pre-install")
	require.ErrorContains(t, err, "admission denied")
	exists, err := ReleaseExists(cfg, "web")
	require.NoError(t, err)
	assert.False(t, exists, "a failed release is removed so the install can be retried")
	assert.Equal(t, []string{"install web false by 7"}, recordedHistory(t))
}
