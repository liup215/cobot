package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/liup215/cobot/types"
)

// TestBuildMessagesReplaysReasoningAcrossTurns pins the ONE reasoning policy:
// the model's own reasoning_content is replayed on EVERY assistant message in
// the history, not just the current turn.
//
// Two reasons, both load-bearing:
//   - DeepSeek's thinking mode REQUIRES previous turns' reasoning_content when
//     the request carries tools (400 otherwise);
//   - dropping it at the previous turn rewrote bytes in the middle of the
//     prompt on every new user message, which killed the provider prefix
//     cache from that point (the whole previous turn re-read at full price).
func TestBuildMessagesReplaysReasoningAcrossTurns(t *testing.T) {
	p := NewOpenAIProvider("k", "m", "http://example.invalid")
	msgs := []types.Message{
		{Role: types.RoleSystem, Content: "sys"},
		{Role: types.RoleUser, Content: "u1"},
		{Role: types.RoleAssistant, Content: "a1", ReasoningContent: "r1", ToolCalls: []types.ToolCall{{ID: "c1", Name: "t", Input: json.RawMessage(`{}`)}}},
		{Role: types.RoleTool, ToolCallID: "c1", Content: "tool out"},
		{Role: types.RoleAssistant, Content: "a2", ReasoningContent: "r2"},
		{Role: types.RoleUser, Content: "u2"},
	}
	got := p.buildMessages(&MessageRequest{Messages: msgs})

	var assistantReasoning []string
	for _, m := range got {
		if m.Role == "assistant" && m.ReasoningContent != "" {
			assistantReasoning = append(assistantReasoning, m.ReasoningContent)
		}
	}
	if len(assistantReasoning) != 2 || assistantReasoning[0] != "r1" || assistantReasoning[1] != "r2" {
		t.Fatalf("assistant reasoning = %v, want [r1 r2] (every assistant message replays its reasoning)", assistantReasoning)
	}
}

// TestStreamStripsReasoningAfter400 pins the self-healing fallback: a strict
// gateway that rejects the reasoning_content field answers 400; the provider
// retries the SAME request without the field, succeeds, and remembers the
// verdict for all later requests (no setting, no user config).
func TestStreamStripsReasoningAfter400(t *testing.T) {
	var withReasoning, withoutReasoning int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "reasoning_content") {
			atomic.AddInt32(&withReasoning, 1)
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"Unrecognized key: reasoning_content","type":"invalid_request_error"}}`)
			return
		}
		atomic.AddInt32(&withoutReasoning, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: {\"id\":\"1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p := NewOpenAIProvider("k", "m", srv.URL)
	req := &MessageRequest{Messages: []types.Message{
		{Role: types.RoleUser, Content: "u1"},
		{Role: types.RoleAssistant, Content: "a1", ReasoningContent: "secret thoughts"},
		{Role: types.RoleUser, Content: "u2"},
	}}

	run := func() string {
		ch, err := p.CreateMessageStream(context.Background(), req)
		if err != nil {
			t.Fatalf("CreateMessageStream: %v", err)
		}
		var out string
		for chunk := range ch {
			if chunk.Error != nil {
				t.Fatalf("stream error: %v", chunk.Error)
			}
			out += chunk.Content
		}
		return out
	}

	if got := run(); got != "hi" {
		t.Fatalf("first run content = %q, want hi", got)
	}
	if got := run(); got != "hi" {
		t.Fatalf("second run content = %q, want hi", got)
	}
	if w := atomic.LoadInt32(&withReasoning); w != 1 {
		t.Errorf("requests carrying reasoning_content = %d, want 1 (only the first attempt)", w)
	}
	if wo := atomic.LoadInt32(&withoutReasoning); wo != 2 {
		t.Errorf("requests without reasoning_content = %d, want 2 (retry + next call)", wo)
	}
}

// TestCreateMessageStripsReasoningAfter400 covers the non-streaming path of
// the same fallback.
func TestCreateMessageStripsReasoningAfter400(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		atomic.AddInt32(&calls, 1)
		if strings.Contains(string(body), "reasoning_content") {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"reasoning_content is not allowed","type":"invalid_request_error"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer srv.Close()

	p := NewOpenAIProvider("k", "m", srv.URL)
	resp, err := p.CreateMessage(context.Background(), &MessageRequest{Messages: []types.Message{
		{Role: types.RoleUser, Content: "u1"},
		{Role: types.RoleAssistant, Content: "a1", ReasoningContent: "secret"},
		{Role: types.RoleUser, Content: "u2"},
	}})
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	if resp.Content != "hi" {
		t.Errorf("content = %q, want hi", resp.Content)
	}
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Errorf("server calls = %d, want 2 (400 then retry without reasoning)", n)
	}
}
