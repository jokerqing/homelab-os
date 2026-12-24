package main

import (
	"context"
	"math"
	"net"
	"net/http"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"homelab-agent/internal/config"
	"homelab-agent/internal/httpx"
	"homelab-agent/internal/sysx"
)

var (
	lgProbeSem   = make(chan struct{}, 2)
	lgHostnameRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)+$`)
	lgPingTimeRe = regexp.MustCompile(`time[=<]\s*([0-9]+(?:\.[0-9]+)?)\s*ms`)
	lgPingLossRe = regexp.MustCompile(`(\d+)\s+packets transmitted,\s+(\d+)\s+(?:packets\s+)?received`)
	lgHopRTTRe   = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*ms`)
)

// ==================== LOOKING GLASS PROBE ====================

type lgProbeRequest struct {
	Action    string `json:"action"`
	NodeID    string `json:"nodeId,omitempty"`
	PathID    string `json:"pathId,omitempty"`
	Target    string `json:"target,omitempty"`
	Egress    string `json:"egress,omitempty"`
	ProxyNode string `json:"proxyNode,omitempty"`
}

type lgPingResult struct {
	Sent     int       `json:"sent"`
	Received int       `json:"received"`
	LossPct  float64   `json:"lossPct"`
	MinMs    float64   `json:"minMs"`
	AvgMs    float64   `json:"avgMs"`
	MaxMs    float64   `json:"maxMs"`
	JitterMs float64   `json:"jitterMs"`
	Samples  []float64 `json:"samples"`
	Raw      string    `json:"raw"`
}

type lgTraceHop struct {
	Hop     int       `json:"hop"`
	IP      string    `json:"ip"`
	Label   string    `json:"label,omitempty"`
	ASNHint string    `json:"asnHint,omitempty"`
	LossPct float64   `json:"lossPct"`
	AvgMs   float64   `json:"avgMs"`
	Samples []float64 `json:"samples"`
}

type lgPathHopResult struct {
	NodeID     string  `json:"nodeId"`
	Name       string  `json:"name"`
	Code       string  `json:"code,omitempty"`
	CityName   string  `json:"cityName"`
	Role       string  `json:"role,omitempty"`
	Online     bool    `json:"online"`
	RttMs      float64 `json:"rttMs,omitempty"`
	SegmentMs  float64 `json:"segmentMs,omitempty"`
	LossPct    float64 `json:"lossPct,omitempty"`
	Detail     string  `json:"detail,omitempty"`
	Bottleneck bool    `json:"bottleneck,omitempty"`
}

func (h linkTopologyRoutes) handleProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, httpx.CodeMethodNotAllowed, "method not allowed")
		return
	}
	var req lgProbeRequest
	if err := decodeJSONBody(w, r, &req, 4096); err != nil {
		writeDecodeJSONError(w, err, "bad json")
		return
	}
	select {
	case lgProbeSem <- struct{}{}:
		defer func() { <-lgProbeSem }()
	default:
		writeAPIError(w, http.StatusTooManyRequests, httpx.CodeBusy, "probe busy")
		return
	}
	site := h.a.siteConfig()
	action := strings.TrimSpace(req.Action)
	switch action {
	case "path_check":
		h.runPathCheck(w, r, site, req)
	case "ping":
		h.runPingAction(w, r, site, req)
	case "traceroute":
		h.runTracerouteAction(w, r, site, req)
	case "proxy_delay":
		h.runProxyDelayAction(w, r, site, req)
	default:
		writeAPIError(w, http.StatusBadRequest, httpx.CodeBadRequest, "invalid probe action")
	}
}

func resolveLGTarget(site *config.SiteConfig, req lgProbeRequest) (targetIP, label string, defaultDSCP int, ok bool) {
	if id := strings.TrimSpace(req.NodeID); id != "" {
		for _, n := range site.LinkTopology.Nodes {
			if n.ID == id && n.Probe.IP != "" {
				return n.Probe.IP, n.Name, n.Probe.DSCP, true
			}
		}
		return "", "", 0, false
	}
	raw := strings.TrimSpace(req.Target)
	if !validateLGTarget(raw) {
		return "", "", 0, false
	}
	return raw, raw, 0, true
}

func validateLGTarget(raw string) bool {
	if raw == "" || len(raw) > 253 || strings.HasPrefix(raw, "-") {
		return false
	}
	if strings.ContainsAny(raw, " \t\r\n;/&|`$<>()\\\"'") {
		return false
	}
	if ip := net.ParseIP(raw); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
			return false
		}
		return true
	}
	return lgHostnameRe.MatchString(raw)
}

