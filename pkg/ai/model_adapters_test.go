package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests run each language model adapter whole, against a server that
// answers as its provider does. The streams are written by hand from the
// providers' documented formats; none was recorded from a provider.

// modelServer answers every request with one status and stream, and keeps the
// bodies it was sent.
type modelServer struct {
	*httptest.Server
	requests []map[string]any
}

func newModelServer(t *testing.T, status int, stream string) *modelServer {
	t.Helper()
	server := &modelServer{}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var body map[string]any
		assert.NoError(t, json.Unmarshal(raw, &body))
		server.requests = append(server.requests, body)
		if status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
		} else {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		_, _ = io.WriteString(w, stream)
	}))
	t.Cleanup(server.Close)
	return server
}

// openAIStream is the chunks of a chat completion as OpenAI streams them.
func openAIStream(chunks ...string) string {
	var stream strings.Builder
	for _, chunk := range chunks {
		stream.WriteString("data: " + chunk + "\n\n")
	}
	stream.WriteString("data: [DONE]\n\n")
	return stream.String()
}

// openAIDelta is a chunk whose only choice carries delta.
func openAIDelta(delta string) string {
	return `{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":` + delta + `}]}`
}

// openAIFinish is the chunk that ends a choice.
func openAIFinish(reason string) string {
	return `{"id":"c","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"` + reason + `"}]}`
}

// anthropicStream is the events of a message as Anthropic streams them, each
// under the event name its type gives it.
func anthropicStream(t *testing.T, events ...string) string {
	t.Helper()
	var stream strings.Builder
	for _, event := range events {
		var typed struct {
			Type string `json:"type"`
		}
		require.NoError(t, json.Unmarshal([]byte(event), &typed), event)
		stream.WriteString("event: " + typed.Type + "\ndata: " + event + "\n\n")
	}
	return stream.String()
}

const (
	anthropicStart = `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}}`
	anthropicStop  = `{"type":"message_stop"}`
)

func anthropicEnd(reason string) string {
	return `{"type":"message_delta","delta":{"stop_reason":"` + reason + `","stop_sequence":null},"usage":{"output_tokens":2}}`
}

func openAIModel(t *testing.T, server *modelServer) modelProvider {
	t.Helper()
	client, err := NewOpenAIClient(&RuntimeConfig{Enabled: true, Provider: model.GeneralAIProviderOpenAI, APIKey: "test", BaseURL: server.URL})
	require.NoError(t, err)
	return &openAIProvider{client: client}
}

func anthropicModel(t *testing.T, server *modelServer) modelProvider {
	t.Helper()
	client, err := NewAnthropicClient(&RuntimeConfig{Enabled: true, Provider: model.GeneralAIProviderAnthropic, APIKey: "test", BaseURL: server.URL})
	require.NoError(t, err)
	return &anthropicProvider{client: client}
}

// streamedPiece is a piece of the answer a model streamed, as the user
// watches it arrive.
type streamedPiece struct{ block, text string }

// collectInto is a Stream callback that appends each piece to pieces.
func collectInto(pieces *[]streamedPiece) func(blockType, text string) {
	return func(blockType, text string) { *pieces = append(*pieces, streamedPiece{blockType, text}) }
}

// jsonField reads a nested field of a decoded JSON body by map keys and list
// indexes, failing the test when it is not there.
func jsonField(t *testing.T, value any, keys ...any) any {
	t.Helper()
	for _, key := range keys {
		switch key := key.(type) {
		case string:
			object, ok := value.(map[string]any)
			require.True(t, ok, "%v is not an object at %v", value, key)
			value = object[key]
		case int:
			list, ok := value.([]any)
			require.True(t, ok, "%v is not a list at %v", value, key)
			require.Greater(t, len(list), key, "%v", list)
			value = list[key]
		}
	}
	return value
}

func toolCallBlock(id, name, raw string, args map[string]interface{}) ContentBlock {
	return ContentBlock{Type: contentBlockToolCall, ToolCallID: id, ToolName: name, RawArguments: raw, Arguments: args}
}

