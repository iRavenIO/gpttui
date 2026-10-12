package web

import (
	"bytes"
	"context"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Preview is what a link shows: the page's title and description, the site
// and a picture. Image is an address, or empty.
type Preview struct {
	URL, Site, Title, Desc, Image string
	IsImage                       bool // the link is a picture itself
}

// Fetch reads the page a link points to for its preview. A link to a
// picture is a preview of that picture.
func Fetch(ctx context.Context, raw string) (Preview, error) {
	body, ctype, final, _, err := get(ctx, raw, "text/html,application/xhtml+xml,image/*;q=0.8", MaxPage)
	if err != nil {
		return Preview{}, err
	}
	p := Preview{URL: raw, Site: site(final)}
	if strings.HasPrefix(ctype, "image/") {
		p.IsImage, p.Image = true, final.String()
		p.Title = path.Base(final.Path)
		return p, nil
	}
	if ctype != "" && !strings.Contains(ctype, "html") {
		p.Title = path.Base(final.Path)
		return p, nil
	}
	parsePage(&p, final, body)
	return p, nil
}

func site(u *url.URL) string { return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") }

// parsePage fills p from the head of an HTML page: Open Graph first, then
// Twitter's tags, then the plain title and description.
func parsePage(p *Preview, base *url.URL, body []byte) {
	meta := map[string]string{}
	title := ""
	tz := html.NewTokenizer(bytes.NewReader(body))
	inTitle := false
walk:
	for {
		switch tz.Next() {
		case html.ErrorToken:
			break walk
		case html.StartTagToken, html.SelfClosingTagToken:
			t := tz.Token()
			switch t.Data {
			case "body":
				break walk // everything wanted is in the head
			case "title":
				inTitle = true
			case "meta":
				var key, val string
				for _, a := range t.Attr {
					switch a.Key {
					case "property", "name":
						if key == "" {
							key = strings.ToLower(a.Val)
						}
					case "content":
						val = a.Val
					}
				}
				if key != "" && val != "" && meta[key] == "" {
					meta[key] = val
				}
			}
		case html.TextToken:
			if inTitle && title == "" {
				title = string(tz.Text())
			}
		case html.EndTagToken:
			if t := tz.Token(); t.Data == "title" {
				inTitle = false
			}
		}
	}
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(meta[k]); v != "" {
				return v
			}
		}
		return ""
	}
	p.Title = clean(first("og:title", "twitter:title"), 160)
	if p.Title == "" {
		p.Title = clean(title, 160)
	}
	p.Desc = clean(first("og:description", "twitter:description", "description"), 400)
	if s := clean(first("og:site_name"), 60); s != "" {
		p.Site = s
	}
	if img := first("og:image", "og:image:url", "twitter:image", "twitter:image:src"); img != "" {
		if ref, err := url.Parse(img); err == nil {
			if abs := base.ResolveReference(ref); abs.Scheme == "http" || abs.Scheme == "https" {
				p.Image = abs.String()
			}
		}
	}
}

// clean makes s one line of at most max runes.
func clean(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		r := []rune(s)
		s = string(r[:max-1]) + "…"
	}
	return s
}