func resolveLGDSCP(site *config.SiteConfig, egress string, fallback int) int {
	eg := strings.TrimSpace(egress)
	if eg == "" || strings.EqualFold(eg, "auto") {
		return fallback
	}
	return site.SpeedTest.ResolveWANEgress(eg).DirectDSCP
}

func (h linkTopologyRoutes) runPathCheck(w http.ResponseWriter, r *http.Request, site *config.SiteConfig, req lgProbeRequest) {
	pathID := strings.TrimSpace(req.PathID)
	var picked *config.LinkTopoPath
	for i := range site.LinkTopology.Paths {
		if site.LinkTopology.Paths[i].ID == pathID {
			picked = &site.LinkTopology.Paths[i]
			break
		}
	}
	if picked == nil {
		writeAPIError(w, http.StatusBadRequest, httpx.CodeBadRequest, "unknown path")
		return
	}
	t0 := time.Now()
	nodeCfgByID := make(map[string]config.LinkTopoNode, len(site.LinkTopology.Nodes))
	for _, n := range site.LinkTopology.Nodes {
		nodeCfgByID[n.ID] = n
	}
	hopNodes := make([]config.LinkTopoNode, 0, len(picked.Hops))
	for _, hid := range picked.Hops {
		if cfg, ok := nodeCfgByID[hid]; ok {
			if picked.WAN != "" {
				cfg.Probe.DSCP = resolveLGDSCP(site, picked.WAN, cfg.Probe.DSCP)
			}
			hopNodes = append(hopNodes, cfg)
		}
	}
	probes := probeLinkNodes(r.Context(), hopNodes)
	var e2eMs float64
	if picked.ProxyNode != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		d := h.a.measureMihomoNodeDelay(ctx, picked.ProxyNode)
		cancel()
		e2eMs = float64(d)
	}
	hops, verdict, bottleneck := evaluatePathHops(hopNodes, probes, e2eMs)
	writeJSON(w, map[string]any{
		"ok":         true,
		"action":     "path_check",
		"pathId":     picked.ID,
		"pathName":   picked.Name,
		"wan":        picked.WAN,
		"wanLabel":   picked.WANLabel,
		"proxyNode":  picked.ProxyNode,
		"verdict":    verdict,
		"bottleneck": bottleneck,
		"e2eMs":      e2eMs,
		"hops":       hops,
		"elapsedMs":  round1(float64(time.Since(t0).Microseconds()) / 1000.0),
	})
}

func evaluatePathHops(hopNodes []config.LinkTopoNode, probes map[string]linkNodeProbeResult, e2eMs float64) ([]lgPathHopResult, string, string) {
	hops := make([]lgPathHopResult, 0, len(hopNodes))
	var prevRTT float64
	maxSeg := -1.0
	maxSegIdx := -1
	downName := ""
	lossyName := ""
	for i, n := range hopNodes {
		pr := probes[n.ID]
		row := lgPathHopResult{
			NodeID: n.ID, Name: n.Name, Code: n.Code, CityName: n.CityName, Role: n.Role,
			Online: pr.Online, RttMs: pr.RttMs, LossPct: pr.LossPct, Detail: pr.PoolSummary,
		}
		if n.Probe.IP == "" {
			row.Online = e2eMs > 0
			row.Detail = "e2e"
		} else if !row.Online && e2eMs > 0 && (i == len(hopNodes)-1 || len(n.ProxyNodes) > 0) {
			row.Online = true
			row.LossPct = 0
			row.Detail = "icmp-filtered / e2e ok"
		}
		if row.Online && row.LossPct >= 25 && lossyName == "" {
			lossyName = n.Name
		}
		if row.Online && row.RttMs > 0 {
			if prevRTT > 0 && row.RttMs >= prevRTT {
				row.SegmentMs = round1(row.RttMs - prevRTT)
			} else {
				row.SegmentMs = row.RttMs
			}
			prevRTT = row.RttMs
			if row.SegmentMs > maxSeg {
				maxSeg = row.SegmentMs
				maxSegIdx = i
			}
		} else if !row.Online && downName == "" {
			downName = n.Name
		}
		hops = append(hops, row)
	}
	verdict := "healthy"
	bottleneck := ""
	if downName != "" {
		verdict = "down"
		bottleneck = downName
	} else if lossyName != "" {
		verdict = "degraded"
		bottleneck = lossyName
	} else if maxSegIdx >= 0 && maxSeg > 240 {
		verdict = "degraded"
		bottleneck = hops[maxSegIdx].Name
		hops[maxSegIdx].Bottleneck = true
	} else if maxSegIdx >= 0 {
		hops[maxSegIdx].Bottleneck = false
	}
	return hops, verdict, bottleneck
}

