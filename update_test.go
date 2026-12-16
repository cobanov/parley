package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type releaseFiles map[string][]byte

func (files releaseFiles) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.Host != "prly.chat" || req.Method != "GET" || req.URL.RawQuery != "" {
		return nil, fmt.Errorf("unexpected update request %s", req.URL)
	}
	data, ok := files[req.URL.Path]
	res := &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}
	if !ok {
		res.StatusCode = 404
	}
	return res, nil
}

func TestSignedUpdate(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	const latest = "v0.10.0"
	const base = "/dl/" + latest + "/"
	const manifest = base + "SHA256SUMS"
	name := "parley"
	asset := "parley-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
		asset += ".exe"
	}
	script := []byte("  version=" + latest + "\n")
	binary := []byte("verified binary")
	sums := fmt.Sprintf("# parley %s\n%s  install.sh\n%s  %s\n", latest, checksum(script), checksum(binary), asset)
	for _, tc := range []string{"upgrade", "current", "downgrade", "wrong version", "wrong platform",
		"ambiguous", "wrong hash", "bad manifest signature", "bad binary signature", "unsigned",
		"tampered installer", "oversized", "invalid version", "missing receipt", "modified install",
		"link", "busy", "stale", "canceled"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			must(t, os.Chmod(dir, 0700))
			exe, stamp := filepath.Join(dir, name), filepath.Join(dir, ".parley.sha256")
			old := []byte("old binary")
			receipt := checksum(old)
			must(t, os.WriteFile(exe, old, 0755))
			files := releaseFiles{"/install.sh": script}
			sign := func(path string, data []byte) {
				sum := sha256.Sum256(data)
				sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, sum[:])
				must(t, err)
				files[path], files[path+".sig"] = data, sig
			}
			sign(manifest, []byte(sums))
			sign(base+asset, binary)
			current := "v0.9.9"
			switch tc {
			case "current":
				current = latest
				delete(files, base+asset)
			case "downgrade":
				current = "v0.11.0"
			case "wrong version":
				sign(manifest, []byte(strings.Replace(sums, latest, "v0.9.0", 1)))
			case "wrong platform":
				sign(manifest, []byte(strings.Replace(sums, asset, "parley-other", 1)))
			case "ambiguous":
				sign(manifest, []byte(sums+checksum(binary)+"  "+asset+"\n"))
			case "wrong hash":
				sign(base+asset, []byte("another valid release"))
			case "bad manifest signature":
				files[manifest+".sig"][0] ^= 1
			case "bad binary signature":
				files[base+asset+".sig"][0] ^= 1
			case "unsigned":
				delete(files, base+asset+".sig")
			case "tampered installer":
				files["/install.sh"] = append([]byte("false\n"), script...)
			case "oversized":
				files["/install.sh"] = append(script, make([]byte, 32768)...)
			case "invalid version":
				files["/install.sh"] = []byte("  version=v0.010.0\n")
			case "modified install":
				receipt = checksum([]byte("expected binary"))
			case "link":
				must(t, os.Link(exe, filepath.Join(dir, "linked")))
			case "busy":
				lock, err := lockFile(filepath.Join(dir, ".parley-update.lock"), "busy")
				must(t, err)
				defer lock.Close()
			case "stale":
				must(t, os.Mkdir(filepath.Join(dir, ".parley-update"), 0700))
			}
			if tc != "missing receipt" {
				must(t, os.WriteFile(stamp, []byte(receipt), 0600))
			}
			r := releases{client(""), &key.PublicKey}
			r.client.Transport = files
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc == "canceled" {
				cancel()
			}
			got, err := r.install(ctx, exe, current)
			if tc == "upgrade" || tc == "stale" || tc == "current" {
				must(t, err)
				if got != latest {
					t.Fatal(got)
				}
			} else if err == nil {
				t.Fatal("unexpected update success")
			}
			want := old
			if tc == "upgrade" || tc == "stale" {
				want = binary
				receipt = checksum(want) + "\n"
			}
			b, err := os.ReadFile(exe)
			must(t, err)
			if !bytes.Equal(b, want) {
				t.Fatal("incorrect executable")
			}
			s, err := os.ReadFile(stamp)
			if tc == "missing receipt" {
				if !os.IsNotExist(err) {
					t.Fatal("created a missing receipt")
				}
			} else if err != nil || string(s) != receipt {
				t.Fatal("incorrect installer receipt")
			}
			_, err = os.Lstat(filepath.Join(dir, ".parley-update"))
			if tc == "stale" && err != nil || tc != "stale" && !os.IsNotExist(err) {
				t.Fatal("incorrect update lock state")
			}
		})
	}
}

func TestUpdateArguments(t *testing.T) {
	for _, cmd := range []string{"u", "update"} {
		if !errors.Is(run(t.Context(), []string{cmd, "v0.1.0"}), usage) {
			t.Fatalf("%s accepted a target version", cmd)
		}
	}
}

func TestUpdateProtectsExistingFiles(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	name := "parley"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe := filepath.Join(dir, name)
	stamp := filepath.Join(dir, ".parley.sha256")
	old, next := []byte("old binary"), []byte("new binary")
	must(t, os.WriteFile(exe, old, 0755))
	must(t, os.WriteFile(stamp, []byte(checksum(old)), 0600))
	before, err := executableInfo(exe)
	must(t, err)
	must(t, os.Rename(exe, exe+".moved"))
	must(t, os.WriteFile(exe, old, 0755))
	if replaceInstall(exe, before, next, checksum(next)) == nil {
		t.Fatal("overwrote a concurrent installation")
	}
	before, err = executableInfo(exe)
	must(t, err)
	if runtime.GOOS == "windows" {
		// Force the swap to fail after the receipt has been replaced.
		must(t, os.WriteFile(filepath.Join(dir, ".parley-previous.exe"), []byte("unrelated"), 0600))
	} else {
		must(t, os.Chmod(stamp, 0664))
	}
	if replaceInstall(exe, before, next, checksum(next)) == nil {
		t.Fatal("unsafe destination accepted")
	}
	installed, err := os.ReadFile(exe)
	must(t, err)
	receipt, err := os.ReadFile(stamp)
	must(t, err)
	if !bytes.Equal(installed, old) || string(receipt) != checksum(old) {
		t.Fatal("failed update changed the installation")
	}
}

func TestSuccessiveUpdates(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	name := "parley"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe := filepath.Join(dir, name)
	stamp := filepath.Join(dir, ".parley.sha256")
	old := []byte("first")
	must(t, os.WriteFile(exe, old, 0755))
	must(t, os.WriteFile(stamp, []byte(checksum(old)), 0600))
	for _, version := range []string{"second", "third"} {
		next := []byte(version)
		before, err := executableInfo(exe)
		must(t, err)
		must(t, replaceInstall(exe, before, next, checksum(next)))
		_, err = managedFile(exe, stamp)
		must(t, err)
		if runtime.GOOS == "windows" {
			prev, err := managedFile(filepath.Join(dir, ".parley-previous.exe"), filepath.Join(dir, ".parley-previous.sha256"))
			must(t, err)
			if strings.TrimSpace(prev) != checksum(old) {
				t.Fatal("wrong previous executable")
			}
		}
		old = next
	}
}
