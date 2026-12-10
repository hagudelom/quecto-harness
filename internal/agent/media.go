package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/jesdga95/quecto-harness/internal/llm"
	"github.com/jesdga95/quecto-harness/internal/store"
)

// mediaReadTimeout bounds the read that asks the model server what it takes,
// which runs inside the request that sends the message.
const mediaReadTimeout = 5 * time.Second

// readable is what the model server can be sent beyond text and images.
// Unsure is set when the model's own features could not be read, which
// happens on a server whose model is not loaded yet, and the server read for
// another model takes documents or video. A file is then sent and the
// server's refusal, if any, is the answer.
type readable struct {
	features llm.Features
	unsure   bool
}

// readableBy asks what the session's model takes. A prepared session already
// knows. Otherwise the model is read without loading it, and failing that the
// server is read without naming one.
func (e *Engine) readableBy(s *Session) *readable {
	s.mu.Lock()
	prepared, features, child, agentID := s.prepared, s.features, s.Parent != "", s.AgentID
	s.mu.Unlock()
	if prepared {
		return &readable{features: features}
	}
	a, err := e.active()
	if child {
		var ok bool
		if a, ok = e.cfg.Config().AgentByID(agentID); !ok {
			err = ErrNoAgent
		}
	}
	if err != nil {
		return &readable{}
	}
	ctx, cancel := context.WithTimeout(e.ctx, mediaReadTimeout)
	defer cancel()
	back := e.backends.For(a)
	if p, err := back.Props(ctx, a.Model); err == nil {
		return &readable{features: p.Features}
	}
	if p, err := back.Props(ctx, ""); err == nil {
		other := p.Model != a.Model && (p.Features.Documents || p.Features.Video)
		return &readable{features: p.Features, unsure: other}
	}
	return &readable{}
}

// takes refuses a file of a kind the server does not read.
func (r *readable) takes(path, kind string) error {
	switch {
	case r.unsure:
	case kind == "document" && !r.features.Documents:
		return fmt.Errorf("Attach %s: the model server does not read documents", path)
	case kind == "video" && !r.features.Video:
		return fmt.Errorf("Attach %s: the model does not read video on this server", path)
	}
	return nil
}

// mediaPart is the part an attachment travels as, or false when it is not
// sent: a kind this server does not read, or a file the server refused.
func mediaPart(a store.Attachment, raw []byte, f llm.Features) (llm.Part, bool) {
	if a.Refused != "" {
		return llm.Part{}, false
	}
	switch a.Kind {
	case "image":
		return llm.ImagePart(mimeOf(raw), raw), true
	case "document":
		if f.Documents {
			return llm.DocumentPart(filepath.Base(a.Path), a.Mime, raw), true
		}
	case "video":
		if f.Video {
			return llm.VideoPart(a.Mime, raw), true
		}
	}
	return llm.Part{}, false
}

// notSentReason is why an attachment that has no part was left out.
func notSentReason(a store.Attachment, f llm.Features) string {
	switch {
	case a.Refused != "":
		return a.Refused
	case a.Kind == "document" && !f.Documents:
		return "the model server does not read documents"
	case a.Kind == "video" && !f.Video:
		return "the model does not read video on this server"
	}
	return "the file is no longer stored"
}

// refuseMedia marks the attachments a refusal names, in the newest message
// and in every message no reply has followed: a file by its name, a picture
// also by "image" or "vision", a video by "video". A refusal naming none marks
// every unanswered document and video. It reports whether it marked any.
func (e *Engine) refuseMedia(s *Session, err error) bool {
	msg := llm.Reason(err)
	if msg == "" {
		return false
	}
	lower := strings.ToLower(msg)
	s.mu.Lock()
	newest := s.lastUserEntry()
	if newest < 0 {
		s.mu.Unlock()
		return false
	}
	start := unansweredFrom(s.Entries)
	var pending []*store.Attachment
	var named []*store.Attachment
	for i := min(newest, start); i < len(s.Entries); i++ {
		if s.Entries[i].Kind != "user" || i < start && i != newest {
			continue
		}
		for j := range s.Entries[i].Attachments {
			a := &s.Entries[i].Attachments[j]
			if a.Refused != "" {
				continue
			}
			switch {
			case a.Kind == "image":
				if strings.Contains(msg, filepath.Base(a.Path)) ||
					strings.Contains(lower, "image") || strings.Contains(lower, "vision") {
					named = append(named, a)
				}
			case a.Kind == "document" || a.Kind == "video":
				if i >= start {
					pending = append(pending, a)
				}
				if strings.Contains(msg, filepath.Base(a.Path)) ||
					a.Kind == "video" && strings.Contains(lower, "video") {
					named = append(named, a)
				}
			}
		}
	}
	if len(named) == 0 {
		named = pending
	}
	for _, a := range named {
		a.Refused = msg
	}
	s.mu.Unlock()
	if len(named) == 0 {
		return false
	}
	e.save(s)
	e.publish(s.ID, ev("resync", nil))
	return true
}

// unansweredFrom is the index after the newest reply, where the entries no
// request has been taken for begin. The caller holds the lock.
func unansweredFrom(entries []store.Entry) int {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Kind == "assistant" {
			return i + 1
		}
	}
	return 0
}
