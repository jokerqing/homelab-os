package traffic

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"homelab-agent/internal/config"
)

func protoBytesField(fieldNum uint64, payload []byte) []byte {
	var out []byte
	out = binary.AppendUvarint(out, (fieldNum<<3)|2)
	out = binary.AppendUvarint(out, uint64(len(payload)))
	return append(out, payload...)
}

func protoVarintField(fieldNum, val uint64) []byte {
	var out []byte
	out = binary.AppendUvarint(out, fieldNum<<3)
	return binary.AppendUvarint(out, val)
}

func encodeTestGeoIPList(entries map[string][]string) []byte {
	var list []byte
	for code, cidrs := range entries {
		var entry []byte
		entry = append(entry, protoBytesField(1, []byte(code))...)
		for _, c := range cidrs {
			pfx := netip.MustParsePrefix(c)
			var cidrMsg []byte
			cidrMsg = append(cidrMsg, protoBytesField(1, pfx.Addr().AsSlice())...)
			cidrMsg = append(cidrMsg, protoVarintField(2, uint64(pfx.Bits()))...)
			entry = append(entry, protoBytesField(2, cidrMsg)...)
		}
		list = append(list, protoBytesField(1, entry)...)
	}
	return list
}

func TestReadGeoIPDatAndCIDRInference(t *testing.T) {
	raw := encodeTestGeoIPList(map[string][]string{
		"CN":         {"198.51.100.0/24", "2001:db8:1::/48"},
		"US":         {"192.0.2.0/24", "2001:db8:2::/48"},
		"CLOUDFLARE": {"203.0.113.0/24"},
		"ZZ":         {"203.0.113.128/25"},
	})
	resolver := readGeoIPDatBytes(raw)
	if resolver == nil {
		t.Fatal("expected valid geoip resolver")
	}
	if got := resolver.lookupISO(netip.MustParseAddr("198.51.100.42")); got != "CN" {
		t.Fatalf("v4 CN lookup = %q", got)
	}
	if got := resolver.lookupISO(netip.MustParseAddr("192.0.2.7")); got != "US" {
		t.Fatalf("v4 US lookup = %q", got)
	}
	if got := resolver.lookupISO(netip.MustParseAddr("2001:db8:1::1234")); got != "CN" {
		t.Fatalf("v6 CN lookup = %q", got)
	}
	if got := resolver.lookupISO(netip.MustParseAddr("2001:db8:2::9")); got != "US" {
		t.Fatalf("v6 US lookup = %q", got)
	}
	if got := resolver.lookupISO(netip.MustParseAddr("203.0.113.10")); got != "" {
		t.Fatalf("expected non-ISO CLOUDFLARE filtered, got %q", got)
	}
	if got := inferDomainCountry("198.51.100.0/24", "", resolver); got != "CN" {
		t.Fatalf("CIDR /24 inference = %q, want CN", got)
	}
	if got := inferDomainCountry("2001:db8:2::/48", "", resolver); got != "US" {
		t.Fatalf("CIDR /48 inference = %q, want US", got)
	}
	if readGeoIPDatBytes([]byte{0xff, 0xff}) != nil {
		t.Fatal("corrupt protobuf must return nil")
	}
}

func TestSyncDAEGeoIPAndIfModifiedSince(t *testing.T) {
	raw := encodeTestGeoIPList(map[string][]string{"JP": {"192.0.2.0/24"}})
	dest := filepath.Join(t.TempDir(), "geoip.dat")
	serverTime := time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC)
	var seenIMS string
	err := SyncDAEGeoIP(context.Background(), dest, func(_ context.Context, ims string) ([]byte, time.Time, int, error) {
		seenIMS = ims
		return raw, serverTime, http.StatusOK, nil
	})
	if err != nil {
		t.Fatalf("first sync failed: %v", err)
	}
	if seenIMS != "" {
		t.Fatalf("expected empty IMS on first sync, got %q", seenIMS)
	}
	if got, err := os.ReadFile(dest); err != nil || len(got) != len(raw) {
		t.Fatalf("synced file mismatch: len=%d err=%v", len(got), err)
	}
	err = SyncDAEGeoIP(context.Background(), dest, func(_ context.Context, ims string) ([]byte, time.Time, int, error) {
		seenIMS = ims
		return nil, serverTime, http.StatusNotModified, nil
	})
	if err != nil || seenIMS == "" {
		t.Fatalf("304 sync failed: err=%v ims=%q", err, seenIMS)
	}
	if err := SyncDAEGeoIP(context.Background(), dest, func(_ context.Context, _ string) ([]byte, time.Time, int, error) {
		return []byte("bad"), time.Time{}, http.StatusOK, nil
	}); err == nil {
		t.Fatal("expected invalid geoip payload to fail")
	}
}

