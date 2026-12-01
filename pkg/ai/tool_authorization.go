package ai

import (
	"context"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/common"
	pkgmodel "github.com/qzytwway/mplatform/pkg/model"
	"github.com/qzytwway/mplatform/pkg/rbac"
)

type toolPermission struct {
	Resource  string
	Verb      string
	Namespace string
}

func permissionNamespace(resource resourceInfo, namespace string) string {
	if resource.ClusterScoped {
		return ""
	}
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return common.AllNamespaces
	}
	return namespace
}

// tool is everything the AI Assistant knows about one Tool: what the model is
// told about it, who may call it, and what calling it does. A new Tool is one
// of these in registeredTools and nothing else.
type tool struct {
	agentToolDefinition

	// asksUser marks a Tool the user answers instead of the cluster. The
	// conversation handles it, so it has no prepare.
	asksUser bool
	// adminOnly applies RequireAdmin's rule, for what only admins see in the
	// console. Such a Tool may need no permission beyond that.
	adminOnly bool
	// needsApproval makes the conversation wait for the user before the call.
	needsApproval bool
	// offered says whether a cluster's conversations get the Tool; nil
	// offers it everywhere.
	offered func(cs *cluster.ClientSet) bool
	// prepare reads a call's arguments once, into what the user must be
	// allowed to do and the run that uses the same arguments.
	prepare func(ctx context.Context, cs *cluster.ClientSet, args map[string]interface{}) (toolCall, error)
}

type toolCall struct {
	permissions []toolPermission
	run         func(ctx context.Context, user pkgmodel.User) (string, bool)
}

// withPermissions prepares a Tool whose permissions do not depend on its
// arguments.
func withPermissions(permissions []toolPermission, execute func(ctx context.Context, cs *cluster.ClientSet, args map[string]interface{}) (string, bool)) func(context.Context, *cluster.ClientSet, map[string]interface{}) (toolCall, error) {
	return func(_ context.Context, cs *cluster.ClientSet, args map[string]interface{}) (toolCall, error) {
		return toolCall{
			permissions: permissions,
			run: func(ctx context.Context, _ pkgmodel.User) (string, bool) {
				return execute(ctx, cs, args)
			},
		}, nil
	}
}

var registeredTools = allTools()

func findTool(name string) (tool, bool) {
	for _, t := range registeredTools {
		if t.Name == name {
			return t, true
		}
	}
	return tool{}, false
}

// toolDefinitions returns what the model is told about the Tools a cluster's
// conversations get.
func toolDefinitions(cs *cluster.ClientSet) []agentToolDefinition {
	var definitions []agentToolDefinition
	for _, t := range registeredTools {
		if t.offered == nil || t.offered(cs) {
			definitions = append(definitions, t.agentToolDefinition)
		}
	}
	return definitions
}

func currentUserFromGin(c *gin.Context) (pkgmodel.User, bool) {
	rawUser, ok := c.Get("user")
	if !ok {
		return pkgmodel.User{}, false
	}
	user, ok := rawUser.(pkgmodel.User)
	return user, ok
}

// prepareAuthorized reads a call's arguments and returns the call when the
// user may make it, or the result that refuses it.
func prepareAuthorized(ctx context.Context, user pkgmodel.User, cs *cluster.ClientSet, t tool, args map[string]interface{}) (toolCall, string, bool) {
	if t.adminOnly && !rbac.UserHasRole(user, pkgmodel.DefaultAdminRole.Name) {
		return toolCall{}, "Forbidden: inference services are admin-only, and user " + user.Key() + " is not an admin", true
	}
	if t.prepare == nil {
		return toolCall{}, unknownTool(t.Name), true
	}
	call, err := t.prepare(ctx, cs, args)
	if err != nil {
		return toolCall{}, "Error: " + err.Error(), true
	}
	// A Tool that asks for no permission is open to everyone, so only an
	// admin-only one may: a permission forgotten on a new Tool refuses it.
	if call.run == nil || (len(call.permissions) == 0 && !t.adminOnly) {
		return toolCall{}, unknownTool(t.Name), true
	}

	for _, permission := range call.permissions {
		// Same rule as the HTTP handlers: an all-namespaces request needs a
		// grant with no namespace exclusions.
		if permission.Namespace == common.AllNamespaces {
			if rbac.CanAccessAllNamespaces(user, permission.Resource, permission.Verb, cs.Name) {
				continue
			}
		} else if rbac.CanAccess(user, permission.Resource, permission.Verb, cs.Name, permission.Namespace) {
			continue
		}
		return toolCall{}, "Forbidden: " + rbac.NoAccess(user.Key(), permission.Verb, permission.Resource, permission.Namespace, cs.Name), true
	}
	return call, "", false
}

// authorizedCall is prepareAuthorized for the user and Tool of a request.
func authorizedCall(ctx context.Context, c *gin.Context, cs *cluster.ClientSet, toolName string, args map[string]interface{}) (toolCall, pkgmodel.User, string, bool) {
	if c == nil {
		return toolCall{}, pkgmodel.User{}, "Error: authorization context is required", true
	}
	if cs == nil {
		return toolCall{}, pkgmodel.User{}, "Error: cluster client is required", true
	}
	user, ok := currentUserFromGin(c)
	if !ok {
		return toolCall{}, pkgmodel.User{}, "Error: authenticated user not found in context", true
	}
	t, ok := findTool(toolName)
	if !ok {
		return toolCall{}, user, unknownTool(toolName), true
	}
	call, result, isError := prepareAuthorized(ctx, user, cs, t, args)
	return call, user, result, isError
}

// AuthorizeTool reports whether the user of a request may make a call,
// without making it.
func AuthorizeTool(c *gin.Context, cs *cluster.ClientSet, toolName string, args map[string]interface{}) (string, bool) {
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	_, _, result, isError := authorizedCall(ctx, c, cs, toolName, args)
	return result, isError
}

// ExecuteTool runs a tool and returns the result as a string.
func ExecuteTool(ctx context.Context, c *gin.Context, cs *cluster.ClientSet, toolName string, args map[string]interface{}) (string, bool) {
	call, user, result, isError := authorizedCall(ctx, c, cs, toolName, args)
	if isError {
		return result, true
	}
	return call.run(ctx, user)
}

func unknownTool(toolName string) string {
	return fmt.Sprintf("Unknown tool: %s", toolName)
}
