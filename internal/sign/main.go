// Command sign is an operator tool, never linked into Parley or copied to the
// download host. Key generation is explicit, never part of a normal build.
package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/zalando/go-keyring"
)

// Keep the original Keychain identifier to preserve the release signing key.
const service = "dev.cobanov.room.release"
const account = "rsa3072-v1"
const pubPath = "release.pem"

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// The publisher creates a fresh version directory. Refuse to overwrite
// existing signatures, public keys, or links left by an earlier build.
func publish(path string, data []byte) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	check(err)
	_, err = f.Write(data)
	closeErr := f.Close()
	check(err)
	check(closeErr)
}

func main() {
	if runtime.GOOS != "darwin" {
		log.Fatal("sign on the release Mac")
	}
	if len(os.Args) != 2 {
		log.Fatal("usage: sign init | DIRECTORY")
	}
	value, err := keyring.Get(service, account)
	initKey := os.Args[1] == "init"
	if initKey {
		if _, e := os.Stat(pubPath); !os.IsNotExist(e) || !errors.Is(err, keyring.ErrNotFound) {
			log.Fatal("key already exists or keychain unavailable")
		}
		k, e := rsa.GenerateKey(rand.Reader, 3072)
		check(e)
		encoded := base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(k))
		check(keyring.Set(service, account, encoded))
		value, err = keyring.Get(service, account)
		if err != nil || value != encoded {
			log.Fatal("release key read-back failed")
		}
	}
	check(err)
	raw, err := base64.StdEncoding.DecodeString(value)
	check(err)
	key, err := x509.ParsePKCS1PrivateKey(raw)
	check(err)
	check(key.Validate())
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	check(err)
	pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	fmt.Printf("Signing public key SHA-256 (SPKI): %x\n", sha256.Sum256(der))
	if initKey {
		publish(pubPath, pub)
		return
	}
	pin, err := os.ReadFile(pubPath)
	check(err)
	if !bytes.Equal(pin, pub) {
		log.Fatal("unexpected release identity")
	}
	root := os.Args[1]
	sums, err := os.ReadFile(filepath.Join(root, "SHA256SUMS"))
	check(err)
	if !strings.HasPrefix(string(sums), "# parley "+filepath.Base(root)+"\n") {
		log.Fatal("missing release version")
	}
	sign := func(path string) {
		b, e := os.ReadFile(path)
		check(e)
		d := sha256.Sum256(b)
		sig, e := rsa.SignPKCS1v15(nil, key, crypto.SHA256, d[:])
		check(e)
		check(rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, d[:], sig))
		publish(path+".sig", sig)
	}
	for _, osName := range []string{"darwin", "linux", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			name := "parley-" + osName + "-" + arch
			if osName == "windows" {
				name += ".exe"
			}
			path := filepath.Join(root, name)
			binary, e := os.ReadFile(path)
			check(e)
			if !bytes.Contains(sums, []byte(fmt.Sprintf("\n%x  %s\n", sha256.Sum256(binary), name))) {
				log.Fatal("manifest mismatch")
			}
			sign(path)
		}
	}
	publish(filepath.Join(root, pubPath), pub)
	sign(filepath.Join(root, "SHA256SUMS"))
}
