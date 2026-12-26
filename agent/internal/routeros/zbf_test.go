package routeros

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"homelab-agent/internal/config"
)

type fakeROSFirewall struct {
	mu      sync.Mutex
	filters []restFirewallRule
	mangles []restFirewallRule
	nextID  int
}

func (f *fakeROSFirewall) handler() http.Handler {
	mux := http.NewServeMux()
	handleTable := func(table string, ptr *[]restFirewallRule) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			base := "/rest/ip/firewall/" + table
			if r.URL.Path == base {
				switch r.Method {
				case http.MethodGet:
					_ = json.NewEncoder(w).Encode(*ptr)
				case http.MethodPut:
					var body map[string]string
					_ = json.NewDecoder(r.Body).Decode(&body)
					f.nextID++
					rec := restFirewallRule{
						ID:             "*" + string(rune('A'+f.nextID)),
						Chain:          body["chain"],
						Action:         body["action"],
						Disabled:       "false",
						Comment:        body["comment"],
						InInterface:    body["in-interface"],
						OutInterface:   body["out-interface"],
						Protocol:       body["protocol"],
						DstPort:        body["dst-port"],
						DstAddress:     body["dst-address"],
						DstAddressList: body["dst-address-list"],
						SrcAddress:     body["src-address"],
					}
					inserted := false
					if before := body["place-before"]; before != "" {
						for i, cur := range *ptr {
							if cur.ID == before {
								cp := append([]restFirewallRule{}, (*ptr)[:i]...)
								cp = append(cp, rec)
								cp = append(cp, (*ptr)[i:]...)
								*ptr = cp
								inserted = true
								break
							}
						}
					}
					if !inserted {
						*ptr = append(*ptr, rec)
					}
					_ = json.NewEncoder(w).Encode(rec)
				}
				return
			}
			id := strings.TrimPrefix(r.URL.Path, base+"/")
			switch r.Method {
			case http.MethodPatch:
				var body map[string]string
				_ = json.NewDecoder(r.Body).Decode(&body)
				for i := range *ptr {
					if (*ptr)[i].ID == id {
						(*ptr)[i].Disabled = body["disabled"]
						_ = json.NewEncoder(w).Encode((*ptr)[i])
						return
					}
				}
				w.WriteHeader(http.StatusNotFound)
			case http.MethodDelete:
				for i := range *ptr {
					if (*ptr)[i].ID == id {
						*ptr = append((*ptr)[:i], (*ptr)[i+1:]...)
						w.WriteHeader(http.StatusNoContent)
						return
					}
				}
				w.WriteHeader(http.StatusNotFound)
			}
		}
	}
	mux.HandleFunc("/rest/ip/firewall/filter", handleTable("filter", &f.filters))
	mux.HandleFunc("/rest/ip/firewall/filter/", handleTable("filter", &f.filters))
	mux.HandleFunc("/rest/ip/firewall/mangle", handleTable("mangle", &f.mangles))
	mux.HandleFunc("/rest/ip/firewall/mangle/", handleTable("mangle", &f.mangles))
	return mux
}

