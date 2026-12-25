package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"homelab-agent/internal/config"
)

func TestLinkTopologySnapshotOmitsProbeSecretsAndLinksDAE(t *testing.T) {
	a := &Agent{}
	a.cache.cachedTelem.Store(encodeTelemetry(TelemetrySnapshot{
		Mihomo: MihomoTelemetry{
			Selections: map[string]string{"hk-o": "hko_cnix"},
			Proxies: map[string]json.RawMessage{
				"hko_cnix": json.RawMessage(`{"alive":true,"history":[{"delay":37}]}`),
			},
		},
	}))
	site := &config.SiteConfig{
		LinkTopology: config.SiteLinkTopologyConfig{
			Title: "Test Topo",
			Nodes: []config.LinkTopoNode{
				{ID: "home", Name: "Home", CityID: "home", CityName: "Home", Probe: config.LinkTopoProbeSpec{IP: "192.0.2.1"}},
				{ID: "hk", Name: "HK", CityID: "hk", CityName: "Hong Kong", ProxyNodes: []string{"hko_cnix"}, Probe: config.LinkTopoProbeSpec{IP: "198.51.100.20"}},
			},
			Links: []config.LinkTopoEdge{
				{ID: "e1", From: "home", To: "hk", Kind: "dedicated", WAN: "WAN2", ProxyNode: "hko_cnix"},
			},
			Paths: []config.LinkTopoPath{
				{ID: "p1", Name: "HK CNIX", Kind: "dedicated", WAN: "WAN2", ProxyNode: "hko_cnix", Hops: []string{"home", "hk"}, EdgeIDs: []string{"e1"}},
			},
		},
	}
	probes := map[string]linkNodeProbeResult{
		"home": {Online: true, RttMs: 1.0},
		"hk":   {Online: true, RttMs: 24.0, Wan2RttMs: 24.0, PoolSummary: "6/6 UP"},
	}
	snap := buildLinkTopoSnapshot(a, site, probes)
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "198.51.100.20") || strings.Contains(string(raw), "192.0.2.1") {
		t.Fatalf("snapshot leaked server-side probe IPs: %s", raw)
	}
	if !snap.Links[0].Active || snap.Links[0].SegmentMs != 23.0 || snap.Links[0].E2EMs != 37.0 {
		t.Fatalf("unexpected edge enrichment: %+v", snap.Links[0])
	}
	if !snap.Paths[0].Active || snap.Paths[0].Status != "healthy" || snap.Nodes[1].PoolSummary != "6/6 UP" {
		t.Fatalf("unexpected path/node enrichment: %+v %+v", snap.Paths[0], snap.Nodes[1])
	}
}

