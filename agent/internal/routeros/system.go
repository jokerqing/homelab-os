package routeros

import (
	"context"
	"fmt"
	"strings"
	"time"

	"homelab-agent/internal/model"
)

type restResource struct {
	BoardName    string `json:"board-name"`
	Platform     string `json:"platform"`
	Version      string `json:"version"`
	Architecture string `json:"architecture-name"`
	CPU          string `json:"cpu"`
	CPUCount     string `json:"cpu-count"`
	CPULoad      string `json:"cpu-load"`
	FreeMemory   string `json:"free-memory"`
	TotalMemory  string `json:"total-memory"`
	Uptime       string `json:"uptime"`
}

type restHealthEntry struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Type  string `json:"type"`
}

type restIPAddress struct {
	Address         string `json:"address"`
	Network         string `json:"network"`
	Interface       string `json:"interface"`
	ActualInterface string `json:"actual-interface"`
	Disabled        string `json:"disabled"`
	Invalid         string `json:"invalid"`
}

type restPPPoEClient struct {
	Name     string `json:"name"`
	Iface    string `json:"interface"`
	Running  string `json:"running"`
	Disabled string `json:"disabled"`
}

type restIPv6Pool struct {
	Name         string `json:"name"`
	Prefix       string `json:"prefix"`
	ActualPrefix string `json:"actual-prefix"`
}

type restIPv6Address struct {
	Address   string `json:"address"`
	Interface string `json:"interface"`
	FromPool  string `json:"from-pool"`
	Global    string `json:"global"`
	Disabled  string `json:"disabled"`
}

type restQueueTree struct {
	Name     string `json:"name"`
	Parent   string `json:"parent"`
	Queue    string `json:"queue"`
	MaxLimit string `json:"max-limit"`
	Disabled string `json:"disabled"`
	Invalid  string `json:"invalid"`
}

type restQueueType struct {
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	CakeBandwidth string `json:"cake-bandwidth"`
}

type restPackage struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Disabled string `json:"disabled"`
}

type systemCache struct {
	sys      model.SystemTelemetry
	wanIP    string
	wanUp    bool
	lanIP    string
	sqm      model.SQMTelemetry
	services []model.HostServiceTelemetry
	at       time.Time
}

func (s *Service) fetchSystem(ctx context.Context, now time.Time) (systemCache, error) {
	var res restResource
	if err := s.client.GetJSON(ctx, "system/resource", &res); err != nil {
		return systemCache{}, err
	}
	modelName := strings.TrimSpace(res.BoardName)
	if modelName == "" {
		modelName = s.site.HostDisplayName()
	}
	if strings.TrimSpace(res.Platform) != "" && !strings.Contains(strings.ToLower(modelName), strings.ToLower(res.Platform)) {
		modelName = strings.TrimSpace(res.Platform) + " " + modelName
	}
	cpuModel := strings.TrimSpace(s.site.RouterOS.CPUModel)
	if cpuModel == "" {
		arch := strings.TrimSpace(res.Architecture)
		if arch == "" {
			arch = strings.TrimSpace(res.CPU)
		}
		if res.CPUCount != "" {
			cpuModel = arch + " (" + res.CPUCount + "C)"
		} else {
			cpuModel = arch
		}
	}
	osVer := "RouterOS"
	if strings.TrimSpace(res.Version) != "" {
		osVer = "RouterOS " + strings.TrimSpace(res.Version)
	}
	sys := model.SystemTelemetry{
		Host:          s.site.HostDisplayName(),
		Model:         modelName,
		CPUModel:      cpuModel,
		OSVersion:     osVer,
		KernelVersion: strings.TrimSpace(res.Architecture),
		UptimeSec:     parseDurationSec(res.Uptime),
	}
	if load, ok := parseFloat(res.CPULoad); ok && load >= 0 && load <= 100 {
		sys.CPUPct = &load
	}
	totalB, okT := parseUint64(res.TotalMemory)
	freeB, okF := parseUint64(res.FreeMemory)
	if okT && okF && totalB > 0 && freeB <= totalB {
		totalGB := float64(int(float64(totalB)/(1024*1024*1024)*10+0.5)) / 10
		usedGB := float64(int(float64(totalB-freeB)/(1024*1024*1024)*10+0.5)) / 10
		sys.MemTotalGB = &totalGB
		sys.MemUsedGB = &usedGB
	}

	var health []restHealthEntry
	if err := s.client.GetJSON(ctx, "system/health", &health); err == nil {
		for _, h := range health {
			val, ok := parseFloat(h.Value)
			if !ok {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(h.Name)) {
			case "cpu-temperature":
				if val > 0 {
					v := val
					sys.TempC = &v
				}
			case "poe-out-consumption":
				if val >= 0 {
					v := val
					sys.CPUPowerW = &v
				}
			}
		}
	}

	wanIP, wanUp, lanIP, addrMap, gwMap := s.resolveAddresses(ctx)
	sys.WanIP = wanIP
	sys.WanOnline = wanUp
	sys.LanIP = lanIP

	sqm, sqmByParent := s.fetchSQM(ctx)
	wanLinks := s.buildWANLinks(ctx, addrMap, gwMap, sqmByParent)
	if len(wanLinks) > 0 {
		sys.WANLinks = wanLinks
		sys.WanCarrierID = wanLinks[0].CarrierID
		sys.WanISP = wanLinks[0].Label
		for _, wl := range wanLinks {
			if wl.IPv6Prefix != "" {
				sys.WanAddress = &model.WANAddressSummary{Prefix: wl.IPv6Prefix}
				break
			}
		}
	}
	services := s.fetchServices(ctx, wanUp)

	return systemCache{
		sys:      sys,
		wanIP:    wanIP,
		wanUp:    wanUp,
		lanIP:    lanIP,
		sqm:      sqm,
		services: services,
		at:       now,
	}, nil
}

