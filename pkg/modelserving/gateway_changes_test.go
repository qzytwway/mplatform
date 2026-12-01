package modelserving

import (
	"context"
	"errors"
	"testing"

	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// These tests change a cluster's Gateway through clusterGateway and read
// what the gateway then enforces: the plugins applied to the cluster and the
// quotas held by its quota administration. Names and values the gateway
// reads are written out, not taken from the production constants, so a
// changed constant fails a test.

// unlimitedTokens is the quota that exempts a caller from quota enforcement.
const unlimitedTokens int64 = 1_000_000_000_000_000_000

// pluginConfig returns the default configuration of a gateway plugin, and
// whether the plugin is applied.
func pluginConfig(t *testing.T, cs *cluster.ClientSet, name string) (map[string]any, bool) {
	t.Helper()
	plugin := &unstructured.Unstructured{}
	plugin.SetGroupVersionKind(wasmPluginGVK)
	err := cs.K8sClient.Get(context.Background(), client.ObjectKey{Namespace: "higress-system", Name: "mplatform-" + name}, plugin)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	require.NoError(t, err)
	config, _, err := unstructured.NestedMap(plugin.Object, "spec", "defaultConfig")
	require.NoError(t, err)
	return config, true
}

// credentials returns the credential the gateway accepts for each caller.
func credentials(t *testing.T, cs *cluster.ClientSet) map[string]string {
	t.Helper()
	config, ok := pluginConfig(t, cs, "key-auth")
	require.True(t, ok, "key-auth is not applied")
	credentials := map[string]string{}
	for _, item := range config["consumers"].([]any) {
		consumer := item.(map[string]any)
		credentials[consumer["name"].(string)] = consumer["credential"].(string)
	}
	return credentials
}

// allowedCallers returns the callers the gateway lets through on each route.
func allowedCallers(t *testing.T, cs *cluster.ClientSet) map[string][]any {
	t.Helper()
	plugin := &unstructured.Unstructured{}
	plugin.SetGroupVersionKind(wasmPluginGVK)
	require.NoError(t, cs.K8sClient.Get(context.Background(), client.ObjectKey{Namespace: "higress-system", Name: "mplatform-key-auth"}, plugin))
	rules, _, err := unstructured.NestedSlice(plugin.Object, "spec", "matchRules")
	require.NoError(t, err)
	allowed := map[string][]any{}
	for _, item := range rules {
		rule := item.(map[string]any)
		allow, _, err := unstructured.NestedSlice(rule, "config", "allow")
		require.NoError(t, err)
		allowed[rule["ingress"].([]any)[0].(string)] = allow
	}
	return allowed
}

// quotasEnforced tells whether the gateway checks quotas on requests.
func quotasEnforced(t *testing.T, cs *cluster.ClientSet) bool {
	t.Helper()
	config, ok := pluginConfig(t, cs, "ai-quota")
	require.True(t, ok, "ai-quota is not applied")
	return enforcesQuotas(config)
}

func enforcesQuotas(quotaConfig map[string]any) bool {
	paths, _ := quotaConfig["enable_path_suffixes"].([]any)
	return len(paths) > 0 && paths[0] == "/v1/chat/completions"
}

func TestNewCallerMayOnlyCallItsModels(t *testing.T) {
	services := append(serviceWorkload("qwen", "qwen-7b", true), serviceWorkload("llama", "llama-8b", true)...)
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(services, crdObject(lwsCRD))...)

	caller, key, err := clusterGateway{cs}.createCaller(context.Background(), &callerRequest{Name: " team-a ", Models: []string{"qwen-7b", "qwen-7b"}})

	require.NoError(t, err)
	assert.Equal(t, "team-a", caller.Name)
	assert.Equal(t, model.SliceString{"qwen-7b"}, caller.Models)
	assert.Equal(t, "Bearer "+key, credentials(t, cs)["team-a"])
	allowed := allowedCallers(t, cs)
	assert.Equal(t, []any{"team-a"}, allowed["default/qwen-gateway"])
	// A route nobody may call allows a name no caller can have.
	assert.Equal(t, []any{"_nobody"}, allowed["default/llama-gateway"])
}

func TestCallerAllowedEveryModelMayCallEveryPublishedService(t *testing.T) {
	services := append(serviceWorkload("qwen", "qwen-7b", true), serviceWorkload("llama", "llama-8b", true)...)
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(services, crdObject(lwsCRD))...)

	_, _, err := clusterGateway{cs}.createCaller(context.Background(), &callerRequest{Name: "team-a", AllowAll: true})

	require.NoError(t, err)
	allowed := allowedCallers(t, cs)
	assert.Equal(t, []any{"team-a"}, allowed["default/qwen-gateway"])
	assert.Equal(t, []any{"team-a"}, allowed["default/llama-gateway"])
}

