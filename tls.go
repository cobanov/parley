package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"runtime"
	"time"
)

func digest(der []byte) string {
	d := sha256.Sum256(der)
	return b64.EncodeToString(d[:])
}

func ephemeral() (tls.Certificate, string, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	t := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(8 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, pub, priv)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, digest(der), err
}

// macOS can keep a negative address record after the system nameservers
// already return a valid address. Retry only the public relay, using those
// same nameservers. TLS still verifies the original hostname.
func dialRelay(ctx context.Context, network, address string) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, address)
	if err == nil || runtime.GOOS != "darwin" || address != publicRelay+":443" || ctx.Err() != nil {
		return conn, err
	}
	d.Resolver = &net.Resolver{PreferGo: true}
	return d.DialContext(ctx, network, address)
}

// A pinned connection authenticates exactly one certificate by its entire
// DER digest. Never fall back to Web PKI if a pin does not match.
func pinnedTLS(pin string, mismatch error) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // VerifyConnection replaces CA verification.
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) != 1 || digest(cs.PeerCertificates[0].Raw) != pin {
				return mismatch
			}
			return nil
		},
	}
}

func client(pin string) *http.Client {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13}
	if pin != "" {
		cfg = pinnedTLS(pin, errors.New("certificate mismatch"))
	}
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:        cfg,
			DialContext:            dialRelay,
			TLSHandshakeTimeout:    5 * time.Second,
			ResponseHeaderTimeout:  9 * time.Second,
			DisableKeepAlives:      true,
			DisableCompression:     true,
			MaxResponseHeaderBytes: 16 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Only the optional landing page allows same-origin assets. Room traffic never does.
const defaultCSP = "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"

func secureHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", defaultCSP)
		h.Set("Strict-Transport-Security", "max-age=31536000")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if !plainPath(r) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func plainPath(r *http.Request) bool {
	return r.URL.RawPath == "" && r.URL.RawQuery == "" && !r.URL.ForceQuery && r.URL.User == nil && r.RequestURI == r.URL.Path
}

func serve(ctx context.Context, ln net.Listener, cert tls.Certificate, h http.Handler) error {
	s := http.Server{
		Handler:           secureHTTP(h),
		ReadTimeout:       10 * time.Second,
		ReadHeaderTimeout: 4 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    4096,
		ErrorLog:          log.New(io.Discard, "", 0),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	err := s.Serve(tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}))
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
