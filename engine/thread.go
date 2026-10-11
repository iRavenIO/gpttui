package engine

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// parseTime reads the two shapes ChatGPT uses: unix seconds (number) and an
// ISO 8601 string. Anything else is the zero time.
func parseTime(raw json.RawMessage) time.Time {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return time.Time{}
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if json.Unmarshal(raw, &str) != nil {
			return time.Time{}
		}
		if t, err := time.Parse(time.RFC3339Nano, str); err == nil {
			return t
		}
		return time.Time{}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f == 0 {
		return time.Time{}
	}
	return time.Unix(int64(f), int64((f-float64(int64(f)))*1e9))
}

// parseConversations reads one page. The backend's "total" is not reliable
// (often offset+len+1), so it is not read at all.
func parseConversations(body string) ([]Conversation, error) {
	var doc struct {
		Items []struct {
			ID         string          `json:"id"`
			Title      string          `json:"title"`
			UpdateTime json.RawMessage `json:"update_time"`
			Archived   bool            `json:"is_archived"`
			PinnedTime json.RawMessage `json:"pinned_time"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		return nil, err
	}
	out := make([]Conversation, 0, len(doc.Items))
	for _, it := range doc.Items {
		pinned := strings.TrimSpace(string(it.PinnedTime))
		out = append(out, Conversation{
			ID: it.ID, Title: it.Title, Updated: parseTime(it.UpdateTime),
			Pinned: pinned != "" && pinned != "null", Archived: it.Archived,
		})
	}
	return out, nil
}

// parseThread walks from current_node up through parent and keeps the
// visible user and assistant text messages, oldest first.
func parseThread(id, body string) (Thread, error) {
	var doc struct {
		Title       string `json:"title"`
		Model       string `json:"default_model_slug"`
		CurrentNode string `json:"current_node"`
		Mapping     map[string]struct {
			Parent  string `json:"parent"`
			Message *struct {
				ID         string          `json:"id"`
				CreateTime json.RawMessage `json:"create_time"`
				Author     struct {
					Role string `json:"role"`
				} `json:"author"`
				Content struct {
					Type  string            `json:"content_type"`
					Parts []json.RawMessage `json:"parts"`
				} `json:"content"`
				Metadata struct {
					Hidden bool `json:"is_visually_hidden_from_conversation"`
				} `json:"metadata"`
			} `json:"message"`
		} `json:"mapping"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		return Thread{}, err
	}
	th := Thread{ID: id, Title: doc.Title, Model: doc.Model}
	seen := map[string]bool{}
	for node := doc.CurrentNode; node != "" && !seen[node]; {
		seen[node] = true
		n, ok := doc.Mapping[node]
		if !ok {
			break
		}
		if m := n.Message; m != nil && !m.Metadata.Hidden && (m.Content.Type == "text" || m.Content.Type == "multimodal_text") &&
			(m.Author.Role == "user" || m.Author.Role == "assistant") {
			var parts []string
			for _, p := range m.Content.Parts {
				if s := partText(p); s != "" {
					parts = append(parts, s)
				}
			}
			if text := strings.Join(parts, "\n"); text != "" {
				th.Messages = append(th.Messages, Message{ID: m.ID, Role: m.Author.Role, Text: text, Created: parseTime(m.CreateTime)})
			}
		}
		node = n.Parent
	}
	for i, j := 0, len(th.Messages)-1; i < j; i, j = i+1, j-1 {
		th.Messages[i], th.Messages[j] = th.Messages[j], th.Messages[i]
	}
	return th, nil
}

// partText is a text part: a plain string, or the transcript of a voice mode
// turn ({"content_type":"audio_transcription","text":...}, in
// multimodal_text messages). Images and other parts give "".
func partText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var p struct {
		Type string `json:"content_type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &p) == nil && p.Type == "audio_transcription" {
		return strings.TrimSpace(p.Text)
	}
	return ""
}

// currentNode is the conversation's current_node: the message a share link
// points at.
func currentNode(body string) (string, error) {
	var doc struct {
		CurrentNode string `json:"current_node"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		return "", err
	}
	if doc.CurrentNode == "" {
		return "", errors.New("this conversation has no messages to share")
	}
	return doc.CurrentNode, nil
}

func parseModels(body string) ([]Model, error) {
	var doc struct {
		Models []struct {
			Slug, Title, Description string
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		return nil, err
	}
	out := make([]Model, 0, len(doc.Models))
	for _, m := range doc.Models {
		out = append(out, Model{Slug: m.Slug, Title: m.Title, Description: m.Description})
	}
	return out, nil
}

// answerPath is the one rule for which request carries the answer:
// POST .../backend-api/f/conversation or .../backend-api/conversation, not
// /conversation/prepare, /conversation/<id> and the like. hookJS tees the
// requests whose path matches it, and the pump follows only POSTs.
const answerPath = `/backend-api/(f/)?conversation$`

var answerRE = regexp.MustCompile(answerPath)

func isAnswer(method, u string) bool {
	p, err := url.Parse(u)
	if err != nil {
		return false
	}
	return strings.EqualFold(method, "POST") && answerRE.MatchString(p.Path)
}