func TestLinkTopologyProbeValidationAndParsers(t *testing.T) {
	if validateLGTarget("-c") || validateLGTarget("127.0.0.1") || validateLGTarget("169.254.1.1") || validateLGTarget("example.com;id") {
		t.Fatal("expected unsafe probe targets to be rejected")
	}
	if !validateLGTarget("198.51.100.10") || !validateLGTarget("example.com") {
		t.Fatal("expected valid probe targets to be accepted")
	}
	ping := parsePingOutput("64 bytes from 198.51.100.10: icmp_seq=1 ttl=51 time=16.4 ms\n64 bytes from 198.51.100.10: icmp_seq=2 ttl=51 time=18.2 ms\n2 packets transmitted, 2 received, 0% packet loss", 2)
	if ping.Received != 2 || ping.LossPct != 0 || ping.AvgMs != 17.3 || ping.JitterMs != 1.8 {
		t.Fatalf("unexpected ping parse: %+v", ping)
	}
	hops := parseTracerouteOutput("traceroute to 198.51.100.10\n 1  192.0.2.1  0.5 ms  0.4 ms\n 2  59.43.130.1  14.2 ms *\n 3  * *", []config.LinkTopoNode{
		{ID: "gw", Name: "GW", Code: "HOME-GW", Probe: config.LinkTopoProbeSpec{IP: "192.0.2.1"}},
	})
	if len(hops) != 3 || hops[0].Label != "GW" || hops[1].ASNHint != "AS4809 CN2 GIA" || hops[1].LossPct != 50 || hops[2].IP != "*" {
		t.Fatalf("unexpected traceroute parse: %+v", hops)
	}
	if got := parseHAProxyCSVSummary("# pxname,svname,status\ncloudflare_nodes,cf01,UP\ncloudflare_nodes,cf02,DOWN\ncloudflare_nodes,BACKEND,UP\n"); got != "1/2 UP" {
		t.Fatalf("unexpected HAProxy CSV summary: %q", got)
	}
	a := &Agent{}
	mux := http.NewServeMux()
	(linkTopologyRoutes{a}).register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/link-topology/probe", bytes.NewBufferString(`{"action":"ping","target":"127.0.0.1"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for loopback target, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestLinkTopologyICMPFilteredFallbackAndPathThresholds(t *testing.T) {
	a := &Agent{}
	a.cache.cachedTelem.Store(encodeTelemetry(TelemetrySnapshot{
		Mihomo: MihomoTelemetry{
			Selections: map[string]string{"us-o": "uso_direct"},
			Proxies: map[string]json.RawMessage{
				"uso_direct": json.RawMessage(`{"alive":true,"history":[{"delay":228}]}`),
				"uso_dead":   json.RawMessage(`{"alive":false,"history":[]}`),
			},
		},
	}))
	site := &config.SiteConfig{
		LinkTopology: config.SiteLinkTopologyConfig{
			Nodes: []config.LinkTopoNode{
				{ID: "home", Name: "Home", CityID: "home", CityName: "Home", Probe: config.LinkTopoProbeSpec{IP: "192.0.2.1"}},
				{ID: "us-ok", Name: "US-OK", CityID: "us", CityName: "LA", ProxyNodes: []string{"uso_direct"}, Probe: config.LinkTopoProbeSpec{IP: "198.51.100.30"}},
				{ID: "us-dead", Name: "US-DEAD", CityID: "us", CityName: "LA", ProxyNodes: []string{"uso_dead"}, Probe: config.LinkTopoProbeSpec{IP: "198.51.100.31"}},
			},
		},
	}
	probes := map[string]linkNodeProbeResult{
		"home":    {Online: true, RttMs: 1.0},
		"us-ok":   {Online: false, LossPct: 100},
		"us-dead": {Online: false, LossPct: 100},
	}
	snap := buildLinkTopoSnapshot(a, site, probes)
	if !snap.Nodes[1].Online || snap.Nodes[1].LossPct != 0 {
		t.Fatalf("expected ICMP-filtered node with E2E to be online: %+v", snap.Nodes[1])
	}
	if snap.Nodes[2].Online {
		t.Fatalf("expected dead node without E2E to remain offline: %+v", snap.Nodes[2])
	}
	// Trans-Pacific 150ms segment should remain healthy (<= 240ms).
	hopNodes := []config.LinkTopoNode{
		{ID: "sz", Name: "SZ", CityName: "SZ", Probe: config.LinkTopoProbeSpec{IP: "198.51.100.1"}},
		{ID: "la", Name: "LA", CityName: "LA", ProxyNodes: []string{"us_wgss"}, Probe: config.LinkTopoProbeSpec{IP: "198.51.100.2"}},
	}
	_, verdict, _ := evaluatePathHops(hopNodes, map[string]linkNodeProbeResult{
		"sz": {Online: true, RttMs: 22.0},
		"la": {Online: true, RttMs: 172.0},
	}, 202)
	if verdict != "healthy" {
		t.Fatalf("expected 150ms trans-Pacific hop to be healthy, got %q", verdict)
	}
	// ICMP-filtered landing hop should be healthy when E2E succeeds, down when E2E fails.
	hopsOK, verdictOK, _ := evaluatePathHops(hopNodes, map[string]linkNodeProbeResult{
		"sz": {Online: true, RttMs: 22.0},
		"la": {Online: false, LossPct: 100},
	}, 228)
	if verdictOK != "healthy" || !hopsOK[1].Online || hopsOK[1].Detail != "icmp-filtered / e2e ok" {
		t.Fatalf("expected ICMP-filtered hop with E2E to be healthy: verdict=%q hop=%+v", verdictOK, hopsOK[1])
	}
	_, verdictDown, _ := evaluatePathHops(hopNodes, map[string]linkNodeProbeResult{
		"sz": {Online: true, RttMs: 22.0},
		"la": {Online: false, LossPct: 100},
	}, 0)
	if verdictDown != "down" {
		t.Fatalf("expected ICMP-filtered hop without E2E to be down, got %q", verdictDown)
	}
}

