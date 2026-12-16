package main

import (
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLandingPage(t *testing.T) {
	serve := func(dir, path, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		secureHTTP(downloads(http.NotFoundHandler(), dir)).ServeHTTP(w, r)
		return w
	}
	const dir = "site/public"
	const browser = "text/html,application/xhtml+xml,*/*;q=0.8"
	for path, media := range siteFiles {
		w := serve(dir, path, browser)
		if w.Header().Get("Cache-Control") != "no-store, no-transform" {
			t.Errorf("unexpected cache policy for %s", path)
		}
		if w.Code != 200 || w.Header().Get("Content-Type") != media || w.Body.Len() == 0 {
			t.Errorf("missing or mistyped site asset %s", path)
		}
	}
	w := serve(dir, "/", browser)
	policy := w.Header().Get("Content-Security-Policy")
	if w.Header().Get("Vary") != "Accept" || !strings.HasPrefix(policy, defaultCSP) || !strings.Contains(policy, "script-src 'self'") || strings.Contains(policy, "unsafe") {
		t.Error("unexpected landing page headers")
	}
	page := html.UnescapeString(w.Body.String())
	// Check both commands for each platform, including their default visibility.
	guide := readme
	for _, block := range []struct{ lang, tag string }{
		{"bash", `<code class="quick">`},
		{"powershell", `<code class="quick">`},
		{"sh", `<code class="pinned" hidden>`},
		{"powershell", `<code class="pinned" hidden>`},
	} {
		_, body, ok := strings.Cut(guide, "```"+block.lang+"\n")
		cmd, rest, end := strings.Cut(body, "\n```")
		if !ok || !end || !strings.Contains(page, block.tag+cmd+"</code>") || !strings.Contains(installHelp(), cmd) {
			t.Errorf("%s installer on website differs from README", block.lang)
		}
		guide = rest
	}
	if !strings.Contains(page, "/dl/"+version+"/README.md") {
		t.Error("website must reference current release")
	}
	for _, r := range []*httptest.ResponseRecorder{
		serve(dir, "/", "*/*"),
		serve(dir, "/", "text/plain"),
		serve(t.TempDir(), "/", browser),
	} {
		if r.Body.String() != installHelp() || r.Header().Get("Content-Security-Policy") != defaultCSP {
			t.Error("lost plain-text installation help")
		}
	}
	for _, path := range []string{"/r/test", "/join.html", "/index.html", "/private.txt", "/../README.md", "/site.js?test", "/dl/" + version + "/site.js"} {
		w := serve(dir, path, browser)
		if w.Code != 404 || w.Header().Get("Content-Security-Policy") != defaultCSP {
			t.Errorf("unexpected site fallback for %s", path)
		}
	}
	if serve("", "/", browser).Code != 404 {
		t.Error("website enabled on a relay without downloads")
	}
}

func TestInvitationPage(t *testing.T) {
	const path = "/r/0123456789abcdef0123456789abcdef"
	relay := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	h := secureHTTP(downloads(relay, "site/public"))
	request := func(method, url string, header http.Header) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, nil)
		r.Header = header
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := request("GET", "/j", http.Header{"Accept": {"text/html"}})
	page := w.Body.String()
	if w.Code != 200 || w.Header().Get("Content-Type") != siteFiles["/"] ||
		!strings.Contains(page, "<code>parley join</code>") || strings.Contains(page, "<script") ||
		strings.Contains(page, path[3:]) || page != request("GET", path, nil).Body.String() ||
		page != request("GET", "/r/"+strings.Repeat("f", 32), nil).Body.String() {
		t.Fatal("expected the same static instructions for every room")
	}
	policy := w.Header().Get("Content-Security-Policy")
	if !strings.HasPrefix(policy, defaultCSP) || strings.Contains(policy, "script-src") ||
		w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Cache-Control") != "no-store, no-transform" ||
		w.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatal("unsafe invitation headers")
	}
	for _, url := range []string{"/j", path} {
		if request("HEAD", url, nil).Code != 200 || request("GET", url+"?invite=test", nil).Code != 404 {
			t.Error("unexpected invitation route")
		}
	}
	if request("GET", path, http.Header{"Upgrade": {"websocket"}}).Code != http.StatusTeapot ||
		request("GET", path, http.Header{"Room-Version": {"2"}}).Code != http.StatusTeapot ||
		request("POST", path, nil).Code != http.StatusTeapot {
		t.Error("website intercepted a relay request")
	}
}
