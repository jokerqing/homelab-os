package routeros

import (
	"context"
	"net"
	"strings"
	"time"

	"homelab-agent/internal/model"
)

type restDHCPLease struct {
	Address  string `json:"address"`
	MAC      string `json:"mac-address"`
	HostName string `json:"host-name"`
	Status   string `json:"status"`
	Dynamic  string `json:"dynamic"`
	Comment  string `json:"comment"`
	LastSeen string `json:"last-seen"`
	Server   string `json:"server"`
}

type restARP struct {
	Address  string `json:"address"`
	MAC      string `json:"mac-address"`
	Iface    string `json:"interface"`
	Complete string `json:"complete"`
	Dynamic  string `json:"dynamic"`
	Disabled string `json:"disabled"`
	Invalid  string `json:"invalid"`
	Status   string `json:"status"`
}

type restBridgeHost struct {
	MAC     string `json:"mac-address"`
	OnIface string `json:"on-interface"`
	Local   string `json:"local"`
	Invalid string `json:"invalid"`
}

type restDHCPServer struct {
	Name  string `json:"name"`
	Iface string `json:"interface"`
}

type clientsCache struct {
	clients  []model.ClientTelemetry
	lanPorts map[string]string
	at       time.Time
}

func inferBandFromIface(iface string) string {
	low := strings.ToLower(strings.TrimSpace(iface))
	if strings.Contains(low, "iot") || strings.Contains(low, "vlan20") {
		return "iot"
	}
	return "wired"
}

func (s *Service) fetchClients(ctx context.Context, connsByIP map[string]int, now time.Time) (clientsCache, error) {
	var leases []restDHCPLease
	if err := s.client.GetJSON(ctx, "ip/dhcp-server/lease?.proplist=address,mac-address,host-name,status,dynamic,comment,last-seen,server", &leases); err != nil {
		return clientsCache{}, err
	}
	serverIface := map[string]string{}
	var servers []restDHCPServer
	if err := s.client.GetJSON(ctx, "ip/dhcp-server?.proplist=name,interface", &servers); err == nil {
		for _, srv := range servers {
			serverIface[srv.Name] = srv.Iface
		}
	}

	arpReachable := map[string]bool{}
	arpIfaceByMAC := map[string]string{}
	var arps []restARP
	if err := s.client.GetJSON(ctx, "ip/arp?.proplist=address,mac-address,interface,complete,dynamic,disabled,invalid,status", &arps); err == nil {
		for _, a := range arps {
			if parseBool(a.Disabled) || parseBool(a.Invalid) {
				continue
			}
			mac := strings.ToUpper(strings.TrimSpace(a.MAC))
			if mac == "" {
				continue
			}
			if parseBool(a.Complete) {
				st := strings.ToLower(strings.TrimSpace(a.Status))
				if st == "reachable" || st == "delay" || st == "probe" || st == "permanent" {
					arpReachable[mac] = true
				}
			}
			if a.Iface != "" {
				arpIfaceByMAC[mac] = a.Iface
			}
		}
	}

	byMAC := make(map[string]*model.ClientTelemetry, len(leases)+len(arps))
	for _, l := range leases {
		mac := strings.ToUpper(strings.TrimSpace(l.MAC))
		ip := strings.TrimSpace(l.Address)
		if mac == "" || ip == "" {
			continue
		}
		host := strings.TrimSpace(l.HostName)
		if host == "" {
			host = strings.TrimSpace(l.Comment)
		}
		if host == "" {
			host = ip
		}
		iface := serverIface[l.Server]
		if iface == "" {
			iface = arpIfaceByMAC[mac]
		}
		if iface == "" {
			iface = "bridge"
		}
		bound := strings.EqualFold(l.Status, "bound")
		conns := connsByIP[ip]
		online := arpReachable[mac] || bound || conns > 0
		byMAC[mac] = &model.ClientTelemetry{
			MAC:        mac,
			IP:         ip,
			Hostname:   host,
			FixedIP:    !parseBool(l.Dynamic),
			Online:     online,
			Interface:  iface,
			Band:       inferBandFromIface(iface),
			UplinkNode: "router",
			Conns:      conns,
		}
	}

	for _, a := range arps {
		if parseBool(a.Disabled) || parseBool(a.Invalid) || !parseBool(a.Complete) {
			continue
		}
		mac := strings.ToUpper(strings.TrimSpace(a.MAC))
		ip := strings.TrimSpace(a.Address)
		if mac == "" || ip == "" {
			continue
		}
		if _, exists := byMAC[mac]; exists {
			continue
		}
		parsedIP := net.ParseIP(ip)
		if parsedIP == nil || !s.site.IsClientSubnetIP(parsedIP) {
			continue
		}
		iface := strings.TrimSpace(a.Iface)
		if iface == "" {
			iface = "bridge"
		}
		byMAC[mac] = &model.ClientTelemetry{
			MAC:        mac,
			IP:         ip,
			Hostname:   ip,
			FixedIP:    !parseBool(a.Dynamic),
			Online:     true,
			Interface:  iface,
			Band:       inferBandFromIface(iface),
			UplinkNode: "router",
			Conns:      connsByIP[ip],
		}
	}

	lanPorts := make(map[string]string)
	var fdb []restBridgeHost
	if err := s.client.GetJSON(ctx, "interface/bridge/host?.proplist=mac-address,on-interface,local,invalid,dynamic", &fdb); err == nil {
		for _, h := range fdb {
			if parseBool(h.Local) || parseBool(h.Invalid) {
				continue
			}
			mac := strings.ToLower(strings.TrimSpace(h.MAC))
			port := strings.ToLower(strings.TrimSpace(h.OnIface))
			if mac != "" && port != "" {
				lanPorts[mac] = port
			}
		}
	}

	out := make([]model.ClientTelemetry, 0, len(byMAC))
	for _, c := range byMAC {
		out = append(out, *c)
	}
	return clientsCache{
		clients:  out,
		lanPorts: lanPorts,
		at:       now,
	}, nil
}
