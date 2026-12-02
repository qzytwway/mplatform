package modelserving

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	"gorm.io/gorm"
	releasecommon "helm.sh/helm/v4/pkg/release/common"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/klog/v2"
)

// clusterGateway installs, upgrades and removes a cluster's Gateway (see
// gateway_lifecycle.go) and changes who may call what through it: its Callers,
// their quotas and the Inference Services it publishes. A change touches the
// database, the cluster and the gateway's quota store, which share no
// transaction, so each method keeps the order that fails safe:
//
//   - a Caller gets its quota before it is saved as quota-limited;
//   - a change is saved before the gateway is synced with it, and a failed
//     sync is reported as errors of kind notSynced, which a resync recovers;
//   - a route is taken down before its service stops being marked published.
type clusterGateway struct {
	cs *cluster.ClientSet
}

type gatewayErrorKind int

const (
	// invalidRequest: the request breaks a rule, nothing was changed.
	invalidRequest gatewayErrorKind = iota
	// conflicting: what is there is in the way, such as a taken name or
	// Model, a gateway already installed or one that still publishes;
	// nothing was changed.
	conflicting
	// quotaAdminFailed: the gateway's quota administration failed.
	quotaAdminFailed
	// notSynced: the change was saved, the gateway does not apply it yet.
	notSynced
	// missing: there is nothing to remove, nothing was changed. Only an
	// uninstall answers so; the other routes refuse a cluster without a
	// gateway as invalidRequest, as they always have.
	missing
)

// gatewayError is a failure the handlers answer with the status of its kind.
// Every other error of a gateway method is internal, apart from
// errQuotaUnavailable and errIngressNameTaken.
type gatewayError struct {
	kind    gatewayErrorKind
	message string
}

func (e *gatewayError) Error() string { return e.message }

func invalid(format string, args ...any) error {
	return &gatewayError{invalidRequest, fmt.Sprintf(format, args...)}
}

// sync applies what was saved to the cluster's gateway, when the platform
// installed one.
func (g clusterGateway) sync(ctx context.Context) error {
	if err := syncInstalledGateway(ctx, g.cs); err != nil {
		klog.Errorf("Failed to sync model gateway in cluster %s: %v", g.cs.Name, err)
		return &gatewayError{notSynced, "the change was saved, but syncing it to the gateway failed; resync the gateway: " + err.Error()}
	}
	return nil
}

// limitsAdmin returns the gateway's quota administration for a request that
// limits a caller, and nil for one that does not. It fails with
// errQuotaUnavailable when the gateway cannot enforce the limits.
func (g clusterGateway) limitsAdmin(req *callerRequest) (*quotaAdmin, error) {
	if req.TokensPerMinute == 0 && !req.QuotaLimited {
		return nil, nil
	}
	return newQuotaAdmin(g.cs)
}

// startQuota gives a caller its first quota before it is saved as
// quota-limited, so the gateway never sees it limited but without a quota of
// its own.
func startQuota(ctx context.Context, admin *quotaAdmin, caller string, tokens int64) error {
	if err := admin.set(ctx, caller, tokens); err != nil {
		return &gatewayError{quotaAdminFailed, "nothing was saved, because setting the caller's quota failed: " + err.Error()}
	}
	return nil
}