func TestGatewayWithoutCallersStillAsksForAKey(t *testing.T) {
	cs, _ := setupGateway(t, "", interceptor.Funcs{})

	err := clusterGateway{cs}.sync(context.Background())

	require.NoError(t, err)
	config, _ := pluginConfig(t, cs, "key-auth")
	assert.Equal(t, true, config["global_auth"])
	accepted := credentials(t, cs)
	assert.Len(t, accepted, 1)
	assert.NotEmpty(t, accepted["_unused"])
}

func TestNewQuotaLimitedCallerStartsWithItsQuota(t *testing.T) {
	cs, quotas := setupGateway(t, testQuotaKey, interceptor.Funcs{})

	_, _, err := clusterGateway{cs}.createCaller(context.Background(), &callerRequest{Name: "team-a", QuotaLimited: true, Quota: 100})

	require.NoError(t, err)
	tokens, _ := quotas.quota("team-a")
	assert.Equal(t, int64(100), tokens)
	assert.True(t, quotasEnforced(t, cs))
}

func TestQuotasAreNotEnforcedWhileNoCallerIsLimited(t *testing.T) {
	cs, quotas := setupGateway(t, testQuotaKey, interceptor.Funcs{})

	_, _, err := clusterGateway{cs}.createCaller(context.Background(), &callerRequest{Name: "team-a"})

	require.NoError(t, err)
	assert.False(t, quotasEnforced(t, cs))
	_, given := quotas.quota("team-a")
	assert.False(t, given)
}

// ai-quota rejects every caller without a quota once it enforces them, so
// the callers that are not limited hold theirs before it starts.
func TestOtherCallersAreExemptBeforeQuotasAreEnforced(t *testing.T) {
	var quotas *quotaAdminServer
	var heldWhenEnforced []int64
	observe := func(obj client.Object) {
		plugin, ok := obj.(*unstructured.Unstructured)
		if !ok || plugin.GetName() != "mplatform-ai-quota" {
			return
		}
		config, _, _ := unstructured.NestedMap(plugin.Object, "spec", "defaultConfig")
		if enforcesQuotas(config) {
			tokens, _ := quotas.quota("team-free")
			heldWhenEnforced = append(heldWhenEnforced, tokens)
		}
	}
	funcs := interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			observe(obj)
			return c.Create(ctx, obj, opts...)
		},
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			observe(obj)
			return c.Update(ctx, obj, opts...)
		},
	}
	cs, quotas := setupGateway(t, testQuotaKey, funcs)
	saveCaller(t, model.ModelCaller{Name: "team-free", Enabled: true})

	_, _, err := clusterGateway{cs}.createCaller(context.Background(), &callerRequest{Name: "team-paid", QuotaLimited: true, Quota: 100})

	require.NoError(t, err)
	assert.Equal(t, []int64{unlimitedTokens}, heldWhenEnforced)
}

func TestCallerThatBecomesQuotaLimitedStartsWithoutQuota(t *testing.T) {
	cs, quotas := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	caller := saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true})
	quotas.quotas["team-a"] = unlimitedTokens
	enabled := true

	updated, err := clusterGateway{cs}.updateCaller(context.Background(), &caller, &callerRequest{Enabled: &enabled, QuotaLimited: true})

	require.NoError(t, err)
	assert.True(t, updated.QuotaLimited)
	tokens, _ := quotas.quota("team-a")
	assert.Zero(t, tokens)
	assert.True(t, quotasEnforced(t, cs))
}

// While quotas are enforced, a caller that is not limited is let through by
// the quota that exempts it. Limiting it empties that quota first, so a save
// that then fails must not leave the caller, still unlimited, without one.
func TestCallerKeepsItsExemptionWhenLimitingItIsNotSaved(t *testing.T) {
	cs, quotas := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	caller := saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true})
	quotas.quotas["team-a"] = unlimitedTokens
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register("fail", func(db *gorm.DB) {
		_ = db.AddError(errors.New("database is down"))
	}))
	enabled := true

	_, err := clusterGateway{cs}.updateCaller(context.Background(), &caller, &callerRequest{Enabled: &enabled, QuotaLimited: true})

	require.EqualError(t, err, "database is down")
	tokens, _ := quotas.quota("team-a")
	assert.Equal(t, unlimitedTokens, tokens)
}

