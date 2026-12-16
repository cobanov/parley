package main

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed release.pem
var releaseKey []byte

const maxBinary = 32 << 20

var (
	versionLine = regexp.MustCompile(`(?m)^  version=(v[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9})$`)
	badRelease  = errors.New("release verification failed")
	unmanaged   = errors.New("not a verified installer-managed copy. Use the installer in a private directory")
)

func update(ctx context.Context) error {
	block, _ := pem.Decode(releaseKey)
	if block == nil {
		return badRelease
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := pub.(*rsa.PublicKey)
	if err != nil || !ok || key.N.BitLen() != 3072 {
		return badRelease
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// A release needs several requests to the same server.
	httpClient := client("")
	transport := httpClient.Transport.(*http.Transport)
	transport.DisableKeepAlives = false
	transport.ResponseHeaderTimeout = 30 * time.Second
	defer httpClient.CloseIdleConnections()
	src := releases{httpClient, key}
	latest, err := src.install(ctx, exe, version)
	if err != nil {
		return err
	}
	if latest == version {
		fmt.Println("Parley is up to date (" + version + ").")
	} else {
		fmt.Printf("Updated Parley %s → %s. Open rooms keep their current version.\n", version, latest)
	}
	return nil
}

type releases struct {
	client *http.Client
	key    *rsa.PublicKey
}

func (r releases) fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+publicRelay+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update download failed (HTTP %d)", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, badRelease
	}
	return data, nil
}

func (r releases) signed(ctx context.Context, path string, limit int64) ([]byte, error) {
	data, err := r.fetch(ctx, path, limit)
	if err != nil {
		return nil, err
	}
	sig, err := r.fetch(ctx, path+".sig", int64(r.key.Size()))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if rsa.VerifyPKCS1v15(r.key, crypto.SHA256, sum[:], sig) != nil {
		return nil, badRelease
	}
	return data, nil
}

// Release versions have exactly three decimal components.
func versionParts(v string) ([]int, error) {
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 || !strings.HasPrefix(v, "v") {
		return nil, badRelease
	}
	numbers := make([]int, 3)
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || strconv.Itoa(n) != part {
			return nil, badRelease
		}
		numbers[i] = n
	}
	return numbers, nil
}

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// The existing bootstrap script is only a version hint. Never execute it.
func targetVersion(hint []byte, current string) (string, error) {
	match := versionLine.FindAllSubmatch(hint, 2)
	if len(match) != 1 {
		return "", badRelease
	}
	latest := string(match[0][1])
	next, err := versionParts(latest)
	if err != nil {
		return "", err
	}
	old, err := versionParts(current)
	if err != nil {
		return "", err
	}
	if slices.Compare(next, old) < 0 {
		return "", errors.New("refusing to downgrade Parley")
	}
	return latest, nil
}

// Bind the exact bootstrap script and platform to this signed release.
func releaseHash(manifest, hint []byte, latest, asset string) (string, error) {
	header, lines, _ := strings.Cut(string(manifest), "\n")
	if header != "# parley "+latest {
		return "", badRelease
	}
	files := make(map[string]string)
	for line := range strings.SplitSeq(strings.TrimSuffix(lines, "\n"), "\n") {
		hash, name, ok := strings.Cut(line, "  ")
		if !ok || len(hash) != 64 || files[name] != "" {
			return "", badRelease
		}
		files[name] = hash
	}
	if files["install.sh"] != checksum(hint) || files[asset] == "" {
		return "", badRelease
	}
	return files[asset], nil
}

// Capture the file ID before downloading. On Windows, a path-based Stat
// can defer the ID lookup until SameFile, after another copy has replaced it.
func executableInfo(path string) (os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
}

func (r releases) install(ctx context.Context, exe, current string) (string, error) {
	original, err := executableInfo(exe)
	if err != nil {
		return "", err
	}
	hint, err := r.fetch(ctx, "/install.sh", 32768)
	if err != nil {
		return "", err
	}
	latest, err := targetVersion(hint, current)
	if err != nil {
		return "", err
	}
	base := "/dl/" + latest + "/"
	manifest, err := r.signed(ctx, base+"SHA256SUMS", 16384)
	if err != nil {
		return "", err
	}
	asset := "parley-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		asset += ".exe"
	}
	hash, err := releaseHash(manifest, hint, latest, asset)
	if err != nil {
		return "", err
	}
	if latest == current {
		return current, nil
	}
	binary, err := r.signed(ctx, base+asset, maxBinary)
	if err != nil {
		return "", err
	}
	if checksum(binary) != hash || len(binary) == 0 {
		return "", badRelease
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return latest, replaceInstall(exe, original, binary, hash)
}

