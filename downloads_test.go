package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHostedDefaultAndAliases(t *testing.T) {
	i, err := hostRoom(context.Background(), "", "")
	must(t, err)
	if i.host != "prly.chat" || i.pin != "" {
		t.Fatal("expected public relay")
	}
	for arg, want := range map[string]string{"c": "create", "j": "join", "a": "agent", "r": "read", "s": "send", "w": "watch", "u": "update", "join": "join", "hello": "hello"} {
		if expand(arg) != want {
			t.Fatal(arg)
		}
	}
}
func TestPublicDownloads(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "install.sh"), []byte("hello"), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "origin.key"), []byte("secret"), 0600))
	dir2 := filepath.Join(dir, "dl", version)
	must(t, os.MkdirAll(dir2, 0700))
	must(t, os.WriteFile(filepath.Join(dir2, "parley-linux-amd64"), []byte("binary"), 0600))
	h := downloads(http.NotFoundHandler(), dir)
	for path, want := range map[string]int{"/": 200, "/install.sh": 200, "/dl/" + version + "/parley-linux-amd64": 200, "/dl/": 404, "/r/test": 404, "/origin.key": 404, "/dl/v0.2.0/../../origin.key": 404, "/install.sh/../origin.key": 404} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want || w.Body.String() == "secret" {
			t.Fatal(path, w.Code)
		}
	}
}

func TestLegacyDownload(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "dl", "v0.3.2")
	must(t, os.MkdirAll(legacy, 0700))
	must(t, os.WriteFile(filepath.Join(legacy, "room-linux-amd64"), []byte("legacy"), 0600))
	w := httptest.NewRecorder()
	downloads(http.NotFoundHandler(), dir).ServeHTTP(w, httptest.NewRequest("GET", "/dl/v0.3.2/room-linux-amd64", nil))
	if w.Code != 200 || w.Body.String() != "legacy" || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatal("legacy download unavailable")
	}
}
