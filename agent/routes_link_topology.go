package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"homelab-agent/internal/config"
	"homelab-agent/internal/httpx"
)

type linkTopologyRoutes struct{ a *Agent }

func (h linkTopologyRoutes) register(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/link-topology", h.handleSnapshot)
	mux.HandleFunc("/api/v1/link-topology/probe", h.handleProbe)
	if h.a != nil && h.a.sub.traffic != nil {
		go func() {
			defer recoverTask("link_topology_warmup")
			time.Sleep(800 * time.Millisecond)
			nodes := h.a.siteConfig().LinkTopology.Nodes
			if len(nodes) == 0 {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			_ = h.cachedNodeProbes(ctx, nodes, false)
		}()
	}
}

type linkNodeProbeResult struct {
	Online      bool
	RttMs       float64
	Wan1RttMs   float64
	Wan2RttMs   float64
	LossPct     float64
	PoolSummary string
	CheckedAt   int64
}

type linkNodeDTO struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Code         string   `json:"code,omitempty"`
	CityID       string   `json:"cityId"`
	CityName     string   `json:"cityName"`
	CountryCode  string   `json:"countryCode,omitempty"`
	Region       string   `json:"region,omitempty"`
	Lat          float64  `json:"lat"`
	Lon          float64  `json:"lon"`
	Tier         string   `json:"tier,omitempty"`
	Role         string   `json:"role,omitempty"`
	Carrier      string   `json:"carrier,omitempty"`
	Endpoint     string   `json:"endpoint,omitempty"`
	Protocols    []string `json:"protocols,omitempty"`
	ProxyNodes   []string `json:"proxyNodes,omitempty"`
	DirectProbe  bool     `json:"directProbe"`
	Online       bool     `json:"online"`
	RttMs        float64  `json:"rttMs,omitempty"`
	Wan1RttMs    float64  `json:"wan1RttMs,omitempty"`
	Wan2RttMs    float64  `json:"wan2RttMs,omitempty"`
	LossPct      float64  `json:"lossPct,omitempty"`
	E2EBestMs    float64  `json:"e2eBestMs,omitempty"`
	ActiveGroups []string `json:"activeGroups,omitempty"`
	PoolSummary  string   `json:"poolSummary,omitempty"`
	CheckedAt    int64    `json:"checkedAt,omitempty"`
}

type linkEdgeDTO struct {
	ID           string   `json:"id"`
	From         string   `json:"from"`
	To           string   `json:"to"`
	Kind         string   `json:"kind"`
	Corridor     string   `json:"corridor,omitempty"`
	Label        string   `json:"label,omitempty"`
	Protocol     string   `json:"protocol,omitempty"`
	WAN          string   `json:"wan,omitempty"`
	MTU          int      `json:"mtu,omitempty"`
	ProxyNode    string   `json:"proxyNode,omitempty"`
	RttMs        float64  `json:"rttMs,omitempty"`
	SegmentMs    float64  `json:"segmentMs,omitempty"`
	E2EMs        float64  `json:"e2eMs,omitempty"`
	Active       bool     `json:"active"`
	ActiveGroups []string `json:"activeGroups,omitempty"`
}

type linkPathDTO struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Region       string   `json:"region,omitempty"`
	RegionLabel  string   `json:"regionLabel,omitempty"`
	Kind         string   `json:"kind"`
	WAN          string   `json:"wan,omitempty"`
	WANLabel     string   `json:"wanLabel,omitempty"`
	ProxyNode    string   `json:"proxyNode,omitempty"`
	PolicyGroup  string   `json:"policyGroup,omitempty"`
	Hops         []string `json:"hops"`
	EdgeIDs      []string `json:"edgeIds,omitempty"`
	Note         string   `json:"note,omitempty"`
	UnderlayMs   float64  `json:"underlayMs,omitempty"`
	E2EMs        float64  `json:"e2eMs,omitempty"`
	Active       bool     `json:"active"`
	ActiveGroups []string `json:"activeGroups,omitempty"`
	Status       string   `json:"status"`
}

