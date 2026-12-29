package coordinator

import (
	"fmt"
	"strings"

	"ceraa/harness/llm"
	"ceraa/harness/sessionstore"
)

// Standing context blocks: date, goal, follow-through, and work state.
//
// These used to ride every request as an ephemeral tail, re-attached
// after the newest history message and never persisted. That shape is
// a prefix-cache hit on providers that cache any shared prefix, but
// some providers only reuse a request that is an exact extension of
// the previous one. There, new history inserted before the re-attached
// tail meant the previous request was never a prefix of the next, and
// the whole prompt was re-read at full price on every step.
//
// So standing blocks are append-only history now, on every provider:
// a block is persisted once when its content changes, deduplicated
// against the newest persisted block of its kind, and labelled as
// superseding earlier blocks of that kind. Every step request is the
// previous request plus a suffix.
//
// One-shot nudges are append-only too. A nudge that fires once today
// can fire every step tomorrow, and an ephemeral suffix breaks exact
// extension every time it fires. A directive persists once while it
// is active, labelled as applying to the immediate next response
// only and spent once answered, so it cannot govern later runs. The
// same directive firing again after an answer appends fresh.
//
// A fold drops every standing block instead of retaining or
// summarizing it: the next step re-appends the current blocks fresh
// behind the checkpoint, so stale copies never bloat the retained
// tail or argue with the current one.

const (
	standingDate      = "date"
	standingGoal      = "goal"
	standingFollow    = "follow-through"
	standingState     = "state"
	standingDirective = "directive"
)

// standingBlockText wraps one rendered block with its supersede
// label. An empty render becomes an explicit cleared note, so a goal
// that finished or commitments that closed stop steering the model
// instead of leaving the last block standing forever.
func standingBlockText(kind, rendered string) string {
	if strings.TrimSpace(rendered) == "" {
		return fmt.Sprintf("<standing-context kind=%q>\nThere is no current %s context. This supersedes every earlier %s context block in this conversation.\n</standing-context>", kind, kind, kind)
	}
	return fmt.Sprintf("<standing-context kind=%q>\nThis is the current %s context. It supersedes every earlier %s context block in this conversation.\n\n%s\n</standing-context>", kind, kind, kind, rendered)
}

// appendStandingBlock persists one standing block if it differs from
// the newest persisted block of the same kind and scope. An empty
// render appends the cleared note only when a block of that kind is
// already standing; a session that never had one stays clean.
func appendStandingBlock(sess *sessionstore.Session, kind, scope, rendered string) bool {
	if sess == nil {
		return false
	}
	text := standingBlockText(kind, rendered)
	for i := len(sess.Messages) - 1; i >= 0; i-- {
		message := sess.Messages[i]
		if message.StandingKind != kind {
			continue
		}
		if message.StandingScope == scope && message.Content == text {
			return false
		}
		break
	}
	if strings.TrimSpace(rendered) == "" {
		standing := false
		for _, message := range sess.Messages {
			if message.StandingKind == kind {
				standing = true
				break
			}
		}
		if !standing {
			return false
		}
	}
	sess.Messages = append(sess.Messages, sessionstore.Message{
		Role:          llm.RoleUser,
		Content:       text,
		StandingKind:  kind,
		StandingScope: scope,
	})
	return true
}

// appendStandingBlocks refreshes every standing block and appends the
// ones that changed. Owner-only blocks (follow-through, state) append
// only in owner scope; a group or unresolved run neither sees nor
// writes them, and assembly filters persisted owner blocks out of
// non-owner requests (see messages).
func (r *Runner) appendStandingBlocks(sess *sessionstore.Session) {
	if sess == nil {
		return
	}
	scope := privacyScopeOrNone(r.resolveScope(sess))
	appendStandingBlock(sess, standingDate, scope, r.dateTailItem(sess).Text)
	appendStandingBlock(sess, standingGoal, scope, r.refreshGoalRendered())
	if scope == "owner" {
		appendStandingBlock(sess, standingFollow, scope, r.refreshFollowRendered(sess))
		appendStandingBlock(sess, standingState, scope, r.refreshStateRendered(sess))
	}
}

// filterStandingForScope drops persisted owner-scope standing blocks
// from a non-owner assembly. Within one scope nothing is filtered,
// so the prefix never rewrites; a scope change is exactly when
// privacy must win over cache shape.
func filterStandingForScope(messages []sessionstore.Message, scope string) []sessionstore.Message {
	if scope == "owner" {
		return messages
	}
	filtered := messages[:0:0]
	for _, message := range messages {
		if message.StandingKind != "" && message.StandingScope == "owner" {
			continue
		}
		filtered = append(filtered, message)
	}
	return filtered
}

// directiveText wraps one one-shot nudge with its expiry label. The
// label is the safety property that lets a directive persist: a stop
// or act-now order in history must read as spent the moment the next
// response lands, never as a standing instruction for later runs.
func directiveText(text string) string {
	return fmt.Sprintf("<one-shot-directive>\nThis directive applies to your immediate next response only. Once you have answered, it is spent: it does not govern later responses or later runs, and a newer directive supersedes it.\n\n%s\n</one-shot-directive>", text)
}

// appendDirective persists one directive unless the identical
// directive is already standing unanswered. An assistant message
// after the newest identical directive spends it, so the same
// directive firing again appends a fresh copy: one shot can be more
// than one shot, and each firing is its own append.
func appendDirective(sess *sessionstore.Session, scope, text string) bool {
	if sess == nil || strings.TrimSpace(text) == "" {
		return false
	}
	wrapped := directiveText(text)
	for i := len(sess.Messages) - 1; i >= 0; i-- {
		message := sess.Messages[i]
		if message.Role == llm.RoleAssistant {
			break
		}
		if message.StandingKind == standingDirective && message.Content == wrapped {
			return false
		}
	}
	sess.Messages = append(sess.Messages, sessionstore.Message{
		Role:          llm.RoleUser,
		Content:       wrapped,
		StandingKind:  standingDirective,
		StandingScope: scope,
	})
	return true
}

// appendPendingDirectives persists the run's active one-shot nudges
// before assembly, deduplicated while unanswered.
func (r *Runner) appendPendingDirectives(sess *sessionstore.Session) {
	if sess == nil {
		return
	}
	r.promptMu.Lock()
	pending := append([]string(nil), r.pendingDirectives...)
	r.promptMu.Unlock()
	scope := privacyScopeOrNone(r.resolveScope(sess))
	for _, text := range pending {
		appendDirective(sess, scope, text)
	}
}
