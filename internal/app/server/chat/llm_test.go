package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	data_client "xiaozhi-esp32-server-golang/internal/data/client"
	config_types "xiaozhi-esp32-server-golang/internal/domain/config/types"
	"xiaozhi-esp32-server-golang/internal/domain/speaker"

	"github.com/cloudwego/eino/schema"
	mcp_go "github.com/mark3labs/mcp-go/mcp"
)

func TestHandleToolResultAcceptsPlainText(t *testing.T) {
	manager := &LLMManager{}

	result, ok := manager.handleToolResult("普通文本返回")
	if !ok {
		t.Fatal("expected plain text tool result to be accepted")
	}

	if result.IsError {
		t.Fatal("expected plain text tool result not to be marked as error")
	}

	if len(result.Content) != 1 {
		t.Fatalf("expected 1 content item, got %d", len(result.Content))
	}

	textContent, ok := result.Content[0].(mcp_go.TextContent)
	if !ok {
		t.Fatalf("expected text content, got %T", result.Content[0])
	}

	if textContent.Text != "普通文本返回" {
		t.Fatalf("expected original text to be preserved, got %q", textContent.Text)
	}
}

func TestHandleToolResultAcceptsMCPJSON(t *testing.T) {
	manager := &LLMManager{}

	result, ok := manager.handleToolResult(`{"content":[{"type":"text","text":"json返回"}],"isError":false}`)
	if !ok {
		t.Fatal("expected MCP JSON tool result to be accepted")
	}

	if len(result.Content) != 1 {
		t.Fatalf("expected 1 content item, got %d", len(result.Content))
	}

	textContent, ok := result.Content[0].(mcp_go.TextContent)
	if !ok {
		t.Fatalf("expected text content, got %T", result.Content[0])
	}

	if textContent.Text != "json返回" {
		t.Fatalf("expected parsed text content, got %q", textContent.Text)
	}
}

func TestGetMessagesUsesToolRoundMessagesInNoneMode(t *testing.T) {
	manager := newTestLLMManager(data_client.MemoryModeNone)
	user := schema.UserMessage("帮我查一下上海天气")
	assistant := schema.AssistantMessage("", []schema.ToolCall{
		{
			ID:   "call_weather_1",
			Type: "function",
			Function: schema.FunctionCall{
				Name:      "get_weather",
				Arguments: `{"city":"Shanghai"}`,
			},
		},
	})
	toolMsg := schema.ToolMessage("上海今天多云，22度", "call_weather_1")

	ctx := appendToolRoundMessagesToContext(context.Background(), []*schema.Message{user, assistant, toolMsg})
	messages := manager.GetMessages(ctx, nil, 10, nil)

	if len(messages) != 4 {
		t.Fatalf("expected system + 3 tool-round messages, got %d", len(messages))
	}
	if messages[1].Role != schema.User || messages[1].Content != user.Content {
		t.Fatalf("expected tool-round user message to be forwarded, got role=%s content=%q", messages[1].Role, messages[1].Content)
	}
	if messages[2].Role != schema.Assistant || len(messages[2].ToolCalls) != 1 || messages[2].ToolCalls[0].ID != "call_weather_1" {
		t.Fatalf("expected assistant tool call message to be forwarded, got %+v", messages[2])
	}
	if messages[3].Role != schema.Tool || messages[3].ToolCallID != "call_weather_1" || messages[3].Content != toolMsg.Content {
		t.Fatalf("expected tool result message to be forwarded, got %+v", messages[3])
	}
}

func TestAppendToolRoundMessagesAccumulatesInOrder(t *testing.T) {
	user := schema.UserMessage("帮我订闹钟")
	assistant := schema.AssistantMessage("", []schema.ToolCall{
		{
			ID:   "call_alarm_1",
			Type: "function",
			Function: schema.FunctionCall{
				Name:      "set_alarm",
				Arguments: `{"time":"07:30"}`,
			},
		},
	})
	toolMsg := schema.ToolMessage("闹钟已设置为早上7点半", "call_alarm_1")

	ctx := context.Background()
	ctx = appendToolRoundMessagesToContext(ctx, []*schema.Message{user})
	ctx = appendToolRoundMessagesToContext(ctx, []*schema.Message{assistant, toolMsg})

	messages := toolRoundMessagesFromContext(ctx)
	if len(messages) != 3 {
		t.Fatalf("expected 3 accumulated tool-round messages, got %d", len(messages))
	}
	if messages[0].Role != schema.User || messages[1].Role != schema.Assistant || messages[2].Role != schema.Tool {
		t.Fatalf("expected user -> assistant -> tool order, got roles %s -> %s -> %s", messages[0].Role, messages[1].Role, messages[2].Role)
	}
}

