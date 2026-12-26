package config

import (
	"net"
	"strings"
)

// RouterOSPortSpec describes a physical interface on a MikroTik RouterOS gateway.
type RouterOSPortSpec struct {
	ID    string `json:"id"`
	Role  string `json:"role,omitempty"`  // "WAN1" | "WAN2" | "LAN"
	Label string `json:"label,omitempty"` // Optional human-readable label (e.g. "ETH1 / CT WAN")
}

// RouterOSConfig configures remote read-only telemetry collection from a MikroTik RouterOS v7 REST API.
type RouterOSConfig struct {
	Enabled            bool               `json:"enabled,omitempty"`
	URL                string             `json:"url,omitempty"`
	Username           string             `json:"username,omitempty"`
	PasswordFile       string             `json:"passwordFile,omitempty"`
	PasswordEnv        string             `json:"passwordEnv,omitempty"`
	CAFile             string             `json:"caFile,omitempty"`
	InsecureSkipVerify bool               `json:"insecureSkipVerify,omitempty"`
	CPUModel           string             `json:"cpuModel,omitempty"`
	AuxTempLabel       string             `json:"auxTempLabel,omitempty"`
	WANInterfaces      []string           `json:"wanInterfaces,omitempty"`
	WANLabels          map[string]string  `json:"wanLabels,omitempty"`
	LANInterfaces      []string           `json:"lanInterfaces,omitempty"`
	Ports              []RouterOSPortSpec `json:"ports,omitempty"`
	ClientSubnets      []string           `json:"clientSubnets,omitempty"`
	WriteEnabled       bool               `json:"writeEnabled,omitempty"`
	InternalInterface  string             `json:"internalInterface,omitempty"`
	IoTInterface       string             `json:"iotInterface,omitempty"`
	HAHostIP           string             `json:"haHostIp,omitempty"`
	ZoneLabels         map[string]string  `json:"zoneLabels,omitempty"`
}

func (s *SiteConfig) normalizeRouterOS() {
	rc := &s.RouterOS
	rc.URL = strings.TrimRight(strings.TrimSpace(rc.URL), "/")
	rc.Username = strings.TrimSpace(rc.Username)
	rc.PasswordFile = strings.TrimSpace(rc.PasswordFile)
	rc.PasswordEnv = strings.TrimSpace(rc.PasswordEnv)
	rc.CAFile = strings.TrimSpace(rc.CAFile)
	rc.CPUModel = strings.TrimSpace(rc.CPUModel)
	rc.AuxTempLabel = strings.TrimSpace(rc.AuxTempLabel)

	cleanList := func(in []string) []string {
		if len(in) == 0 {
			return nil
		}
		out := make([]string, 0, len(in))
		for _, v := range in {
			if t := strings.TrimSpace(v); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	rc.WANInterfaces = cleanList(rc.WANInterfaces)
	if len(rc.WANLabels) > 0 {
		cleaned := make(map[string]string, len(rc.WANLabels))
		for k, v := range rc.WANLabels {
			kk, vv := strings.TrimSpace(k), strings.TrimSpace(v)
			if kk != "" && vv != "" {
				cleaned[kk] = vv
			}
		}
		rc.WANLabels = cleaned
	}
	rc.LANInterfaces = cleanList(rc.LANInterfaces)
	rc.ClientSubnets = cleanList(rc.ClientSubnets)
	rc.InternalInterface = strings.TrimSpace(rc.InternalInterface)
	if rc.InternalInterface == "" {
		rc.InternalInterface = "bridge"
	}
	rc.IoTInterface = strings.TrimSpace(rc.IoTInterface)
	rc.HAHostIP = strings.TrimSpace(rc.HAHostIP)
	if len(rc.ZoneLabels) > 0 {
		cleaned := make(map[string]string, len(rc.ZoneLabels))
		for k, v := range rc.ZoneLabels {
			kk, vv := strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
			if kk != "" && vv != "" {
				cleaned[kk] = vv
			}
		}
		rc.ZoneLabels = cleaned
	}

	for i := range rc.Ports {
		rc.Ports[i].ID = strings.TrimSpace(rc.Ports[i].ID)
		rc.Ports[i].Role = strings.ToUpper(strings.TrimSpace(rc.Ports[i].Role))
		rc.Ports[i].Label = strings.TrimSpace(rc.Ports[i].Label)
	}

	s.clientNets = nil
	for _, raw := range rc.ClientSubnets {
		if _, ipNet, err := net.ParseCIDR(raw); err == nil {
			s.clientNets = append(s.clientNets, ipNet)
		}
	}
}

// IsClientSubnetIP reports whether ip is a usable client IPv4 address in LANSubnet
// or any additional routeros.clientSubnets (such as an isolated IoT VLAN).
// It does not widen ContainsLANIP console access trust boundaries.
func (s *SiteConfig) IsClientSubnetIP(ip net.IP) bool {
	if s == nil || s.Corrupt || ip == nil {
		return false
	}
	if s.IsLANHostIP(ip) {
		return true
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	for _, netBlock := range s.clientNets {
		if !netBlock.Contains(ip4) {
			continue
		}
		netIP := netBlock.IP.To4()
		mask := netBlock.Mask
		if netIP == nil || len(mask) != 4 {
			continue
		}
		if ip4.Equal(netIP) {
			continue
		}
		bcast := make(net.IP, 4)
		for i := 0; i < 4; i++ {
			bcast[i] = netIP[i] | ^mask[i]
		}
		if ip4.Equal(bcast) {
			continue
		}
		// Skip typical .1 subnet gateway in secondary VLANs only if matched literally.
		return true
	}
	return false
}
