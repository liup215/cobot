package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

// orderStub is a minimal Tool used to observe registry ordering.
type orderStub struct {
	name string
	cat  ToolCategory
}

func (s orderStub) Name() string                    { return s.name }
func (s orderStub) Description() string             { return "stub " + s.name }
func (s orderStub) InputSchema() json.RawMessage    { return json.RawMessage(`{"type":"object"}`) }
func (s orderStub) Execute(context.Context, json.RawMessage) (string, error) {
	return "", nil
}

// TestRegistryOrderIsDeterministic pins the fix for a prompt-cache killer:
// Go map iteration randomizes the tool list, and the loop renders that list
// into the system prompt on EVERY request. Any reordering invalidates the
// provider's cached prefix (system prompt + whole conversation), so with ~100
// tools a session could never hit a prefix cache.
func TestRegistryOrderIsDeterministic(t *testing.T) {
	reg := NewRegistry()
	const n = 40
	for i := 0; i < n; i++ {
		info := &ToolInfo{
			Tool:         orderStub{name: fmt.Sprintf("tool_%02d", i), cat: CategoryFile},
			Category:     CategoryFile,
			AllowedModes: []string{"act"},
		}
		if err := reg.Register(info); err != nil {
			t.Fatalf("register: %v", err)
		}
	}

	names := func(list []Tool) []string {
		out := make([]string, 0, len(list))
		for _, tl := range list {
			out = append(out, tl.Name())
		}
		return out
	}
	assertSorted := func(what string, got []string) {
		t.Helper()
		if len(got) != n {
			t.Fatalf("%s: got %d tools, want %d", what, len(got), n)
		}
		for i := 1; i < len(got); i++ {
			if got[i-1] >= got[i] {
				t.Fatalf("%s: order unstable at %d: %q >= %q", what, i, got[i-1], got[i])
			}
		}
	}

	for i := 0; i < 10; i++ {
		assertSorted("GetForMode", names(reg.GetForMode("act")))
		assertSorted("GetAll", names(reg.GetAll()))
		assertSorted("GetByCategory", names(reg.GetByCategory(CategoryFile)))
		infos := reg.GetAllInfo()
		got := make([]string, 0, len(infos))
		for _, in := range infos {
			got = append(got, in.Tool.Name())
		}
		assertSorted("GetAllInfo", got)
	}
}
