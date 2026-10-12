// Package web fetches the pages and pictures that links in an answer point
// to, for link previews and web images. The address comes from the text of
// an answer, so nothing here may reach a machine on this computer or its
// network: every connection is checked as it is made.
package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const (
	// MaxImage is the most bytes a picture may have.
	MaxImage = 12 << 20
	// MaxPage is how much of a page is read for its title and picture.
	MaxPage = 512 << 10

	timeout   = 12 * time.Second
	maxRedirs = 5
	userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36"
)

// ErrBlocked is an address that is not on the public internet.
var ErrBlocked = errors.New("that address is not on the public internet")

// publicIP says whether ip is a global unicast address that is not
// private, loopback, link-local, carrier-grade NAT or otherwise special.
func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	switch {
	case !ip.IsValid(), !ip.IsGlobalUnicast(), ip.IsPrivate(), ip.IsLoopback(), ip.IsLinkLocalUnicast(),
		ip.IsLinkLocalMulticast(), ip.IsMulticast(), ip.IsUnspecified(), ip.IsInterfaceLocalMulticast():
		return false
	}
	if ip.Is4() {
		b := ip.As4()
		switch {
		case b[0] == 100 && b[1]&0xc0 == 64: // 100.64.0.0/10
			return false
		case b[0] == 192 && b[1] == 0 && b[2] == 0: // 192.0.0.0/24
			return false
		case b[0] == 198 && (b[1] == 18 || b[1] == 19): // 198.18.0.0/15
			return false
		case b[0] >= 240:
			return false
		}
	}
	return true
}

// guard runs on every connection the client makes, redirects and name
// lookups included, with the address about to be dialled.
func guard(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return ErrBlocked
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !publicIP(ip) {
		return ErrBlocked
	}
	return nil
}

// CheckURL accepts only http and https addresses on the usual ports, with
// no password in them.
func CheckURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%q is not a web address", raw)
	}
	if u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("%q is not a plain web address", raw)
	}
	if p := u.Port(); p != "" && p != "80" && p != "443" {
		return nil, fmt.Errorf("port %s is not used for links", p)
	}
	return u, nil
}

func client() *http.Client {
	d := &net.Dialer{Timeout: 8 * time.Second, Control: guard}
	tr := &http.Transport{
		Proxy:                  nil, // the guard sees the real address
		DialContext:            d.DialContext,
		TLSHandshakeTimeout:    8 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 64 << 10,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirs {
				return errors.New("too many redirects")
			}
			_, err := CheckURL(req.URL.String())
			return err
		},
	}
}

// get fetches raw and returns the body read up to max bytes, with its
// content type; truncated says there was more.
func get(ctx context.Context, raw, accept string, max int64) (body []byte, ctype string, final *url.URL, truncated bool, err error) {
	u, err := CheckURL(raw)
	if err != nil {
		return nil, "", nil, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", nil, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "en")
	resp, err := client().Do(req)
	if err != nil {
		return nil, "", nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", nil, false, fmt.Errorf("the site answered HTTP %d", resp.StatusCode)
	}
	ctype = strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
	body, err = io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, "", nil, false, err
	}
	if int64(len(body)) > max {
		body, truncated = body[:max], true
	}
	return body, ctype, resp.Request.URL, truncated, nil
}

// Image fetches a picture. A page or a file too large is an error.
func Image(ctx context.Context, raw string) ([]byte, error) {
	body, ctype, _, truncated, err := get(ctx, raw, "image/png,image/jpeg,image/gif,image/webp,image/*;q=0.8", MaxImage)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, errors.New("the picture is too large")
	}
	if !strings.HasPrefix(ctype, "image/") {
		return nil, fmt.Errorf("that address is not a picture (%s)", ctype)
	}
	return body, nil
}
