package netutil

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

//go:embed cacerts.pem.gz
var embeddedCABundleGZ []byte

var (
	caOnce sync.Once
	caPool *x509.CertPool
)

// RootCAs returns an x509.CertPool combining system roots (when available) with an
// embedded up-to-date root CA bundle so old Kindle Linux 4.1.15 systems verify modern
// TLS certificates without ever falling back to InsecureSkipVerify.
func RootCAs() *x509.CertPool {
	caOnce.Do(func() {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if len(embeddedCABundleGZ) > 0 {
			if gz, err := gzip.NewReader(bytes.NewReader(embeddedCABundleGZ)); err == nil {
				if pemBytes, err := io.ReadAll(gz); err == nil {
					pool.AppendCertsFromPEM(pemBytes)
				}
				_ = gz.Close()
			}
		}
		caPool = pool
	})
	return caPool
}

// NewSharedTransport returns a reusable keep-alive *http.Transport configured with
// verified modern RootCAs and conservative timeouts suitable for Kindle ARMv7.
func NewSharedTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   8 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig: &tls.Config{
			RootCAs:    RootCAs(),
			MinVersion: tls.VersionTLS12,
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       45 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// IsPublicIP reports whether ip is a publicly routable unicast address, rejecting
// loopback, RFC1918 private, CGNAT (100.64/10), link-local, unspecified, and multicast IPs.
func IsPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		if v4[0] == 0 || (v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127) {
			return false
		}
		if v4[0] == 192 && v4[1] == 0 && (v4[2] == 0 || v4[2] == 2) {
			return false
		}
		if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
			return false
		}
	}
	return true
}

// ValidatePublicURL verifies that raw is an HTTP(S) URL targeting a public host
// with no embedded credentials or local/private IP literals.
func ValidatePublicURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("empty url")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("url must use http or https")
	}
	if u.User != nil {
		return nil, errors.New("url must not contain credentials")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return nil, errors.New("url missing host")
	}
	if strings.Contains(host, "%") || host == "localhost" ||
		strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return nil, errors.New("url host is not public")
	}
	if ip := net.ParseIP(host); ip != nil && !IsPublicIP(ip) {
		return nil, errors.New("url host is not public")
	}
	return u, nil
}

// PublicDialContext returns a DialContext function that resolves hostnames and
// connects only to publicly routable IPs, blocking DNS rebinding into LAN/loopback.
func PublicDialContext(timeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip := net.ParseIP(host); ip != nil {
			if !IsPublicIP(ip) {
				return nil, fmt.Errorf("host %s is not public", host)
			}
			return dialer.DialContext(ctx, network, addr)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		rejected := 0
		for _, rec := range ips {
			if !IsPublicIP(rec.IP) {
				rejected++
				continue
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(rec.IP.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, lastErr
		}
		if rejected > 0 {
			return nil, fmt.Errorf("host %s only resolves to %d non-public address(es)", host, rejected)
		}
		return nil, fmt.Errorf("host %s has no public address", host)
	}
}