// Read only regular, single-link files owned by this user on Unix.
// As in the installers, the account and parent directories must be trusted.
func installedBytes(path string, limit int64) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || !installOwner(st) || st.Size() > limit {
		return nil, unmanaged
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) || !singleLink(f) {
		return nil, unmanaged
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) != st.Size() {
		return nil, unmanaged
	}
	return data, err
}

func managedFile(exe, stamp string) (string, error) {
	saved, err := installedBytes(stamp, 65)
	if err != nil {
		return "", err
	}
	b, err := installedBytes(exe, maxBinary)
	if err != nil {
		return "", err
	}
	hash := checksum(b)
	if strings.TrimSuffix(string(saved), "\n") != hash {
		return "", unmanaged
	}
	return string(saved), nil
}

func replaceInstall(exe string, original os.FileInfo, binary []byte, hash string) error {
	dir, name := filepath.Dir(exe), filepath.Base(exe)
	expected := "parley"
	if runtime.GOOS == "windows" {
		expected += ".exe"
	}
	st, err := os.Lstat(dir)
	if name != expected || err != nil || !st.IsDir() || !installOwner(st) {
		return unmanaged
	}
	// File locks are released by the OS on a crash. Old work directories
	// have no authority over new updates and are never reused.
	lock, err := lockFile(filepath.Join(dir, ".parley-update.lock"), "another update is running")
	if err != nil {
		return err
	}
	defer lock.Close()
	tmp, err := os.MkdirTemp(dir, ".parley-update-")
	if err != nil {
		return fmt.Errorf("cannot start update: %w", err)
	}
	defer os.Remove(tmp)
	if now, err := os.Lstat(exe); err != nil || !os.SameFile(original, now) {
		return errors.New("installation changed during update. Run parley update again")
	}
	stamp := filepath.Join(dir, ".parley.sha256")
	oldReceipt, err := managedFile(exe, stamp)
	if err != nil {
		return err
	}
	next := filepath.Join(tmp, name)
	nextStamp := filepath.Join(tmp, "stamp")
	oldStamp := filepath.Join(tmp, "original")
	if err := writePrivate(next, binary); err != nil {
		return err
	}
	defer os.Remove(next)
	if err := os.Chmod(next, 0755); err != nil {
		return err
	}
	if err := writePrivate(nextStamp, []byte(hash+"\n")); err != nil {
		return err
	}
	defer os.Remove(nextStamp)
	if err := writePrivate(oldStamp, []byte(oldReceipt)); err != nil {
		return err
	}
	defer os.Remove(oldStamp)

	// The replacement and receipt stay on the same volume. If the executable
	// cannot be replaced, restore the original receipt before returning.
	if err := os.Rename(nextStamp, stamp); err != nil {
		return err
	}
	if err := swapExecutable(exe, next); err != nil {
		return errors.Join(err, os.Rename(oldStamp, stamp))
	}
	if runtime.GOOS == "windows" {
		// The new executable and receipt are already live. Only the old
		// copy needs its own receipt so the next update can replace it.
		if err := os.Rename(oldStamp, filepath.Join(dir, ".parley-previous.sha256")); err != nil {
			return fmt.Errorf("Parley updated, could not save previous receipt: %w", err)
		}
	}
	return nil
}

func swapExecutable(exe, next string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(next, exe)
	}
	// Windows allows a running image to be renamed, but not overwritten or
	// removed. Retain just one previous copy, guarded by its own receipt.
	dir := filepath.Dir(exe)
	prev := filepath.Join(dir, ".parley-previous.exe")
	receipt := filepath.Join(dir, ".parley-previous.sha256")
	_, prevErr := os.Lstat(prev)
	_, receiptErr := os.Lstat(receipt)
	if !os.IsNotExist(prevErr) || !os.IsNotExist(receiptErr) {
		if _, err := managedFile(prev, receipt); err != nil {
			return err
		}
	}
	if err := os.Rename(exe, prev); err != nil {
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		if restore := os.Rename(prev, exe); restore != nil {
			return errors.Join(err, restore)
		}
		if receiptErr == nil {
			return errors.Join(err, os.Remove(receipt))
		}
		return err
	}
	return nil
}
