package ai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/qzytwway/mplatform/pkg/cluster"
	"github.com/qzytwway/mplatform/pkg/common"
	"github.com/qzytwway/mplatform/pkg/kube"
	"github.com/qzytwway/mplatform/pkg/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// scriptedModel answers each request with the next message of a script, and
// keeps what it was asked.
type scriptedModel struct {
	script []AgentMessage
	// streams are the pieces it streams before each message.
	streams  []streamedPiece
	err      error
	requests []providerRequest
}

func (m *scriptedModel) Stream(_ context.Context, request providerRequest, streamed func(blockType, text string)) (AgentMessage, error) {
	m.requests = append(m.requests, request)
	for _, piece := range m.streams {
		streamed(piece.block, piece.text)
	}
	if m.err != nil {
		return AgentMessage{}, m.err
	}
	// The last message repeats, for a model that never stops calling tools.
	next := m.script[min(len(m.requests), len(m.script))-1]
	return next, nil
}

func says(text string) AgentMessage {
	return AgentMessage{Role: messageRoleAssistant, Content: []ContentBlock{{Type: contentBlockText, Text: text}}}
}

func calls(name string, args map[string]interface{}) AgentMessage {
	return AgentMessage{Role: messageRoleAssistant, Content: []ContentBlock{
		{Type: contentBlockToolCall, ToolCallID: "call-1", ToolName: name, Arguments: args},
	}}
}

var askWhichNamespace = calls(requestChoiceTool, map[string]interface{}{
	"name":  "namespace",
	"title": "Which namespace?",
	"options": []interface{}{
		map[string]interface{}{"label": "default", "value": "default"},
		map[string]interface{}{"label": "kube-system", "value": "kube-system"},
	},
})

// conversation drives an Agent as the chat routes do, collecting its events.
type conversation struct {
	t      *testing.T
	agent  *Agent
	model  *scriptedModel
	events []AgentEvent
}

// newConversation is a conversation with a scripted model in a cluster that
// holds one config map, with pending sessions kept in a database of its own.
func newConversation(t *testing.T, script ...AgentMessage) *conversation {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	// One connection, so the cleanup a save starts in the background reads
	// the same in-memory database.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.PendingSession{}); err != nil {
		t.Fatal(err)
	}
	model.DB = db

	configMap := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "app-config", Namespace: "default"}}
	scripted := &scriptedModel{script: script}
	return &conversation{t: t, model: scripted, agent: &Agent{
		providerName: "test",
		provider:     scripted,
		model:        "test-model",
		cs:           &cluster.ClientSet{Name: "test", K8sClient: &kube.K8sClient{Client: fake.NewClientBuilder().WithObjects(configMap).Build()}},
	}}
}

func chatContext(userID uint, roles ...common.Role) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/ai/chat", nil)
	c.Set("user", model.User{Model: model.Model{ID: userID}, Username: "alice", Roles: roles})
	return c
}

func (c *conversation) ask(ctx *gin.Context, question string) {
	c.events = nil
	c.agent.ProcessChat(ctx, &ChatRequest{Messages: []AgentMessage{
		{Role: messageRoleUser, Content: []ContentBlock{{Type: contentBlockText, Text: question}}},
	}}, func(event AgentEvent) { c.events = append(c.events, event) })
}

func (c *conversation) answer(ctx *gin.Context, sessionID, action string, values map[string]interface{}) error {
	c.events = nil
	return c.agent.ContinuePending(ctx, sessionID, action, values, func(event AgentEvent) { c.events = append(c.events, event) })
}

func (c *conversation) eventTypes() []string {
	types := make([]string, 0, len(c.events))
	for _, event := range c.events {
		types = append(types, event.Type)
	}
	return types
}

// toolResult is the one tool result of the last turn.
func (c *conversation) toolResult() ToolResult {
	c.t.Helper()
	for _, event := range c.events {
		if data, ok := event.Data.(ToolResultEvent); ok {
			return data.ToolResult
		}
	}
	c.t.Fatalf("no tool result among %v", c.eventTypes())
	return ToolResult{}
}

// pendingSessionID is the session the last turn paused on.
func (c *conversation) pendingSessionID() string {
	c.t.Helper()
	for _, event := range c.events {
		if data, ok := event.Data.(InputRequiredEvent); ok {
			return data.SessionID
		}
	}
	c.t.Fatalf("the conversation did not pause: %v", c.eventTypes())
	return ""
}

