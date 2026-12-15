package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Use local fixtures so no installer test needs the live distribution host.
func TestInstaller(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell installer")
	}
	dir := t.TempDir()
	write := func(name, body string) { must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0700)) }
	write("fixture", "#!/bin/sh\necho 'room "+version+"'\n")
	write("curl", `#!/bin/sh
set -eu
while [ "$1" != "-o" ]; do url=$1; shift; done
case "$url" in
 */SHA256SUMS)
    for os in linux darwin; do
      for arch in amd64 arm64; do
        printf '%s  room-%s-%s\n' "$CHECKSUM" "$os" "$arch"
      done
    done > "$2" ;;
 *) cp "$HOME/fixture" "$2" ;;
esac
`)
	fixture, err := os.ReadFile(filepath.Join(dir, "fixture"))
	must(t, err)
	hash := fmt.Sprintf("%x", sha256.Sum256(fixture))
	install := func(sum string, pass bool) {
		cmd := exec.Command("sh", "install.sh")
		cmd.Env = []string{"HOME=" + dir, "PATH=" + dir + ":/usr/bin:/bin", "SHELL=/bin/zsh", "CHECKSUM=" + sum}
		out, err := cmd.CombinedOutput()
		if (err == nil) != pass {
			t.Fatalf("install: %v %s", err, out)
		}
	}
	install(strings.Repeat("0", 64), false)
	dest := filepath.Join(dir, ".local", "bin", "room")
	if _, err = os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("corrupt download installed")
	}
	install(hash, true)
	install(hash, true)
	rc, err := os.ReadFile(filepath.Join(dir, ".zshrc"))
	must(t, err)
	if strings.Count(string(rc), "export PATH=") != 1 {
		t.Fatal("duplicated shell configuration")
	}
	write(".local/bin/room", "unrelated")
	install(hash, false)
	got, err := os.ReadFile(dest)
	must(t, err)
	if string(got) != "unrelated" {
		t.Fatal("unrelated binary overwritten")
	}
}
