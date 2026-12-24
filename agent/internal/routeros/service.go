package routeros

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"homelab-agent/internal/config"
	gw "homelab-agent/internal/gateway"
	"homelab-agent/internal/model"
)

// Service wraps Client with tiered in-memory caching so HomeLab OS keeps
// RouterOS REST API overhead negligible (typically ~1% CPU on an RB5009).
type Service struct {
	site     *config.SiteConfig
	client   *Client
	uiActive func() bool

	mu         sync.RWMutex
	ethLinks   map[string]ethLinkMeta
	ethLinksAt time.Time
	sys        systemCache
	clients    clientsCache
	seenFlows  map[string]flowState
	flowsInit  bool
	wanRates   map[string][2]float64
	ctSnap     atomic.Pointer[gw.ConntrackSnapshot]
}

// NewService constructs a RouterOS telemetry service when site.RouterOS.Enabled is true.
func NewService(site *config.SiteConfig, uiActive func() bool) (*Service, error) {
	c, err := NewClient(site.RouterOS)
	if err != nil {
		return nil, err
	}
	if uiActive == nil {
		uiActive = func() bool { return true }
	}
	s := &Service{
		site:      site,
		client:    c,
		uiActive:  uiActive,
		ethLinks:  make(map[string]ethLinkMeta),
		seenFlows: make(map[string]flowState),
		wanRates:  make(map[string][2]float64),
	}
	s.ctSnap.Store(&gw.ConntrackSnapshot{PerIP: map[string]int{}})
	return s, nil
}

func (s *Service) sysInterval() time.Duration {
	if s.uiActive() {
		return 4 * time.Second
	}
	return 15 * time.Second
}

func (s *Service) clientInterval() time.Duration {
	if s.uiActive() {
		return 15 * time.Second
	}
	return 30 * time.Second
}

func (s *Service) ethInterval() time.Duration {
	if s.uiActive() {
		return 20 * time.Second
	}
	return 60 * time.Second
}

// SamplePorts fetches interface counters and summed WAN L3 bytes directly from RouterOS.
func (s *Service) SamplePorts(ctx context.Context) (PortsSnapshot, error) {
	return s.fetchPorts(ctx, time.Now())
}

// SystemSnapshot returns cached RouterOS system, address, health, SQM, and service telemetry.
func (s *Service) SystemSnapshot(ctx context.Context) (model.SystemTelemetry, model.SQMTelemetry, []model.HostServiceTelemetry) {
	now := time.Now()
	s.mu.RLock()
	cached := s.sys
	fresh := !cached.at.IsZero() && now.Sub(cached.at) < s.sysInterval()
	s.mu.RUnlock()
	if !fresh {
		if fetched, err := s.fetchSystem(ctx, now); err == nil {
			s.mu.Lock()
			s.sys = fetched
			s.mu.Unlock()
			cached = fetched
		} else {
			log.Printf("routeros: system refresh failed: %v", err)
		}
	}
	return cached.sys, cached.sqm, append([]model.HostServiceTelemetry(nil), cached.services...)
}

// WANStatus returns the latest cached WAN IPv4 address and online state.
func (s *Service) WANStatus(ctx context.Context) (string, bool) {
	sys, _, _ := s.SystemSnapshot(ctx)
	return sys.WanIP, sys.WanOnline
}

// ClientsAndLANPorts returns cached DHCP+ARP client inventory and bridge MAC->port map.
func (s *Service) ClientsAndLANPorts(ctx context.Context, connsByIP map[string]int) ([]model.ClientTelemetry, map[string]string) {
	now := time.Now()
	s.mu.RLock()
	cached := s.clients
	fresh := !cached.at.IsZero() && now.Sub(cached.at) < s.clientInterval()
	s.mu.RUnlock()
	if !fresh {
		if fetched, err := s.fetchClients(ctx, connsByIP, now); err == nil {
			s.mu.Lock()
			s.clients = fetched
			s.mu.Unlock()
			cached = fetched
		} else {
			log.Printf("routeros: clients refresh failed: %v", err)
		}
	}
	outClients := make([]model.ClientTelemetry, len(cached.clients))
	copy(outClients, cached.clients)
	for i := range outClients {
		if connsByIP != nil {
			outClients[i].Conns = connsByIP[outClients[i].IP]
		}
	}
	portsCopy := make(map[string]string, len(cached.lanPorts))
	for k, v := range cached.lanPorts {
		portsCopy[k] = v
	}
	return outClients, portsCopy
}

// PollFlows fetches RouterOS connection tracking entries, updates ConntrackSnapshot, and returns byte deltas.
func (s *Service) PollFlows(ctx context.Context, ipToMac map[string]string, now time.Time) []gw.DirectFlowEntry {
	entries, snap, err := s.fetchFlows(ctx, ipToMac, now)
	if err != nil {
		log.Printf("routeros: conntrack poll failed: %v", err)
		return nil
	}
	s.ctSnap.Store(&snap)
	return entries
}

// LatestConntrackSnapshot returns the most recent RouterOS conntrack count snapshot.
func (s *Service) LatestConntrackSnapshot() *gw.ConntrackSnapshot {
	if snap := s.ctSnap.Load(); snap != nil {
		return snap
	}
	return &gw.ConntrackSnapshot{PerIP: map[string]int{}}
}

// LANPorts returns the cached bridge FDB lowercase MAC -> port name map.
func (s *Service) LANPorts() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.clients.lanPorts) == 0 {
		return nil
	}
	out := make(map[string]string, len(s.clients.lanPorts))
	for k, v := range s.clients.lanPorts {
		out[k] = v
	}
	return out
}

// RecordWANRates stores the latest per-WAN instantaneous Mbps rates ([0]=rx, [1]=tx).
func (s *Service) RecordWANRates(rates map[string][2]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wanRates == nil {
		s.wanRates = make(map[string][2]float64, len(rates))
	}
	clear(s.wanRates)
	for k, v := range rates {
		s.wanRates[k] = v
	}
}

// WANRates returns a copy of the latest per-WAN instantaneous Mbps rates.
func (s *Service) WANRates() map[string][2]float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.wanRates) == 0 {
		return nil
	}
	out := make(map[string][2]float64, len(s.wanRates))
	for k, v := range s.wanRates {
		out[k] = v
	}
	return out
}