func TestRateLimitedCallerIsLimitedPerMinute(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	gw := clusterGateway{cs}
	ctx := context.Background()
	_, applied := pluginConfig(t, cs, "ai-token-ratelimit")
	require.False(t, applied)

	_, _, err := gw.createCaller(ctx, &callerRequest{Name: "team-a", TokensPerMinute: 500})

	require.NoError(t, err)
	config, applied := pluginConfig(t, cs, "ai-token-ratelimit")
	require.True(t, applied)
	limits, _, err := unstructured.NestedSlice(config, "rule_items")
	require.NoError(t, err)
	assert.Equal(t, []any{map[string]any{"key": "team-a", "token_per_minute": int64(500)}}, limits[0].(map[string]any)["limit_keys"])
}

func TestResetKeyReplacesTheCredential(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	gw := clusterGateway{cs}
	ctx := context.Background()
	caller, oldKey, err := gw.createCaller(ctx, &callerRequest{Name: "team-a"})
	require.NoError(t, err)

	newKey, err := gw.resetCallerKey(ctx, caller)

	require.NoError(t, err)
	assert.NotEqual(t, oldKey, newKey)
	assert.Equal(t, map[string]string{"team-a": "Bearer " + newKey, "_quota_admin": testQuotaKey}, credentials(t, cs))
}

func TestDisabledCallerLosesItsCredential(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	gw := clusterGateway{cs}
	ctx := context.Background()
	caller, _, err := gw.createCaller(ctx, &callerRequest{Name: "team-a"})
	require.NoError(t, err)
	require.Contains(t, credentials(t, cs), "team-a")
	enabled := false

	updated, err := gw.updateCaller(ctx, caller, &callerRequest{Enabled: &enabled})

	require.NoError(t, err)
	assert.False(t, updated.Enabled)
	assert.NotContains(t, credentials(t, cs), "team-a")
}

func TestDeletedCallerLosesItsCredentialAndQuota(t *testing.T) {
	cs, quotas := setupGateway(t, testQuotaKey, interceptor.Funcs{})
	gw := clusterGateway{cs}
	ctx := context.Background()
	caller, _, err := gw.createCaller(ctx, &callerRequest{Name: "team-a", QuotaLimited: true, Quota: 70})
	require.NoError(t, err)

	err = gw.deleteCaller(ctx, caller)

	require.NoError(t, err)
	assert.NotContains(t, credentials(t, cs), "team-a")
	// A later caller of this name must not inherit what was left.
	tokens, _ := quotas.quota("team-a")
	assert.Zero(t, tokens)
	assert.Empty(t, callerNames(t))
}

func TestDeleteCallerOnAGatewayWithoutQuotas(t *testing.T) {
	cs, _ := setupGateway(t, "", interceptor.Funcs{})
	caller := saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true})

	err := clusterGateway{cs}.deleteCaller(context.Background(), &caller)

	require.NoError(t, err)
	assert.Empty(t, callerNames(t))
}

func TestPublishedServiceIsRoutedToItsCallers(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(serviceWorkload("qwen", "qwen-7b", false), crdObject(lwsCRD))...)
	saveCaller(t, model.ModelCaller{Name: "team-a", Enabled: true, AllowAll: true, APIKey: "sk-a"})

	published, err := clusterGateway{cs}.setPublished(context.Background(), addonOperator, lwsCRD, qwenWorkload(t, cs), true)

	require.NoError(t, err)
	assert.True(t, isPublished(published))
	assert.True(t, qwenHasRoute(t, cs))
	assert.Equal(t, []any{"team-a"}, allowedCallers(t, cs)["default/qwen-gateway"])
	assert.Equal(t, []bool{true}, historyResults(t))
}

func TestUnpublishedServiceLosesItsRouteAndRule(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(serviceWorkload("qwen", "qwen-7b", true), crdObject(lwsCRD))...)
	gw := clusterGateway{cs}
	ctx := context.Background()
	require.NoError(t, gw.sync(ctx))
	require.Contains(t, allowedCallers(t, cs), "default/qwen-gateway")

	unpublished, err := gw.setPublished(ctx, addonOperator, lwsCRD, qwenWorkload(t, cs), false)

	require.NoError(t, err)
	assert.False(t, isPublished(unpublished))
	assert.False(t, qwenHasRoute(t, cs))
	assert.NotContains(t, allowedCallers(t, cs), "default/qwen-gateway")
	assert.Equal(t, []bool{true}, historyResults(t))
}

func TestPublishingAgainKeepsTheService(t *testing.T) {
	cs, _ := setupGateway(t, testQuotaKey, interceptor.Funcs{}, append(serviceWorkload("qwen", "qwen-7b", true), crdObject(lwsCRD))...)

	published, err := clusterGateway{cs}.setPublished(context.Background(), addonOperator, lwsCRD, qwenWorkload(t, cs), true)

	require.NoError(t, err)
	assert.True(t, isPublished(published))
	assert.True(t, qwenHasRoute(t, cs))
}
