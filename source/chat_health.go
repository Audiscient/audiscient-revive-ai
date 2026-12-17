package main

import (
	"context"
	"fmt"
)

// The status describes the rollout bytes, never the completeness of a conversation.
const (
	chatReadable    = "Readable"
	chatDamaged     = "Damaged"
	chatReview      = "Needs review"
	chatUnavailable = "Cannot check"
)

// Accumulate evidence during the existing search. Only genuine format-error
// candidates need the independent, stable reads used by Check files.
type chatEvidence struct {
	shape   logShape
	problem string
	suspect bool
}

func (c *chatEvidence) note(line int, why string) {
	if c.problem == "" {
		c.problem = fmt.Sprintf("Line %d. %s", line, why)
	}
}

func (c *chatEvidence) rejected(raw []byte, line int, over bool) {
	if over {
		c.note(line, "Record exceeds the 8 MiB reader limit.")
		return
	}
	var a = jsonAudit{Lines: true}
	a.add(raw, int64(line), 0, false)
	if a.invalid() > 0 && !a.reviewOnly() {
		if !c.suspect {
			c.problem = a.first()
		}
		c.suspect = true
	} else if c.problem == "" {
		c.problem = a.first()
		if c.problem == "" {
			c.note(line, "Unrecognized record layout. The JSON may still be valid.")
		}
	}
}

func (c *chatEvidence) finish(ctx context.Context, root string, h *ChatHit) error {
	h.Health = chatReview
	switch {
	case h.Issue != "":
		h.Evidence = h.Issue
	case c.suspect:
		f := checkedFile(ctx, root, h.Relative)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f.SHA256 != "" && f.SHA256 != h.SHA256 {
			return fmt.Errorf("rollout changed during verification, search again when idle")
		}
		if f.VerifiedIssue && f.SHA256 == h.SHA256 && f.SHA256 != "" {
			h.Health = chatDamaged
			h.Evidence = c.problem + " The file check confirmed a format error on matching reads."
		} else {
			h.Evidence = c.problem + " Damage is unconfirmed. Close Codex and check again."
		}
	case c.problem != "":
		h.Evidence = c.problem
	case c.shape.issue != "":
		h.Evidence = c.shape.issue + " Check the session details. A different layout can be valid."
	case h.Messages == 0:
		h.Evidence = "No supported messages found. The session may be empty or use another layout."
	default:
		h.Health = chatReadable
		h.Evidence = "The records parsed successfully."
		if why := c.shape.reason(); why != "" {
			h.Evidence = "Readable JSON. " + why + " This can be a version difference."
		}
	}
	return nil
}

func (h ChatHit) needsChatReview() bool {
	return h.Health == chatDamaged || h.Health == chatReview || h.Health == chatUnavailable
}
