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
	"time"
)

const (
	maxBodyBytes  = 4 << 20
	maxGeoIPBytes = 48 << 20
)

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

// FetchGeoIP fetches /dae/v1/geoip.dat from the DAE bridge with optional If-Modified-Since caching.
func FetchGeoIP(ctx context.Context, cfg Config, ifModifiedSince string) ([]byte, time.Time, int, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, time.Time{}, 0, fmt.Errorf("dae bridge url is empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/dae/v1/geoip.dat", nil)
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	if cfg.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Secret)
	}
	if strings.TrimSpace(ifModifiedSince) != "" {
		req.Header.Set("If-Modified-Since", strings.TrimSpace(ifModifiedSince))
	}
	client := cfg.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	defer resp.Body.Close()
	var lastMod time.Time
	if lm := strings.TrimSpace(resp.Header.Get("Last-Modified")); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			lastMod = t
		}
	}
	if resp.StatusCode == http.StatusNotModified {
		return nil, lastMod, resp.StatusCode, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxGeoIPBytes+1))
	if err != nil {
		return nil, lastMod, resp.StatusCode, err
	}
	if len(data) > maxGeoIPBytes {
		return nil, lastMod, resp.StatusCode, fmt.Errorf("dae geoip response exceeds limit")
	}
	return data, lastMod, resp.StatusCode, nil
}

// PolicyRule represents one homelab-os managed routing rule inside DAE config.
type PolicyRule struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	Comment string `json:"comment,omitempty"`
	Expr    string `json:"expr"`
	Target  string `json:"target"`
}

// PolicyRulesResponse is returned by GET/POST /dae/v1/policy-rules.
type PolicyRulesResponse struct {
	OK            bool         `json:"ok"`
	Message       string       `json:"message,omitempty"`
	Error         string       `json:"error,omitempty"`
	QuicBlocked   bool         `json:"quicBlocked"`
	QuicRuleFound bool         `json:"quicRuleFound"`
	DaeOnline     bool         `json:"daeOnline"`
	TCXEquivalent bool         `json:"tcxEquivalent"`
	Groups        []string     `json:"groups,omitempty"`
	Rules         []PolicyRule `json:"rules"`
}

// FetchPolicyRules reads live DAE ZBF policy state from /dae/v1/policy-rules.
func FetchPolicyRules(ctx context.Context, cfg Config) (PolicyRulesResponse, int, error) {
	data, code, err := doRequest(ctx, cfg, http.MethodGet, "/dae/v1/policy-rules", nil)
	if err != nil {
		return PolicyRulesResponse{}, code, err
	}
	var out PolicyRulesResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return PolicyRulesResponse{}, code, err
	}
	return out, code, nil
}

// MutatePolicyRule submits a policy rule mutation to POST /dae/v1/policy-rules.
func MutatePolicyRule(ctx context.Context, cfg Config, payload map[string]any) (PolicyRulesResponse, int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return PolicyRulesResponse{}, 0, err
	}
	data, code, err := doRequest(ctx, cfg, http.MethodPost, "/dae/v1/policy-rules", body)
	if err != nil {
		return PolicyRulesResponse{}, code, err
	}
	var out PolicyRulesResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return PolicyRulesResponse{}, code, err
	}
	return out, code, nil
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
