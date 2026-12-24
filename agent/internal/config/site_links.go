package config

import "strings"

// LinkTopoProbeSpec holds server-side probe targets for a topology node.
// It is never serialized directly into API responses.
type LinkTopoProbeSpec struct {
	IP            string `json:"ip,omitempty"`
	TCPPort       int    `json:"tcpPort,omitempty"`
	DSCP          int    `json:"dscp,omitempty"`
	AltIP         string `json:"altIp,omitempty"`
	AltDSCP       int    `json:"altDscp,omitempty"`
	HAProxyCSVURL string `json:"haproxyCsvUrl,omitempty"`
}

// LinkTopoNode describes one PoP or gateway node in the WAN-to-global link topology.
type LinkTopoNode struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Code        string            `json:"code,omitempty"`
	CityID      string            `json:"cityId"`
	CityName    string            `json:"cityName"`
	CountryCode string            `json:"countryCode,omitempty"`
	Region      string            `json:"region,omitempty"`
	Lat         float64           `json:"lat"`
	Lon         float64           `json:"lon"`
	Tier        string            `json:"tier,omitempty"`
	Role        string            `json:"role,omitempty"`
	Carrier     string            `json:"carrier,omitempty"`
	Endpoint    string            `json:"endpoint,omitempty"`
	Protocols   []string          `json:"protocols,omitempty"`
	ProxyNodes  []string          `json:"proxyNodes,omitempty"`
	Probe       LinkTopoProbeSpec `json:"probe,omitempty"`
}

// LinkTopoEdge describes one directed hop segment between two topology nodes.
type LinkTopoEdge struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Kind      string `json:"kind"`
	Corridor  string `json:"corridor,omitempty"`
	Label     string `json:"label,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
	WAN       string `json:"wan,omitempty"`
	MTU       int    `json:"mtu,omitempty"`
	ProxyNode string `json:"proxyNode,omitempty"`
}

// LinkTopoPath describes one complete end-to-end multi-hop route from home to a landing node.
type LinkTopoPath struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Region      string   `json:"region,omitempty"`
	RegionLabel string   `json:"regionLabel,omitempty"`
	Kind        string   `json:"kind"`
	WAN         string   `json:"wan,omitempty"`
	WANLabel    string   `json:"wanLabel,omitempty"`
	ProxyNode   string   `json:"proxyNode,omitempty"`
	PolicyGroup string   `json:"policyGroup,omitempty"`
	Hops        []string `json:"hops"`
	EdgeIDs     []string `json:"edgeIds,omitempty"`
	Note        string   `json:"note,omitempty"`
}

// SiteLinkTopologyConfig defines the site's WAN-to-global backbone map for the Looking Glass module.
type SiteLinkTopologyConfig struct {
	Title string         `json:"title,omitempty"`
	Nodes []LinkTopoNode `json:"nodes,omitempty"`
	Links []LinkTopoEdge `json:"links,omitempty"`
	Paths []LinkTopoPath `json:"paths,omitempty"`
}

func (c *SiteLinkTopologyConfig) normalize() {
	c.Title = strings.TrimSpace(c.Title)
	for i := range c.Nodes {
		n := &c.Nodes[i]
		n.ID = strings.TrimSpace(n.ID)
		n.Name = strings.TrimSpace(n.Name)
		n.Code = strings.TrimSpace(n.Code)
		n.CityID = strings.TrimSpace(n.CityID)
		if n.CityID == "" {
			n.CityID = n.ID
		}
		n.CityName = strings.TrimSpace(n.CityName)
		if n.CityName == "" {
			n.CityName = n.Name
		}
		n.CountryCode = strings.ToUpper(strings.TrimSpace(n.CountryCode))
		n.Region = strings.TrimSpace(n.Region)
		n.Tier = strings.TrimSpace(n.Tier)
		n.Role = strings.TrimSpace(n.Role)
		n.Carrier = strings.TrimSpace(n.Carrier)
		n.Endpoint = strings.TrimSpace(n.Endpoint)
		n.Probe.IP = strings.TrimSpace(n.Probe.IP)
		n.Probe.AltIP = strings.TrimSpace(n.Probe.AltIP)
		n.Probe.HAProxyCSVURL = strings.TrimSpace(n.Probe.HAProxyCSVURL)
		if n.Probe.TCPPort < 0 || n.Probe.TCPPort > 65535 {
			n.Probe.TCPPort = 0
		}
		if n.Probe.DSCP < 0 || n.Probe.DSCP > 63 {
			n.Probe.DSCP = 0
		}
		if n.Probe.AltDSCP < 0 || n.Probe.AltDSCP > 63 {
			n.Probe.AltDSCP = 0
		}
	}
	for i := range c.Links {
		e := &c.Links[i]
		e.ID = strings.TrimSpace(e.ID)
		e.From = strings.TrimSpace(e.From)
		e.To = strings.TrimSpace(e.To)
		e.Kind = strings.TrimSpace(e.Kind)
		if e.Kind == "" {
			e.Kind = "direct"
		}
		e.Corridor = strings.TrimSpace(e.Corridor)
		e.Label = strings.TrimSpace(e.Label)
		e.Protocol = strings.TrimSpace(e.Protocol)
		e.WAN = strings.TrimSpace(e.WAN)
		e.ProxyNode = strings.TrimSpace(e.ProxyNode)
	}
	for i := range c.Paths {
		p := &c.Paths[i]
		p.ID = strings.TrimSpace(p.ID)
		p.Name = strings.TrimSpace(p.Name)
		p.Region = strings.TrimSpace(p.Region)
		p.RegionLabel = strings.TrimSpace(p.RegionLabel)
		p.Kind = strings.TrimSpace(p.Kind)
		if p.Kind == "" {
			p.Kind = "direct"
		}
		p.WAN = strings.TrimSpace(p.WAN)
		p.WANLabel = strings.TrimSpace(p.WANLabel)
		p.ProxyNode = strings.TrimSpace(p.ProxyNode)
		p.PolicyGroup = strings.TrimSpace(p.PolicyGroup)
		p.Note = strings.TrimSpace(p.Note)
	}
}