type linkWANSummary struct {
	ID     string `json:"id"`
	Iface  string `json:"iface"`
	Label  string `json:"label"`
	Online bool   `json:"online"`
	IPv4   string `json:"ipv4,omitempty"`
}

type linkTopoSnapshot struct {
	OK        bool             `json:"ok"`
	Title     string           `json:"title,omitempty"`
	SampledAt int64            `json:"sampledAt"`
	Nodes     []linkNodeDTO    `json:"nodes"`
	Links     []linkEdgeDTO    `json:"links"`
	Paths     []linkPathDTO    `json:"paths"`
	WANLinks  []linkWANSummary `json:"wanLinks,omitempty"`
}

type linkTopoCacheEntry struct {
	at         time.Time
	refreshing bool
	results    map[string]linkNodeProbeResult
}

var (
	linkTopoCacheMu sync.Mutex
	linkTopoCaches  = make(map[*Agent]linkTopoCacheEntry)
)

const linkTopoCacheTTL = 25 * time.Second

func (h linkTopologyRoutes) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, httpx.CodeMethodNotAllowed, "method not allowed")
		return
	}
	site := h.a.siteConfig()
	force := r.URL.Query().Get("refresh") == "1"
	probes := h.cachedNodeProbes(r.Context(), site.LinkTopology.Nodes, force)
	snap := buildLinkTopoSnapshot(h.a, site, probes)
	writeJSON(w, snap)
}

func (h linkTopologyRoutes) cachedNodeProbes(ctx context.Context, nodes []config.LinkTopoNode, force bool) map[string]linkNodeProbeResult {
	linkTopoCacheMu.Lock()
	entry, ok := linkTopoCaches[h.a]
	if !force && ok && len(entry.results) == len(nodes) {
		stale := time.Since(entry.at) >= linkTopoCacheTTL
		startRefresh := stale && !entry.refreshing
		if startRefresh {
			entry.refreshing = true
			linkTopoCaches[h.a] = entry
		}
		cached := entry.results
		linkTopoCacheMu.Unlock()
		if startRefresh {
			nodesCopy := append([]config.LinkTopoNode(nil), nodes...)
			go func() {
				defer recoverTask("link_topology_bg_refresh")
				bgCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				results := probeLinkNodes(bgCtx, nodesCopy)
				linkTopoCacheMu.Lock()
				linkTopoCaches[h.a] = linkTopoCacheEntry{at: time.Now(), results: results}
				linkTopoCacheMu.Unlock()
			}()
		}
		return cached
	}
	linkTopoCacheMu.Unlock()
	results := probeLinkNodes(ctx, nodes)
	linkTopoCacheMu.Lock()
	linkTopoCaches[h.a] = linkTopoCacheEntry{at: time.Now(), results: results}
	linkTopoCacheMu.Unlock()
	return results
}

