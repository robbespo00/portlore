package probe

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func probe(t *testing.T, addr net.Addr) Page {
	t.Helper()
	return Prober{UserAgent: "test"}.Probe(context.Background(), "127.0.0.1", addr.(*net.TCPAddr).Port)
}

const page = `<!doctype html><html><head>
<!-- <title>Old</title> --><svg><title>Logo</title></svg>
<title>
  Tom &amp; Jerry</title>
<meta content='Cat &lt;3 mouse' name="Description">
<link rel="shortcut icon" href="/static/icon.png?v=1&amp;x=2">
</head></html>`

func TestProbePage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.Redirect(w, r, "/home", http.StatusFound)
		case "/home":
			_, _ = w.Write([]byte(page))
		case "/static/icon.png":
			if r.URL.Query().Get("x") != "2" {
				t.Errorf("icon query = %q", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("PNG"))
		}
	}))
	defer srv.Close()

	got := probe(t, srv.Listener.Addr())
	if !got.Web || got.Scheme != "http" || got.Title != "Tom & Jerry" || got.Description != "Cat <3 mouse" {
		t.Errorf("page = %+v", got)
	}
	if string(got.Icon) != "PNG" || got.IconType != "image/png" {
		t.Errorf("icon = %q (%s)", got.Icon, got.IconType)
	}
}

func TestProbeTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><title>Secure</title>"))
	}))
	defer srv.Close()
	if got := probe(t, srv.Listener.Addr()); got.Scheme != "https" || got.Title != "Secure" {
		t.Errorf("page = %+v", got)
	}
}

func TestProbeErrorPageHasNoTitle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("<title>404 Not Found</title>"))
	}))
	defer srv.Close()
	if got := probe(t, srv.Listener.Addr()); !got.Web || got.Title != "" || got.Status != 404 {
		t.Errorf("page = %+v", got)
	}
}

// A redirect must not make portlore call out to another host.
func TestProbeStaysLocal(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "http://example.com/", http.StatusFound)
	}))
	defer srv.Close()
	if got := probe(t, srv.Listener.Addr()); !got.Web || got.Status != http.StatusFound {
		t.Errorf("page = %+v", got)
	}
	if hits > 2 { // the page and its favicon
		t.Errorf("followed the redirect: %d requests", hits)
	}
}

func TestProbeNotHTTP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("-ERR unknown command\r\n"))
			c.Close()
		}
	}()
	if got := probe(t, ln.Addr()); got.Web {
		t.Errorf("page = %+v", got)
	}
}

func TestDataURIIcon(t *testing.T) {
	href := iconHref(`<link rel="icon" href="data:image/svg+xml,<svg xmlns=%22x%22><text>⚓</text></svg>">`)
	icon, kind := decodeDataURI(href[len("data:"):])
	if string(icon) != `<svg xmlns="x"><text>⚓</text></svg>` || kind != "image/svg+xml" {
		t.Errorf("icon = %q (%s)", icon, kind)
	}
}
