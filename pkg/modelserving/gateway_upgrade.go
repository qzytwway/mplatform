package modelserving

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	releasecommon "helm.sh/helm/v4/pkg/release/common"
)

// gatewayUpgradeRequired reports whether the gateway's release lacks values
// the platform installs it with now, such as Redis and its password, or the
// gateway has no key to administer quotas with yet.
func gatewayUpgradeRequired(ctx context.Context, cs *cluster.ClientSet, gateway *model.ModelGateway) (bool, error) {
	rel, err := gatewayRelease.find(cs)
	if err != nil || rel == nil {
		return false, err
	}
	// A failed upgrade leaves its values in the release without applying them.
	if rel.Info.Status != releasecommon.StatusDeployed {
		return true, nil
	}
	values, err := gatewayReleaseValues(ctx, cs, gateway)
	if errors.Is(err, errNoDefaultStorageClass) {
		return true, nil
	} else if err != nil {
		return false, err
	}
	// The release stores its values as JSON, so compare them decoded from it.
	var want any
	encoded, err := json.Marshal(values)
	if err == nil {
		err = json.Unmarshal(encoded, &want)
	}
	if err != nil {
		return false, err
	}
	return gateway.QuotaAdminKey == "" || gateway.RedisPassword == "" || !valuesContain(rel.Config, want), nil
}

// valuesContain reports whether have sets every value of want.
func valuesContain(have, want any) bool {
	wantMap, ok := want.(map[string]any)
	if !ok {
		return reflect.DeepEqual(have, want)
	}
	haveMap, _ := have.(map[string]any)
	for key, value := range wantMap {
		if !valuesContain(haveMap[key], value) {
			return false
		}
	}
	return true
}

// UpgradeGateway brings an installed gateway to the values new gateways are
// installed with, keeping its address and hub.
func (h *Handler) UpgradeGateway(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := (clusterGateway{cs}).upgrade(c.Request.Context(), c.MustGet("user").(model.User).ID); err != nil {
		writeGatewayError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "gateway upgraded"})
}
