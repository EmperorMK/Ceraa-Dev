package compaction

import (
	"fmt"
	"strings"
	"testing"

	"ceraa/harness/llm"
	"ceraa/harness/sessionstore"
)

// A fold drops every standing context block: none is summarized,
// none is retained, and capped user replay never resurrects one.
// The next step re-appends the current blocks fresh.
func TestFoldDropsStandingBlocks(t *testing.T) {
	messages := []sessionstore.Message{
		{Role: llm.RoleUser, Content: "marathon opener"},
	}
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("call-%02d", i)
		messages = append(messages,
			sessionstore.Message{Role: llm.RoleUser, Content: fmt.Sprintf("<standing-context kind=\"state\">state %d</standing-context>", i), StandingKind: "state", StandingScope: "owner"},
			sessionstore.Message{Role: llm.RoleAssistant, Content: "working",
				ToolCalls: []sessionstore.ToolCallRef{{ID: id, Name: "bash", Args: `{"command":"make"}`}}},
			sessionstore.Message{Role: llm.RoleTool, ToolCallID: id, ToolName: "bash",
				ToolResult: strings.Repeat("result body\n", 100)},
		)
	}
	head, recent := selectMessageUnits(messages, 0.16)
	for _, part := range [][]sessionstore.Message{head, recent} {
		for _, message := range part {
			if message.StandingKind != "" {
				t.Fatalf("standing block survived fold selection: %+v", message)
			}
		}
	}
	if capped := cappedUserMessages(messages, 0, len(messages)); len(capped) != 1 || capped[0].Content != "marathon opener" {
		t.Fatalf("capped replay = %+v, want only the real user turn", capped)
	}
}

// A stub-only fold keeps the newest standing block of each kind and
// drops superseded copies.
func TestDropSupersededStandingKeepsNewest(t *testing.T) {
	messages := []sessionstore.Message{
		{Role: llm.RoleUser, Content: "hello"},
		{Role: llm.RoleUser, Content: "state one", StandingKind: "state"},
		{Role: llm.RoleAssistant, Content: "working"},
		{Role: llm.RoleUser, Content: "state two", StandingKind: "state"},
		{Role: llm.RoleUser, Content: "goal one", StandingKind: "goal"},
	}
	kept := dropSupersededStanding(messages)
	if len(kept) != 4 {
		t.Fatalf("kept %d, want 4: %+v", len(kept), kept)
	}
	for _, message := range kept {
		if message.Content == "state one" {
			t.Fatal("superseded state block kept")
		}
	}
}
