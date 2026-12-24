package routeros

import (
	"context"
	"net/netip"
	"sort"
	"strings"
	"time"

	gw "homelab-agent/internal/gateway"
)

type restNATRule struct {
	Chain       string `json:"chain"`
	Action      string `json:"action"`
	Protocol    string `json:"protocol"`
	InInterface string `json:"in-interface"`
	DstPort     string `json:"dst-port"`
	ToAddresses string `json:"to-addresses"`
	ToPorts     string `json:"to-ports"`
	Comment     string `json:"comment"`
	Disabled    string `json:"disabled"`
	Invalid     string `json:"invalid"`
}

type restFilterRule struct {
	Chain       string `json:"chain"`
	Action      string `json:"action"`
	Protocol    string `json:"protocol"`
	InInterface string `json:"in-interface"`
	DstPort     string `json:"dst-port"`
	Comment     string `json:"comment"`
	Disabled    string `json:"disabled"`
	Invalid     string `json:"invalid"`
}

type restUPnP struct {
	Enabled string `json:"enabled"`
}

type restDHCPServerFull struct {
	Name        string `json:"name"`
	Iface       string `json:"interface"`
	AddressPool string `json:"address-pool"`
	LeaseTime   string `json:"lease-time"`
	Disabled    string `json:"disabled"`
}

type restPool struct {
	Name   string `json:"name"`
	Ranges string `json:"ranges"`
}

// CollectExposure maps RouterOS NAT/filter rules and UPnP state into gateway.ExposureView.
func (s *Service) CollectExposure(ctx context.Context) gw.ExposureView {
	out := gw.ExposureView{
		Sources: map[string]bool{
			"static": false,
			"kernel": false,
			"upnp":   false,
		},
		Entries: []gw.ExposureEntry{},
	}
	wanSet := make(map[string]bool, len(s.site.RouterOS.WANInterfaces))
	for _, wn := range s.site.RouterOS.WANInterfaces {
		wanSet[wn] = true
	}

	var natRules []restNATRule
	if err := s.client.GetJSON(ctx, "ip/firewall/nat", &natRules); err == nil {
		out.Sources["static"] = true
		out.Sources["kernel"] = true
		for _, r := range natRules {
			if parseBool(r.Disabled) || parseBool(r.Invalid) || !strings.EqualFold(r.Chain, "dstnat") {
				continue
			}
			if len(wanSet) > 0 && r.InInterface != "" && !wanSet[r.InInterface] {
				continue
			}
			if r.Action != "dst-nat" && r.Action != "endpoint-independent-nat" {
				continue
			}
			proto := strings.ToLower(strings.TrimSpace(r.Protocol))
			if proto == "" {
				proto = "any"
			}
			inPort := strings.TrimSpace(r.ToPorts)
			if inPort == "" {
				inPort = strings.TrimSpace(r.DstPort)
			}
			out.Entries = append(out.Entries, gw.ExposureEntry{
				Kind:         "dnat",
				Protocol:     proto,
				ExternalPort: strings.TrimSpace(r.DstPort),
				Target:       strings.TrimSpace(r.ToAddresses),
				InternalPort: inPort,
				Family:       "ipv4",
				Name:         strings.TrimSpace(r.Comment),
				Source:       "routeros-nat",
				Consistency:  "consistent",
			})
		}
	}

	var filterRules []restFilterRule
	if err := s.client.GetJSON(ctx, "ip/firewall/filter", &filterRules); err == nil {
		out.Sources["kernel"] = true
		for _, r := range filterRules {
			if parseBool(r.Disabled) || parseBool(r.Invalid) || !strings.EqualFold(r.Chain, "input") || !strings.EqualFold(r.Action, "accept") {
				continue
			}
			if len(wanSet) > 0 && !wanSet[r.InInterface] {
				continue
			}
			proto := strings.ToLower(strings.TrimSpace(r.Protocol))
			if proto == "" {
				proto = "any"
			}
			out.Entries = append(out.Entries, gw.ExposureEntry{
				Kind:         "input",
				Protocol:     proto,
				ExternalPort: strings.TrimSpace(r.DstPort),
				Family:       "ipv4",
				Name:         strings.TrimSpace(r.Comment),
				Source:       "routeros-filter",
				Consistency:  "consistent",
			})
		}
	}

	var upnp restUPnP
	if err := s.client.GetJSON(ctx, "ip/upnp", &upnp); err == nil {
		out.Sources["upnp"] = parseBool(upnp.Enabled)
	}
	return out
}

