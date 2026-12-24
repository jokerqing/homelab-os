// Package dae provides a small HTTP client for a honk-inspired DAE bridge
// (GET /dae/v1/status and POST /dae/v1/action).
package dae

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const maxBodyBytes = 4 << 20

// Config holds the base URL, bearer secret, and HTTP client for the DAE bridge.
type Config struct {
	BaseURL    string
	Secret     string
	HTTPClient *http.Client
}

// AllowedActions lists the operational actions supported by the bridge.
func AllowedActions(action string) bool {
	switch strings.TrimSpace(action) {
	case "reload", "validate", "suspend", "resume", "update_subs", "update_geodata":
		return true
	default:
		return false
	}
}

// FetchStatus fetches the raw JSON status payload from /dae/v1/status.
func FetchStatus(ctx context.Context, cfg Config) ([]byte, int, error) {
	return doRequest(ctx, cfg, http.MethodGet, "/dae/v1/status", nil)
}

// RunAction invokes POST /dae/v1/action on the bridge and returns the raw JSON response.
func RunAction(ctx context.Context, cfg Config, action string) ([]byte, int, error) {
	body, err := json.Marshal(map[string]string{"action": strings.TrimSpace(action)})
	if err != nil {
		return nil, 0, err
	}
	return doRequest(ctx, cfg, http.MethodPost, "/dae/v1/action", body)
}

func doRequest(ctx context.Context, cfg Config, method, path string, body []byte) ([]byte, int, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, 0, fmt.Errorf("dae bridge url is empty")
	}
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, reader)
	if err != nil {
		return nil, 0, err
	}
	if cfg.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Secret)
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	client := cfg.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if len(data) > maxBodyBytes {
		return nil, resp.StatusCode, fmt.Errorf("dae bridge response exceeds limit")
	}
	return data, resp.StatusCode, nil
}
