package engine

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Deep research answers twice: the stream of the message ends with a short
// "research has started" reply, and the report comes later, as another
// assistant message of the same conversation. The report's wire shape is not
// measured yet (see docs/composer-tools.md), so the wait below takes the
// first assistant message with text that appears after the start reply.

// ErrNoResearchInTemp is why a temporary chat cannot take the research tool.
var ErrNoResearchInTemp = errors.New("deep research is not offered in a temporary chat")

// ErrResearchTimeout is returned when the report did not arrive in time.
var ErrResearchTimeout = errors.New("deep research is still running: the report has not arrived yet")

// researchPoll is how often the conversation is read while waiting.
var researchPoll = 30 * time.Second

// reportAfter gives the first assistant message with text past the first
// `have` messages, the report of a research started by the last message.
func reportAfter(msgs []Message, have int) (Message, bool) {
	for i := have; i < len(msgs); i++ {
		if msgs[i].Role == "assistant" && strings.TrimSpace(msgs[i].Text) != "" {
			return msgs[i], true
		}
	}
	return Message{}, false
}

// WaitReport waits up to limit for the report of the research that the
// message number `have` (the count of messages in the conversation when the
// start reply ended) started. It reads the conversation by the page's own
// request, never reloads the page, and calls progress with the elapsed time
// at every poll.
func (e *Engine) WaitReport(id string, have int, limit time.Duration, progress func(time.Duration)) (Message, error) {
	start := time.Now()
	for {
		if t, err := e.Thread(id); err == nil {
			if m, ok := reportAfter(t.Messages, have); ok {
				return m, nil
			}
		} else if errors.Is(err, ErrRateLimited) || errors.Is(err, ErrNotSignedIn) {
			return Message{}, err
		}
		el := time.Since(start)
		if el+researchPoll > limit {
			return Message{}, fmt.Errorf("%w (waited %d minutes; conversation %s, read it later with: gpttui show %s)", ErrResearchTimeout, int(el.Minutes()), id, id)
		}
		if progress != nil {
			progress(el)
		}
		select {
		case <-e.c.dead:
			return Message{}, errEngineStopped
		case <-time.After(researchPoll):
		}
	}
}

// RawConversation is the conversation's JSON as ChatGPT sends it, for
// studying shapes that parseThread does not know.
func (e *Engine) RawConversation(id string) (string, error) {
	if err := CheckID("conversation", id); err != nil {
		return "", err
	}
	return e.call("conversation", 30*time.Second, id)
}
