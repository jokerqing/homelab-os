package routeros

import (
	"context"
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
	Interface       string `json:"interface"`
	ActualInterface string `json:"actual-interface"`
	Disabled        string `json:"disabled"`
	Invalid         string `json:"invalid"`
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

	wanIP, wanUp, lanIP := s.resolveAddresses(ctx)
	sys.WanIP = wanIP
	sys.WanOnline = wanUp
	sys.LanIP = lanIP

	sqm := s.fetchSQM(ctx)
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

func (s *Service) resolveAddresses(ctx context.Context) (wanIP string, wanUp bool, lanIP string) {
	lanIP = strings.TrimSpace(s.site.GatewayIP)
	var addrs []restIPAddress
	if err := s.client.GetJSON(ctx, "ip/address", &addrs); err != nil {
		return "", false, lanIP
	}
	byIface := make(map[string]string, len(addrs))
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
	return wanIP, wanUp, lanIP
}

func (s *Service) fetchSQM(ctx context.Context) model.SQMTelemetry {
	var queues []restQueueTree
	if err := s.client.GetJSON(ctx, "queue/tree", &queues); err != nil {
		return model.SQMTelemetry{}
	}
	var qtypes []restQueueType
	typeMap := map[string]restQueueType{}
	if err := s.client.GetJSON(ctx, "queue/type?.proplist=name,kind,cake-bandwidth", &qtypes); err == nil {
		for _, qt := range qtypes {
			typeMap[qt.Name] = qt
		}
	}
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
		return model.SQMTelemetry{
			Enabled: true,
			Iface:   q.Parent,
			UpKbps:  int(bps / 1000),
			Qdisc:   "cake",
		}
	}
	return model.SQMTelemetry{}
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
