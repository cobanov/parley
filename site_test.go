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
	// Check the copyable blocks byte for byte against the pinned release commands.
	page := w.Body.String()
	for _, lang := range []string{"sh", "powershell"} {
		_, block, ok := strings.Cut(readme, "```"+lang+"\n")
		cmd, _, end := strings.Cut(block, "\n```")
		if !ok || !end || !strings.Contains(html.UnescapeString(page), "<code>"+cmd+"</code>") {
			t.Errorf("%s installer on website differs from README", lang)
		}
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
	for _, path := range []string{"/r/test", "/index.html", "/private.txt", "/../README.md", "/site.js?test", "/dl/v0.4.0/site.js"} {
		w := serve(dir, path, browser)
		if w.Code != 404 || w.Header().Get("Content-Security-Policy") != defaultCSP {
			t.Errorf("unexpected site fallback for %s", path)
		}
	}
	if serve("", "/", browser).Code != 404 {
		t.Error("website enabled on a relay without downloads")
	}
}
