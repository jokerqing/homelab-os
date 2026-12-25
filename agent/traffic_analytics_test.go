package main

import (
	"net/netip"
	"testing"

	"homelab-agent/internal/traffic"
)

func TestFilterRouterOSDirectFlowsDedupsDAETuples(t *testing.T) {
	tuples := map[traffic.DirectFlowKey]struct{}{
		{
			Proto: 6,
			Src:   netip.MustParseAddr("198.51.100.4"),
			Sport: 51234,
			Dst:   netip.MustParseAddr("192.0.2.10"),
			Dport: 443,
		}: {},
	}
	in := []DirectFlowEntry{
		{
			Key:             "ros:TCP:198.51.100.4:51234->192.0.2.10:443",
			SourceIP:        "198.51.100.4",
			DestinationIP:   "192.0.2.10",
			DestinationPort: 443,
			Network:         "TCP",
		},
		{
			Key:             "ros:TCP:198.51.100.20:51235->203.0.113.8:443",
			SourceIP:        "198.51.100.20",
			DestinationIP:   "203.0.113.8",
			DestinationPort: 443,
			Network:         "TCP",
		},
	}
	got := filterRouterOSDirectFlows(in, tuples)
	if len(got) != 1 || got[0].SourceIP != "198.51.100.20" {
		t.Fatalf("expected only non-duplicate flow kept, got %+v", got)
	}
}