func probeLinkNodes(parent context.Context, nodes []config.LinkTopoNode) map[string]linkNodeProbeResult {
	out := make(map[string]linkNodeProbeResult, len(nodes))
	if len(nodes) == 0 {
		return out
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, n := range nodes {
		node := n
		wg.Add(1)
		go func() {
			defer recoverTask("link_topology_probe")
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-parent.Done():
				return
			}
			res := probeSingleLinkNode(parent, node)
			mu.Lock()
			out[node.ID] = res
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

func probeSingleLinkNode(parent context.Context, node config.LinkTopoNode) linkNodeProbeResult {
	res := linkNodeProbeResult{CheckedAt: time.Now().UnixMilli()}
	spec := node.Probe
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		altRecv bool
		altAvg  float64
		altLoss float64
	)
	if spec.IP != "" {
		wg.Add(1)
		go func() {
			defer recoverTask("link_topology_subprobe")
			defer wg.Done()
			if spec.TCPPort > 0 {
				rtt, ok := probeTCPConnect(parent, net.JoinHostPort(spec.IP, strconv.Itoa(spec.TCPPort)), 1600*time.Millisecond)
				mu.Lock()
				res.Online = ok
				if ok {
					res.RttMs = rtt
				} else {
					res.LossPct = 100
				}
				mu.Unlock()
				return
			}
			p := runPingProbe(parent, spec.IP, 2, 1, spec.DSCP)
			mu.Lock()
			res.Online = p.Received > 0
			res.RttMs = p.AvgMs
			res.LossPct = p.LossPct
			if spec.DSCP == 2 && p.Received > 0 {
				res.Wan1RttMs = p.AvgMs
			} else if spec.DSCP == 3 && p.Received > 0 {
				res.Wan2RttMs = p.AvgMs
			}
			mu.Unlock()
		}()
	}
	if spec.AltIP != "" {
		wg.Add(1)
		go func() {
			defer recoverTask("link_topology_subprobe")
			defer wg.Done()
			pAlt := runPingProbe(parent, spec.AltIP, 2, 1, spec.AltDSCP)
			if pAlt.Received > 0 {
				mu.Lock()
				altRecv = true
				altAvg = pAlt.AvgMs
				altLoss = pAlt.LossPct
				if spec.AltDSCP == 2 {
					res.Wan1RttMs = pAlt.AvgMs
				} else if spec.AltDSCP == 3 {
					res.Wan2RttMs = pAlt.AvgMs
				}
				mu.Unlock()
			}
		}()
	}
	if spec.HAProxyCSVURL != "" {
		wg.Add(1)
		go func() {
			defer recoverTask("link_topology_subprobe")
			defer wg.Done()
			if summary := fetchHAProxyPoolSummary(parent, spec.HAProxyCSVURL); summary != "" {
				mu.Lock()
				res.PoolSummary = summary
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if altRecv && !res.Online {
		res.Online = true
		res.RttMs = altAvg
		res.LossPct = altLoss
	}
	return res
}

func probeTCPConnect(parent context.Context, addr string, timeout time.Duration) (float64, bool) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	t0 := time.Now()
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return 0, false
	}
	_ = conn.Close()
	return round1(float64(time.Since(t0).Microseconds()) / 1000.0), true
}

func fetchHAProxyPoolSummary(parent context.Context, rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(parent, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ""
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return ""
	}
	return parseHAProxyCSVSummary(string(body))
}

func parseHAProxyCSVSummary(raw string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "# ")
	records, err := csv.NewReader(strings.NewReader(trimmed)).ReadAll()
	if err != nil || len(records) < 2 {
		return ""
	}
	header := records[0]
	pxIdx, svIdx, stIdx := -1, -1, -1
	for i, col := range header {
		switch strings.TrimSpace(col) {
		case "pxname":
			pxIdx = i
		case "svname":
			svIdx = i
		case "status":
			stIdx = i
		}
	}
	if pxIdx < 0 || svIdx < 0 || stIdx < 0 {
		return ""
	}
	total, up := 0, 0
	for _, row := range records[1:] {
		if len(row) <= max(pxIdx, max(svIdx, stIdx)) {
			continue
		}
		sv := row[svIdx]
		if sv == "FRONTEND" || sv == "BACKEND" {
			continue
		}
		if strings.Contains(strings.ToLower(row[pxIdx]), "stats") {
			continue
		}
		total++
		if strings.HasPrefix(strings.ToUpper(row[stIdx]), "UP") {
			up++
		}
	}
	if total == 0 {
		return ""
	}
	return fmt.Sprintf("%d/%d UP", up, total)
}

type proxyLiveInfo struct {
	delayMs float64
	alive   bool
}

func extractProxyLiveState(a *Agent) (map[string]proxyLiveInfo, map[string][]string, []linkWANSummary) {
	info := make(map[string]proxyLiveInfo)
	nodeGroups := make(map[string][]string)
	var wans []linkWANSummary
	if a == nil {
		return info, nodeGroups, wans
	}
	payload := a.cache.cachedTelem.Load()
	if a.sub.traffic != nil && (payload == nil || payload.history == nil || time.Since(time.UnixMilli(payload.history.Timestamp)) > 15*time.Second) {
		payload = a.ensureTelemetryCached()
	}
	if payload == nil || payload.history == nil {
		return info, nodeGroups, wans
	}
	snap := payload.history
	for _, w := range snap.System.WANLinks {
		wans = append(wans, linkWANSummary{
			ID: w.ID, Iface: w.Iface, Label: w.Label, Online: w.Online, IPv4: w.IPv4,
		})
	}
	selections := snap.Mihomo.Selections
	for name, raw := range snap.Mihomo.Proxies {
		var m struct {
			Alive   bool    `json:"alive"`
			Delay   float64 `json:"delay"`
			History []struct {
				Delay float64 `json:"delay"`
			} `json:"history"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		var delay float64
		if len(m.History) > 0 && m.History[len(m.History)-1].Delay > 0 {
			delay = m.History[len(m.History)-1].Delay
		} else if m.Delay > 0 {
			delay = m.Delay
		}
		info[name] = proxyLiveInfo{delayMs: round1(delay), alive: m.Alive || delay > 0}
	}
	for grp, sel := range selections {
		if grp == "" || grp == "GLOBAL" || grp == "speedtest" || strings.HasPrefix(grp, "probe_") || strings.HasPrefix(grp, "sub_") {
			continue
		}
		leaf := resolveSelectionLeaf(sel, selections)
		if leaf != "" && leaf != "DIRECT" && leaf != "REJECT" && leaf != "PASS-RULE" {
			nodeGroups[leaf] = appendUniqueString(nodeGroups[leaf], grp)
		}
	}
	for k := range nodeGroups {
		sort.Strings(nodeGroups[k])
	}
	return info, nodeGroups, wans
}

func resolveSelectionLeaf(cur string, selections map[string]string) string {
	seen := make(map[string]bool)
	for i := 0; i < 8; i++ {
		if cur == "" || seen[cur] {
			return cur
		}
		seen[cur] = true
		next, ok := selections[cur]
		if !ok || next == "" || next == cur {
			return cur
		}
		cur = next
	}
	return cur
}

func appendUniqueString(list []string, v string) []string {
	for _, existing := range list {
		if existing == v {
			return list
		}
	}
	return append(list, v)
}

func buildLinkTopoSnapshot(a *Agent, site *config.SiteConfig, probes map[string]linkNodeProbeResult) linkTopoSnapshot {
	proxyInfo, nodeGroups, wans := extractProxyLiveState(a)
	cfg := site.LinkTopology
	nodeByID := make(map[string]linkNodeDTO, len(cfg.Nodes))
	nodes := make([]linkNodeDTO, 0, len(cfg.Nodes))

	for _, n := range cfg.Nodes {
		pr := probes[n.ID]
		dto := linkNodeDTO{
			ID: n.ID, Name: n.Name, Code: n.Code, CityID: n.CityID, CityName: n.CityName,
			CountryCode: n.CountryCode, Region: n.Region, Lat: n.Lat, Lon: n.Lon,
			Tier: n.Tier, Role: n.Role, Carrier: n.Carrier, Endpoint: n.Endpoint,
			Protocols: n.Protocols, ProxyNodes: n.ProxyNodes,
			DirectProbe: n.Probe.IP != "",
			Online:      pr.Online, RttMs: pr.RttMs, Wan1RttMs: pr.Wan1RttMs, Wan2RttMs: pr.Wan2RttMs,
			LossPct: pr.LossPct, PoolSummary: pr.PoolSummary, CheckedAt: pr.CheckedAt,
		}
		var bestE2E float64
		for _, pn := range n.ProxyNodes {
			if pi, ok := proxyInfo[pn]; ok && pi.delayMs > 0 && (bestE2E == 0 || pi.delayMs < bestE2E) {
				bestE2E = pi.delayMs
			}
			for _, g := range nodeGroups[pn] {
				dto.ActiveGroups = appendUniqueString(dto.ActiveGroups, g)
			}
		}
		dto.E2EBestMs = bestE2E
		if !dto.Online && (bestE2E > 0 || (n.Probe.IP == "" && len(dto.ActiveGroups) > 0)) {
			// Relay/landing node without direct ICMP (IPv6-only or ICMP-filtered VPS) follows its proxy E2E health.
			dto.Online = true
			dto.LossPct = 0
		}
		nodeByID[dto.ID] = dto
		nodes = append(nodes, dto)
	}

	links := make([]linkEdgeDTO, 0, len(cfg.Links))
	for _, e := range cfg.Links {
		fromNode := nodeByID[e.From]
		toNode := nodeByID[e.To]
		dto := linkEdgeDTO{
			ID: e.ID, From: e.From, To: e.To, Kind: e.Kind, Corridor: e.Corridor,
			Label: e.Label, Protocol: e.Protocol, WAN: e.WAN, MTU: e.MTU, ProxyNode: e.ProxyNode,
			RttMs: edgeEffectiveRTT(e.WAN, toNode),
		}
		fromRTT := edgeEffectiveRTT(e.WAN, fromNode)
		if dto.RttMs > 0 && fromRTT > 0 && dto.RttMs >= fromRTT {
			dto.SegmentMs = round1(dto.RttMs - fromRTT)
		} else if dto.RttMs > 0 {
			dto.SegmentMs = dto.RttMs
		}
		if e.ProxyNode != "" {
			if pi, ok := proxyInfo[e.ProxyNode]; ok {
				dto.E2EMs = pi.delayMs
			}
			dto.ActiveGroups = append([]string(nil), nodeGroups[e.ProxyNode]...)
			dto.Active = len(dto.ActiveGroups) > 0
		} else if e.Corridor == "local" {
			dto.Active = fromNode.Online && toNode.Online
		}
		links = append(links, dto)
	}

	paths := buildLinkPathDTOs(cfg.Paths, nodeByID, proxyInfo, nodeGroups)
	return linkTopoSnapshot{
		OK: true, Title: cfg.Title, SampledAt: time.Now().UnixMilli(),
		Nodes: nodes, Links: links, Paths: paths, WANLinks: wans,
	}
}

func edgeEffectiveRTT(wan string, node linkNodeDTO) float64 {
	if strings.EqualFold(wan, "WAN1") && node.Wan1RttMs > 0 {
		return node.Wan1RttMs
	}
	if strings.EqualFold(wan, "WAN2") && node.Wan2RttMs > 0 {
		return node.Wan2RttMs
	}
	return node.RttMs
}

func buildLinkPathDTOs(
	cfgPaths []config.LinkTopoPath,
	nodeByID map[string]linkNodeDTO,
	proxyInfo map[string]proxyLiveInfo,
	nodeGroups map[string][]string,
) []linkPathDTO {
	paths := make([]linkPathDTO, 0, len(cfgPaths))
	for _, p := range cfgPaths {
		dto := linkPathDTO{
			ID: p.ID, Name: p.Name, Region: p.Region, RegionLabel: p.RegionLabel,
			Kind: p.Kind, WAN: p.WAN, WANLabel: p.WANLabel, ProxyNode: p.ProxyNode,
			PolicyGroup: p.PolicyGroup, Hops: p.Hops, EdgeIDs: p.EdgeIDs, Note: p.Note,
			Status: "unknown",
		}
		if len(p.Hops) > 0 {
			lastNode := nodeByID[p.Hops[len(p.Hops)-1]]
			dto.UnderlayMs = edgeEffectiveRTT(p.WAN, lastNode)
			if lastNode.Online {
				dto.Status = "healthy"
			} else if lastNode.ID != "" {
				dto.Status = "degraded"
			}
		}
		if p.ProxyNode != "" {
			if pi, ok := proxyInfo[p.ProxyNode]; ok {
				dto.E2EMs = pi.delayMs
				if pi.delayMs > 0 {
					dto.Status = "healthy"
				} else if !pi.alive {
					dto.Status = "down"
				}
			}
			dto.ActiveGroups = append([]string(nil), nodeGroups[p.ProxyNode]...)
			dto.Active = len(dto.ActiveGroups) > 0
		}
		paths = append(paths, dto)
	}
	return paths
}

