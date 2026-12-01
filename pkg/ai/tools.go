package ai

import (
	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/openai/openai-go"
	"github.com/openai/openai-go/shared"
)

type agentToolDefinition struct {
	Name        string
	Description string
	Properties  map[string]any
	Required    []string
}

// allTools lists every Tool, in the order the model is told about them. The
// system prompt in agent.go and the chat UI (ai-chat-utils.ts) name some of
// them, so a renamed Tool changes there too.
func allTools() []tool {
	tools := []tool{
		{agentToolDefinition: agentToolDefinition{
			Name:        requestChoiceTool,
			Description: "Pause the conversation and ask the user to pick one option by clicking. Use this instead of a free-form follow-up question when the next step is a short list of known choices. Do not use this to confirm a Pod command; exec_in_pod already asks the user for confirmation.",
			Properties: map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "The field name for the selected value, e.g. resourceType or namespace.",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "Short prompt shown above the options.",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "Optional extra context to help the user choose.",
				},
				"options": interactionOptionsSchema("The clickable options."),
			},
			Required: []string{"name", "title", "options"},
		}, asksUser: true},
		{agentToolDefinition: agentToolDefinition{
			Name:        requestFormTool,
			Description: "Pause the conversation and ask the user to fill a small structured form. Use this when a few predictable inputs are needed to narrow a diagnosis or tailor advice. Do not use this to confirm a Pod command; exec_in_pod already asks the user for confirmation.",
			Properties: map[string]any{
				"title": map[string]any{
					"type":        "string",
					"description": "Short form title shown to the user.",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "Optional context describing why these fields are needed.",
				},
				"submit_label": map[string]any{
					"type":        "string",
					"description": "Optional custom submit button label.",
				},
				"fields": map[string]any{
					"type":        "array",
					"description": "Form fields to collect. Keep the form short and ask only for the minimum required inputs.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"name": map[string]any{
								"type":        "string",
								"description": "Field key returned in the submitted values object.",
							},
							"label": map[string]any{
								"type":        "string",
								"description": "Field label shown to the user.",
							},
							"type": map[string]any{
								"type":        "string",
								"description": "Field type.",
								"enum":        []string{"text", "number", "textarea", "select", "switch"},
							},
							"required": map[string]any{
								"type":        "boolean",
								"description": "Whether the field must be provided.",
							},
							"placeholder": map[string]any{
								"type":        "string",
								"description": "Optional placeholder text.",
							},
							"description": map[string]any{
								"type":        "string",
								"description": "Optional short helper text.",
							},
							"default_value": map[string]any{
								"type":        "string",
								"description": "Optional default value as a string. For switch use 'true' or 'false'.",
							},
							"options": interactionOptionsSchema("Options for select fields."),
						},
						"required": []string{"name", "label", "type"},
					},
				},
			},
			Required: []string{"title", "fields"},
		}, asksUser: true},
		{agentToolDefinition: agentToolDefinition{
			Name:        "get_resource",
			Description: "Get one Kubernetes resource as YAML. Pass kind, name, and namespace as separate fields; never put namespace in name.",
			Properties: map[string]any{
				"kind": map[string]any{
					"type":        "string",
					"description": "Resource kind, such as Pod, Deployment, Service, Node, or widgets.example.com.",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "Resource name without a namespace prefix.",
				},
				"namespace": map[string]any{
					"type":        "string",
					"description": "Namespace for a namespaced resource. Omit for cluster-scoped resources.",
				},
			},
			Required: []string{"kind", "name"},
		}, prepare: prepareResourceTool(executeGetResource)},
		{agentToolDefinition: agentToolDefinition{
			Name:        "list_resources",
			Description: "List Kubernetes resources and return a compact diagnostic summary. Use get_resource when the full YAML of one resource is needed.",
			Properties: map[string]any{
				"kind": map[string]any{
					"type":        "string",
					"description": "Resource kind, such as Pod, Deployment, Service, Node, Event, or widgets.example.com.",
				},
				"namespace": map[string]any{
					"type":        "string",
					"description": "Namespace to list. Omit to list all namespaces or for cluster-scoped resources.",
				},
				"label_selector": map[string]any{
					"type":        "string",
					"description": "Optional Kubernetes label selector, such as app=nginx.",
				},
			},
			Required: []string{"kind"},
		}, prepare: prepareResourceTool(executeListResources)},
		{agentToolDefinition: agentToolDefinition{
			Name:        "describe_resource",
			Description: "Describe one Kubernetes resource, including related events when supported. Pass kind, name, and namespace as separate fields; never put namespace in name.",
			Properties: map[string]any{
				"kind": map[string]any{
					"type":        "string",
					"description": "Resource kind, such as Pod, Deployment, Service, or Node.",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "Resource name without a namespace prefix.",
				},
				"namespace": map[string]any{
					"type":        "string",
					"description": "Namespace for a namespaced resource. Omit for cluster-scoped resources.",
				},
			},
			Required: []string{"kind", "name"},
		}, prepare: prepareResourceTool(executeDescribeResource)},
		{agentToolDefinition: agentToolDefinition{
			Name:        "get_pod_logs",
			Description: "Get recent logs from one Pod. The pod name and namespace are separate required fields.",
			Properties: map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "Pod name without a namespace prefix.",
				},
				"namespace": map[string]any{
					"type":        "string",
					"description": "Pod namespace.",
				},
				"container": map[string]any{
					"type":        "string",
					"description": "Optional container name.",
				},
				"tail_lines": map[string]any{
					"type":        "integer",
					"description": "Number of recent lines. Defaults to 100.",
				},
				"previous": map[string]any{
					"type":        "boolean",
					"description": "Return logs from the previous terminated container instance.",
				},
			},
			Required: []string{"name", "namespace"},
		}, prepare: prepareGetPodLogs},
		{agentToolDefinition: agentToolDefinition{
			Name:        "exec_in_pod",
			Description: "Run one non-interactive command in a Pod container and return stdout and stderr. Pass the executable and arguments as an array. Shell syntax is not interpreted unless the command explicitly invokes a shell. The command has no stdin or TTY and requires user confirmation.",
			Properties: map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "Pod name without a namespace prefix.",
				},
				"namespace": map[string]any{
					"type":        "string",
					"description": "Pod namespace.",
				},
				"container": map[string]any{
					"type":        "string",
					"description": "Optional container name.",
				},
				"command": map[string]any{
					"type":        "array",
					"description": "Executable and arguments, one item per argument. Example: [\"cat\", \"/etc/os-release\"].",
					"items":       map[string]any{"type": "string"},
				},
				"timeout_seconds": map[string]any{
					"type":        "integer",
					"description": "Positive command timeout in seconds. Choose a duration appropriate for the command.",
				},
			},
			Required: []string{"name", "namespace", "command", "timeout_seconds"},
		}, needsApproval: true, prepare: prepareExecInPod},
		{agentToolDefinition: agentToolDefinition{
			Name:        "get_cluster_overview",
			Description: "Get a compact overview of cluster nodes, pods, namespaces, and services. Use this as the first step for a broad cluster health check.",
			Properties:  map[string]any{},
		}, prepare: prepareGetClusterOverview},
	}
	tools = append(tools, prometheusTool())
	tools = append(tools, inferenceServiceTools()...)
	return tools
}

