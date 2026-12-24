package main

import (
	"homelab-agent/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadTailscaleLiveFromStatusURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"Version": "1.106.4-test",
			"BackendState": "Running",
			"Self": {
				"TailscaleIPs": ["100.64.0.10", "fd7a:115c:a1e0::1"],
				"HostName": "gw-exit",
				"DNSName": "gw-exit.example.ts.net.",
				"ExitNode": false,
				"ExitNodeOption": true,
				"PrimaryRoutes": ["192.0.2.0/24"],
				"Relay": "example-derp"
			},
			"Peer": {
				"a": {"Online": true, "CurAddr": "198.51.100.1:41641"},
				"b": {"Online": true, "CurAddr": ""},
				"c": {"Online": false, "CurAddr": ""}
			}
		}`))
	}))
	defer srv.Close()

	site := config.Default()
	site.TailscaleStatusURL = srv.URL + "/status"
	site.TailscaleNodeIP = "198.51.100.16"
	ts := readTailscaleLive(site)
	if !ts.Online {
		t.Fatalf("expected online, got %+v", ts)
	}
	if ts.IP != "100.64.0.10" {
		t.Fatalf("expected IPv4 100.64.0.10, got %q", ts.IP)
	}
	if ts.Subnet != "192.0.2.0/24" {
		t.Fatalf("expected subnet 192.0.2.0/24, got %q", ts.Subnet)
	}
	if ts.HostName != "gw-exit" || ts.DNSName != "gw-exit.example.ts.net" {
		t.Fatalf("unexpected names: %+v", ts)
	}
	if ts.NodeLANIP != "198.51.100.16" || !ts.ExitNodeOption || ts.Relay != "example-derp" {
		t.Fatalf("unexpected exit node metadata: %+v", ts)
	}
	if ts.DirectPeers != 1 || ts.RelayPeers != 1 {
		t.Fatalf("unexpected peers: %+v", ts)
	}
	if ts.PeersOnline == nil || *ts.PeersOnline != 2 || ts.PeersTotal == nil || *ts.PeersTotal != 3 {
		t.Fatalf("unexpected peer counts: online=%v total=%v", ts.PeersOnline, ts.PeersTotal)
	}
}
