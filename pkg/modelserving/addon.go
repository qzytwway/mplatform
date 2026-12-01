package modelserving

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/helmutil"
	"github.com/qzytwway/mplatform/pkg/model"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage/driver"
)

// An add-on is software model serving installs into a cluster as a Helm
// release of a chart in the local chart directory. The functions here return
// errors unwrapped, with the status of the response, because their text is
// the response body.

// addonActionTimeout bounds every Helm action on an add-on.
const addonActionTimeout = 5 * time.Minute

// newActionConfig gives add-on code the Helm configuration of a namespace;
// tests keep the releases in memory instead.
var newActionConfig = helmutil.NewActionConfig

// addonRelease is the Helm release of an add-on.
type addonRelease struct{ chart, name, namespace string }

// find returns the release in whatever state, nil when there is none.
func (r addonRelease) find(cs *cluster.ClientSet) (*release.Release, error) {
	cfg, err := newActionConfig(cs.K8sClient.Configuration, r.namespace)
	if err != nil {
		return nil, err
	}
	rel, err := helmutil.GetRelease(cfg, r.name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil, nil
	}
	return rel, err
}

func (r addonRelease) installed(cs *cluster.ClientSet) (bool, error) {
	rel, err := r.find(cs)
	return rel != nil, err
}

// loadChart loads the newest version of the chart in the local chart
// directory: 400 when there is none.
func (r addonRelease) loadChart() (*chart.Chart, int, error) {
	loaded, err := helmutil.LoadLocalChart(r.chart)
	if errors.Is(err, helmutil.ErrLocalChartNotFound) {
		return nil, http.StatusBadRequest, err
	} else if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	return loaded, http.StatusOK, nil
}

// installChart installs loaded with values after removing a failed earlier
// attempt: 409 when the release is installed.
func (r addonRelease) installChart(ctx context.Context, cs *cluster.ClientSet, operatorID uint, loaded *chart.Chart, values map[string]any) (int, error) {
	cfg, err := newActionConfig(cs.K8sClient.Configuration, r.namespace)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	claimOpts := helmutil.UninstallReleaseOptions{Timeout: addonActionTimeout}
	if err := helmutil.ClaimReleaseName(cfg, cs.Name, operatorID, r.name, r.namespace, claimOpts); err != nil {
		return installErrorStatus(err), err
	}
	err = helmutil.InstallPlatformRelease(ctx, cfg, cs.Name, operatorID, loaded, values, helmutil.InstallReleaseOptions{
		ReleaseName:     r.name,
		Namespace:       r.namespace,
		Timeout:         addonActionTimeout,
		Description:     "Installed by MPlatform model serving",
		CreateNamespace: true,
	})
	if err != nil {
		return installErrorStatus(err), err
	}
	return http.StatusOK, nil
}

func installErrorStatus(err error) int {
	if errors.Is(err, helmutil.ErrReleaseAlreadyInstalled) {
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

func (r addonRelease) uninstall(cs *cluster.ClientSet, operatorID uint) error {
	cfg, err := newActionConfig(cs.K8sClient.Configuration, r.namespace)
	if err != nil {
		return err
	}
	opts := helmutil.UninstallReleaseOptions{Timeout: addonActionTimeout, Description: "Uninstalled by MPlatform model serving"}
	return helmutil.UninstallPlatformRelease(cfg, cs.Name, operatorID, r.name, r.namespace, opts)
}

// addon is an add-on whose release says whether it is installed, installed
// and uninstalled the same way by every route. The Gateway is not one: its
// row says whether it is installed.
type addon struct {
	release addonRelease
	// title names the add-on in responses: "<title> installed".
	title string
	// noun names it when it is not installed, title when empty.
	noun string
	// testedVersion is the chart version the platform is verified with.
	testedVersion string
	values        func(*chart.Chart) map[string]any
	// clusterValues, when set, gives the values to install with in a
	// cluster, where they depend on what the cluster already has.
	clusterValues func(context.Context, *cluster.ClientSet, *chart.Chart) (map[string]any, error)
	// admit, when set, refuses to install the loaded chart, with the status
	// of the response. Like inUse, it only reads the cluster, so a refusal
	// changes nothing.
	admit func(context.Context, *cluster.ClientSet, *chart.Chart) (int, error)
	// inUse names what still depends on the add-on, "" when nothing does.
	inUse func(context.Context, *cluster.ClientSet) (string, error)
}

// addonStatus says of an add-on in a cluster whether the platform installed
// it, and what an install would use.
type addonStatus struct {
	Installed bool `json:"installed"`
	// Version is the chart version of the installed release, which differs
	// from the local chart's when either was updated since the install.
	Version string      `json:"version,omitempty"`
	Chart   chartStatus `json:"chart"`
}

func (a addon) status(ctx context.Context, cs *cluster.ClientSet) (addonStatus, error) {
	status := addonStatus{}
	rel, err := a.release.find(cs)
	if err != nil {
		return status, err
	}
	if rel != nil {
		status.Installed = true
		if rel.Chart != nil && rel.Chart.Metadata != nil {
			status.Version = rel.Chart.Metadata.Version
		}
	}
	status.Chart, err = componentChartStatus(ctx, a.release.chart, a.release.name, a.release.namespace, a.testedVersion, cs.Version, a.values)
	return status, err
}

// with adds what else a response says of the add-on to its status.
func (s addonStatus) with(fields gin.H) gin.H {
	fields["installed"], fields["chart"] = s.Installed, s.Chart
	if s.Version != "" {
		fields["version"] = s.Version
	}
	return fields
}

func (a addon) install(ctx context.Context, cs *cluster.ClientSet, operatorID uint) (int, error) {
	loaded, status, err := a.release.loadChart()
	if err != nil {
		return status, err
	}
	if a.admit != nil {
		if status, err := a.admit(ctx, cs, loaded); err != nil {
			return status, err
		}
	}
	values := a.values(loaded)
	if a.clusterValues != nil {
		var err error
		if values, err = a.clusterValues(ctx, cs, loaded); err != nil {
			return http.StatusInternalServerError, err
		}
	}
	return a.release.installChart(ctx, cs, operatorID, loaded, values)
}

// uninstall answers 404 when the platform has not installed the add-on and
// 409 while something depends on it.
func (a addon) uninstall(ctx context.Context, cs *cluster.ClientSet, operatorID uint) (int, error) {
	installed, err := a.release.installed(cs)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if !installed {
		noun := a.noun
		if noun == "" {
			noun = a.title
		}
		return http.StatusNotFound, errors.New(noun + " is not installed by this platform")
	}
	reason, err := a.inUse(ctx, cs)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if reason != "" {
		return http.StatusConflict, errors.New(reason)
	}
	if err := a.release.uninstall(cs, operatorID); err != nil {
		return http.StatusInternalServerError, err
	}
	return http.StatusOK, nil
}

// install installs a in the request's cluster.
func (h *Handler) install(c *gin.Context, a addon) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	installAddon(c, cs, a)
}

// installAddon installs a in cs for the request's user and answers 201.
func installAddon(c *gin.Context, cs *cluster.ClientSet, a addon) {
	if status, err := a.install(c.Request.Context(), cs, c.MustGet("user").(model.User).ID); err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": a.title + " installed"})
}

// uninstall uninstalls a from the request's cluster for the request's user.
func (h *Handler) uninstall(c *gin.Context, a addon) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if status, err := a.uninstall(c.Request.Context(), cs, c.MustGet("user").(model.User).ID); err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": a.title + " uninstalled"})
}