// ReadDHCPLedger maps RouterOS DHCP servers, pools, leases, and ARP table into gateway.DHCPLedger.
func (s *Service) ReadDHCPLedger(ctx context.Context) gw.DHCPLedger {
	now := time.Now().Unix()
	out := gw.DHCPLedger{
		Sources: map[string]bool{
			"config":    false,
			"leases":    false,
			"neighbors": false,
		},
		Pools:   []gw.DHCPPool{},
		Entries: []gw.LedgerAddress{},
	}

	poolsByName := map[string]string{}
	var pools []restPool
	if err := s.client.GetJSON(ctx, "ip/pool", &pools); err == nil {
		for _, p := range pools {
			poolsByName[p.Name] = p.Ranges
		}
	}
	var servers []restDHCPServerFull
	if err := s.client.GetJSON(ctx, "ip/dhcp-server", &servers); err == nil {
		out.Sources["config"] = true
		for _, srv := range servers {
			if parseBool(srv.Disabled) {
				continue
			}
			start, end := "", ""
			rng := strings.Split(poolsByName[srv.AddressPool], ",")[0]
			if a, b, ok := strings.Cut(strings.TrimSpace(rng), "-"); ok {
				start, end = strings.TrimSpace(a), strings.TrimSpace(b)
			}
			out.Pools = append(out.Pools, gw.DHCPPool{
				Interface: srv.Iface,
				Start:     start,
				End:       end,
				Lease:     srv.LeaseTime,
			})
		}
	}

	type idKey struct{ ip, mac string }
	rows := map[idKey]*gw.LedgerAddress{}
	owners := map[string]map[string]bool{}
	row := func(ip, mac string) *gw.LedgerAddress {
		k := idKey{ip, mac}
		if rows[k] == nil {
			rows[k] = &gw.LedgerAddress{IP: ip, MAC: mac, Kind: "observed"}
			if owners[ip] == nil {
				owners[ip] = map[string]bool{}
			}
			owners[ip][mac] = true
		}
		return rows[k]
	}

	var leases []restDHCPLease
	if err := s.client.GetJSON(ctx, "ip/dhcp-server/lease?.proplist=address,mac-address,host-name,status,dynamic,comment,last-seen,server", &leases); err == nil {
		out.Sources["leases"] = true
		for _, l := range leases {
			ip := strings.TrimSpace(l.Address)
			mac := strings.ToUpper(strings.TrimSpace(l.MAC))
			if ip == "" {
				continue
			}
			r := row(ip, mac)
			name := strings.TrimSpace(l.HostName)
			if name == "" {
				name = strings.TrimSpace(l.Comment)
			}
			if name != "" {
				r.Name = name
			}
			if !parseBool(l.Dynamic) {
				r.Kind = "static"
			} else if r.Kind != "static" {
				r.Kind = "dynamic"
			}
			if age := parseDurationSec(l.LastSeen); age > 0 && age < now {
				r.LastSeen = now - age
			}
		}
	}

	var arps []restARP
	if err := s.client.GetJSON(ctx, "ip/arp?.proplist=address,mac-address,interface,complete,dynamic,disabled,invalid", &arps); err == nil {
		out.Sources["neighbors"] = true
		for _, a := range arps {
			if parseBool(a.Disabled) || parseBool(a.Invalid) || !parseBool(a.Complete) {
				continue
			}
			ip := strings.TrimSpace(a.Address)
			mac := strings.ToUpper(strings.TrimSpace(a.MAC))
			if ip == "" || mac == "" {
				continue
			}
			r := row(ip, mac)
			r.LastSeen = now
		}
	}

	for _, r := range rows {
		if len(owners[r.IP]) > 1 {
			r.Kind = "conflict"
		}
		out.Entries = append(out.Entries, *r)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if (a.Kind == "conflict") != (b.Kind == "conflict") {
			return a.Kind == "conflict"
		}
		ai, ae := netip.ParseAddr(a.IP)
		bi, be := netip.ParseAddr(b.IP)
		if ae == nil && be == nil && ai != bi {
			return ai.Less(bi)
		}
		if a.IP != b.IP {
			return a.IP < b.IP
		}
		return a.MAC < b.MAC
	})
	return out
}
