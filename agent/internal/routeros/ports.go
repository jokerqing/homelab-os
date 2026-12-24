package routeros

import (
	"context"
	"strings"
	"time"

	"homelab-agent/internal/config"
)

// PortSample holds one physical interface sample plus aggregate WAN L3 counters.
type PortSample struct {
	Name     string
	Role     string
	Label    string
	LinkUp   bool
	Speed    int
	SpeedOK  bool
	Duplex   string
	RxBytes  uint64
	RxOK     bool
	TxBytes  uint64
	TxOK     bool
	CRC      uint64
	CRCOK    bool
	SampleAt time.Time
}

// PortsSnapshot combines physical port readings with summed active WAN interface counters.
type PortsSnapshot struct {
	Ports      []PortSample
	WANRxBytes uint64
	WANTxBytes uint64
	WANOK      bool
	PerWAN     map[string][2]uint64
	SampleAt   time.Time
}

type restInterface struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Running  string `json:"running"`
	Disabled string `json:"disabled"`
	RxByte   string `json:"rx-byte"`
	TxByte   string `json:"tx-byte"`
	RxError  string `json:"rx-error"`
	TxError  string `json:"tx-error"`
	FCSError string `json:"fcs-error"`
}

type restEthMonitor struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Rate       string `json:"rate"`
	FullDuplex string `json:"full-duplex"`
}

type restEthernet struct {
	Name     string `json:"name"`
	Speed    string `json:"speed"`
	Running  string `json:"running"`
	Disabled string `json:"disabled"`
}

type ethLinkMeta struct {
	speed   int
	speedOK bool
	duplex  string
}

func (s *Service) fetchEthLinks(ctx context.Context, names []string) map[string]ethLinkMeta {
	links := make(map[string]ethLinkMeta, len(names))
	if len(names) == 0 {
		return links
	}
	var mon []restEthMonitor
	err := s.client.PostJSON(ctx, "interface/ethernet/monitor", map[string]any{
		"numbers": strings.Join(names, ","),
		"once":    true,
	}, &mon)
	if err == nil && len(mon) > 0 {
		for _, m := range mon {
			meta := ethLinkMeta{duplex: "--"}
			if strings.EqualFold(m.Status, "link-ok") {
				if spd, ok := parseLinkRateMbps(m.Rate); ok {
					meta.speed = spd
					meta.speedOK = true
				}
				if parseBool(m.FullDuplex) {
					meta.duplex = "Full"
				} else if strings.EqualFold(strings.TrimSpace(m.FullDuplex), "false") {
					meta.duplex = "Half"
				}
			}
			links[m.Name] = meta
		}
		return links
	}
	// Fallback to static ethernet speed field when monitor endpoint is unavailable.
	var eths []restEthernet
	if err := s.client.GetJSON(ctx, "interface/ethernet?.proplist=name,speed,running,disabled", &eths); err == nil {
		for _, e := range eths {
			meta := ethLinkMeta{duplex: "--"}
			if parseBool(e.Running) && !parseBool(e.Disabled) {
				if spd, ok := parseLinkRateMbps(e.Speed); ok {
					meta.speed = spd
					meta.speedOK = true
					meta.duplex = "Full"
				}
			}
			links[e.Name] = meta
		}
	}
	return links
}

func (s *Service) fetchPorts(ctx context.Context, now time.Time) (PortsSnapshot, error) {
	var ifaces []restInterface
	err := s.client.GetJSON(ctx, "interface?.proplist=name,type,running,disabled,rx-byte,tx-byte,rx-error,tx-error,fcs-error", &ifaces)
	if err != nil {
		return PortsSnapshot{}, err
	}
	byName := make(map[string]restInterface, len(ifaces))
	var ethNames []string
	for _, it := range ifaces {
		byName[it.Name] = it
		if it.Type == "ether" {
			ethNames = append(ethNames, it.Name)
		}
	}

	specs := s.site.RouterOS.Ports
	if len(specs) == 0 {
		specs = make([]config.RouterOSPortSpec, 0, len(ethNames))
		for _, n := range ethNames {
			specs = append(specs, config.RouterOSPortSpec{ID: n, Role: "LAN"})
		}
	} else {
		ethNames = ethNames[:0]
		for _, sp := range specs {
			if sp.ID != "" {
				ethNames = append(ethNames, sp.ID)
			}
		}
	}

	s.mu.RLock()
	needLinks := s.ethLinksAt.IsZero() || now.Sub(s.ethLinksAt) >= s.ethInterval()
	links := s.ethLinks
	s.mu.RUnlock()
	if needLinks {
		freshLinks := s.fetchEthLinks(ctx, ethNames)
		if len(freshLinks) > 0 {
			s.mu.Lock()
			s.ethLinks = freshLinks
			s.ethLinksAt = now
			s.mu.Unlock()
			links = freshLinks
		}
	}

	out := PortsSnapshot{
		Ports:    make([]PortSample, 0, len(specs)),
		SampleAt: now,
	}
	for _, sp := range specs {
		it, ok := byName[sp.ID]
		if !ok {
			continue
		}
		linkUp := parseBool(it.Running) && !parseBool(it.Disabled)
		rxB, rxOK := parseUint64(it.RxByte)
		txB, txOK := parseUint64(it.TxByte)
		crc, crcOK := parseUint64(it.FCSError)
		if !crcOK {
			crc, crcOK = parseUint64(it.RxError)
		}
		meta := links[sp.ID]
		duplex := meta.duplex
		if duplex == "" {
			duplex = "--"
		}
		out.Ports = append(out.Ports, PortSample{
			Name:     sp.ID,
			Role:     sp.Role,
			Label:    sp.Label,
			LinkUp:   linkUp,
			Speed:    meta.speed,
			SpeedOK:  linkUp && meta.speedOK,
			Duplex:   duplex,
			RxBytes:  rxB,
			RxOK:     rxOK,
			TxBytes:  txB,
			TxOK:     txOK,
			CRC:      crc,
			CRCOK:    crcOK,
			SampleAt: now,
		})
	}

	wanNames := s.site.RouterOS.WANInterfaces
	if len(wanNames) == 0 {
		for _, sp := range specs {
			if sp.Role == "WAN1" || sp.Role == "WAN2" {
				wanNames = append(wanNames, sp.ID)
			}
		}
	}
	for _, wn := range wanNames {
		it, ok := byName[wn]
		if !ok || !parseBool(it.Running) || parseBool(it.Disabled) {
			continue
		}
		rxB, rxOK := parseUint64(it.RxByte)
		txB, txOK := parseUint64(it.TxByte)
		if rxOK && txOK {
			if out.PerWAN == nil {
				out.PerWAN = make(map[string][2]uint64, len(wanNames))
			}
			out.PerWAN[wn] = [2]uint64{rxB, txB}
			out.WANRxBytes += rxB
			out.WANTxBytes += txB
			out.WANOK = true
		}
	}
	return out, nil
}
