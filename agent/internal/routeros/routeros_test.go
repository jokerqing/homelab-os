package routeros

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"homelab-agent/internal/config"
)

func TestParsers(t *testing.T) {
	if got := parseDurationSec("1w6h24m53s"); got != 7*86400+6*3600+24*60+53 {
		t.Fatalf("parseDurationSec mismatch: got %d", got)
	}
	if got := parseDurationSec("never"); got != 0 {
		t.Fatalf("expected 0 for never, got %d", got)
	}
	for _, tc := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"2.5Gbps", 2500, true},
		{"1Gbps", 1000, true},
		{"100Mbps", 100, true},
		{"10Gbps", 10000, true},
		{"2.5G-baseT", 2500, true},
		{"none", 0, false},
	} {
		got, ok := parseLinkRateMbps(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseLinkRateMbps(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	if got := stripCIDR("198.51.100.10/32"); got != "198.51.100.10" {
		t.Fatalf("stripCIDR got %q", got)
	}
	ip, port := splitAddrPort("192.0.2.10", "54321")
	if ip != "192.0.2.10" || port != 54321 {
		t.Fatalf("splitAddrPort separate failed: %q %d", ip, port)
	}
	ip, port = splitAddrPort("192.0.2.10:443", "")
	if ip != "192.0.2.10" || port != 443 {
		t.Fatalf("splitAddrPort combined failed: %q %d", ip, port)
	}
}

func TestRouterOSServiceEndToEnd(t *testing.T) {
	pwFile := filepath.Join(t.TempDir(), "ros.pass")
	if err := os.WriteFile(pwFile, []byte("synthetic-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	connTick := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/rest/system/resource", func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "ro" || p != "synthetic-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"board-name":        "RB5009UPr+S+",
			"platform":          "MikroTik",
			"version":           "7.25.2",
			"architecture-name": "arm64",
			"cpu-count":         "4",
			"cpu-load":          "3",
			"free-memory":       "896094208",
			"total-memory":      "1073741824",
			"uptime":            "1w2h3m4s",
		})
	})
	mux.HandleFunc("/rest/system/health", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "cpu-temperature", "value": "44", "type": "C"},
			{"name": "poe-out-consumption", "value": "15.4", "type": "W"},
		})
	})
	mux.HandleFunc("/rest/ip/address", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"address": "192.0.2.1/24", "interface": "bridge", "actual-interface": "bridge", "disabled": "false", "invalid": "false"},
			{"address": "198.51.100.7/32", "network": "198.51.100.1", "interface": "pppoe-out1", "actual-interface": "pppoe-out1", "disabled": "false", "invalid": "false"},
			{"address": "203.0.113.9/32", "network": "203.0.113.1", "interface": "pppoe-out2-cmcc", "actual-interface": "pppoe-out2-cmcc", "disabled": "false", "invalid": "false"},
		})
	})
	mux.HandleFunc("/rest/interface/pppoe-client", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "pppoe-out1", "interface": "ether1", "running": "true", "disabled": "false"},
			{"name": "pppoe-out2-cmcc", "interface": "ether2", "running": "true", "disabled": "false"},
		})
	})
	mux.HandleFunc("/rest/ipv6/pool", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "cmcc-v6-pool", "prefix": "2001:db8:1234::/60", "actual-prefix": "2001:db8:1234::/60"},
		})
	})
	mux.HandleFunc("/rest/ipv6/address", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{})
	})
	mux.HandleFunc("/rest/queue/tree", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "sqm-up-ct", "parent": "pppoe-out1", "queue": "cake-up", "max-limit": "46000000", "disabled": "false", "invalid": "false"},
		})
	})
	mux.HandleFunc("/rest/queue/type", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "cake-up", "kind": "cake", "cake-bandwidth": "45000000"},
		})
	})
	mux.HandleFunc("/rest/system/package", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "routeros", "version": "7.25.2", "disabled": "false"},
		})
	})
	mux.HandleFunc("/rest/interface", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "ether1", "type": "ether", "running": "true", "disabled": "false", "rx-byte": "10000", "tx-byte": "2000", "fcs-error": "0"},
			{"name": "ether3", "type": "ether", "running": "true", "disabled": "false", "rx-byte": "5000", "tx-byte": "8000", "fcs-error": "1"},
			{"name": "pppoe-out1", "type": "pppoe-out", "running": "true", "disabled": "false", "rx-byte": "9000", "tx-byte": "1500"},
		})
	})
	mux.HandleFunc("/rest/interface/ethernet/monitor", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "ether1", "status": "link-ok", "rate": "2.5Gbps", "full-duplex": "true"},
			{"name": "ether3", "status": "link-ok", "rate": "1Gbps", "full-duplex": "true"},
		})
	})
	mux.HandleFunc("/rest/ip/dhcp-server", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "defconf", "interface": "bridge", "address-pool": "dhcp", "lease-time": "12h", "disabled": "false"},
		})
	})
	mux.HandleFunc("/rest/ip/pool", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"name": "dhcp", "ranges": "192.0.2.20-192.0.2.250"},
		})
	})
	mux.HandleFunc("/rest/ip/dhcp-server/lease", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"address": "192.0.2.31", "mac-address": "02:00:00:00:00:31", "host-name": "workstation", "status": "bound", "dynamic": "false", "server": "defconf", "last-seen": "5m"},
		})
	})
	mux.HandleFunc("/rest/ip/arp", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"address": "192.0.2.31", "mac-address": "02:00:00:00:00:31", "interface": "bridge", "complete": "true", "dynamic": "true", "disabled": "false", "invalid": "false"},
			{"address": "198.51.100.20", "mac-address": "02:00:00:00:01:20", "interface": "vlan-iot", "complete": "true", "dynamic": "true", "disabled": "false", "invalid": "false"},
		})
	})
	mux.HandleFunc("/rest/interface/bridge/host", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"mac-address": "02:00:00:00:00:31", "on-interface": "ether3", "local": "false", "invalid": "false"},
		})
	})
	mux.HandleFunc("/rest/ip/firewall/connection", func(w http.ResponseWriter, _ *http.Request) {
		connTick++
		repl := "1000"
		orig := "200"
		if connTick >= 2 {
			repl = "5000"
			orig = "800"
		}
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"protocol": "tcp", "src-address": "192.0.2.31", "src-port": "50000", "dst-address": "203.0.113.10", "dst-port": "443", "orig-bytes": orig, "repl-bytes": repl},
		})
	})
	mux.HandleFunc("/rest/ip/firewall/nat", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{
			{"chain": "dstnat", "action": "dst-nat", "protocol": "udp", "in-interface": "pppoe-out1", "dst-port": "3074", "to-addresses": "192.0.2.31", "comment": "game", "disabled": "false", "invalid": "false"},
		})
	})
	mux.HandleFunc("/rest/ip/firewall/filter", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{})
	})
	mux.HandleFunc("/rest/ip/upnp", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"enabled": "false"})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	site := config.Default()
	site.GatewayIP = "192.0.2.1"
	site.LANSubnet = "192.0.2.0/24"
	site.RouterOS = config.RouterOSConfig{
		Enabled:       true,
		URL:           srv.URL,
		Username:      "ro",
		PasswordFile:  pwFile,
		WANInterfaces: []string{"pppoe-out1"},
		LANInterfaces: []string{"bridge"},
		ClientSubnets: []string{"198.51.100.0/24"},
		Ports: []config.RouterOSPortSpec{
			{ID: "ether1", Role: "WAN1", Label: "ETH1 / WAN"},
			{ID: "ether3", Role: "LAN", Label: "ETH3 / LAN"},
		},
	}
	site.Normalize()

	svc, err := NewService(site, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	ctx := context.Background()

	ports, err := svc.SamplePorts(ctx)
	if err != nil || len(ports.Ports) != 2 || !ports.WANOK || ports.WANRxBytes != 9000 {
		t.Fatalf("unexpected ports snapshot: %+v err=%v", ports, err)
	}
	if ports.Ports[0].Speed != 2500 || ports.Ports[0].Duplex != "Full" {
		t.Fatalf("unexpected ether1 link metadata: %+v", ports.Ports[0])
	}

	sys, sqm, svcs := svc.SystemSnapshot(ctx)
	if sys.OSVersion != "RouterOS 7.25.2" || sys.WanIP != "198.51.100.7" || !sys.WanOnline {
		t.Fatalf("unexpected system telemetry: %+v", sys)
	}
	if sys.TempC == nil || *sys.TempC != 44 || sys.CPUPowerW == nil || *sys.CPUPowerW != 15.4 {
		t.Fatalf("unexpected health telemetry: temp=%v power=%v", sys.TempC, sys.CPUPowerW)
	}
	if !sqm.Enabled || sqm.UpKbps != 45000 || len(svcs) == 0 {
		t.Fatalf("unexpected sqm/services: sqm=%+v svcs=%+v", sqm, svcs)
	}
	if len(sys.WANLinks) != 1 || sys.WANLinks[0].ID != "WAN1" || sys.WANLinks[0].CarrierID != "telecom" {
		t.Fatalf("unexpected wanLinks: %+v", sys.WANLinks)
	}

	// First conntrack poll establishes baseline; second yields delta bytes.
	t0 := time.Now()
	ipToMac := map[string]string{"192.0.2.31": "02:00:00:00:00:31"}
	_ = svc.PollFlows(ctx, ipToMac, t0)
	flows := svc.PollFlows(ctx, ipToMac, t0.Add(2*time.Second))
	if len(flows) != 1 || flows[0].DeltaDown != 4000 || flows[0].DeltaUp != 600 {
		t.Fatalf("unexpected flow deltas: %+v", flows)
	}
	if snap := svc.LatestConntrackSnapshot(); snap.Total != 1 || snap.PerIP["192.0.2.31"] != 1 {
		t.Fatalf("unexpected conntrack snap: %+v", snap)
	}

	clients, lanPorts := svc.ClientsAndLANPorts(ctx, map[string]int{"192.0.2.31": 1})
	if len(clients) != 2 || lanPorts["02:00:00:00:00:31"] != "ether3" {
		t.Fatalf("unexpected clients/lanPorts: clients=%+v lanPorts=%+v", clients, lanPorts)
	}

	exp := svc.CollectExposure(ctx)
	if !exp.Sources["static"] || len(exp.Entries) != 1 || exp.Entries[0].Target != "192.0.2.31" {
		t.Fatalf("unexpected exposure: %+v", exp)
	}
	ledger := svc.ReadDHCPLedger(ctx)
	if len(ledger.Pools) != 1 || len(ledger.Entries) != 2 || ledger.Entries[0].Kind != "static" || ledger.Entries[1].Kind != "observed" {
		t.Fatalf("unexpected ledger: %+v", ledger)
	}
}