func TestOpenAIModelReadsWhatItStreams(t *testing.T) {
	tests := []struct {
		name   string
		chunks []string
		blocks []ContentBlock
		heard  []streamedPiece
		stop   string
	}{
		{
			name:   "text in pieces",
			chunks: []string{openAIDelta(`{"role":"assistant","content":"Hel"}`), openAIDelta(`{"content":"lo"}`), openAIFinish("stop")},
			blocks: []ContentBlock{{Type: contentBlockText, Text: "Hello"}},
			heard:  []streamedPiece{{contentBlockText, "Hel"}, {contentBlockText, "lo"}},
			stop:   "stop",
		},
		{
			name:   "its reasoning before its answer",
			chunks: []string{openAIDelta(`{"reasoning_content":"the pod "}`), openAIDelta(`{"reasoning_content":"is pending"}`), openAIDelta(`{"content":"It waits."}`), openAIFinish("stop")},
			blocks: []ContentBlock{{Type: contentBlockThinking, Text: "the pod is pending"}, {Type: contentBlockText, Text: "It waits."}},
			heard:  []streamedPiece{{contentBlockThinking, "the pod "}, {contentBlockThinking, "is pending"}, {contentBlockText, "It waits."}},
			stop:   "stop",
		},
		{
			// Providers do not agree on the field's name.
			name:   "reasoning under another provider's name",
			chunks: []string{openAIDelta(`{"reasoning":"hm"}`), openAIDelta(`{"content":"Yes."}`), openAIFinish("stop")},
			blocks: []ContentBlock{{Type: contentBlockThinking, Text: "hm"}, {Type: contentBlockText, Text: "Yes."}},
			heard:  []streamedPiece{{contentBlockThinking, "hm"}, {contentBlockText, "Yes."}},
			stop:   "stop",
		},
		{
			name: "two tool calls whose arguments arrive interleaved",
			chunks: []string{
				openAIDelta(`{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"get_resource","arguments":"{\"kind\":"}},{"index":1,"id":"call_b","type":"function","function":{"name":"list_resources","arguments":""}}]}`),
				openAIDelta(`{"tool_calls":[{"index":1,"function":{"arguments":"{\"kind\":\"Pod\"}"}}]}`),
				openAIDelta(`{"tool_calls":[{"index":0,"function":{"arguments":"\"Node\"}"}}]}`),
				openAIFinish("tool_calls"),
			},
			blocks: []ContentBlock{
				toolCallBlock("call_a", "get_resource", `{"kind":"Node"}`, map[string]interface{}{"kind": "Node"}),
				toolCallBlock("call_b", "list_resources", `{"kind":"Pod"}`, map[string]interface{}{"kind": "Pod"}),
			},
			stop: "tool_calls",
		},
		{
			name: "what it says before the tool it calls",
			chunks: []string{
				openAIDelta(`{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"list_clusters","arguments":"{}"}}]}`),
				openAIDelta(`{"content":"Checking."}`),
				openAIFinish("tool_calls"),
			},
			blocks: []ContentBlock{{Type: contentBlockText, Text: "Checking."}, toolCallBlock("call_a", "list_clusters", "{}", map[string]interface{}{})},
			heard:  []streamedPiece{{contentBlockText, "Checking."}},
			stop:   "tool_calls",
		},
		{
			name:   "a tool call without an id or arguments",
			chunks: []string{openAIDelta(`{"tool_calls":[{"index":0,"type":"function","function":{"name":"list_clusters"}}]}`), openAIFinish("tool_calls")},
			blocks: []ContentBlock{toolCallBlock("tool_call_0", "list_clusters", "", map[string]interface{}{})},
			stop:   "tool_calls",
		},
		{
			name:   "a refusal when it said nothing else",
			chunks: []string{openAIDelta(`{"refusal":"I can't "}`), openAIDelta(`{"refusal":"do that."}`), openAIFinish("stop")},
			blocks: []ContentBlock{{Type: contentBlockText, Text: "I can't do that."}},
			heard:  []streamedPiece{{contentBlockText, "I can't do that."}},
			stop:   "stop",
		},
		{
			name:   "its answer over a refusal",
			chunks: []string{openAIDelta(`{"content":"Done.","refusal":"no"}`), openAIFinish("stop")},
			blocks: []ContentBlock{{Type: contentBlockText, Text: "Done."}},
			heard:  []streamedPiece{{contentBlockText, "Done."}},
			stop:   "stop",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newModelServer(t, http.StatusOK, openAIStream(tt.chunks...))
			var heard []streamedPiece

			message, err := openAIModel(t, server).Stream(context.Background(), providerRequest{Model: "m", MaxTokens: 64}, collectInto(&heard))

			require.NoError(t, err)
			assert.Equal(t, messageRoleAssistant, message.Role)
			assert.Equal(t, tt.blocks, message.Content)
			assert.Equal(t, tt.heard, heard)
			assert.Equal(t, tt.stop, message.StopReason)
		})
	}
}

