package client

import (
	"fmt"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestGetMessagesStableKeepsPrefixAcrossChunkStep(t *testing.T) {
	state := &ClientState{Dialogue: &Dialogue{}}
	for i := 0; i < 10; i++ {
		state.AddMessage(schema.UserMessage(fmt.Sprintf("msg-%d", i)))
	}

	// From 10 to 15 messages with targetCount=10, chunkStep=6, the oldest message stays msg-0.
	for total := 10; total <= 15; total++ {
		if total > 10 {
			state.AddMessage(schema.UserMessage(fmt.Sprintf("msg-%d", total-1)))
		}
		msgs := state.GetMessagesStable(10, 6)
		if len(msgs) != total {
			t.Fatalf("total=%d: expected %d messages, got %d", total, total, len(msgs))
		}
		if msgs[0].Content != "msg-0" {
			t.Fatalf("total=%d: expected stable prefix starting at msg-0, got %q", total, msgs[0].Content)
		}
	}

	// At 16 messages (excess=6), it drops one chunk of 6 messages at once -> starts at msg-6.
	state.AddMessage(schema.UserMessage("msg-15"))
	msgs := state.GetMessagesStable(10, 6)
	if len(msgs) != 10 {
		t.Fatalf("total=16: expected 10 messages after chunk drop, got %d", len(msgs))
	}
	if msgs[0].Content != "msg-6" {
		t.Fatalf("total=16: expected new stable prefix starting at msg-6, got %q", msgs[0].Content)
	}

	// Next 5 messages (17..21) keep starting at msg-6.
	for total := 17; total <= 21; total++ {
		state.AddMessage(schema.UserMessage(fmt.Sprintf("msg-%d", total-1)))
		msgs = state.GetMessagesStable(10, 6)
		if msgs[0].Content != "msg-6" {
			t.Fatalf("total=%d: expected stable prefix starting at msg-6, got %q", total, msgs[0].Content)
		}
	}
}