// createCaller saves a new Caller and returns it with its API key.
func (g clusterGateway) createCaller(ctx context.Context, req *callerRequest) (*model.ModelCaller, string, error) {
	name := strings.TrimSpace(req.Name)
	if len(validation.IsDNS1123Label(name)) > 0 {
		return nil, "", invalid("name must be lowercase letters, digits or '-', and at most 63 characters")
	}
	models, err := parseCallerModels(req.Models)
	if err == nil {
		err = validateCallerLimits(req)
	}
	if err != nil {
		return nil, "", err
	}
	admin, err := g.limitsAdmin(req)
	if err != nil {
		return nil, "", err
	}
	var count int64
	if err := model.DB.Model(&model.ModelCaller{}).Where("cluster_name = ? AND name = ?", g.cs.Name, name).Count(&count).Error; err != nil {
		return nil, "", err
	}
	if count > 0 {
		return nil, "", &gatewayError{conflicting, fmt.Sprintf("caller %s already exists", name)}
	}
	key, err := newAPIKey()
	if err != nil {
		return nil, "", err
	}
	caller := model.ModelCaller{
		ClusterName: g.cs.Name,
		Name:        name,
		Description: strings.TrimSpace(req.Description),
		Enabled:     true,
		APIKey:      model.SecretString(key),
		AllowAll:    req.AllowAll,
		Models:      models,

		TokensPerMinute: req.TokensPerMinute,
		QuotaLimited:    req.QuotaLimited,
	}
	if caller.QuotaLimited {
		if err := startQuota(ctx, admin, caller.Name, req.Quota); err != nil {
			return nil, "", err
		}
	}
	if err := model.DB.Create(&caller).Error; err != nil {
		return nil, "", err
	}
	if err := g.sync(ctx); err != nil {
		return nil, "", err
	}
	return &caller, key, nil
}

// updateCaller saves the changed settings of a Caller and returns it.
func (g clusterGateway) updateCaller(ctx context.Context, caller *model.ModelCaller, req *callerRequest) (*model.ModelCaller, error) {
	if req.Enabled == nil {
		return nil, invalid("enabled is required")
	}
	models, err := parseCallerModels(req.Models)
	if err == nil {
		err = validateCallerLimits(req)
	}
	if err == nil && req.Quota != 0 {
		err = invalid("quota can only be set when creating a caller; adjust the quota instead")
	}
	if err != nil {
		return nil, err
	}
	admin, err := g.limitsAdmin(req)
	if err != nil {
		return nil, err
	}
	// A caller that becomes quota-limited starts without quota, whatever it
	// held before.
	if req.QuotaLimited && !caller.QuotaLimited {
		if err := startQuota(ctx, admin, caller.Name, 0); err != nil {
			return nil, err
		}
	}
	updated := *caller
	updated.Description = strings.TrimSpace(req.Description)
	updated.Enabled = *req.Enabled
	updated.AllowAll = req.AllowAll
	updated.Models = models
	updated.TokensPerMinute = req.TokensPerMinute
	updated.QuotaLimited = req.QuotaLimited
	if err := model.DB.Save(&updated).Error; err != nil {
		if req.QuotaLimited && !caller.QuotaLimited {
			// The caller stays unlimited, so it gets back the quota that
			// exempts it while quotas are enforced.
			if restoreErr := admin.set(context.WithoutCancel(ctx), caller.Name, unlimitedQuota); restoreErr != nil {
				klog.Errorf("Failed to restore the quota exemption of caller %s in cluster %s, resync the gateway: %v", caller.Name, g.cs.Name, restoreErr)
			}
		}
		return nil, err
	}
	return &updated, g.sync(ctx)
}

// resetCallerKey replaces the API key of a Caller and returns the new one.
func (g clusterGateway) resetCallerKey(ctx context.Context, caller *model.ModelCaller) (string, error) {
	key, err := newAPIKey()
	if err != nil {
		return "", err
	}
	if err := model.DB.Model(caller).Update("api_key", model.SecretString(key)).Error; err != nil {
		return "", err
	}
	return key, g.sync(ctx)
}

func (g clusterGateway) deleteCaller(ctx context.Context, caller *model.ModelCaller) error {
	if err := model.DB.Delete(caller).Error; err != nil {
		return err
	}
	if err := g.sync(ctx); err != nil {
		return err
	}
	// ai-quota cannot delete a quota; an empty one reads and acts the same,
	// and keeps a later caller of this name from inheriting it.
	admin, err := newQuotaAdmin(g.cs)
	if err == nil {
		err = admin.set(ctx, caller.Name, 0)
	}
	if err != nil && !errors.Is(err, errQuotaUnavailable) {
		return fmt.Errorf("the caller was deleted, but clearing its quota on the gateway failed: %w", err)
	}
	return nil
}