func TestOpenAIModelReportsArgumentsItCannotRead(t *testing.T) {
	server := newModelServer(t, http.StatusOK, openAIStream(
		openAIDelta(`{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"get_resource","arguments":"{\"kind\":"}}]}`),
		openAIFinish("length"),
	))

	message, err := openAIModel(t, server).Stream(context.Background(), providerRequest{Model: "m", MaxTokens: 64}, func(string, string) {})

	require.NoError(t, err)
	require.Len(t, message.Content, 1)
	call := message.Content[0]
	assert.Equal(t, `{"kind":`, call.RawArguments)
	assert.Nil(t, call.Arguments)
	assert.NotEmpty(t, call.ArgumentError)
}

func TestOpenAIModelFailsWithItsProvider(t *testing.T) {
	// A status the client does not retry.
	server := newModelServer(t, http.StatusBadRequest, `{"error":{"message":"unknown model","type":"invalid_request_error"}}`)

	_, err := openAIModel(t, server).Stream(context.Background(), providerRequest{Model: "m", MaxTokens: 64}, func(string, string) {})

	require.ErrorContains(t, err, "unknown model")
	assert.Len(t, server.requests, 1)
}

// toolConversation is a chat that used a Tool, as the next request sends it back.
func toolConversation() providerRequest {
	return providerRequest{
		SystemPrompt: "Be brief.",
		Model:        "m",
		MaxTokens:    64,
		Tools: []agentToolDefinition{{
			Name:        "get_resource",
			Description: "Reads one resource.",
			Properties:  map[string]any{"kind": map[string]any{"type": "string"}},
			Required:    []string{"kind"},
		}},
		Messages: []AgentMessage{
			{Role: messageRoleUser, Content: []ContentBlock{{Type: contentBlockText, Text: "Why is it pending?"}}},
			{Role: messageRoleAssistant, Content: []ContentBlock{
				{Type: contentBlockThinking, Text: "look at the pod", Signature: "sig"},
				{Type: contentBlockThinking, Text: "unsigned"},
				{Type: contentBlockRedactedThinking, Data: "opaque"},
				{Type: contentBlockText, Text: "Checking."},
				// Spaced as no marshalling would: the model's own text goes back.
				toolCallBlock("call_a", "get_resource", `{"kind": "Pod"}`, map[string]interface{}{"kind": "Pod"}),
			}},
			{Role: messageRoleTool, Content: []ContentBlock{
				{Type: contentBlockToolResult, ToolCallID: "call_a", ToolName: "get_resource", Text: "forbidden", IsError: true},
			}},
			// Thinking without a signature is all this one holds.
			{Role: messageRoleAssistant, Content: []ContentBlock{{Type: contentBlockThinking, Text: "unsigned"}}},
		},
	}
}

