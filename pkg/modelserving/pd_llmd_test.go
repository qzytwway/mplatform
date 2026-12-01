package modelserving

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
)

// PD disaggregation has one Routing, so a request need not name it.
func TestPDServiceIsAlwaysRoutedByLLMD(t *testing.T) {
	body := pdBody()
	body.Routing = ""

	req := parseTestRequest(t, body)

	assert.Equal(t, routingLLMD, req.Routing)
	require.NotNil(t, req.LLMD)
	assert.Equal(t, defaultSidecarImage, req.LLMD.SidecarImage)
}

func TestPDServiceRefusesTheHostRDMAMode(t *testing.T) {
	body := pdBody()
	body.Routing = ""
	body.RDMA = &rdmaRequest{Mode: rdmaModeHost}

	_, err := parseServiceRequest(&body)

	require.EqualError(t, err, "llm-d routing of pd services cannot use the host RDMA mode; use device-plugin")
}

// Without the screener an edit, which rolls both roles out, lets the picker
// pair a prefill and a decode server of different revisions.
func TestPDEndpointPickerKeepsToOneRevision(t *testing.T) {
	req := parseTestRequest(t, pdBody())

	objects, _, err := buildServiceObjects(&req, chatModel(), nil)

	require.NoError(t, err)
	var router *appsv1.Deployment
	for _, object := range objects {
		if deployment, ok := object.(*appsv1.Deployment); ok {
			router = deployment
		}
	}
	require.NotNil(t, router)
	args := router.Spec.Template.Spec.Containers[0].Args
	assert.Contains(t, args, "--allow-experimental-plugins=true")
	config := args[indexOf(t, args, "--config-text")+1]
	assert.Contains(t, config, `- type: disaggregatedset-rollout-screener
  parameters:
    scope:
      labelSelector: "disaggregatedset.x-k8s.io/name=`+req.Name+`"
    revisionGating:
      mode: max-role
      requiredRoles: [prefill, decode]
`)
}

// A service that is not disaggregated has no revisions to keep apart.
func TestAggregatedEndpointPickerRunsNoExperimentalPlugins(t *testing.T) {
	body := singleBody()
	body.Routing = routingLLMD
	req := parseTestRequest(t, body)

	assert.NotContains(t, eppContainer(&req).Args, "--allow-experimental-plugins=true")
}

func indexOf(t *testing.T, values []string, value string) int {
	t.Helper()
	for i := range values {
		if values[i] == value {
			return i
		}
	}
	require.Failf(t, "missing", "%q is not in %v", value, values)
	return -1
}
