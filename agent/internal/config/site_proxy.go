package config

import "strings"

// WANSpeedEgress describes one direct WAN egress path selectable during internet speed tests.
type WANSpeedEgress struct {
	ID       string `json:"id"`
	Iface    string `json:"iface,omitempty"`
	Label    string `json:"label,omitempty"`
	DSCP     int    `json:"dscp,omitempty"`
	BindIP   string `json:"bindIp,omitempty"`
	DNS      string `json:"dns,omitempty"`
	ServerID string `json:"serverId,omitempty"`
}

// SpeedTestConfig tunes the WAN and proxy speed tests for one site.
type SpeedTestConfig struct {
	// ServerID is a preferred speedtest.net server. Empty picks one automatically.
	ServerID string `json:"serverId,omitempty"`
	// PreferredRegions are lowercase city or province words that rank servers of the
	// site's own carrier when the preferred server is unavailable.
	PreferredRegions []string `json:"preferredRegions,omitempty"`
	// ProxyGroup is a proxy Selector reserved for speed tests. It is switched for the
	// test and restored afterwards (or updated in place for DAE bridge mode). Without it
	// only latency is measured.
	ProxyGroup string `json:"proxyGroup,omitempty"`
	// DirectDSCP tags WAN speedtest sockets so an upstream router can steer them straight
	// out of a WAN line instead of through a transparent proxy.
	DirectDSCP int `json:"directDscp,omitempty"`
	// DirectDNS overrides DNS resolution for WAN speedtest lookups using the same DSCP tag.
	DirectDNS string `json:"directDns,omitempty"`
	// ProxyURL points to an HTTP CONNECT proxy (such as dae-honk-bridge) used for proxy speed tests.
	// When empty, the agent falls back to the local OpenWrt/Nikki mixed proxy.
	ProxyURL string `json:"proxyUrl,omitempty"`
	// WANEgresses lists selectable direct WAN egress lines for dual-WAN deployments.
	WANEgresses    []WANSpeedEgress `json:"wanEgresses,omitempty"`
	ActiveWANID    string           `json:"activeWanId,omitempty"`
	ActiveWANLabel string           `json:"activeWanLabel,omitempty"`
	ActiveBindIP   string           `json:"activeBindIp,omitempty"`
}

// ResolveWANEgress returns a copy of c configured for the requested WAN egress ID or interface.
func (c SpeedTestConfig) ResolveWANEgress(wanID string) SpeedTestConfig {
	out := c
	if len(c.WANEgresses) == 0 {
		return out
	}
	want := strings.TrimSpace(wanID)
	var picked *WANSpeedEgress
	if want != "" {
		for i := range c.WANEgresses {
			e := &c.WANEgresses[i]
			if strings.EqualFold(strings.TrimSpace(e.ID), want) || strings.EqualFold(strings.TrimSpace(e.Iface), want) {
				picked = e
				break
			}
		}
	}
	if picked == nil {
		picked = &c.WANEgresses[0]
	}
	out.ActiveWANID = strings.TrimSpace(picked.ID)
	out.ActiveWANLabel = strings.TrimSpace(picked.Label)
	out.ActiveBindIP = strings.TrimSpace(picked.BindIP)
	if picked.DSCP > 0 {
		out.DirectDSCP = picked.DSCP
	}
	if strings.TrimSpace(picked.DNS) != "" {
		out.DirectDNS = strings.TrimSpace(picked.DNS)
	}
	if strings.TrimSpace(picked.ServerID) != "" {
		out.ServerID = strings.TrimSpace(picked.ServerID)
	}
	return out
}

// ProxyViewConfig describes how the console presents this site's proxy groups.
// Group names are compared without a leading emoji and without case.
type ProxyViewConfig struct {
	ExpandedGroups []string          `json:"expandedGroups,omitempty"` // opened by default
	HiddenGroups   []string          `json:"hiddenGroups,omitempty"`   // helper groups, folded away
	NodeProviders  map[string]string `json:"nodeProviders,omitempty"`  // word in a node name -> hosting provider
}

// GatewayDeviceLabel names the gateway in speed-test history.
func (s *SiteConfig) GatewayDeviceLabel() string {
	label := DefaultRouterLabel
	if s != nil && s.RouterLabel != "" {
		label = s.RouterLabel
	}
	return strings.TrimSuffix(label, "本机")
}

// LatencyProxyGroups are the mihomo groups used to measure sites behind the proxy.
func (s *SiteConfig) LatencyProxyGroups() []string {
	if s == nil || len(s.ProbeTargets.ProxyGroups) == 0 {
		return []string{"GLOBAL"}
	}
	return s.ProbeTargets.ProxyGroups
}