func TestGetMessagesIgnoresToolRoundMessagesOutsideNoneMode(t *testing.T) {
	manager := newTestLLMManager(data_client.MemoryModeShort)
	historyUser := schema.UserMessage("历史消息")
	manager.clientState.AddMessage(historyUser)

	ctx := appendToolRoundMessagesToContext(context.Background(), []*schema.Message{
		schema.UserMessage("工具链临时消息"),
	})
	messages := manager.GetMessages(ctx, nil, 10, nil)

	if len(messages) != 2 {
		t.Fatalf("expected system + history message, got %d", len(messages))
	}
	if messages[1].Content != historyUser.Content {
		t.Fatalf("expected short memory mode to keep dialogue history, got %q", messages[1].Content)
	}
}

func TestTTSTurnTrackerWaitBlocksUntilAllDone(t *testing.T) {
	tracker := newTTSTurnTracker()
	done1 := tracker.Add()
	done2 := tracker.Add()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- tracker.Wait(ctx)
	}()

	select {
	case err := <-waitDone:
		t.Fatalf("wait returned too early: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	done1(nil)

	select {
	case err := <-waitDone:
		t.Fatalf("wait returned before final TTS item completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	done2(nil)

	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("wait returned unexpected error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not return after all TTS items completed")
	}
}

func TestTTSTurnTrackerWaitHonorsContextCancellation(t *testing.T) {
	tracker := newTTSTurnTracker()
	_ = tracker.Add()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := tracker.Wait(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
}

func TestWaitForTTSTurnDrainIfRootSkipsNestedContexts(t *testing.T) {
	ctx := ensureTTSTurnTrackerInContext(context.Background())
	tracker := ttsTurnTrackerFromContext(ctx)
	if tracker == nil {
		t.Fatal("expected tracker to be stored in context")
	}

	done := tracker.Add()
	defer done(nil)

	nestedCtx := context.WithValue(ctx, "nest", 2)
	waitCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if err := waitForTTSTurnDrainIfRoot(nestedCtx); err != nil {
		t.Fatalf("expected nested context wait to be skipped, got %v", err)
	}

	rootWaitDone := make(chan error, 1)
	go func() {
		rootWaitDone <- waitForTTSTurnDrainIfRoot(context.WithValue(ctx, "nest", 1))
	}()

	select {
	case err := <-rootWaitDone:
		t.Fatalf("root wait returned before TTS item completion: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	done(nil)

	select {
	case err := <-rootWaitDone:
		if err != nil {
			t.Fatalf("root wait returned unexpected error: %v", err)
		}
	case <-waitCtx.Done():
		t.Fatal("root wait did not finish after TTS item completion")
	}
}

func TestGetMessagesKeepsStaticSystemPromptAndDefersDynamicContext(t *testing.T) {
	manager := newTestLLMManager(data_client.MemoryModeShort)
	manager.clientState.DeviceConfig.VoiceIdentify = map[string]config_types.SpeakerGroupInfo{
		"Hung": {Name: "Hung", Prompt: "Người nói là anh Hùng"},
	}

	user1 := schema.UserMessage("Hôm nay trời thế nào?")
	msgs1 := manager.GetMessages(context.Background(), user1, 10, &speaker.IdentifyResult{
		Identified:  true,
		SpeakerName: "Hung",
	})

	user2 := schema.UserMessage("Kể một câu chuyện vui đi")
	msgs2 := manager.GetMessages(context.Background(), user2, 10, nil)

	if len(msgs1) != 2 || len(msgs2) != 2 {
		t.Fatalf("expected 2 messages each, got %d and %d", len(msgs1), len(msgs2))
	}

	// System prompt must stay identical across turns (no per-second clock, no speaker prompt).
	if msgs1[0].Content != msgs2[0].Content {
		t.Fatalf("expected static system prompt to match across turns:\n1=%q\n2=%q", msgs1[0].Content, msgs2[0].Content)
	}
	if strings.Contains(msgs1[0].Content, "当前时间和日期:") {
		t.Fatalf("expected system prompt not to contain per-second timestamp, got %q", msgs1[0].Content)
	}
	if strings.Contains(msgs1[0].Content, "Người nói là anh Hùng") {
		t.Fatalf("expected speaker prompt to be deferred out of system prompt, got %q", msgs1[0].Content)
	}

	// Dynamic context must be attached to the outgoing cloned user message without mutating original.
	if !strings.Contains(msgs1[1].Content, "Người nói là anh Hùng") || !strings.Contains(msgs1[1].Content, "当前时间:") {
		t.Fatalf("expected dynamic context in outgoing user message, got %q", msgs1[1].Content)
	}
	if user1.Content != "Hôm nay trời thế nào?" {
		t.Fatalf("expected original userMessage not to be mutated, got %q", user1.Content)
	}
}

func newTestLLMManager(memoryMode string) *LLMManager {
	return &LLMManager{
		clientState: &data_client.ClientState{
			Dialogue: &data_client.Dialogue{},
			DeviceConfig: config_types.UConfig{
				MemoryMode: memoryMode,
			},
			SystemPrompt: "你是一个测试助手",
		},
	}
}
