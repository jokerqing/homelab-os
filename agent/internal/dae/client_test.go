package dae

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDAEClientStatusAndAction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/dae/v1/status":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"version":"dae v2.1.3","tcxEquivalent":true}`))
		case "/dae/v1/action":
			var body struct {
				Action string `json:"action"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"output":"validated","tcxEquivalent":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := Config{BaseURL: srv.URL, Secret: "test-secret", HTTPClient: srv.Client()}
	raw, code, err := FetchStatus(context.Background(), cfg)
	if err != nil || code != http.StatusOK {
		t.Fatalf("FetchStatus failed: code=%d err=%v", code, err)
	}
	var st struct {
		OK            bool   `json:"ok"`
		Version       string `json:"version"`
		TCXEquivalent bool   `json:"tcxEquivalent"`
	}
	if err := json.Unmarshal(raw, &st); err != nil || !st.OK || !st.TCXEquivalent {
		t.Fatalf("unexpected status payload: %s (err=%v)", raw, err)
	}
	if !AllowedActions("reload") || !AllowedActions("validate") || AllowedActions("rm-rf") {
		t.Fatal("AllowedActions mismatch")
	}
	actRaw, actCode, actErr := RunAction(context.Background(), cfg, "validate")
	if actErr != nil || actCode != http.StatusOK {
		t.Fatalf("RunAction failed: code=%d err=%v raw=%s", actCode, actErr, actRaw)
	}
}