func (h linkTopologyRoutes) runPingAction(w http.ResponseWriter, r *http.Request, site *config.SiteConfig, req lgProbeRequest) {
	target, label, defDSCP, ok := resolveLGTarget(site, req)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, httpx.CodeBadRequest, "invalid probe target")
		return
	}
	dscp := resolveLGDSCP(site, req.Egress, defDSCP)
	t0 := time.Now()
	res := runPingProbe(r.Context(), target, 4, 2, dscp)
	writeJSON(w, map[string]any{
		"ok":        res.Received > 0,
		"action":    "ping",
		"label":     label,
		"egress":    req.Egress,
		"dscp":      dscp,
		"ping":      res,
		"elapsedMs": round1(float64(time.Since(t0).Microseconds()) / 1000.0),
	})
}

func (h linkTopologyRoutes) runTracerouteAction(w http.ResponseWriter, r *http.Request, site *config.SiteConfig, req lgProbeRequest) {
	target, label, defDSCP, ok := resolveLGTarget(site, req)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, httpx.CodeBadRequest, "invalid probe target")
		return
	}
	dscp := resolveLGDSCP(site, req.Egress, defDSCP)
	t0 := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	args := []string{"-I", "-n", "-w", "1", "-q", "2", "-m", "20"}
	if runtime.GOOS == "linux" && dscp > 0 {
		args = append(args, "-t", strconv.Itoa((dscp&0x3f)<<2))
	}
	args = append(args, target)
	out, err := sysx.Command(ctx, "traceroute", args...).CombinedOutput()
	raw := strings.TrimSpace(string(out))
	if err != nil && (strings.Contains(strings.ToLower(raw), "operation not permitted") || strings.Contains(strings.ToLower(raw), "privileges")) {
		udpArgs := []string{"-n", "-w", "1", "-q", "2", "-m", "20"}
		if runtime.GOOS == "linux" && dscp > 0 {
			udpArgs = append(udpArgs, "-t", strconv.Itoa((dscp&0x3f)<<2))
		}
		udpArgs = append(udpArgs, target)
		out, _ = sysx.Command(ctx, "traceroute", udpArgs...).CombinedOutput()
		raw = strings.TrimSpace(string(out))
	}
	hops := parseTracerouteOutput(raw, site.LinkTopology.Nodes)
	writeJSON(w, map[string]any{
		"ok":        len(hops) > 0,
		"action":    "traceroute",
		"label":     label,
		"egress":    req.Egress,
		"dscp":      dscp,
		"hops":      hops,
		"raw":       raw,
		"elapsedMs": round1(float64(time.Since(t0).Microseconds()) / 1000.0),
	})
}

func (h linkTopologyRoutes) runProxyDelayAction(w http.ResponseWriter, r *http.Request, site *config.SiteConfig, req lgProbeRequest) {
	proxyNode := strings.TrimSpace(req.ProxyNode)
	if proxyNode == "" {
		writeAPIError(w, http.StatusBadRequest, httpx.CodeBadRequest, "missing proxy node")
		return
	}
	allowed := false
	for _, n := range site.LinkTopology.Nodes {
		for _, pn := range n.ProxyNodes {
			if pn == proxyNode {
				allowed = true
			}
		}
	}
	for _, p := range site.LinkTopology.Paths {
		if p.ProxyNode == proxyNode {
			allowed = true
		}
	}
	if !allowed {
		proxyInfo, _, _ := extractProxyLiveState(h.a)
		_, allowed = proxyInfo[proxyNode]
	}
	if !allowed {
		writeAPIError(w, http.StatusBadRequest, httpx.CodeBadRequest, "unknown proxy node")
		return
	}
	t0 := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	delay := h.a.measureMihomoNodeDelay(ctx, proxyNode)
	cancel()
	writeJSON(w, map[string]any{
		"ok":        delay > 0,
		"action":    "proxy_delay",
		"proxyNode": proxyNode,
		"delayMs":   delay,
		"elapsedMs": round1(float64(time.Since(t0).Microseconds()) / 1000.0),
	})
}

func runPingProbe(parent context.Context, target string, count, waitSec, dscp int) lgPingResult {
	if count <= 0 {
		count = 2
	}
	if waitSec <= 0 {
		waitSec = 1
	}
	timeout := time.Duration(count*waitSec+3) * time.Second
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	args := []string{"-n", "-c", strconv.Itoa(count), "-W", strconv.Itoa(waitSec)}
	if runtime.GOOS == "linux" && dscp > 0 {
		args = append(args, "-Q", strconv.Itoa((dscp&0x3f)<<2))
	}
	args = append(args, target)
	out, _ := sysx.Command(ctx, "ping", args...).CombinedOutput()
	return parsePingOutput(string(out), count)
}