func interactionOptionsSchema(description string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": description,
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"label": map[string]any{
					"type":        "string",
					"description": "User-facing label.",
				},
				"value": map[string]any{
					"type":        "string",
					"description": "Submitted value.",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "Optional short helper text.",
				},
			},
			"required": []string{"label", "value"},
		},
	}
}

func OpenAIToolDefs(defs []agentToolDefinition) []openai.ChatCompletionToolParam {
	tools := make([]openai.ChatCompletionToolParam, 0, len(defs))

	for _, def := range defs {
		parameters := shared.FunctionParameters{
			"type":       "object",
			"properties": def.Properties,
		}
		if len(def.Required) > 0 {
			parameters["required"] = def.Required
		}

		tools = append(tools, openai.ChatCompletionToolParam{
			Function: shared.FunctionDefinitionParam{
				Name:        def.Name,
				Description: openai.String(def.Description),
				Parameters:  parameters,
			},
		})
	}

	return tools
}

func AnthropicToolDefs(defs []agentToolDefinition) []anthropic.ToolUnionParam {
	tools := make([]anthropic.ToolUnionParam, 0, len(defs))

	for _, def := range defs {
		tool := anthropic.ToolParam{
			Name:        def.Name,
			Description: anthropic.String(def.Description),
			InputSchema: anthropic.ToolInputSchemaParam{
				Type:       "object",
				Properties: def.Properties,
				Required:   def.Required,
			},
		}
		tools = append(tools, anthropic.ToolUnionParam{OfTool: &tool})
	}

	return tools
}
