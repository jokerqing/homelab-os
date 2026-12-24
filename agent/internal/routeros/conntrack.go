package routeros

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	gw "homelab-agent/internal/gateway"
)

const flowGraceTTL = 25 * time.Second

type restConnection struct {
	Protocol   string `json:"protocol"`
	SrcAddress string `json:"src-address"`
	SrcPort    string `json:"src-port"`
	DstAddress string `json:"dst-address"`
	DstPort    string `json:"dst-port"`
	OrigBytes  string `json:"orig-bytes"`
	ReplBytes  string `json:"repl-bytes"`
}

type flowState struct {
	down      uint64
	up        uint64
	firstSeen time.Time
	lastSeen  time.Time
}

func (s *Service) fetchFlows(ctx context.Context, ipToMac map[string]string, now time.Time) ([]gw.DirectFlowEntry, gw.ConntrackSnapshot, error) {
	var rows []restConnection
	err := s.client.GetJSON(ctx, "ip/firewall/connection?.proplist=protocol,src-address,src-port,dst-address,dst-port,orig-bytes,repl-bytes", &rows)
	if err != nil {
		return nil, gw.ConntrackSnapshot{}, err
	}

	perIP := make(map[string]int, 32)
	seenKeys := make(map[string]struct{}, len(rows))
	entries := make([]gw.DirectFlowEntry, 0, len(rows))

	s.mu.Lock()
	if s.seenFlows == nil {
		s.seenFlows = make(map[string]flowState, 256)
	}
	baseline := !s.flowsInit
	s.flowsInit = true

	for _, row := range rows {
		srcIP, srcPort := splitAddrPort(row.SrcAddress, row.SrcPort)
		dstIP, dstPort := splitAddrPort(row.DstAddress, row.DstPort)
		srcParsed := net.ParseIP(srcIP)
		if srcParsed == nil {
			continue
		}
		if s.site.IsClientSubnetIP(srcParsed) {
			perIP[srcIP]++
		} else {
			continue
		}
		dstAddr, err := netip.ParseAddr(dstIP)
		if err != nil || !dstAddr.IsValid() {
			continue
		}
		dstAddr = dstAddr.Unmap()
		if dstAddr.IsLoopback() || dstAddr.IsPrivate() || dstAddr.IsMulticast() || dstAddr.IsLinkLocalUnicast() || dstAddr.IsUnspecified() {
			continue
		}

		proto := strings.ToUpper(strings.TrimSpace(row.Protocol))
		if proto == "" {
			proto = "TCP"
		}
		key := fmt.Sprintf("ros:%s:%s:%d->%s:%d", proto, srcIP, srcPort, dstIP, dstPort)
		seenKeys[key] = struct{}{}

		origB, _ := parseUint64(row.OrigBytes)
		replB, _ := parseUint64(row.ReplBytes)

		prev, existed := s.seenFlows[key]
		firstSeen := now
		var dDown, dUp uint64
		if existed {
			firstSeen = prev.firstSeen
			if replB >= prev.down {
				dDown = replB - prev.down
			}
			if origB >= prev.up {
				dUp = origB - prev.up
			}
		} else if !baseline {
			dDown = replB
			dUp = origB
		}
		s.seenFlows[key] = flowState{
			down:      replB,
			up:        origB,
			firstSeen: firstSeen,
			lastSeen:  now,
		}

		mac := strings.ToUpper(strings.TrimSpace(ipToMac[srcIP]))
		isActive := dDown > 0 || dUp > 0 || !existed
		if baseline || (!isActive && replB+origB == 0) {
			continue
		}
		entries = append(entries, gw.DirectFlowEntry{
			Key:             key,
			ClientMAC:       mac,
			SourceIP:        srcIP,
			DestinationIP:   dstIP,
			DestinationPort: int(dstPort),
			Host:            dstIP,
			Network:         proto,
			FirstSeen:       firstSeen,
			TotalDown:       replB,
			TotalUp:         origB,
			DeltaDown:       dDown,
			DeltaUp:         dUp,
			IsNew:           !existed,
			IsActive:        dDown > 0 || dUp > 0,
		})
	}

	for k, st := range s.seenFlows {
		if _, ok := seenKeys[k]; !ok && now.Sub(st.lastSeen) > flowGraceTTL {
			delete(s.seenFlows, k)
		}
	}
	s.mu.Unlock()

	snap := gw.ConntrackSnapshot{
		SampledAt: now,
		Total:     len(rows),
		PerIP:     perIP,
	}
	return entries, snap, nil
}
