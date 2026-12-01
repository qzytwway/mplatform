package modelserving

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func modeBodies() map[string]serviceRequest {
	return map[string]serviceRequest{modeSingle: singleBody(), modeMulti: multiBody(), modePD: pdBody()}
}

// The form offers what the service options say, so a request is checked
// against the same rules.
func TestServiceOptionsCarryTheModeRules(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/service-options", nil)

	(&Handler{}).ListServiceOptions(c)

	var options struct {
		Modes                map[string]modeRule `json:"modes"`
		LLMDChatOnly         *bool               `json:"llmdChatOnly"`
		MinGPUMemoryFraction float64             `json:"minGPUMemoryFraction"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &options))
	assert.Equal(t, modeRules, options.Modes)
	require.NotNil(t, options.LLMDChatOnly)
	assert.Equal(t, llmdChatOnly, *options.LLMDChatOnly)
	assert.Equal(t, minGPUMemoryFraction, options.MinGPUMemoryFraction)
}

func TestRequestsFollowTheModeRules(t *testing.T) {
	embedding := &model.ServedModel{Name: "bge", Type: modelTypeEmbedding}
	for mode, body := range modeBodies() {
		rule, ok := modeRules[mode]
		require.True(t, ok, "mode %s has no rule", mode)

		t.Run(mode+" model types", func(t *testing.T) {
			req := parseTestRequest(t, body)
			req.Routing = ""

			err := validateModelMode(&req, embedding)

			assert.Equal(t, rule.ChatOnly, err != nil, "error: %v", err)
		})

		for _, rdma := range []rdmaRequest{{Mode: rdmaModeHost}, {Mode: rdmaModeDevicePlugin, Resource: "rdma/hca", ResourceCount: 1}} {
			t.Run(mode+" rdma "+rdma.Mode, func(t *testing.T) {
				body := body
				body.RDMA = &rdma

				req, err := parseServiceRequest(&body)

				allowed := slices.Contains(rule.RDMAModes, rdma.Mode)
				if len(rule.RDMAModes) == 0 {
					// A mode without RDMA drops it instead of refusing it.
					require.NoError(t, err)
					assert.Nil(t, req.RDMA)
					return
				}
				assert.Equal(t, !allowed, err != nil, "error: %v", err)
			})
		}

		if mode == modePD {
			// The roles of a PD service size their own groups.
			continue
		}
		t.Run(mode+" minimums", func(t *testing.T) {
			atMinimum := body
			atMinimum.GroupSize, atMinimum.GPUCount = rule.MinGroupSize, rule.MinGPUCount
			_, err := parseServiceRequest(&atMinimum)
			require.NoError(t, err)

			if rule.MinGPUCount > 0 {
				below := atMinimum
				below.GPUCount = rule.MinGPUCount - 1
				_, err := parseServiceRequest(&below)
				assert.Error(t, err)
			}
			if rule.MinGroupSize > 1 {
				below := atMinimum
				below.GroupSize = rule.MinGroupSize - 1
				_, err := parseServiceRequest(&below)
				assert.Error(t, err)
			}
		})
	}
}