func (s *Service) resolveAddresses(ctx context.Context) (wanIP string, wanUp bool, lanIP string, byIface, gwByIface map[string]string) {
	lanIP = strings.TrimSpace(s.site.GatewayIP)
	byIface = make(map[string]string)
	gwByIface = make(map[string]string)
	var addrs []restIPAddress
	if err := s.client.GetJSON(ctx, "ip/address", &addrs); err != nil {
		return "", false, lanIP, byIface, gwByIface
	}
	for _, a := range addrs {
		if parseBool(a.Disabled) || parseBool(a.Invalid) {
			continue
		}
		ifName := strings.TrimSpace(a.ActualInterface)
		if ifName == "" {
			ifName = strings.TrimSpace(a.Interface)
		}
		ip := stripCIDR(a.Address)
		if ip == "" || ifName == "" {
			continue
		}
		if _, exists := byIface[ifName]; !exists {
			byIface[ifName] = ip
			gwByIface[ifName] = strings.TrimSpace(a.Network)
		}
	}
	for _, wn := range s.site.RouterOS.WANInterfaces {
		if ip := byIface[wn]; ip != "" {
			wanIP = ip
			wanUp = true
			break
		}
	}
	if lanIP == "" {
		for _, ln := range s.site.RouterOS.LANInterfaces {
			if ip := byIface[ln]; ip != "" {
				lanIP = ip
				break
			}
		}
	}
	return wanIP, wanUp, lanIP, byIface, gwByIface
}

func inferCarrierID(hints ...string) string {
	joined := strings.ToLower(strings.Join(hints, " "))
	switch {
	case strings.Contains(joined, "cmcc") || strings.Contains(joined, "mobile") || strings.Contains(joined, "chinamobile"):
		return "mobile"
	case strings.Contains(joined, "unicom") || (strings.Contains(joined, "cu") && strings.Contains(joined, "wan")):
		return "unicom"
	case strings.Contains(joined, "telecom") || strings.Contains(joined, "chinanet") || strings.Contains(joined, "ct-") || strings.Contains(joined, "pppoe-out1"):
		return "telecom"
	default:
		return "other"
	}
}

