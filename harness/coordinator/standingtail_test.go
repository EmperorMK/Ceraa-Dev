package coordinator

import (
	"reflect"
	"strings"
	"testing"

	"ceraa/harness/llm"
	"ceraa/harness/sessionstore"
)

// Standing blocks append once per change, carry the supersede label,
// and an empty render clears a standing block exactly once.
func TestStandingBlockAppendsOncePerChange(t *testing.T) {
	sess := &sessionstore.Session{Messages: []sessionstore.Message{
		{Role: llm.RoleUser, Content: "hello"},
	}}
	if !appendStandingBlock(sess, standingGoal, "owner", "You are working on: ship it.") {
		t.Fatal("first goal block did not append")
	}
	if appendStandingBlock(sess, standingGoal, "owner", "You are working on: ship it.") {
		t.Fatal("unchanged goal block appended again")
	}
	if !appendStandingBlock(sess, standingGoal, "owner", "You are working on: ship it faster.") {
		t.Fatal("changed goal block did not append")
	}
	last := sess.Messages[len(sess.Messages)-1]
	if last.StandingKind != standingGoal || last.StandingScope != "owner" {
		t.Fatalf("standing stamps missing: %+v", last)
	}
	if !strings.Contains(last.Content, "supersedes every earlier goal context block") {
		t.Fatalf("supersede label missing:\n%s", last.Content)
	}
	if !appendStandingBlock(sess, standingGoal, "owner", "") {
		t.Fatal("cleared goal did not append its note")
	}
	if appendStandingBlock(sess, standingGoal, "owner", "") {
		t.Fatal("cleared goal note appended twice")
	}
	// A kind that never stood stays clean when empty.
	if appendStandingBlock(sess, standingState, "owner", "") {
		t.Fatal("empty state block appended to a session that never had one")
	}
}

// The cache-shape invariant: consecutive step requests are exact
// extensions. Request N+1 messages must carry request N messages as
// an exact prefix, standing-block changes included, so providers
// that only reuse exact conversation extensions still hit cache.
func TestStepRequestsAreExactExtensions(t *testing.T) {
	runner, sess := liveRequestTestRunner(t)
	runner.cfg.Scope = "owner"
	sess.Scope = "owner"

	var previous []llm.Item
	runner.setPromptTail(llm.Item{Kind: "text", Role: llm.RoleUser, Text: "Keep going."})
	for step := 0; step < 4; step++ {
		runner.appendStandingBlocks(sess)
		runner.appendPendingDirectives(sess)
		request := runner.messages(sess, runner.toolDefs(sess))
		if previous != nil {
			if len(request) < len(previous) {
				t.Fatalf("step %d shrank: %d after %d", step, len(request), len(previous))
			}
			for i := range previous {
				if !reflect.DeepEqual(request[i], previous[i]) {
					t.Fatalf("step %d rewrote message %d:\nwas %+v\nnow %+v", step, i, previous[i], request[i])
				}
			}
		}
		previous = append([]llm.Item(nil), request...)
		// The step's own work lands in history before the next step.
		sess.Messages = append(sess.Messages,
			sessionstore.Message{Role: llm.RoleAssistant, Content: "working"},
			sessionstore.Message{Role: llm.RoleUser, Content: "continue"},
		)
		sess.Operations = append(sess.Operations, stateOp("edit", "completed", map[string]any{"path": "a.go"}, nil, ""))
	}
	// Date appended once, state appended as it changed, nothing
	// re-attached per step.
	dates, states := 0, 0
	for _, message := range sess.Messages {
		switch message.StandingKind {
		case standingDate:
			dates++
		case standingState:
			states++
		}
	}
	if dates != 1 {
		t.Fatalf("date block appended %d times, want 1", dates)
	}
	if states == 0 {
		t.Fatal("state block never appended in owner scope")
	}
	// The directive fired every step and was answered every step,
	// so each firing appended fresh without rewriting the prefix.
	directives := 0
	for _, message := range sess.Messages {
		if message.StandingKind == standingDirective {
			directives++
		}
	}
	if directives != 4 {
		t.Fatalf("directive appended %d times over 4 answered steps, want 4", directives)
	}
}

// Owner standing blocks never render into a group or unresolved
// request, and same-scope assembly filters nothing.
func TestStandingBlocksRespectScope(t *testing.T) {
	messages := []sessionstore.Message{
		{Role: llm.RoleUser, Content: "hello"},
		{Role: llm.RoleUser, Content: "owner state", StandingKind: standingState, StandingScope: "owner"},
		{Role: llm.RoleUser, Content: "date", StandingKind: standingDate, StandingScope: "group"},
	}
	if got := filterStandingForScope(messages, "owner"); len(got) != 3 {
		t.Fatalf("owner assembly filtered: %d", len(got))
	}
	got := filterStandingForScope(messages, "group")
	if len(got) != 2 {
		t.Fatalf("group assembly kept %d, want 2", len(got))
	}
	for _, message := range got {
		if message.StandingScope == "owner" {
			t.Fatalf("owner block leaked into group assembly: %+v", message)
		}
	}
	if got := filterStandingForScope(messages, "none"); len(got) != 2 {
		t.Fatalf("unresolved assembly kept %d, want 2", len(got))
	}
}