func TestOpenAIModelIsSentTheConversation(t *testing.T) {
	server := newModelServer(t, http.StatusOK, openAIStream(openAIDelta(`{"content":"ok"}`), openAIFinish("stop")))

	_, err := openAIModel(t, server).Stream(context.Background(), toolConversation(), func(string, string) {})

	require.NoError(t, err)
	require.Len(t, server.requests, 1)
	body := server.requests[0]
	assert.Equal(t, "m", body["model"])
	assert.Equal(t, true, body["stream"])
	assert.InDelta(t, 64, body["max_completion_tokens"], 0)
	assert.Equal(t, "auto", body["tool_choice"])
	assert.Equal(t, map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "get_resource",
			"description": "Reads one resource.",
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{"kind": map[string]any{"type": "string"}},
				"required":   []any{"kind"},
			},
		},
	}, jsonField(t, body, "tools", 0))
	assert.Equal(t, map[string]any{"role": "system", "content": "Be brief."}, jsonField(t, body, "messages", 0))
	assert.Equal(t, map[string]any{"role": "user", "content": "Why is it pending?"}, jsonField(t, body, "messages", 1))
	assert.Equal(t, map[string]any{
		"role":    "assistant",
		"content": "Checking.",
		// What the adapter does today, not a decision: every thinking block,
		// unsigned ones too, joined with nothing between them.
		"reasoning_content": "look at the podunsigned",
		"tool_calls": []any{map[string]any{
			"id":       "call_a",
			"type":     "function",
			"function": map[string]any{"name": "get_resource", "arguments": `{"kind": "Pod"}`},
		}},
	}, jsonField(t, body, "messages", 2))
	assert.Equal(t, map[string]any{"role": "tool", "tool_call_id": "call_a", "content": "forbidden"}, jsonField(t, body, "messages", 3))
}

func TestAnthropicModelReadsWhatItStreams(t *testing.T) {
	server := newModelServer(t, http.StatusOK, anthropicStream(t,
		anthropicStart,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"the pod "}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"is pending"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"opaque"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Check"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"ing."}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_a","name":"get_resource","input":{}}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"kind\":"}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"\"Pod\"}"}}`,
		`{"type":"content_block_stop","index":3}`,
		`{"type":"content_block_start","index":4,"content_block":{"type":"tool_use","id":"toolu_b","name":"list_clusters","input":{}}}`,
		`{"type":"content_block_stop","index":4}`,
		anthropicEnd("tool_use"),
		anthropicStop,
	))
	var heard []streamedPiece

	message, err := anthropicModel(t, server).Stream(context.Background(), providerRequest{Model: "m", MaxTokens: 64}, collectInto(&heard))

	require.NoError(t, err)
	assert.Equal(t, messageRoleAssistant, message.Role)
	assert.Equal(t, "tool_use", message.StopReason)
	assert.Equal(t, []ContentBlock{
		{Type: contentBlockThinking, Text: "the pod is pending", Signature: "sig"},
		{Type: contentBlockRedactedThinking, Data: "opaque"},
		{Type: contentBlockText, Text: "Checking."},
		toolCallBlock("toolu_a", "get_resource", `{"kind":"Pod"}`, map[string]interface{}{"kind": "Pod"}),
		toolCallBlock("toolu_b", "list_clusters", "{}", map[string]interface{}{}),
	}, message.Content)
	assert.Equal(t, []streamedPiece{
		{contentBlockThinking, "the pod "}, {contentBlockThinking, "is pending"},
		{contentBlockText, "Check"}, {contentBlockText, "ing."},
	}, heard)
}

func TestAnthropicModelFailsWithItsProvider(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		stream    string
		wantError string
	}{
		{
			// A status the client does not retry.
			name:      "refusing the request",
			status:    http.StatusBadRequest,
			stream:    `{"type":"error","error":{"type":"invalid_request_error","message":"unknown model"}}`,
			wantError: "unknown model",
		},
		{
			name:      "failing while it streams",
			status:    http.StatusOK,
			stream:    anthropicStream(t, anthropicStart, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`),
			wantError: "Overloaded",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newModelServer(t, tt.status, tt.stream)

			_, err := anthropicModel(t, server).Stream(context.Background(), providerRequest{Model: "m", MaxTokens: 64}, func(string, string) {})

			require.ErrorContains(t, err, tt.wantError)
			assert.Len(t, server.requests, 1)
		})
	}
}

// A thinking block may open with text of its own, before any delta.
func TestAnthropicModelStreamsThinkingABlockOpensWith(t *testing.T) {
	server := newModelServer(t, http.StatusOK, anthropicStream(t,
		anthropicStart,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"first ","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"then"}}`,
		`{"type":"content_block_stop","index":0}`,
		anthropicEnd("end_turn"),
		anthropicStop,
	))
	var heard []streamedPiece

	message, err := anthropicModel(t, server).Stream(context.Background(), providerRequest{Model: "m", MaxTokens: 64}, collectInto(&heard))

	require.NoError(t, err)
	assert.Equal(t, []ContentBlock{{Type: contentBlockThinking, Text: "first then"}}, message.Content)
	assert.Equal(t, []streamedPiece{{contentBlockThinking, "first "}, {contentBlockThinking, "then"}}, heard)
}

