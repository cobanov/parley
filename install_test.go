package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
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
	must(t, os.Chmod(dir, 0700))
	write := func(name, body string) { must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0700)) }
	write("fixture", "#!/bin/sh\necho 'parley "+version+"'\n")
	write("curl", `#!/bin/sh
set -eu
[ "$1" = "-q" ] || exit 1
while [ "$1" != "-o" ]; do url=$1; shift; done
case "$url" in
 */SHA256SUMS) cp "$HOME/manifest" "$2" ;;
 */SHA256SUMS.sig) cp "$HOME/manifest.sig" "$2" ;;
 *.sig) cp "$HOME/fixture.sig" "$2" ;;
 *) cp "$HOME/fixture" "$2" ;;
esac
`)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	must(t, err)
	pin, err := os.ReadFile("release.pem")
	must(t, err)
	script, err := os.ReadFile("install.sh")
	must(t, err)
	installer := strings.Replace(string(script), string(pin), string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})), 1)
	write("test.sh", installer)
	sign := func(name string) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		must(t, err)
		d := sha256.Sum256(b)
		sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, d[:])
		must(t, err)
		write(name+".sig", string(sig))
	}
	fixture, err := os.ReadFile(filepath.Join(dir, "fixture"))
	must(t, err)
	hash := fmt.Sprintf("%x", sha256.Sum256(fixture))
	install := func(sum string, pass bool) {
		write("manifest", fmt.Sprintf("# parley %s\n%s  parley-%s-%s\n", version, sum, runtime.GOOS, runtime.GOARCH))
		sign("manifest")
		quick := exec.Command("sh")
		quick.Stdin = strings.NewReader(installer)
		pinned := exec.Command("sh", filepath.Join(dir, "test.sh"))
		for _, cmd := range []*exec.Cmd{quick, pinned} {
			cmd.Env = []string{"HOME=" + dir, "PATH=" + dir + ":/usr/bin:/bin", "SHELL=/bin/zsh"}
			out, err := cmd.CombinedOutput()
			if (err == nil) != pass {
				t.Fatalf("install via %v: %v %s", cmd.Args, err, out)
			}
		}
	}
	write("fixture.sig", "forged")
	install(hash, false)
	sign("fixture")
	install(strings.Repeat("0", 64), false)
	dest := filepath.Join(dir, ".local", "bin", "parley")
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
	// Neither a writable directory nor a dangling stamp is permission to overwrite.
	bin := filepath.Dir(dest)
	must(t, os.Chmod(bin, 0777))
	install(hash, false)
	must(t, os.Chmod(bin, 0700))
	must(t, os.Remove(dest))
	install(hash, false)
	must(t, os.Remove(filepath.Join(bin, ".parley.sha256")))
	must(t, os.Rename(bin, bin+"-saved"))
	must(t, os.Symlink(bin+"-saved", bin))
	install(hash, false)
	must(t, os.Remove(bin))
	must(t, os.Rename(bin+"-saved", bin))
	write(".local/bin/parley", "unrelated")
	install(hash, false)
	got, err := os.ReadFile(dest)
	must(t, err)
	if string(got) != "unrelated" {
		t.Fatal("unrelated binary overwritten")
	}
}
