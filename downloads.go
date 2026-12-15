package main

import (
	_ "embed"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// Keep the versioned commands and independent pinning warning identical to
// the signed README. No script text comes from an HTTP request.
//
//go:embed README.md
var readme string

func installHelp() string {
	_, section, _ := strings.Cut(readme, "## Install or update\n")
	help, _, _ := strings.Cut(section, "Never pipe")
	return "Parley · encrypted terminal chat\n" + help + "  parley c Mert   create\n  parley j Fethi  join\n  parley --help\n"
}

// Only a standalone, explicitly configured relay serves public releases.
// No directory listings, redirects, arbitrary paths or access outside root.
var releaseFile = regexp.MustCompile(
	`^/dl/v[0-9]+\.[0-9]+\.[0-9]+/(` +
		`install\.(sh|ps1)|README\.md|DESIGN\.md|` +
		`release\.pem|SHA256SUMS(\.sig)?|LICENSE|THIRD-PARTY\.txt|` +
		`(parley|room)-(darwin|linux|windows)-(amd64|arm64)(\.exe)?(\.sig)?)$`,
)

// The website is optional and has a fixed set of files. Room and download
// URLs never use the HTML handler, even when opened in a browser.
var siteFiles = map[string]string{
	"/":                            "text/html; charset=utf-8",
	"/style.css":                   "text/css; charset=utf-8",
	"/site.js":                     "text/javascript; charset=utf-8",
	"/mono.woff2":                  "font/woff2",
	"/parley-horizontal-light.svg": "image/svg+xml",
	"/scarlet.png":                 "image/png",
	"/blue.png":                    "image/png",
	"/favicon.svg":                 "image/svg+xml",
	"/favicon.ico":                 "image/x-icon",
	"/apple-touch-icon.png":        "image/png",
	"/og.png":                      "image/png",
	"/robots.txt":                  "text/plain; charset=utf-8",
	"/llms.txt":                    "text/plain; charset=utf-8",
	"/OFL.txt":                     "text/plain; charset=utf-8",
	"/sitemap.xml":                 "application/xml",
}

func downloads(next http.Handler, dir string) http.Handler {
	if dir == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if (r.Method != "GET" && r.Method != "HEAD") || strings.HasPrefix(path, "/r/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if path == "/" {
			w.Header().Set("Vary", "Accept")
			if !strings.Contains(r.Header.Get("Accept"), "text/html") {
				io.WriteString(w, installHelp())
				return
			}
		}
		name := strings.TrimPrefix(path, "/")
		media := siteFiles[path]
		switch {
		case path == "/":
			name = "index.html"
		case media != "", path == "/install.sh", path == "/install.ps1":
		default:
			if !releaseFile.MatchString(path) {
				http.NotFound(w, r)
				return
			}
			if strings.Contains(path, "/parley-") || strings.Contains(path, "/room-") || strings.HasSuffix(path, ".sig") {
				w.Header().Set("Content-Type", "application/octet-stream")
			}
			w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
		}
		f, err := os.OpenInRoot(dir, name)
		if path == "/" && os.IsNotExist(err) {
			io.WriteString(w, installHelp())
			return
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if media != "" {
			w.Header().Set("Content-Type", media)
			// Keep proxies from injecting analytics into the landing page.
			w.Header().Set("Cache-Control", "no-store, no-transform")
		}
		if path == "/" {
			const assets = "; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'"
			w.Header().Set("Content-Security-Policy", defaultCSP+assets)
		}
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
		http.ServeContent(w, r, st.Name(), st.ModTime(), f)
	})
}
