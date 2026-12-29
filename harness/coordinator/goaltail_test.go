package coordinator

import (
	"strings"
	"testing"

	"ceraa/harness/followthrough"
	"ceraa/harness/llm"
	"ceraa/harness/sessionstore"
)

// One-shot directives append to history once while unanswered,
// carry the spent-once-answered label, and firing the same
// directive again after an answer appends it fresh.
func TestDirectivesAppendOnceWhileUnanswered(t *testing.T) {
	r := &Runner{cfg: RunnerConfig{SessionID: "s1", Scope: "owner"}}
	sess := &sessionstore.Session{ID: "s1", Scope: "owner", Messages: []sessionstore.Message{
		{Role: llm.RoleUser, Content: "hello"},
	}}
	r.setPromptTail(llm.Item{Kind: "text", Role: llm.RoleUser, Text: "Stop working and report now."})
	r.appendPendingDirectives(sess)
	r.appendPendingDirectives(sess)
	directives := 0
	for _, message := range sess.Messages {
		if message.StandingKind == standingDirective {
			directives++
			if !strings.Contains(message.Content, "immediate next response only") ||
				!strings.Contains(message.Content, "it is spent") {
				t.Fatalf("directive missing expiry label:\n%s", message.Content)
			}
		}
	}
	if directives != 1 {
		t.Fatalf("directive appended %d times while unanswered, want 1", directives)
	}
	// Answered, then fired again: a fresh copy appends.
	sess.Messages = append(sess.Messages, sessionstore.Message{Role: llm.RoleAssistant, Content: "report"})
	r.appendPendingDirectives(sess)
	directives = 0
	for _, message := range sess.Messages {
		if message.StandingKind == standingDirective {
			directives++
		}
	}
	if directives != 2 {
		t.Fatalf("directive refired after answer appended %d total, want 2", directives)
	}
	r.clearPromptTail()
	before := len(sess.Messages)
	r.appendPendingDirectives(sess)
	if len(sess.Messages) != before {
		t.Fatal("cleared directives appended")
	}
}

// The follow-through block appends to history once per change in
// owner scope, deduplicates unchanged renders, and an unresolved
// scope neither writes nor sees owner commitments.
func TestFollowThroughStandingBlockAppendsAndDedupes(t *testing.T) {
	registry := t.TempDir() + "/followthrough.json"
	t.Setenv("CERAA_FOLLOWTHROUGH_FILE", registry)
	t.Setenv("CERAA_PROACTIVITY", "")
	store := followthrough.NewStore(registry, followthrough.DefaultPolicy())
	if _, err := store.CreateItem(followthrough.Item{
		OwnerScope: "owner", SessionID: "s1", Title: "Ship the fix",
		State: followthrough.StateWatching, BlockerSummary: "waiting on the runner",
		SourceKind: followthrough.SourceGoal, SourceID: "session:s1",
	}); err != nil {
		t.Fatal(err)
	}
	r := &Runner{cfg: RunnerConfig{SessionID: "s1", Scope: "owner"}}
	sess := &sessionstore.Session{ID: "s1", Scope: "owner"}
	r.appendStandingBlocks(sess)
	follows := 0
	for _, message := range sess.Messages {
		if message.StandingKind == standingFollow {
			follows++
			if !strings.Contains(message.Content, "Ship the fix") {
				t.Fatalf("follow-through block missing the commitment:\n%s", message.Content)
			}
		}
	}
	if follows != 1 {
		t.Fatalf("follow-through block appended %d times, want 1", follows)
	}
	before := len(sess.Messages)
	r.appendStandingBlocks(sess)
	if len(sess.Messages) != before {
		t.Fatal("unchanged standing blocks appended again")
	}
	blind := &Runner{cfg: RunnerConfig{SessionID: "s1"}}
	blindSess := &sessionstore.Session{ID: "s1"}
	blind.appendStandingBlocks(blindSess)
	for _, message := range blindSess.Messages {
		if message.StandingKind == standingFollow || strings.Contains(message.Content, "Ship the fix") {
			t.Fatalf("unresolved scope saw owner follow-through: %+v", message)
		}
	}
}
