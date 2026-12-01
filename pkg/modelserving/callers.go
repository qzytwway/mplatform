package modelserving

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/model"
	"gorm.io/gorm"
)

const (
	apiKeyPrefix = "sk-"
	apiKeyBytes  = 24
)

type callerRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Enabled     *bool    `json:"enabled"`
	AllowAll    bool     `json:"allowAll"`
	Models      []string `json:"models"`

	TokensPerMinute int64 `json:"tokensPerMinute"`
	QuotaLimited    bool  `json:"quotaLimited"`
	// Quota is the initial quota of a new quota-limited caller.
	Quota int64 `json:"quota"`
}

type createdCaller struct {
	model.ModelCaller
	APIKey string `json:"apiKey"`
}

func newAPIKey() (string, error) {
	buf := make([]byte, apiKeyBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("failed to generate API key: %w", err)
	}
	return apiKeyPrefix + hex.EncodeToString(buf), nil
}

// parseCallerModels validates and deduplicates the model names a caller may
// call.
func parseCallerModels(models []string) (model.SliceString, error) {
	parsed := model.SliceString{}
	seen := map[string]bool{}
	for _, name := range models {
		name = strings.TrimSpace(name)
		if len(name) > maxModelNameLength || !modelNamePattern.MatchString(name) {
			return nil, invalid("models must contain valid model names")
		}
		if !seen[name] {
			seen[name] = true
			parsed = append(parsed, name)
		}
	}
	return parsed, nil
}

// validateCallerLimits checks the rate limit and initial quota of a request.
func validateCallerLimits(req *callerRequest) error {
	if req.TokensPerMinute < 0 || req.TokensPerMinute > maxQuotaTokens {
		return invalid("tokensPerMinute must be between 0 and %d", maxQuotaTokens)
	}
	if req.Quota < 0 || req.Quota > maxQuotaTokens {
		return invalid("quota must be between 0 and %d", maxQuotaTokens)
	}
	if req.Quota > 0 && !req.QuotaLimited {
		return invalid("quota needs quotaLimited to be set")
	}
	return nil
}

// callerView hides the empty element an empty model list is stored as.
func callerView(caller model.ModelCaller) model.ModelCaller {
	models := model.SliceString{}
	for _, name := range caller.Models {
		if name != "" {
			models = append(models, name)
		}
	}
	caller.Models = models
	return caller
}

func (h *Handler) ListCallers(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var callers []model.ModelCaller
	if err := model.DB.Where("cluster_name = ?", cs.Name).Order("name").Find(&callers).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	items := make([]model.ModelCaller, 0, len(callers))
	for _, caller := range callers {
		items = append(items, callerView(caller))
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *Handler) CreateCaller(c *gin.Context) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var req callerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	caller, key, err := clusterGateway{cs}.createCaller(c.Request.Context(), &req)
	if err != nil {
		writeGatewayError(c, err)
		return
	}
	c.JSON(http.StatusCreated, createdCaller{ModelCaller: callerView(*caller), APIKey: key})
}

func (h *Handler) UpdateCaller(c *gin.Context) {
	cs, caller, ok := h.loadCaller(c)
	if !ok {
		return
	}
	var req callerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	updated, err := clusterGateway{cs}.updateCaller(c.Request.Context(), caller, &req)
	if err != nil {
		writeGatewayError(c, err)
		return
	}
	c.JSON(http.StatusOK, callerView(*updated))
}

func (h *Handler) GetCallerKey(c *gin.Context) {
	_, caller, ok := h.loadCaller(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"apiKey": string(caller.APIKey)})
}

func (h *Handler) ResetCallerKey(c *gin.Context) {
	cs, caller, ok := h.loadCaller(c)
	if !ok {
		return
	}
	key, err := clusterGateway{cs}.resetCallerKey(c.Request.Context(), caller)
	if err != nil {
		writeGatewayError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"apiKey": key})
}

func (h *Handler) DeleteCaller(c *gin.Context) {
	cs, caller, ok := h.loadCaller(c)
	if !ok {
		return
	}
	if err := (clusterGateway{cs}).deleteCaller(c.Request.Context(), caller); err != nil {
		writeGatewayError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "caller deleted"})
}

// loadCaller resolves the cluster and the caller named in the route, writing
// the error response when either is missing.
func (h *Handler) loadCaller(c *gin.Context) (*cluster.ClientSet, *model.ModelCaller, bool) {
	cs, err := h.cm.GetClientSet(c.Param("cluster"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, nil, false
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid caller id"})
		return nil, nil, false
	}
	var caller model.ModelCaller
	err = model.DB.Where("cluster_name = ?", cs.Name).First(&caller, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "caller not found"})
		return nil, nil, false
	} else if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return nil, nil, false
	}
	return cs, &caller, true
}