func parsePingOutput(raw string, fallbackSent int) lgPingResult {
	res := lgPingResult{Sent: fallbackSent, Raw: strings.TrimSpace(raw)}
	for _, line := range strings.Split(raw, "\n") {
		if m := lgPingTimeRe.FindStringSubmatch(line); len(m) == 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				res.Samples = append(res.Samples, round1(v))
			}
		}
		if m := lgPingLossRe.FindStringSubmatch(line); len(m) == 3 {
			if s, err := strconv.Atoi(m[1]); err == nil && s > 0 {
				res.Sent = s
			}
			if rx, err := strconv.Atoi(m[2]); err == nil {
				res.Received = rx
			}
		}
	}
	if res.Received == 0 && len(res.Samples) > 0 {
		res.Received = len(res.Samples)
	}
	if res.Sent > 0 {
		res.LossPct = round1(math.Max(0, float64(res.Sent-res.Received)*100.0/float64(res.Sent)))
	}
	if len(res.Samples) > 0 {
		minV, maxV, sum := res.Samples[0], res.Samples[0], 0.0
		var jit float64
		for i, v := range res.Samples {
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
			sum += v
			if i > 0 {
				jit += math.Abs(v - res.Samples[i-1])
			}
		}
		res.MinMs = round1(minV)
		res.MaxMs = round1(maxV)
		res.AvgMs = round1(sum / float64(len(res.Samples)))
		if len(res.Samples) > 1 {
			res.JitterMs = round1(jit / float64(len(res.Samples)-1))
		}
	}
	return res
}

func parseTracerouteOutput(raw string, nodes []config.LinkTopoNode) []lgTraceHop {
	byIP := make(map[string]config.LinkTopoNode, len(nodes)*2)
	for _, n := range nodes {
		if n.Probe.IP != "" {
			byIP[n.Probe.IP] = n
		}
		if n.Probe.AltIP != "" {
			byIP[n.Probe.AltIP] = n
		}
	}
	var hops []lgTraceHop
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hopNum, err := strconv.Atoi(fields[0])
		if err != nil || hopNum <= 0 || hopNum > 64 {
			continue
		}
		hop := lgTraceHop{Hop: hopNum}
		stars := 0
		for _, f := range fields[1:] {
			if f == "*" {
				stars++
			} else if hop.IP == "" && net.ParseIP(f) != nil {
				hop.IP = f
			}
		}
		for _, m := range lgHopRTTRe.FindAllStringSubmatch(line, -1) {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				hop.Samples = append(hop.Samples, round1(v))
			}
		}
		if len(hop.Samples) > 0 {
			sum := 0.0
			for _, v := range hop.Samples {
				sum += v
			}
			hop.AvgMs = round1(sum / float64(len(hop.Samples)))
		}
		totalProbes := len(hop.Samples) + stars
		if totalProbes > 0 {
			hop.LossPct = round1(float64(stars) * 100.0 / float64(totalProbes))
		}
		if hop.IP == "" {
			hop.IP = "*"
			hop.LossPct = 100
		} else if n, ok := byIP[hop.IP]; ok {
			hop.Label = n.Name
			hop.ASNHint = n.Code
		} else {
			hop.ASNHint = classifyHopASN(hop.IP)
		}
		hops = append(hops, hop)
	}
	return hops
}

func classifyHopASN(ipStr string) string {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return ""
	}
	if ip.IsPrivate() {
		return "LAN / Private"
	}
	v4 := ip.To4()
	if v4 == nil {
		return "IPv6"
	}
	if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return "CGNAT / ISP Access"
	}
	switch {
	case v4[0] == 59 && v4[1] == 43:
		return "AS4809 CN2 GIA"
	case v4[0] == 202 && v4[1] == 97:
		return "AS4134 China Telecom"
	case v4[0] == 221 && v4[1] == 183, v4[0] == 111 && v4[1] == 8:
		return "AS9808 China Mobile"
	case v4[0] == 223 && v4[1] == 120, v4[0] == 223 && v4[1] == 118:
		return "AS58453 CMI"
	case v4[0] == 219 && v4[1] == 158:
		return "AS4837 China Unicom"
	case v4[0] == 1 && v4[1] == 1, v4[0] == 104 && v4[1] >= 16 && v4[1] <= 31:
		return "AS13335 Cloudflare"
	default:
		return ""
	}
}
