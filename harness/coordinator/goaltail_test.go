package coordinator

import (
	"strings"
	"testing"

	"ceraa/harness/followthrough"
	"ceraa/harness/llm"
	"ceraa/harness/sessionstore"
)

// One-shot nudges ride the ephemeral prompt tail; standing blocks
// are append-only history and never appear there.
func TestPromptTailCarriesOnlyOneShotNudges(t *testing.T) {
	r := &Runner{}
	r.setPromptTail(llm.Item{Kind: "text", Role: llm.RoleUser, Text: "Stop working and report now."})
	items := r.promptTailItems()
	if len(items) != 1 || items[0].Text != "Stop working and report now." {
		t.Fatalf("nudge did not ride the prompt tail: %+v", items)
	}
	r.clearPromptTail()
	if items := r.promptTailItems(); len(items) != 0 {
		t.Fatalf("run end clears nudges: %+v", items)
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