func (s *Service) buildWANLinks(ctx context.Context, addrMap, gwMap map[string]string, sqmByParent map[string]model.SQMTelemetry) []model.WANLinkTelemetry {
	wanIfaces := s.site.RouterOS.WANInterfaces
	if len(wanIfaces) == 0 {
		return nil
	}
	pppoeMap := make(map[string]restPPPoEClient)
	var pppoeClients []restPPPoEClient
	if err := s.client.GetJSON(ctx, "interface/pppoe-client?.proplist=name,interface,running,disabled", &pppoeClients); err == nil {
		for _, pc := range pppoeClients {
			pppoeMap[pc.Name] = pc
		}
	}
	portLabelByID := make(map[string]string, len(s.site.RouterOS.Ports))
	portByRole := make(map[string]string, len(s.site.RouterOS.Ports))
	for _, p := range s.site.RouterOS.Ports {
		portLabelByID[p.ID] = p.Label
		if p.Role != "" {
			portByRole[p.Role] = p.ID
		}
	}
	v6ByPool := make(map[string]string)
	var v6Pools []restIPv6Pool
	if err := s.client.GetJSON(ctx, "ipv6/pool?.proplist=name,prefix,actual-prefix", &v6Pools); err == nil {
		for _, p := range v6Pools {
			pref := strings.TrimSpace(p.ActualPrefix)
			if pref == "" {
				pref = strings.TrimSpace(p.Prefix)
			}
			if pref != "" {
				v6ByPool[p.Name] = pref
			}
		}
	}
	v6IfaceHasGlobal := make(map[string]bool)
	var v6Addrs []restIPv6Address
	if err := s.client.GetJSON(ctx, "ipv6/address?.proplist=address,interface,from-pool,global,disabled", &v6Addrs); err == nil {
		for _, a := range v6Addrs {
			if parseBool(a.Disabled) || !parseBool(a.Global) {
				continue
			}
			v6IfaceHasGlobal[a.Interface] = true
		}
	}

	out := make([]model.WANLinkTelemetry, 0, len(wanIfaces))
	for i, iface := range wanIfaces {
		id := fmt.Sprintf("WAN%d", i+1)
		pc, hasPC := pppoeMap[iface]
		portID := strings.TrimSpace(pc.Iface)
		if portID == "" {
			portID = portByRole[id]
		}
		customLabel := s.site.RouterOS.WANLabels[iface]
		carrier := inferCarrierID(iface, customLabel, portLabelByID[portID])
		ipv4 := addrMap[iface]
		online := ipv4 != ""
		if hasPC {
			online = online && parseBool(pc.Running) && !parseBool(pc.Disabled)
		}
		prefix := ""
		for pName, pVal := range v6ByPool {
			if carrier != "other" && inferCarrierID(pName) == carrier {
				prefix = pVal
				break
			}
		}
		if prefix == "" && v6IfaceHasGlobal[iface] && len(v6ByPool) == 1 {
			for _, pVal := range v6ByPool {
				prefix = pVal
			}
		}
		link := model.WANLinkTelemetry{
			ID:         id,
			Iface:      iface,
			PortID:     portID,
			Label:      customLabel,
			CarrierID:  carrier,
			Online:     online,
			IPv4:       ipv4,
			Gateway:    gwMap[iface],
			IPv6Prefix: prefix,
		}
		if sq, ok := sqmByParent[iface]; ok {
			link.UpLimitKbps = sq.UpKbps
			link.Qdisc = sq.Qdisc
		}
		out = append(out, link)
	}
	return out
}

func (s *Service) fetchSQM(ctx context.Context) (model.SQMTelemetry, map[string]model.SQMTelemetry) {
	byParent := make(map[string]model.SQMTelemetry)
	var queues []restQueueTree
	if err := s.client.GetJSON(ctx, "queue/tree", &queues); err != nil {
		return model.SQMTelemetry{}, byParent
	}
	var qtypes []restQueueType
	typeMap := map[string]restQueueType{}
	if err := s.client.GetJSON(ctx, "queue/type?.proplist=name,kind,cake-bandwidth", &qtypes); err == nil {
		for _, qt := range qtypes {
			typeMap[qt.Name] = qt
		}
	}
	var primary model.SQMTelemetry
	for _, q := range queues {
		if parseBool(q.Disabled) || parseBool(q.Invalid) {
			continue
		}
		qt, hasType := typeMap[q.Queue]
		if !hasType || !strings.EqualFold(qt.Kind, "cake") {
			continue
		}
		bps, ok := parseUint64(qt.CakeBandwidth)
		if !ok || bps == 0 {
			bps, _ = parseUint64(q.MaxLimit)
		}
		sq := model.SQMTelemetry{
			Enabled: true,
			Iface:   q.Parent,
			UpKbps:  int(bps / 1000),
			Qdisc:   "cake",
		}
		byParent[q.Parent] = sq
		if !primary.Enabled {
			primary = sq
		}
	}
	return primary, byParent
}

func (s *Service) fetchServices(ctx context.Context, wanUp bool) []model.HostServiceTelemetry {
	out := make([]model.HostServiceTelemetry, 0, 4)
	if len(s.site.RouterOS.WANInterfaces) > 0 {
		out = append(out, model.HostServiceTelemetry{
			ID:      "pppoe",
			Name:    "WAN PPPoE",
			Running: wanUp,
			Enabled: true,
		})
	}
	var pkgs []restPackage
	if err := s.client.GetJSON(ctx, "system/package", &pkgs); err == nil {
		for _, p := range pkgs {
			if p.Name == "routeros" || p.Name == "container" || p.Name == "wireless" {
				out = append(out, model.HostServiceTelemetry{
					ID:      p.Name,
					Name:    "RouterOS " + p.Name,
					Running: !parseBool(p.Disabled),
					Enabled: !parseBool(p.Disabled),
				})
			}
		}
	}
	return out
}
