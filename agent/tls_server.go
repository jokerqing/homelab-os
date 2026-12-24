package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"homelab-agent/internal/config"
	"homelab-agent/internal/sysx"
)

func ensureConsoleTLSCert(dataDir, certPath, keyPath string, site *config.SiteConfig) (tls.Certificate, error) {
	if certPath != "" && keyPath != "" {
		return tls.LoadX509KeyPair(certPath, keyPath)
	}
	tlsDir := filepath.Join(dataDir, "tls")
	if err := os.MkdirAll(tlsDir, 0o700); err != nil {
		return tls.Certificate{}, fmt.Errorf("create tls dir: %w", err)
	}
	if certPath == "" {
		certPath = filepath.Join(tlsDir, "console.crt")
	}
	if keyPath == "" {
		keyPath = filepath.Join(tlsDir, "console.key")
	}
	if cert, err := tls.LoadX509KeyPair(certPath, keyPath); err == nil {
		return cert, nil
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate ecdsa key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate serial: %w", err)
	}
	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: "HomeLab OS Console",
		},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	seenDNS := map[string]bool{"localhost": true}
	seenIP := map[string]bool{"127.0.0.1": true, "::1": true}
	if site != nil {
		for _, raw := range site.AllowedHosts {
			h := strings.TrimSpace(raw)
			if h == "" {
				continue
			}
			if ip := net.ParseIP(h); ip != nil {
				if !seenIP[ip.String()] {
					seenIP[ip.String()] = true
					tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
				}
			} else if !seenDNS[h] {
				seenDNS[h] = true
				tmpl.DNSNames = append(tmpl.DNSNames, h)
			}
		}
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range addrs {
			if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP != nil {
				if ip4 := ipNet.IP.To4(); ip4 != nil && !seenIP[ip4.String()] {
					seenIP[ip4.String()] = true
					tmpl.IPAddresses = append(tmpl.IPAddresses, ip4)
				}
			}
		}
	}

	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create certificate: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("marshal key: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := sysx.Replace(certPath, certPEM, 0o644, true); err != nil {
		return tls.Certificate{}, fmt.Errorf("write cert: %w", err)
	}
	if err := sysx.Replace(keyPath, keyPEM, 0o600, true); err != nil {
		return tls.Certificate{}, fmt.Errorf("write key: %w", err)
	}
	log.Printf("tls: generated self-signed console certificate at %s", certPath)
	return tls.X509KeyPair(certPEM, keyPEM)
}

func startConsoleTLSServer(cfg Config, agent *Agent) *http.Server {
	if strings.TrimSpace(cfg.TLSListenAddr) == "" {
		return nil
	}
	cert, err := ensureConsoleTLSCert(cfg.DataDir, cfg.TLSCert, cfg.TLSKey, agent.siteConfig())
	if err != nil {
		log.Fatalf("tls: failed to load/generate certificate: %v", err)
	}
	tlsSrv := &http.Server{
		Addr:    cfg.TLSListenAddr,
		Handler: agent.routes(),
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
		},
		BaseContext:       func(net.Listener) context.Context { return agent.life.ctx },
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ln, err := tls.Listen("tcp", cfg.TLSListenAddr, tlsSrv.TLSConfig)
	if err != nil {
		log.Fatalf("tls: listen %s: %v", cfg.TLSListenAddr, err)
	}
	log.Printf("homelab-agent v%s HTTPS console listening on https://%s", AgentVersion, cfg.TLSListenAddr)
	go func() {
		defer recoverTask("tls_server")
		if err := tlsSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("tls: server error: %v", err)
		}
	}()
	return tlsSrv
}
