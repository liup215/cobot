package provider

import (
	"encoding/json"
	"testing"
)

// TestOpenAIUsageCachedTokens pins the parsing of the prefix-cache breakdown a
// gateway reports in usage.prompt_tokens_details. The desktop reads it to show
// the cache hit rate, so "cached" must survive the wire, and a server that
// omits the breakdown must stay distinguishable (0) rather than error.
func TestOpenAIUsageCachedTokens(t *testing.T) {
	t.Run("cached reported", func(t *testing.T) {
		var u OpenAIUsage
		body := `{"prompt_tokens":11317,"completion_tokens":13,"total_tokens":11330,
		         "prompt_tokens_details":{"cached_tokens":11264,"created_cache_tokens":0}}`
		if err := json.Unmarshal([]byte(body), &u); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got := u.cachedTokens(); got != 11264 {
			t.Errorf("cachedTokens = %d, want 11264", got)
		}
		if u.PromptTokens != 11317 || u.CompletionTokens != 13 {
			t.Errorf("base usage = %d/%d, want 11317/13", u.PromptTokens, u.CompletionTokens)
		}
	})

	t.Run("breakdown absent", func(t *testing.T) {
		var u OpenAIUsage
		if err := json.Unmarshal([]byte(`{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105}`), &u); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if u.PromptTokensDetails != nil {
			t.Errorf("details = %+v, want nil", u.PromptTokensDetails)
		}
		if got := u.cachedTokens(); got != 0 {
			t.Errorf("cachedTokens = %d, want 0", got)
		}
	})

	t.Run("breakdown present but zero", func(t *testing.T) {
		var u OpenAIUsage
		body := `{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"prompt_tokens_details":{"cached_tokens":0}}`
		if err := json.Unmarshal([]byte(body), &u); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if u.PromptTokensDetails == nil {
			t.Fatal("details = nil, want present")
		}
		if got := u.cachedTokens(); got != 0 {
			t.Errorf("cachedTokens = %d, want 0", got)
		}
	})
}

// TestConvertResponseCarriesCachedTokens checks the non-streaming path puts the
// cached count on TokenUsage (the streaming path shares cachedTokens()).
func TestConvertResponseCarriesCachedTokens(t *testing.T) {
	p := NewOpenAIProvider("k", "m", "http://example.invalid")
	resp := &OpenAIResponse{
		Choices: []OpenAIChoice{{Message: OpenAIMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
		Usage: OpenAIUsage{
			PromptTokens: 1000, CompletionTokens: 7, TotalTokens: 1007,
			PromptTokensDetails: &OpenAIPromptTokenDetails{CachedTokens: 768},
		},
	}
	got := p.convertResponse(resp)
	if got.Usage.CachedTokens != 768 {
		t.Errorf("CachedTokens = %d, want 768", got.Usage.CachedTokens)
	}
	if got.Usage.InputTokens != 1000 {
		t.Errorf("InputTokens = %d, want 1000", got.Usage.InputTokens)
	}
}