func TestLinkTopologyCacheStaleWhileRevalidate(t *testing.T) {
	a := &Agent{}
	nodes := []config.LinkTopoNode{
		{ID: "gw", Name: "GW", CityID: "home", CityName: "Home"},
	}
	stale := map[string]linkNodeProbeResult{
		"gw": {Online: true, RttMs: 1.2, CheckedAt: time.Now().Add(-time.Minute).UnixMilli()},
	}
	linkTopoCacheMu.Lock()
	linkTopoCaches[a] = linkTopoCacheEntry{at: time.Now().Add(-2 * linkTopoCacheTTL), results: stale}
	linkTopoCacheMu.Unlock()
	t.Cleanup(func() {
		linkTopoCacheMu.Lock()
		delete(linkTopoCaches, a)
		linkTopoCacheMu.Unlock()
	})
	h := linkTopologyRoutes{a: a}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	t0 := time.Now()
	got := h.cachedNodeProbes(ctx, nodes, false)
	if elapsed := time.Since(t0); elapsed > 50*time.Millisecond {
		t.Fatalf("expected SWR cache hit to return immediately, took %v", elapsed)
	}
	if !got["gw"].Online || got["gw"].RttMs != 1.2 {
		t.Fatalf("expected stale cached result immediately, got %+v", got)
	}
}

func TestLinkTopologyNormalizeTargetAndRelayLookup(t *testing.T) {
	if got := normalizeLGTarget(" https://example.com:8443/path?a=1 "); got != "example.com" {
		t.Fatalf("expected normalized hostname, got %q", got)
	}
	if got := normalizeLGTarget("http://198.51.100.20:443/test"); got != "198.51.100.20" {
		t.Fatalf("expected normalized IPv4, got %q", got)
	}
	if got := normalizeLGTarget("2001:db8::1"); got != "2001:db8::1" {
		t.Fatalf("expected bare IPv6 preserved, got %q", got)
	}
	if got := normalizeLGTarget("[2001:db8::1]:8443"); got != "2001:db8::1" {
		t.Fatalf("expected bracketed IPv6 stripped, got %q", got)
	}
	if validateLGTarget(normalizeLGTarget("http://127.0.0.1:80")) || validateLGTarget(normalizeLGTarget("example.com;id")) {
		t.Fatal("expected unsafe normalized targets to be rejected")
	}

	site := &config.SiteConfig{
		LinkTopology: config.SiteLinkTopologyConfig{
			Nodes: []config.LinkTopoNode{
				{ID: "home", Name: "Home", CityID: "home", CityName: "Home", Probe: config.LinkTopoProbeSpec{IP: "192.0.2.1"}},
				{ID: "relay", Name: "Relay", CityID: "hk", CityName: "HK", Probe: config.LinkTopoProbeSpec{IP: "198.51.100.10", DSCP: 3}},
				{ID: "v6-only", Name: "TW-V6", CityID: "tw", CityName: "TW", ProxyNodes: []string{"tw_cnix"}},
			},
			Paths: []config.LinkTopoPath{
				{ID: "p-tw", Name: "TW Path", Hops: []string{"home", "relay", "v6-only"}, ProxyNode: "tw_cnix"},
			},
		},
	}
	snap := buildLinkTopoSnapshot(&Agent{}, site, map[string]linkNodeProbeResult{
		"home":  {Online: true, RttMs: 1.0},
		"relay": {Online: true, RttMs: 25.0},
	})
	if !snap.Nodes[0].DirectProbe || !snap.Nodes[1].DirectProbe || snap.Nodes[2].DirectProbe {
		t.Fatalf("unexpected directProbe flags: %+v %+v %+v", snap.Nodes[0].DirectProbe, snap.Nodes[1].DirectProbe, snap.Nodes[2].DirectProbe)
	}
	relay, proxyNode, dscp := findRelayForNode(site, &site.LinkTopology.Nodes[2])
	if relay == nil || relay.ID != "relay" || proxyNode != "tw_cnix" || dscp != 3 {
		t.Fatalf("unexpected relay lookup: relay=%v proxyNode=%q dscp=%d", relay, proxyNode, dscp)
	}
}
