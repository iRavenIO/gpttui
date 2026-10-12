package engine

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Source is a page ChatGPT searched or opened. The text of an answer
// points to it with a <Cite refs={["turn3search1"]}/> tag.
type Source struct {
	URL, Title, Domain, Snippet string
}

// parseSources reads the sources of a conversation: the result groups on
// its messages' metadata, each entry named by its ref_id (turn index, kind,
// number) as "turn3search1".
func parseSources(body string) map[string]Source {
	var doc struct {
		Mapping map[string]struct {
			Message *struct {
				Metadata struct {
					Groups []struct {
						Domain  string `json:"domain"`
						Entries []struct {
							Ref struct {
								Turn int    `json:"turn_index"`
								Type string `json:"ref_type"`
								Idx  int    `json:"ref_index"`
							} `json:"ref_id"`
							URL     string `json:"url"`
							Title   string `json:"title"`
							Snippet string `json:"snippet"`
							Attr    string `json:"attribution"`
						} `json:"entries"`
					} `json:"search_result_groups"`
				} `json:"metadata"`
			} `json:"message"`
		} `json:"mapping"`
	}
	if json.Unmarshal([]byte(body), &doc) != nil {
		return nil
	}
	out := map[string]Source{}
	for _, n := range doc.Mapping {
		if n.Message == nil {
			continue
		}
		for _, g := range n.Message.Metadata.Groups {
			for _, e := range g.Entries {
				if e.URL == "" || e.Ref.Type == "" {
					continue
				}
				dom := firstNonEmpty(g.Domain, e.Attr)
				if dom == "" {
					if u, err := url.Parse(e.URL); err == nil {
						dom = u.Hostname()
					}
				}
				out[fmt.Sprintf("turn%d%s%d", e.Ref.Turn, e.Ref.Type, e.Ref.Idx)] = Source{
					URL: e.URL, Title: e.Title, Domain: strings.TrimPrefix(strings.ToLower(dom), "www."), Snippet: e.Snippet,
				}
			}
		}
	}
	return out
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// Sources fetches the conversation and reads its sources; the page stays
// where it is. The window asks once an answer is complete, because the
// stream brings the tags first and the sources later.
func (e *Engine) Sources(id string) (map[string]Source, error) {
	if err := CheckID("conversation", id); err != nil {
		return nil, err
	}
	body, err := e.call("conversation", 30*time.Second, id)
	if err != nil {
		return nil, err
	}
	return parseSources(body), nil
}