func TestAnthropicModelIsSentTheConversation(t *testing.T) {
	server := newModelServer(t, http.StatusOK, anthropicStream(t, anthropicStart, anthropicEnd("end_turn"), anthropicStop))

	_, err := anthropicModel(t, server).Stream(context.Background(), toolConversation(), func(string, string) {})

	require.NoError(t, err)
	require.Len(t, server.requests, 1)
	body := server.requests[0]
	assert.Equal(t, "m", body["model"])
	assert.Equal(t, true, body["stream"])
	assert.InDelta(t, 64, body["max_tokens"], 0)
	assert.Equal(t, map[string]any{"type": "auto"}, body["tool_choice"])
	assert.Equal(t, "Be brief.", jsonField(t, body, "system", 0, "text"))
	assert.Equal(t, map[string]any{
		"name":        "get_resource",
		"description": "Reads one resource.",
		"input_schema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"kind": map[string]any{"type": "string"}},
			"required":   []any{"kind"},
		},
	}, jsonField(t, body, "tools", 0))
	// The message that held only unsigned thinking is left out.
	require.Len(t, body["messages"], 3)
	assert.Equal(t, map[string]any{
		"role":    "user",
		"content": []any{map[string]any{"type": "text", "text": "Why is it pending?"}},
	}, jsonField(t, body, "messages", 0))
	assert.Equal(t, map[string]any{
		"role": "assistant",
		// Thinking goes back only with the signature that proves it.
		"content": []any{
			map[string]any{"type": "thinking", "thinking": "look at the pod", "signature": "sig"},
			map[string]any{"type": "redacted_thinking", "data": "opaque"},
			map[string]any{"type": "text", "text": "Checking."},
			map[string]any{"type": "tool_use", "id": "call_a", "name": "get_resource", "input": map[string]any{"kind": "Pod"}},
		},
	}, jsonField(t, body, "messages", 1))
	// A Tool's result goes back as the user's turn.
	assert.Equal(t, map[string]any{
		"role": "user",
		"content": []any{map[string]any{
			"type":        "tool_result",
			"tool_use_id": "call_a",
			"is_error":    true,
			"content":     []any{map[string]any{"type": "text", "text": "forbidden"}},
		}},
	}, jsonField(t, body, "messages", 2))
}

// A conversation that pauses for the user's answer is kept as JSON, which
// drops the empty arguments of a Tool called without any. A provider takes an
// object there and refuses null.
func TestModelsAreSentAnObjectForAToolCalledWithoutArguments(t *testing.T) {
	kept, err := json.Marshal(toolCallBlock("call_a", "list_clusters", "", map[string]interface{}{}))
	require.NoError(t, err)
	var resumed ContentBlock
	require.NoError(t, json.Unmarshal(kept, &resumed))
	require.Nil(t, resumed.Arguments)
	request := providerRequest{Model: "m", MaxTokens: 64, Messages: []AgentMessage{
		{Role: messageRoleUser, Content: []ContentBlock{{Type: contentBlockText, Text: "Which clusters?"}}},
		{Role: messageRoleAssistant, Content: []ContentBlock{resumed}},
	}}

	t.Run("openai", func(t *testing.T) {
		server := newModelServer(t, http.StatusOK, openAIStream(openAIDelta(`{"content":"ok"}`), openAIFinish("stop")))

		_, err := openAIModel(t, server).Stream(context.Background(), request, func(string, string) {})

		require.NoError(t, err)
		assert.Equal(t, "{}", jsonField(t, server.requests[0], "messages", 2, "tool_calls", 0, "function", "arguments"))
	})
	t.Run("anthropic", func(t *testing.T) {
		server := newModelServer(t, http.StatusOK, anthropicStream(t, anthropicStart, anthropicEnd("end_turn"), anthropicStop))

		_, err := anthropicModel(t, server).Stream(context.Background(), request, func(string, string) {})

		require.NoError(t, err)
		assert.Equal(t, map[string]any{}, jsonField(t, server.requests[0], "messages", 1, "content", 0, "input"))
	})
}