// lastToolMessage is what the model was last told its tools returned.
func (c *conversation) lastToolMessage() string {
	c.t.Helper()
	messages := c.model.requests[len(c.model.requests)-1].Messages
	last := messages[len(messages)-1]
	if last.Role != messageRoleTool || len(last.Content) != 1 {
		c.t.Fatalf("the model was last sent %+v, want one tool result", last)
	}
	return last.Content[0].Text
}

func assertEvents(t *testing.T, c *conversation, want ...string) {
	t.Helper()
	if got := c.eventTypes(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestConversationShowsTheAnswerAsItArrives(t *testing.T) {
	c := newConversation(t, says("All good."))
	c.model.streams = []streamedPiece{{contentBlockThinking, "hm"}, {contentBlockText, "All "}, {contentBlockText, "good."}}

	c.ask(chatContext(1, allPermissionsRole), "How is the cluster?")

	assertEvents(t, c, "message_delta", "message_delta", "message_delta", "message_end")
	want := []interface{}{
		MessageDeltaEvent{BlockType: contentBlockThinking, Content: "hm"},
		MessageDeltaEvent{BlockType: contentBlockText, Content: "All "},
		MessageDeltaEvent{BlockType: contentBlockText, Content: "good."},
	}
	for i, data := range want {
		if c.events[i].Data != data {
			t.Fatalf("event %d = %+v, want %+v", i, c.events[i].Data, data)
		}
	}
}

func TestConversationAnswersWithoutTools(t *testing.T) {
	c := newConversation(t, says("All good."))

	c.ask(chatContext(1, allPermissionsRole), "How is the cluster?")

	assertEvents(t, c, "message_end")
	if len(c.model.requests) != 1 {
		t.Fatalf("the model was asked %d times, want once", len(c.model.requests))
	}
}

func TestConversationRunsAToolAndTellsTheModel(t *testing.T) {
	c := newConversation(t,
		calls("get_resource", map[string]interface{}{"kind": "ConfigMap", "name": "app-config", "namespace": "default"}),
		says("It exists."))

	c.ask(chatContext(1, allPermissionsRole), "Is there an app-config?")

	assertEvents(t, c, "message_end", "tool_call", "tool_result", "message_end")
	if result := c.toolResult(); result.IsError || !strings.Contains(result.Content, "app-config") {
		t.Fatalf("tool result = %+v, want the config map", result)
	}
	if told := c.lastToolMessage(); !strings.Contains(told, "app-config") {
		t.Fatalf("the model was told %q, want the config map", told)
	}
}

// What the user may not read, or what is not a Tool at all, is refused and
// the model is told so; the conversation goes on.
func TestConversationRefusesWhatItMayNotDo(t *testing.T) {
	tests := []struct {
		name  string
		call  AgentMessage
		roles []common.Role
		want  string
	}{
		{
			name: "a resource the user may not read",
			call: calls("get_resource", map[string]interface{}{"kind": "ConfigMap", "name": "app-config", "namespace": "default"}),
			want: "Forbidden:",
		},
		{
			name:  "a command in a Pod, which the AI Assistant no longer runs",
			call:  calls("exec_in_pod", map[string]interface{}{"name": "api", "namespace": "default", "command": []interface{}{"rm", "-rf", "/"}, "timeout_seconds": float64(5)}),
			roles: []common.Role{allPermissionsRole},
			want:  "Unknown tool: exec_in_pod",
		},
		{
			name:  "arguments the model garbled",
			call:  AgentMessage{Role: messageRoleAssistant, Content: []ContentBlock{{Type: contentBlockToolCall, ToolCallID: "call-1", ToolName: "get_resource", ArgumentError: "unexpected end of JSON input"}}},
			roles: []common.Role{allPermissionsRole},
			want:  "Failed to parse arguments:",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newConversation(t, tt.call, says("I could not."))

			c.ask(chatContext(1, tt.roles...), "Do it.")

			assertEvents(t, c, "message_end", "tool_call", "tool_result", "message_end")
			if result := c.toolResult(); !result.IsError || !strings.HasPrefix(result.Content, tt.want) {
				t.Fatalf("tool result = %+v, want an error starting %q", result, tt.want)
			}
			if told := c.lastToolMessage(); !strings.HasPrefix(told, tt.want) {
				t.Fatalf("the model was told %q, want %q", told, tt.want)
			}
		})
	}
}

func TestConversationWaitsForTheUsersAnswer(t *testing.T) {
	c := newConversation(t, askWhichNamespace, says("Looking at kube-system."))
	alice := chatContext(1, allPermissionsRole)

	c.ask(alice, "Check my pods.")

	assertEvents(t, c, "message_end", "tool_call", "input_required")
	if len(c.model.requests) != 1 {
		t.Fatalf("the model was asked %d times before the user answered, want once", len(c.model.requests))
	}
	sessionID := c.pendingSessionID()

	if err := c.answer(alice, sessionID, continuationSubmit, map[string]interface{}{"namespace": "kube-system"}); err != nil {
		t.Fatal(err)
	}

	assertEvents(t, c, "tool_result", "message_end")
	if told := c.lastToolMessage(); !strings.Contains(told, "kube-system") {
		t.Fatalf("the model was told %q, want the chosen namespace", told)
	}
	if err := c.answer(alice, sessionID, continuationSubmit, map[string]interface{}{"namespace": "default"}); err == nil {
		t.Fatal("the same question was answered twice")
	}
}

func TestConversationGoesOnWhenTheUserDeclinesToAnswer(t *testing.T) {
	c := newConversation(t, askWhichNamespace, says("Then I will check every namespace."))
	alice := chatContext(1, allPermissionsRole)
	c.ask(alice, "Check my pods.")

	if err := c.answer(alice, c.pendingSessionID(), continuationDeny, nil); err != nil {
		t.Fatal(err)
	}

	assertEvents(t, c, "tool_result", "message_end")
	if result := c.toolResult(); !result.IsError || result.Content != "User denied the requested action" {
		t.Fatalf("tool result = %+v, want the denial", result)
	}
}

// A question can only be answered by who was asked, in the cluster and with
// the model it was asked from, and only with an answer it offered.
func TestConversationRefusesAnAnswerThatIsNotItsOwn(t *testing.T) {
	alice := chatContext(1, allPermissionsRole)
	tests := []struct {
		name   string
		answer func(c *conversation, sessionID string) error
	}{
		{name: "from another user", answer: func(c *conversation, sessionID string) error {
			return c.answer(chatContext(2, allPermissionsRole), sessionID, continuationSubmit, map[string]interface{}{"namespace": "default"})
		}},
		{name: "in another cluster", answer: func(c *conversation, sessionID string) error {
			c.agent.cs = &cluster.ClientSet{Name: "other"}
			return c.answer(alice, sessionID, continuationSubmit, map[string]interface{}{"namespace": "default"})
		}},
		{name: "after the model was changed", answer: func(c *conversation, sessionID string) error {
			c.agent.model = "another-model"
			return c.answer(alice, sessionID, continuationSubmit, map[string]interface{}{"namespace": "default"})
		}},
		{name: "with an option that was not offered", answer: func(c *conversation, sessionID string) error {
			return c.answer(alice, sessionID, continuationSubmit, map[string]interface{}{"namespace": "prod"})
		}},
		{name: "to a question that was never asked", answer: func(c *conversation, _ string) error {
			return c.answer(alice, "no-such-session", continuationSubmit, map[string]interface{}{"namespace": "default"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newConversation(t, askWhichNamespace, says("Done."))
			c.ask(alice, "Check my pods.")
			sessionID := c.pendingSessionID()

			err := tt.answer(c, sessionID)

			if err == nil {
				t.Fatal("the answer was taken")
			}
			if len(c.events) != 0 || len(c.model.requests) != 1 {
				t.Fatalf("a refused answer went on: events %v, model asked %d times", c.eventTypes(), len(c.model.requests))
			}
		})
	}
}

func TestConversationStopsOnErrors(t *testing.T) {
	loop := calls("get_resource", map[string]interface{}{"kind": "ConfigMap", "name": "app-config", "namespace": "default"})
	tests := []struct {
		name  string
		model *scriptedModel
		want  string
		asked int
	}{
		{name: "the model fails", model: &scriptedModel{err: errors.New("overloaded")}, want: "AI error: overloaded", asked: 1},
		{name: "the model says nothing", model: &scriptedModel{script: []AgentMessage{{Role: messageRoleAssistant}}}, want: "AI returned no content", asked: 1},
		{name: "the model never stops calling tools", model: &scriptedModel{script: []AgentMessage{loop}}, want: "Too many tool calling iterations", asked: maxAgentIterations},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newConversation(t)
			c.model, c.agent.provider = tt.model, tt.model

			c.ask(chatContext(1, allPermissionsRole), "Hello?")

			last := c.events[len(c.events)-1]
			if data, ok := last.Data.(ErrorEvent); !ok || data.Message != tt.want {
				t.Fatalf("last event = %+v, want the error %q", last, tt.want)
			}
			if len(tt.model.requests) != tt.asked {
				t.Fatalf("the model was asked %d times, want %d", len(tt.model.requests), tt.asked)
			}
		})
	}
}
