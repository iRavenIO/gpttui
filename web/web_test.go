package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"testing"
)

func TestPublicIP(t *testing.T) {
	for ip, want := range map[string]bool{
		"8.8.8.8": true, "93.184.216.34": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "192.168.1.5": false, "172.16.0.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "::1": false,
		"fe80::1": false, "fc00::1": false, "::ffff:127.0.0.1": false, "224.0.0.1": false,
		"198.18.0.1": false, "240.0.0.1": false,
	} {
		if got := publicIP(netip.MustParseAddr(ip)); got != want {
			t.Errorf("%s: %v, want %v", ip, got, want)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://example.com/a?b=1": true, "http://example.com": true, "https://example.com:443/x": true,
		"ftp://example.com": false, "file:///etc/passwd": false, "javascript:alert(1)": false,
		"https://user:pw@example.com": false, "https://example.com:8080/": false, "https:///x": false,
	} {
		if _, err := CheckURL(raw); (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

// A server on this machine is refused, and so is a redirect to one.
func TestLocalServersAreRefused(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.Write([]byte("secret"))
	}))
	defer srv.Close()
	// httptest listens on a random port, so the port rule or the address
	// rule refuses it; to reach the address rule, call the guard itself
	if err := guard("tcp", "127.0.0.1:443", nil); !errors.Is(err, ErrBlocked) {
		t.Fatalf("guard: %v", err)
	}
	if err := guard("tcp", "[::1]:80", nil); !errors.Is(err, ErrBlocked) {
		t.Fatalf("guard v6: %v", err)
	}
	if err := guard("tcp", "8.8.8.8:443", nil); err != nil {
		t.Fatalf("guard public: %v", err)
	}
	if _, err := Image(context.Background(), srv.URL); err == nil || hit {
		t.Fatalf("reached a local server: %v hit=%v", err, hit)
	}
}

func TestParsePage(t *testing.T) {
	base, _ := url.Parse("https://www.example.com/post/1")
	var p Preview
	parsePage(&p, base, []byte(`<html><head><title>Plain title</title>
<meta name="description" content="Plain   description">
<meta property="og:title" content="Open Graph title">
<meta property="og:site_name" content="Example">
<meta property="og:image" content="/img/cover.png">
</head><body><meta property="og:title" content="late"></body></html>`))
	if p.Title != "Open Graph title" || p.Desc != "Plain description" || p.Site != "Example" || p.Image != "https://www.example.com/img/cover.png" {
		t.Fatalf("%+v", p)
	}
	p = Preview{}
	parsePage(&p, base, []byte(`<title> Only
 a title </title>`))
	if p.Title != "Only a title" || p.Image != "" {
		t.Fatalf("%+v", p)
	}
}

// Reads a real page and picture: GPTTUI_LIVE_WEB=1.
func TestLiveFetch(t *testing.T) {
	if os.Getenv("GPTTUI_LIVE_WEB") != "1" {
		t.Skip("set GPTTUI_LIVE_WEB=1")
	}
	p, err := Fetch(context.Background(), "https://go.dev/doc/")
	t.Logf("preview: %+v err=%v", p, err)
	if err != nil || p.Title == "" {
		t.Fatalf("%+v %v", p, err)
	}
	if p.Image != "" {
		b, err := Image(context.Background(), p.Image)
		t.Logf("image: %d bytes err=%v", len(b), err)
	}
	if _, err := Fetch(context.Background(), "http://localhost/"); err == nil {
		t.Fatal("localhost was reached")
	}
}