// adjustQuota sets or adds to the quota of a quota-limited Caller and returns
// what it has left.
func (g clusterGateway) adjustQuota(ctx context.Context, caller *model.ModelCaller, req *quotaRequest) (int64, error) {
	if req.Action != "set" && req.Action != "add" {
		return 0, invalid("action must be set or add")
	}
	if req.Tokens < 0 || req.Tokens > maxQuotaTokens {
		return 0, invalid("tokens must be between 0 and %d", maxQuotaTokens)
	}
	if !caller.QuotaLimited {
		return 0, invalid("the caller is not quota-limited")
	}
	admin, err := newQuotaAdmin(g.cs)
	if err != nil {
		return 0, err
	}
	change := admin.set
	if req.Action == "add" {
		change = admin.add
	}
	err = change(ctx, caller.Name, req.Tokens)
	var remaining int64
	if err == nil {
		remaining, err = admin.remaining(ctx, caller.Name)
	}
	if err != nil {
		return 0, &gatewayError{quotaAdminFailed, err.Error()}
	}
	return remaining, nil
}

// setPublished publishes or unpublishes the Inference Service of workload,
// and returns the workload as it is afterwards. It audits the change as the
// operator's, under the workload's CRD name, unless it refused it up front.
func (g clusterGateway) setPublished(ctx context.Context, operator uint, crd string, workload *unstructured.Unstructured, published bool) (*unstructured.Unstructured, error) {
	change := unpublishService
	if published {
		if err := g.checkPublishable(ctx, workload); err != nil {
			return nil, err
		}
		change = publishService
	}
	updated, err := change(ctx, g.cs, workload)
	recordHistoryAs(operator, g.cs, crd, "update", workload, updated, err)
	if err != nil {
		return nil, err
	}
	// Publishing has synced already, as part of what it rolls back on failure.
	if !published {
		if err := g.sync(ctx); err != nil {
			return nil, err
		}
	}
	return updated, nil
}

// checkPublishable refuses to publish a service without a gateway, or whose
// model is already routed elsewhere, or that llm-d routes when the Gateway
// cannot route to its InferencePool.
func (g clusterGateway) checkPublishable(ctx context.Context, workload *unstructured.Unstructured) error {
	gateway, err := loadGateway(g.cs.Name)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return invalid("install the gateway in this cluster first")
	} else if err != nil {
		return err
	}
	if isRoutedByLLMD(workload) {
		if err := g.checkRoutesToPools(ctx, gateway); err != nil {
			return err
		}
	}
	published, err := listPublished(ctx, g.cs)
	if err != nil {
		return err
	}
	modelName := workload.GetAnnotations()[modelAnnotation]
	for _, other := range published {
		sameService := other.Namespace == workload.GetNamespace() && other.Name == workload.GetName()
		if other.Model == modelName && !sameService {
			return &gatewayError{conflicting, fmt.Sprintf("model %s is already published by service %s/%s", modelName, other.Namespace, other.Name)}
		}
	}
	return nil
}

// checkRoutesToPools refuses when the cluster lacks the definitions an
// HTTPRoute to an InferencePool is made of, or the gateway needs an upgrade:
// its release was installed without reading them, or it has no transformer
// plugin yet, which keeps clients from steering the endpoint picker.
func (g clusterGateway) checkRoutesToPools(ctx context.Context, gateway *model.ModelGateway) error {
	for _, crd := range []string{httpRouteCRD, inferencePoolCRD} {
		if installed, err := crdInstalled(ctx, g.cs, crd); err != nil {
			return err
		} else if !installed {
			return invalid("install llm-d in this cluster first: publishing a service it routes needs the Gateway API and the InferencePool")
		}
	}
	const upgradeFirst = "upgrade the gateway in this cluster first: it was installed before it could route to an InferencePool"
	if !holdsQuotas(gateway) {
		return invalid(upgradeFirst)
	}
	rel, err := gatewayRelease.find(g.cs)
	if err != nil || rel == nil {
		return err
	}
	// A failed upgrade leaves its values in the release without applying them.
	global, _ := rel.Config["global"].(map[string]any)
	if rel.Info.Status != releasecommon.StatusDeployed || global["enableInferenceExtension"] != true {
		return invalid(upgradeFirst)
	}
	return nil
}