func TestDAECountryPrecedenceProxyRatesAndExitAttribution(t *testing.T) {
	site := &config.SiteConfig{
		LinkTopology: config.SiteLinkTopologyConfig{
			Nodes: []config.LinkTopoNode{
				{ID: "hk-node", CountryCode: "HK", ProxyNodes: []string{"hko_relay"}},
				{ID: "us-node", CountryCode: "US", ProxyNodes: []string{"us_exit_v2"}},
			},
		},
	}
	if got := inferProxyExitCountry("hko_relay", "", site); got != "HK" {
		t.Fatalf("site proxyNodes lookup = %q, want HK", got)
	}
	if got := inferProxyExitCountry("sub_jp", "", nil); got != "JP" {
		t.Fatalf("sub_jp lookup = %q, want JP", got)
	}
	if got := inferProxyExitCountry("US-Exit", "", nil); got != "" {
		t.Fatalf("generic US-Exit must stay empty, got %q", got)
	}

	// Relay IP maps to CN, but explicit LiveConnection.Country="HK" must win.
	resolver := readGeoIPDatBytes(encodeTestGeoIPList(map[string][]string{
		"CN": {"198.51.100.0/24"},
		"DE": {"192.0.2.0/24"},
	}))
	var round atomic.Int32
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := round.Load()
		if n == 0 {
			fmt.Fprint(w, `{"connections":[],"downloadTotal":0,"uploadTotal":0}`)
			return
		}
		fmt.Fprintf(w, `{"connections":[
			{"id":"dae:sock1","chains":["hko_relay","hk-o"],"country":"HK","download":%d,"upload":%d,"metadata":{"network":"tcp","sourceIP":"198.51.100.4","sourcePort":50001,"destinationIP":"198.51.100.1","destinationPort":16951}},
			{"id":"dae:sock2","chains":["sub_mesl","sub_mesl"],"download":%d,"upload":%d,"metadata":{"network":"tcp","sourceIP":"198.51.100.4","sourcePort":50002,"destinationIP":"192.0.2.5","destinationPort":9443}}
		],"downloadTotal":%d,"uploadTotal":%d}`, 1000*n, 200*n, 500*n, 100*n, 1500*n, 300*n)
	}))
	defer core.Close()

	tc := NewCollectorWithMode(t.TempDir(), false)
	tc.SiteFn = func() *config.SiteConfig { return site }
	tc.countries.Store(resolver)
	deps := PollDeps{
		FetchConnections: func() (*http.Response, error) {
			return core.Client().Get(core.URL + "/connections")
		},
	}
	for n := int32(0); n < 3; n++ {
		round.Store(n)
		tc.LastPoll = time.Now().Add(-2 * time.Second)
		tc.PollOnce(deps)
	}
	summary := tc.LatestSummary()
	if summary.ProxyRateMbps <= 0 || len(summary.ProxyRates) == 0 || summary.ProxyRates[len(summary.ProxyRates)-1].Down <= 0 {
		t.Fatalf("expected non-zero proxy throughput, got rate=%v series=%+v", summary.ProxyRateMbps, summary.ProxyRates)
	}
	var res struct {
		Countries    CountryStats               `json:"countries"`
		CountryRates map[string]CountryLiveRate `json:"countryRates"`
		TopDomains   []TrafficRankRow           `json:"topDomains"`
	}
	if err := json.Unmarshal(tc.QueryJSON(t.Context(), "1h", "", "", "", "", nil, nil, nil), &res); err != nil {
		t.Fatal(err)
	}
	if res.Countries["HK"].Proxy != 2400 {
		t.Fatalf("expected HK proxy=2400 (exit country wins over CN relay IP), got %+v", res.Countries)
	}
	if res.Countries["DE"].Proxy != 1200 {
		t.Fatalf("expected DE proxy=1200 (sub exit resolved via geoip.dat), got %+v", res.Countries)
	}
	if res.CountryRates["HK"].DownBps <= 0 || res.CountryRates["DE"].DownBps <= 0 {
		t.Fatalf("expected live countryRates for HK and DE, got %+v", res.CountryRates)
	}

	// enrichTopDomainCountriesWithSite prioritizes proxy exit country over relay /24.
	rows := []TrafficRankRow{
		{Key: "198.51.100.0/24", Egress: "hko_relay", IsProxy: true},
		{Key: "198.51.100.0/24", Egress: "DIRECT", IsProxy: false},
	}
	enrichTopDomainCountriesWithSite(rows, nil, resolver, site)
	if rows[0].Country != "HK" || rows[1].Country != "CN" {
		t.Fatalf("unexpected enriched countries: %+v", rows)
	}
}
