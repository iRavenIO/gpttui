package engine

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gitlab.com/koushamad/gpttui/stream"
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
// visible user and assistant messages, oldest first. A message with only
// files or pictures is kept. Pictures that tools made (charts) go to the
// next visible assistant message; with none after them they become an
// assistant message of their own.
func parseThread(id, body string) (Thread, error) {
	type wireMessage struct {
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
			Hidden      bool            `json:"is_visually_hidden_from_conversation"`
			SDK         json.RawMessage `json:"chatgpt_sdk"`
			Attachments []struct {
				Name string  `json:"name"`
				Mime string  `json:"mime_type"`
				Size float64 `json:"size"`
			} `json:"attachments"`
			Result struct {
				Messages []struct {
					Type   string  `json:"message_type"`
					URL    string  `json:"image_url"`
					Width  float64 `json:"width"`
					Height float64 `json:"height"`
				} `json:"messages"`
			} `json:"aggregate_result"`
		} `json:"metadata"`
	}
	var doc struct {
		Title       string `json:"title"`
		Model       string `json:"default_model_slug"`
		Gizmo       string `json:"gizmo_id"`
		CurrentNode string `json:"current_node"`
		Mapping     map[string]struct {
			Parent  string       `json:"parent"`
			Message *wireMessage `json:"message"`
		} `json:"mapping"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		return Thread{}, err
	}
	var chain []*wireMessage // newest first
	seen := map[string]bool{}
	for node := doc.CurrentNode; node != "" && !seen[node]; {
		seen[node] = true
		n, ok := doc.Mapping[node]
		if !ok {
			break
		}
		if n.Message != nil {
			chain = append(chain, n.Message)
		}
		node = n.Parent
	}

	th := Thread{ID: id, Title: doc.Title, Model: doc.Model, Gizmo: doc.Gizmo, Sources: parseSources(body)}
	var (
		pending    []Image
		pendingMsg *wireMessage // the first tool message that made pending
		report     *Message     // a research report, shown after the next reply
	)
	addReport := func() {
		if report != nil {
			th.Messages = append(th.Messages, *report)
			report = nil
		}
	}
	flush := func() {
		if len(pending) > 0 {
			th.Messages = append(th.Messages, Message{ID: pendingMsg.ID, Role: "assistant", Created: parseTime(pendingMsg.CreateTime), Images: pending})
		}
		pending, pendingMsg = nil, nil
	}
	for i := len(chain) - 1; i >= 0; i-- {
		m := chain[i]
		if m.Metadata.Hidden {
			continue
		}
		role := m.Author.Role
		if role == "tool" {
			if r, ok := parseResearch(m.Metadata.SDK, parseTime(m.CreateTime)); ok {
				th.Research = r
				report = nil
				if r.Report != "" {
					at := r.Stopped
					if at.IsZero() {
						at = r.Created
					}
					report = &Message{ID: m.ID, Role: "assistant", Text: r.Report, Created: at}
				}
				continue
			}
			for _, x := range m.Metadata.Result.Messages {
				if x.Type != "image" {
					continue
				}
				if fid := stream.FileID(x.URL); fid != "" {
					if pendingMsg == nil {
						pendingMsg = m
					}
					pending = addImage(pending, Image{FileID: fid, W: int(x.Width), H: int(x.Height)})
				}
			}
			for _, p := range m.Content.Parts {
				if im, ok := partImage(p); ok {
					if pendingMsg == nil {
						pendingMsg = m
					}
					pending = addImage(pending, im)
				}
			}
			continue
		}
		if (m.Content.Type != "text" && m.Content.Type != "multimodal_text") || (role != "user" && role != "assistant") {
			continue
		}
		var parts []string
		var images []Image
		for _, p := range m.Content.Parts {
			if s := partText(p); s != "" {
				parts = append(parts, s)
			}
			if im, ok := partImage(p); ok {
				images = addImage(images, im)
			}
		}
		var files []Attachment
		if role == "user" {
			for _, a := range m.Metadata.Attachments {
				files = append(files, Attachment{Name: a.Name, Mime: a.Mime, Size: int64(a.Size)})
			}
		}
		text := strings.Join(parts, "\n")
		if text == "" && len(files) == 0 && len(images) == 0 {
			continue
		}
		if role == "assistant" {
			// tool pictures first, then the ones the message holds itself
			merged := append([]Image(nil), pending...)
			for _, im := range images {
				merged = addImage(merged, im)
			}
			images = merged
			pending, pendingMsg = nil, nil
		} else {
			flush()
		}
		th.Messages = append(th.Messages, Message{ID: m.ID, Role: role, Text: text, Created: parseTime(m.CreateTime), Attachments: files, Images: images})
		if role == "assistant" {
			addReport()
		}
	}
	flush()
	addReport()
	return th, nil
}

func addImage(list []Image, im Image) []Image {
	for _, o := range list {
		if o.FileID == im.FileID {
			return list
		}
	}
	return append(list, im)
}

// partImage is an image_asset_pointer part.
func partImage(raw json.RawMessage) (Image, bool) {
	var p struct {
		Type    string  `json:"content_type"`
		Pointer string  `json:"asset_pointer"`
		Width   float64 `json:"width"`
		Height  float64 `json:"height"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Type != "image_asset_pointer" {
		return Image{}, false
	}
	id := stream.FileID(p.Pointer)
	if id == "" {
		return Image{}, false
	}
	return Image{FileID: id, W: int(p.Width), H: int(p.Height)}, true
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
