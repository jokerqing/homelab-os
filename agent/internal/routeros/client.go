// Package routeros provides a strictly read-only MikroTik RouterOS v7 REST API
// telemetry adapter for running HomeLab OS off-box (for example, in Docker).
package routeros

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"homelab-agent/internal/config"
)

const maxRESTBodyBytes = 8 << 20 // 8 MiB safety cap per RouterOS response

// Client performs bounded, read-only HTTPS/HTTP calls against a RouterOS v7 /rest endpoint.
type Client struct {
	baseURL  string
	username string
	password string
	http     *http.Client
}

// NewClient builds a RouterOS REST client from site configuration.
func NewClient(cfg config.RouterOSConfig) (*Client, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if baseURL == "" {
		return nil, errors.New("routeros: empty url")
	}
	if !strings.HasPrefix(baseURL, "https://") && !strings.HasPrefix(baseURL, "http://") {
		return nil, fmt.Errorf("routeros: unsupported scheme in url %q", baseURL)
	}
	password, err := resolvePassword(cfg)
	if err != nil {
		return nil, err
	}
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.InsecureSkipVerify,
	}
	if caFile := strings.TrimSpace(cfg.CAFile); caFile != "" {
		pemBytes, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("routeros: read caFile: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pemBytes) {
			return nil, errors.New("routeros: caFile contains no valid PEM certificate")
		}
		tlsCfg.RootCAs = pool
	}
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   3 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig:     tlsCfg,
		TLSHandshakeTimeout: 4 * time.Second,
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Client{
		baseURL:  baseURL,
		username: strings.TrimSpace(cfg.Username),
		password: password,
		http: &http.Client{
			Timeout:   6 * time.Second,
			Transport: tr,
		},
	}, nil
}

func resolvePassword(cfg config.RouterOSConfig) (string, error) {
	if p := strings.TrimSpace(cfg.PasswordFile); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("routeros: read passwordFile: %w", err)
		}
		if v := strings.TrimSpace(string(b)); v != "" {
			return v, nil
		}
		return "", errors.New("routeros: passwordFile is empty")
	}
	if envName := strings.TrimSpace(cfg.PasswordEnv); envName != "" {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			return v, nil
		}
	}
	if v := strings.TrimSpace(os.Getenv("HOMELAB_ROUTEROS_PASSWORD")); v != "" {
		return v, nil
	}
	return "", errors.New("routeros: no password configured (set passwordFile or passwordEnv)")
}

// GetJSON issues a GET request to /rest/<path> and decodes the JSON response into dst.
func (c *Client) GetJSON(ctx context.Context, path string, dst any) error {
	return c.doJSON(ctx, http.MethodGet, path, nil, dst)
}

// PostJSON issues a POST request to /rest/<path> with optional JSON body.
func (c *Client) PostJSON(ctx context.Context, path string, body, dst any) error {
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("routeros: marshal %s: %w", path, err)
		}
	}
	return c.doJSON(ctx, http.MethodPost, path, raw, dst)
}

// PutJSON issues a PUT request to /rest/<path> (used by RouterOS v7 REST to add records).
func (c *Client) PutJSON(ctx context.Context, path string, body, dst any) error {
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("routeros: marshal %s: %w", path, err)
		}
	}
	return c.doJSON(ctx, http.MethodPut, path, raw, dst)
}

// PatchJSON issues a PATCH request to /rest/<path> to update an existing RouterOS record.
func (c *Client) PatchJSON(ctx context.Context, path string, body, dst any) error {
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("routeros: marshal %s: %w", path, err)
		}
	}
	return c.doJSON(ctx, http.MethodPatch, path, raw, dst)
}

// Delete issues a DELETE request to /rest/<path>.
func (c *Client) Delete(ctx context.Context, path string) error {
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil)
}

func (c *Client) doJSON(ctx context.Context, method, path string, body []byte, dst any) error {
	rel := strings.TrimLeft(path, "/")
	url := c.baseURL + "/rest/" + rel
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return fmt.Errorf("routeros: new request %s: %w", rel, err)
	}
	req.SetBasicAuth(c.username, c.password)
	req.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("routeros: %s %s: %w", method, rel, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRESTBodyBytes+1))
	if err != nil {
		return fmt.Errorf("routeros: read %s: %w", rel, err)
	}
	if len(data) > maxRESTBodyBytes {
		return fmt.Errorf("routeros: response too large for %s", rel)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Detail  string `json:"detail"`
			Message string `json:"message"`
		}
		reason := ""
		if json.Unmarshal(data, &apiErr) == nil {
			if d := strings.TrimSpace(apiErr.Detail); d != "" {
				reason = d
			} else if m := strings.TrimSpace(apiErr.Message); m != "" {
				reason = m
			}
		}
		if reason != "" {
			return fmt.Errorf("routeros: %s returned HTTP %d: %s", rel, resp.StatusCode, reason)
		}
		return fmt.Errorf("routeros: %s returned HTTP %d", rel, resp.StatusCode)
	}
	if dst == nil {
		return nil
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("routeros: decode %s: %w", rel, err)
	}
	return nil
}
