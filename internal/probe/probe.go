// Package probe asks a local server for its front page and reads the title,
// description and icon from it.
package probe

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Page is what a server says about itself. Web is false when the port does
// not speak HTTP at all.
type Page struct {
	Web         bool
	Scheme      string
	Status      int
	Title       string
	Description string
	Icon        []byte
	IconType    string
}

const (
	pageTimeout = 1500 * time.Millisecond
	iconTimeout = time.Second
	maxPage     = 512 << 10
	maxIcon     = 256 << 10
)

// Prober fetches pages from this machine only.
type Prober struct{ UserAgent string }

// Probe requests / from port, connecting to dialHost ("127.0.0.1", "::1"...).
// The request itself says "localhost", which dev servers with a host
// allowlist expect.
func (p Prober) Probe(ctx context.Context, dialHost string, port int) Page {
	addr := net.JoinHostPort(dialHost, fmt.Sprint(port))
	transport := &http.Transport{
		Proxy: nil, // never send local requests through a proxy
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, addr)
		},
		// Local certificates are self-signed, and the peer is this machine.
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	}
	host := fmt.Sprintf("localhost:%d", port)
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Host != host || len(via) > 5 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}

	for _, scheme := range []string{"http", "https"} {
		page, retry := p.fetch(ctx, client, scheme+"://"+host+"/")
		if !retry {
			page.Scheme = scheme
			return page
		}
	}
	return Page{}
}

// fetch reads the page at address. retry is true when the server did not
// answer in HTTP, or complained that it wants TLS.
func (p Prober) fetch(ctx context.Context, client *http.Client, address string) (page Page, retry bool) {
	pageCtx, cancel := context.WithTimeout(ctx, pageTimeout)
	defer cancel()
	resp, err := p.get(pageCtx, client, address, "text/html,*/*;q=0.8")
	if err != nil {
		return Page{}, true
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	if resp.StatusCode == http.StatusBadRequest && strings.Contains(string(body), "HTTPS") {
		return Page{}, true
	}

	page = Page{Web: true, Status: resp.StatusCode}
	if !strings.Contains(resp.Header.Get("Content-Type"), "html") {
		return page, false
	}
	doc := string(body)
	page.Description = description(doc)
	if resp.StatusCode < 400 { // "404 Not Found" is not a title
		page.Title = title(doc)
	}
	page.Icon, page.IconType = p.icon(ctx, client, resp.Request.URL, doc)
	return page, false
}

func (p Prober) get(ctx context.Context, client *http.Client, address, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.UserAgent)
	req.Header.Set("Accept", accept)
	return client.Do(req)
}

func (p Prober) icon(ctx context.Context, client *http.Client, base *url.URL, doc string) ([]byte, string) {
	href := iconHref(doc)
	if data, ok := strings.CutPrefix(href, "data:"); ok {
		return decodeDataURI(data)
	}
	if href == "" {
		href = "/favicon.ico"
	}
	target, err := base.Parse(href)
	if err != nil || target.Host != base.Host {
		return nil, "" // icons on other hosts are not worth a trip outside
	}
	ctx, cancel := context.WithTimeout(ctx, iconTimeout)
	defer cancel()
	resp, err := p.get(ctx, client, target.String(), "image/*")
	if err != nil {
		return nil, ""
	}
	defer resp.Body.Close()
	contentType := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(contentType, "image/") {
		return nil, ""
	}
	icon, err := io.ReadAll(io.LimitReader(resp.Body, maxIcon+1))
	if err != nil || len(icon) == 0 || len(icon) > maxIcon {
		return nil, ""
	}
	return icon, contentType
}

func decodeDataURI(data string) ([]byte, string) {
	meta, payload, ok := strings.Cut(data, ",")
	if !ok || !strings.HasPrefix(meta, "image/") || len(payload) > maxIcon {
		return nil, ""
	}
	if contentType, isBase64 := strings.CutSuffix(meta, ";base64"); isBase64 {
		icon, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, ""
		}
		return icon, contentType
	}
	text, err := url.PathUnescape(payload)
	if err != nil {
		return nil, ""
	}
	return []byte(text), meta
}

// The head of a page is regular enough for expressions, and staying in the
// standard library keeps the binary free of dependencies.
var (
	titleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	metaTag  = regexp.MustCompile(`(?is)<meta\s[^>]*>`)
	linkTag  = regexp.MustCompile(`(?is)<link\s(?:"[^"]*"|'[^']*'|[^'">])*>`)
	attr     = regexp.MustCompile(`(?is)([a-z:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	svgBlock = regexp.MustCompile(`(?is)<svg\b.*?</svg>|<script\b.*?</script>|<!--.*?-->`)
)

func title(doc string) string {
	m := titleTag.FindStringSubmatch(svgBlock.ReplaceAllString(doc, ""))
	if m == nil {
		return ""
	}
	return clean(m[1])
}

func description(doc string) string {
	var og string
	for _, tag := range metaTag.FindAllString(doc, 200) {
		a := attributes(tag)
		switch {
		case strings.EqualFold(a["name"], "description") && a["content"] != "":
			return clean(a["content"])
		case strings.EqualFold(a["property"], "og:description"):
			og = clean(a["content"])
		}
	}
	return og
}

func iconHref(doc string) string {
	for _, tag := range linkTag.FindAllString(doc, 200) {
		a := attributes(tag)
		for rel := range strings.FieldsSeq(strings.ToLower(a["rel"])) {
			if rel == "icon" {
				return html.UnescapeString(a["href"])
			}
		}
	}
	return ""
}

func attributes(tag string) map[string]string {
	attrs := map[string]string{}
	for _, m := range attr.FindAllStringSubmatch(tag, -1) {
		attrs[strings.ToLower(m[1])] = m[2] + m[3] + m[4]
	}
	return attrs
}

func clean(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(s)), " ")
}
