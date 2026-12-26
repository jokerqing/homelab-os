package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"homelab-agent/internal/config"
	"homelab-agent/internal/routeros"
)

func TestPolicyZonesROSAndDAERoutes(t *testing.T) {
	var mu sync.Mutex
	quicBlocked := true
	daeRules := []map[string]any{}

	daeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != "/dae/v1/policy-rules" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "quicBlocked": quicBlocked, "quicRuleFound": true,
				"daeOnline": true, "tcxEquivalent": true, "rules": daeRules,
			})
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["action"] {
		case "toggle_quic":
			quicBlocked, _ = body["enabled"].(bool)
		case "upsert":
			daeRules = append(daeRules, map[string]any{
				"id": body["id"], "enabled": true, "comment": body["comment"],
				"expr": body["expr"], "target": body["target"],
			})
		case "toggle":
			for _, dr := range daeRules {
				if dr["id"] == body["id"] {
					dr["enabled"] = body["enabled"]
				}
			}
		case "delete":
			var kept []map[string]any
			for _, dr := range daeRules {
				if dr["id"] != body["id"] {
					kept = append(kept, dr)
				}
			}
			daeRules = kept
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "quicBlocked": quicBlocked, "quicRuleFound": true,
			"daeOnline": true, "tcxEquivalent": true, "rules": daeRules,
		})
	}))
	defer daeSrv.Close()

	rosSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/ip/firewall/filter":
			_ = json.NewEncoder(w).Encode([]map[string]string{
				{".id": "*1", "chain": "forward", "action": "accept", "comment": "accept established,related", "connection-state": "established,related", "packets": "50"},
				{".id": "*2", "chain": "input", "action": "drop", "comment": "drop all not coming from LAN", "packets": "10"},
			})
		case "/rest/ip/firewall/mangle":
			_ = json.NewEncoder(w).Encode([]map[string]string{})
		case "/rest/ip/dhcp-server/lease":
			_ = json.NewEncoder(w).Encode([]map[string]string{
				{"address": "192.0.2.10", "mac-address": "02:00:00:00:00:10", "status": "bound", "server": "defconf"},
				{"address": "198.51.100.20", "mac-address": "02:00:00:00:00:20", "status": "bound", "server": "dhcp-iot"},
			})
		case "/rest/ip/dhcp-server":
			_ = json.NewEncoder(w).Encode([]map[string]string{
				{"name": "defconf", "interface": "bridge"},
				{"name": "dhcp-iot", "interface": "vlan20-iot"},
			})
		case "/rest/ip/arp":
			_ = json.NewEncoder(w).Encode([]map[string]string{})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer rosSrv.Close()

	t.Setenv("TEST_ROS_ZBF_PASS", "pw")
	site := &config.SiteConfig{
		GatewayIP: "192.0.2.1",
		LANSubnet: "192.0.2.0/24",
		RouterOS: config.RouterOSConfig{
			Enabled:           true,
			URL:               rosSrv.URL,
			Username:          "ro",
			PasswordEnv:       "TEST_ROS_ZBF_PASS",
			InternalInterface: "bridge",
			IoTInterface:      "vlan20-iot",
			WriteEnabled:      false,
		},
	}
	prevSite := activeSite()
	setActiveSite(site)
	defer setActiveSite(prevSite)

	rosSvc, err := routeros.NewService(site, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &Agent{life: agentLifecycle{cfg: Config{DataDir: t.TempDir(), MihomoURL: daeSrv.URL}, ctx: ctx, cancel: cancel}}
	a.sub.ros = rosSvc
	a.sub.policy6 = newPolicy6State(a)

	mux := http.NewServeMux()
	(policy6Routes{deps: agentPolicyDeps{a}}).register(mux)

	// GET returns live ROS + DAE rules and counts.
	wGet := httptest.NewRecorder()
	mux.ServeHTTP(wGet, httptest.NewRequest(http.MethodGet, "/api/v1/policy/zones", nil))
	if wGet.Code != http.StatusOK {
		t.Fatalf("GET code=%d body=%s", wGet.Code, wGet.Body.String())
	}
	var got struct {
		EngineMode    string             `json:"engineMode"`
		IoTCount      int                `json:"iotCount"`
		InternalCount int                `json:"internalCount"`
		Rules         []ZoneFirewallRule `json:"rules"`
	}
	if err := json.Unmarshal(wGet.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.EngineMode != "ros+dae" || got.IoTCount != 1 || got.InternalCount != 1 {
		t.Fatalf("unexpected counts/mode: %+v", got)
	}

	// POST rejected when writeEnabled=false.
	wRO := httptest.NewRecorder()
	mux.ServeHTTP(wRO, httptest.NewRequest(http.MethodPost, "/api/v1/policy/zones", bytes.NewBufferString(`{"action":"toggle","id":"zbf-int-ext-quic","enabled":false}`)))
	if wRO.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when writeEnabled=false, got %d", wRO.Code)
	}

	// Enable write and verify locked reject + DAE QUIC toggle + DAE custom rule lifecycle.
	site.RouterOS.WriteEnabled = true
	wLock := httptest.NewRecorder()
	mux.ServeHTTP(wLock, httptest.NewRequest(http.MethodPost, "/api/v1/policy/zones", bytes.NewBufferString(`{"action":"toggle","id":"zbf-ext-gw-drop","enabled":false}`)))
	if wLock.Code != http.StatusForbidden {
		t.Fatalf("expected 403 toggling locked rule, got %d", wLock.Code)
	}

	wQuic := httptest.NewRecorder()
	mux.ServeHTTP(wQuic, httptest.NewRequest(http.MethodPost, "/api/v1/policy/zones", bytes.NewBufferString(`{"action":"toggle","id":"zbf-int-ext-quic","enabled":false}`)))
	if wQuic.Code != http.StatusOK || quicBlocked {
		t.Fatalf("QUIC toggle failed: code=%d quicBlocked=%v body=%s", wQuic.Code, quicBlocked, wQuic.Body.String())
	}

	wAdd := httptest.NewRecorder()
	mux.ServeHTTP(wAdd, httptest.NewRequest(http.MethodPost, "/api/v1/policy/zones", bytes.NewBufferString(`{"action":"add","rule":{"srcZone":"internal","dstZone":"external","name":"Direct test","action":"allow","protoPort":"ALL","plane":"dae","sourceIp":"192.0.2.50"}}`)))
	if wAdd.Code != http.StatusOK || len(daeRules) != 1 {
		t.Fatalf("DAE add failed: code=%d rules=%v body=%s", wAdd.Code, daeRules, wAdd.Body.String())
	}
	rid := daeRules[0]["id"].(string)

	wDel := httptest.NewRecorder()
	mux.ServeHTTP(wDel, httptest.NewRequest(http.MethodPost, "/api/v1/policy/zones", bytes.NewBufferString(`{"action":"delete","id":"`+rid+`"}`)))
	if wDel.Code != http.StatusOK || len(daeRules) != 0 {
		t.Fatalf("DAE delete failed: code=%d body=%s", wDel.Code, wDel.Body.String())
	}
}