func TestRouterOSZoneFirewallSnapshotAndMutations(t *testing.T) {
	fk := &fakeROSFirewall{
		filters: []restFirewallRule{
			{ID: "*1", Chain: "input", Action: "drop", Comment: "iot-vlan20: block all input to router", InInterface: "vlan20-iot", Packets: "12"},
			{ID: "*2", Chain: "input", Action: "drop", Comment: "drop all not coming from LAN", Packets: "99"},
			{ID: "*3", Chain: "forward", Action: "accept", Comment: "accept established,related, untracked", ConnState: "established,related", Packets: "1234"},
			{ID: "*4", Chain: "forward", Action: "drop", Comment: "drop all from WAN not DSTNATed", Packets: "45"},
			{ID: "*5", Chain: "forward", Action: "drop", Comment: "iot-vlan20: block new connections to Main LAN/ONT/LOCAL", InInterface: "vlan20-iot", DstAddressList: "LOCAL", Packets: "7"},
			{ID: "*6", Chain: "forward", Action: "accept", Comment: "iot-vlan20: allow internet egress via CT", InInterface: "vlan20-iot", OutInterface: "pppoe-out1", Packets: "88"},
		},
		mangles: []restFirewallRule{
			{ID: "*M1", Chain: "prerouting", Action: "mark-routing", Comment: "iot-vlan20: public egress via bypass", InInterface: "vlan20-iot", Packets: "55"},
		},
	}
	srv := httptest.NewServer(fk.handler())
	defer srv.Close()

	site := &config.SiteConfig{
		GatewayIP: "192.0.2.1",
		LANSubnet: "192.0.2.0/24",
		RouterOS: config.RouterOSConfig{
			Enabled:           true,
			URL:               srv.URL,
			Username:          "test",
			PasswordEnv:       "TEST_ROS_PASS",
			InternalInterface: "bridge",
			IoTInterface:      "vlan20-iot",
			HAHostIP:          "192.0.2.3",
			WriteEnabled:      true,
		},
	}
	t.Setenv("TEST_ROS_PASS", "pw")
	svc, err := NewService(site, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	snap, err := svc.FetchZoneSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Rules) < 9 {
		t.Fatalf("expected >=9 baseline rules, got %d", len(snap.Rules))
	}

	// Enable IoT -> HA push rule; verify placed right before LOCAL drop (*5).
	if _, err := svc.ToggleBuiltinZoneRule(ctx, "zbf-iot-int-ha", true); err != nil {
		t.Fatalf("enable HA rule failed: %v", err)
	}
	fk.mu.Lock()
	var haIdx, dropIdx int
	for i, r := range fk.filters {
		if r.Comment == zbfHARuleComment {
			haIdx = i
		}
		if r.ID == "*5" {
			dropIdx = i
		}
	}
	fk.mu.Unlock()
	if haIdx >= dropIdx {
		t.Fatalf("expected HA rule before LOCAL drop, haIdx=%d dropIdx=%d", haIdx, dropIdx)
	}

	// Disable HA rule cleanly removes it.
	if _, err := svc.ToggleBuiltinZoneRule(ctx, "zbf-iot-int-ha", false); err != nil {
		t.Fatal(err)
	}

	// Enable & disable IoT external port limit rules.
	if _, err := svc.ToggleBuiltinZoneRule(ctx, "zbf-iot-ext-lim", true); err != nil {
		t.Fatal(err)
	}
	if got := len(findByCommentPrefix(fk.filters, zbfExtLimPrefix)); got != 3 {
		t.Fatalf("expected 3 ext limit rules, got %d", got)
	}
	if _, err := svc.ToggleBuiltinZoneRule(ctx, "zbf-iot-ext-lim", false); err != nil {
		t.Fatal(err)
	}

	// Anti-lockout rejects blocking gateway IP.
	if _, _, err := svc.AddCustomZoneRule(ctx, CustomZoneRuleSpec{
		SrcZone: "internal", DstZone: "gateway", Name: "Block GW", Action: "block", ProtoPort: "TCP 443", TargetIP: "192.0.2.1",
	}); err == nil {
		t.Fatal("expected anti-lockout error blocking gateway IP")
	}

	// Custom add -> toggle -> delete round-trip.
	rid, _, err := svc.AddCustomZoneRule(ctx, CustomZoneRuleSpec{
		SrcZone: "iot", DstZone: "internal", Name: "Allow MQTT", Action: "allow", ProtoPort: "TCP 1883", TargetIP: "192.0.2.3",
	})
	if err != nil {
		t.Fatalf("add custom failed: %v", err)
	}
	if _, err := svc.ToggleCustomZoneRule(ctx, rid, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeleteCustomZoneRule(ctx, rid); err != nil {
		t.Fatal(err)
	}

	// Locked baseline rule cannot be toggled.
	if _, err := svc.ToggleBuiltinZoneRule(ctx, "zbf-ext-gw-drop", false); err == nil {
		t.Fatal("expected error toggling locked rule")
	}
}
