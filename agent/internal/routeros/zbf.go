package routeros

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

const (
	zbfCommentPrefix   = "homelab-zbf:"
	zbfCustomPrefix    = "homelab-zbf:custom:"
	zbfHARuleComment   = "homelab-zbf:zbf-iot-int-ha"
	zbfVPNRuleComment  = "homelab-zbf:zbf-iot-vpn-drop"
	zbfExtLimPrefix    = "homelab-zbf:zbf-iot-ext-lim:"
	zbfProplist        = ".id,chain,action,disabled,comment,in-interface,in-interface-list,out-interface,out-interface-list,protocol,dst-port,dst-address,dst-address-list,src-address,connection-state,packets"
	maxCustomZoneRules = 32
)

// ZoneRuleView is a normalized firewall/mangle rule returned to the console.
type ZoneRuleView struct {
	ID             string `json:"id"`
	SrcZone        string `json:"srcZone"`
	DstZone        string `json:"dstZone"`
	Name           string `json:"name"`
	Action         string `json:"action"` // "allow" | "limit" | "block"
	ProtoPort      string `json:"protoPort"`
	Enabled        bool   `json:"enabled"`
	Builtin        bool   `json:"builtin,omitempty"`
	KernelEnforced bool   `json:"kernelEnforced"`
	Hits           int64  `json:"hits,omitempty"`
	Plane          string `json:"plane,omitempty"` // "ros-filter" | "ros-mangle"
	Locked         bool   `json:"locked,omitempty"`
	SourceIP       string `json:"sourceIp,omitempty"`
	TargetIP       string `json:"targetIp,omitempty"`
}

// ZoneSnapshot describes the live RouterOS zone firewall state.
type ZoneSnapshot struct {
	Rules []ZoneRuleView
}

// CustomZoneRuleSpec describes a user-created RouterOS filter rule.
type CustomZoneRuleSpec struct {
	SrcZone   string
	DstZone   string
	Name      string
	Action    string
	ProtoPort string
	SourceIP  string
	TargetIP  string
}

type restFirewallRule struct {
	ID               string `json:".id"`
	Chain            string `json:"chain"`
	Action           string `json:"action"`
	Disabled         string `json:"disabled"`
	Comment          string `json:"comment"`
	InInterface      string `json:"in-interface"`
	InInterfaceList  string `json:"in-interface-list"`
	OutInterface     string `json:"out-interface"`
	OutInterfaceList string `json:"out-interface-list"`
	Protocol         string `json:"protocol"`
	DstPort          string `json:"dst-port"`
	DstAddress       string `json:"dst-address"`
	DstAddressList   string `json:"dst-address-list"`
	SrcAddress       string `json:"src-address"`
	ConnState        string `json:"connection-state"`
	Packets          string `json:"packets"`
}

func (r restFirewallRule) enabled() bool { return !parseBool(r.Disabled) }

func (r restFirewallRule) hits() int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(r.Packets), 10, 64)
	if n < 0 {
		return 0
	}
	return n
}

func (s *Service) iotIface() string {
	if s.site != nil && strings.TrimSpace(s.site.RouterOS.IoTInterface) != "" {
		return strings.TrimSpace(s.site.RouterOS.IoTInterface)
	}
	return "vlan20-iot"
}

func (s *Service) internalIface() string {
	if s.site != nil && strings.TrimSpace(s.site.RouterOS.InternalInterface) != "" {
		return strings.TrimSpace(s.site.RouterOS.InternalInterface)
	}
	return "bridge"
}

func (s *Service) haHostIP() string {
	if s.site != nil && strings.TrimSpace(s.site.RouterOS.HAHostIP) != "" {
		return strings.TrimSpace(s.site.RouterOS.HAHostIP)
	}
	return ""
}

func (s *Service) lanSubnetLabel() string {
	if s.site != nil && strings.TrimSpace(s.site.LANSubnet) != "" {
		return strings.TrimSpace(s.site.LANSubnet)
	}
	return "LAN"
}

func (s *Service) listFirewallRules(ctx context.Context, table string) ([]restFirewallRule, error) {
	var rows []restFirewallRule
	if err := s.client.GetJSON(ctx, "ip/firewall/"+table+"?.proplist="+zbfProplist, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// ZoneClientCounts returns live internal vs IoT client counts from the cached RouterOS client inventory.
func (s *Service) ZoneClientCounts(ctx context.Context) (internalCount, iotCount int) {
	clients, _ := s.ClientsAndLANPorts(ctx, nil)
	iotIf := strings.ToLower(s.iotIface())
	for _, c := range clients {
		if strings.EqualFold(c.Interface, iotIf) || strings.EqualFold(c.Band, "iot") {
			iotCount++
		} else {
			internalCount++
		}
	}
	return internalCount, iotCount
}

func findByComment(rows []restFirewallRule, exact string) (restFirewallRule, bool) {
	for _, r := range rows {
		if strings.TrimSpace(r.Comment) == exact {
			return r, true
		}
	}
	return restFirewallRule{}, false
}

func findByCommentContains(rows []restFirewallRule, substr string) (restFirewallRule, bool) {
	low := strings.ToLower(substr)
	for _, r := range rows {
		if strings.Contains(strings.ToLower(r.Comment), low) {
			return r, true
		}
	}
	return restFirewallRule{}, false
}

func findByCommentPrefix(rows []restFirewallRule, prefix string) []restFirewallRule {
	var out []restFirewallRule
	for _, r := range rows {
		if strings.HasPrefix(r.Comment, prefix) {
			out = append(out, r)
		}
	}
	return out
}

func parseCustomComment(comment string) (id, src, dst, action, name string, ok bool) {
	if !strings.HasPrefix(comment, zbfCustomPrefix) {
		return "", "", "", "", "", false
	}
	parts := strings.SplitN(comment[len(zbfCustomPrefix):], "|", 5)
	if len(parts) < 5 || parts[0] == "" {
		return "", "", "", "", "", false
	}
	return parts[0], parts[1], parts[2], parts[3], parts[4], true
}

func formatProtoPort(r restFirewallRule) string {
	p := strings.ToUpper(strings.TrimSpace(r.Protocol))
	dp := strings.TrimSpace(r.DstPort)
	if p != "" && dp != "" {
		return p + " " + dp
	}
	if p != "" {
		return p
	}
	if dp != "" {
		return "PORT " + dp
	}
	return "ALL"
}

// FetchZoneSnapshot reads live RouterOS filter & mangle rules and maps them to zone matrix entries.
func (s *Service) FetchZoneSnapshot(ctx context.Context) (ZoneSnapshot, error) {
	filters, err := s.listFirewallRules(ctx, "filter")
	if err != nil {
		return ZoneSnapshot{}, err
	}
	mangles, err := s.listFirewallRules(ctx, "mangle")
	if err != nil {
		return ZoneSnapshot{}, err
	}
	var out []ZoneRuleView
	iotIf := s.iotIface()

	if r, ok := findByCommentContains(filters, "accept established,related"); ok && r.Chain == "forward" {
		out = append(out, ZoneRuleView{
			ID: "zbf-iot-int-est", SrcZone: "iot", DstZone: "internal",
			Name: "允许已建立连接回包 (Established / Related)", Action: "allow",
			ProtoPort: "ALL / CT STATE", Enabled: r.enabled(), Builtin: true,
			KernelEnforced: r.enabled(), Hits: r.hits(), Plane: "ros-filter", Locked: true,
		})
	} else {
		for _, r := range filters {
			if r.Chain == "forward" && r.Action == "accept" && strings.Contains(r.ConnState, "established") {
				out = append(out, ZoneRuleView{
					ID: "zbf-iot-int-est", SrcZone: "iot", DstZone: "internal",
					Name: "允许已建立连接回包 (Established / Related)", Action: "allow",
					ProtoPort: "ALL / CT STATE", Enabled: r.enabled(), Builtin: true,
					KernelEnforced: r.enabled(), Hits: r.hits(), Plane: "ros-filter", Locked: true,
				})
				break
			}
		}
	}

	haRule, haFound := findByComment(filters, zbfHARuleComment)
	haTarget := s.haHostIP()
	haLabel := "TCP 8123 -> HA"
	if haTarget != "" {
		haLabel = "TCP 8123 -> " + haTarget
	}
	out = append(out, ZoneRuleView{
		ID: "zbf-iot-int-ha", SrcZone: "iot", DstZone: "internal",
		Name: "允许 IoT 主动推送至 Home Assistant", Action: "allow",
		ProtoPort: haLabel, Enabled: haFound && haRule.enabled(), Builtin: true,
		KernelEnforced: haFound && haRule.enabled(), Hits: haRule.hits(), Plane: "ros-filter",
	})

	iotDrop, iotDropFound := findIoTLocalDrop(filters, iotIf)
	out = append(out, ZoneRuleView{
		ID: "zbf-iot-int-drop", SrcZone: "iot", DstZone: "internal",
		Name: "拦截 IoT 主动访问主网 / 内网段 (LOCAL)", Action: "block",
		ProtoPort: "ALL -> LOCAL (" + s.lanSubnetLabel() + ")", Enabled: iotDropFound && iotDrop.enabled(), Builtin: true,
		KernelEnforced: iotDropFound && iotDrop.enabled(), Hits: iotDrop.hits(), Plane: "ros-filter",
	})

	vpnRule, vpnFound := findByComment(filters, zbfVPNRuleComment)
	vpnViaLocal := iotDropFound && iotDrop.enabled()
	vpnEnabled := (vpnFound && vpnRule.enabled()) || vpnViaLocal
	vpnHits := vpnRule.hits()
	if !vpnFound && vpnViaLocal {
		vpnHits = iotDrop.hits()
	}
	out = append(out, ZoneRuleView{
		ID: "zbf-iot-vpn-drop", SrcZone: "iot", DstZone: "vpn",
		Name: "禁止 IoT 设备访问 Tailscale VPN 子网", Action: "block",
		ProtoPort: "ALL -> 100.64.0.0/10", Enabled: vpnEnabled, Builtin: true,
		KernelEnforced: vpnEnabled, Hits: vpnHits, Plane: "ros-filter",
	})

	if r, ok := findIoTBypassMangle(mangles, iotIf); ok {
		out = append(out, ZoneRuleView{
			ID: "zbf-iot-ext-bypass", SrcZone: "iot", DstZone: "external",
			Name: "IoT 公网流量绕过 DAE 直出双拨 (bypass)", Action: "allow",
			ProtoPort: "ALL (!LOCAL -> WAN)", Enabled: r.enabled(), Builtin: true,
			KernelEnforced: r.enabled(), Hits: r.hits(), Plane: "ros-mangle",
		})
	}

	extLimRules := findByCommentPrefix(filters, zbfExtLimPrefix)
	var extLimEn bool
	var extLimHits int64
	for _, r := range extLimRules {
		if r.enabled() {
			extLimEn = true
		}
		if r.Action == "drop" {
			extLimHits += r.hits()
		}
	}
	out = append(out, ZoneRuleView{
		ID: "zbf-iot-ext-lim", SrcZone: "iot", DstZone: "external",
		Name: "限制 IoT 外网仅放行 443 / 8883 / DNS / NTP", Action: "limit",
		ProtoPort: "TCP 443,8883 / UDP 53,123", Enabled: extLimEn, Builtin: true,
		KernelEnforced: extLimEn, Hits: extLimHits, Plane: "ros-filter",
	})

	gwDrop, gwDropFound := findIoTInputDrop(filters, iotIf)
	out = append(out, ZoneRuleView{
		ID: "zbf-iot-gw-lim", SrcZone: "iot", DstZone: "gateway",
		Name: "禁止 IoT 访问主路由全部服务 (保留 DHCP 67)", Action: "block",
		ProtoPort: "ALL -> ROUTER (UDP 67 豁免)", Enabled: gwDropFound && gwDrop.enabled(), Builtin: true,
		KernelEnforced: gwDropFound && gwDrop.enabled(), Hits: gwDrop.hits(), Plane: "ros-filter",
	})

	out = append(out, ZoneRuleView{
		ID: "zbf-vpn-int-ok", SrcZone: "vpn", DstZone: "internal",
		Name: "允许 Tailscale 回家访问内网设备", Action: "allow",
		ProtoPort: "ALL", Enabled: true, Builtin: true,
		KernelEnforced: true, Plane: "ros-filter", Locked: true,
	})

	if r, ok := findByCommentContains(filters, "drop all not coming from LAN"); ok {
		out = append(out, ZoneRuleView{
			ID: "zbf-ext-gw-drop", SrcZone: "external", DstZone: "gateway",
			Name: "严格拦截公网直接入站管理口", Action: "block",
			ProtoPort: "ALL INBOUND (!LAN)", Enabled: r.enabled(), Builtin: true,
			KernelEnforced: r.enabled(), Hits: r.hits(), Plane: "ros-filter", Locked: true,
		})
	}

	if r, ok := findByCommentContains(filters, "drop all from WAN not DSTNATed"); ok {
		hits := r.hits()
		for _, f := range filters {
			if strings.Contains(f.Comment, "drop-wan-ct-inbound-new-tcp") {
				hits += f.hits()
			}
		}
		out = append(out, ZoneRuleView{
			ID: "zbf-ext-int-drop", SrcZone: "external", DstZone: "internal",
			Name: "拦截 WAN 未经 DSTNAT 入站及电信新建 TCP", Action: "block",
			ProtoPort: "NEW (!DSTNAT) / CT TCP", Enabled: r.enabled(), Builtin: true,
			KernelEnforced: r.enabled(), Hits: hits, Plane: "ros-filter", Locked: true,
		})
	}

	for _, r := range filters {
		id, src, dst, act, name, ok := parseCustomComment(r.Comment)
		if !ok {
			continue
		}
		out = append(out, ZoneRuleView{
			ID: id, SrcZone: src, DstZone: dst, Name: name, Action: act,
			ProtoPort: formatProtoPort(r), Enabled: r.enabled(), Builtin: false,
			KernelEnforced: r.enabled(), Hits: r.hits(), Plane: "ros-filter",
			SourceIP: r.SrcAddress, TargetIP: r.DstAddress,
		})
	}
	return ZoneSnapshot{Rules: out}, nil
}

func findIoTLocalDrop(rows []restFirewallRule, iotIf string) (restFirewallRule, bool) {
	for _, r := range rows {
		if r.Chain == "forward" && r.Action == "drop" && r.InInterface == iotIf && strings.EqualFold(r.DstAddressList, "LOCAL") {
			return r, true
		}
	}
	return restFirewallRule{}, false
}

func findIoTInputDrop(rows []restFirewallRule, iotIf string) (restFirewallRule, bool) {
	for _, r := range rows {
		if r.Chain == "input" && r.Action == "drop" && r.InInterface == iotIf {
			return r, true
		}
	}
	return restFirewallRule{}, false
}

func findIoTExtAllowCT(rows []restFirewallRule, iotIf string) (restFirewallRule, bool) {
	for _, r := range rows {
		if r.Chain == "forward" && r.Action == "accept" && r.InInterface == iotIf && strings.HasPrefix(r.OutInterface, "pppoe-") {
			return r, true
		}
	}
	return restFirewallRule{}, false
}

func findIoTBypassMangle(rows []restFirewallRule, iotIf string) (restFirewallRule, bool) {
	for _, r := range rows {
		if r.Chain == "prerouting" && r.InInterface == iotIf && r.Action == "mark-routing" {
			return r, true
		}
	}
	return restFirewallRule{}, false
}

func (s *Service) patchDisabled(ctx context.Context, table, id string, disabled bool) error {
	val := "false"
	if disabled {
		val = "true"
	}
	return s.client.PatchJSON(ctx, "ip/firewall/"+table+"/"+id, map[string]string{"disabled": val}, nil)
}

func (s *Service) deleteByID(ctx context.Context, table, id string) error {
	return s.client.Delete(ctx, "ip/firewall/"+table+"/"+id)
}

func (s *Service) putFilterRule(ctx context.Context, body map[string]string) error {
	return s.client.PutJSON(ctx, "ip/firewall/filter", body, nil)
}

// ToggleBuiltinZoneRule toggles one supported RouterOS builtin or homelab-zbf managed rule.
func (s *Service) ToggleBuiltinZoneRule(ctx context.Context, id string, enabled bool) (string, error) {
	filters, err := s.listFirewallRules(ctx, "filter")
	if err != nil {
		return "", err
	}
	iotIf := s.iotIface()
	switch id {
	case "zbf-iot-int-ha":
		return s.setIoTHARule(ctx, filters, iotIf, enabled)
	case "zbf-iot-int-drop":
		r, ok := findIoTLocalDrop(filters, iotIf)
		if !ok {
			return "", errors.New("未找到 RouterOS IoT 隔离基线规则")
		}
		if err := s.patchDisabled(ctx, "filter", r.ID, !enabled); err != nil {
			return "", err
		}
		return "已更新 RouterOS IoT 内网隔离规则", nil
	case "zbf-iot-vpn-drop":
		return s.setIoTVPNRule(ctx, filters, iotIf, enabled)
	case "zbf-iot-ext-bypass":
		mangles, err := s.listFirewallRules(ctx, "mangle")
		if err != nil {
			return "", err
		}
		r, ok := findIoTBypassMangle(mangles, iotIf)
		if !ok {
			return "", errors.New("未找到 RouterOS IoT bypass Mangle 规则")
		}
		if err := s.patchDisabled(ctx, "mangle", r.ID, !enabled); err != nil {
			return "", err
		}
		if enabled {
			return "IoT 公网流量已切换为绕过 DAE 直出双拨", nil
		}
		return "IoT 公网流量已切换为跟随主路由/DAE 分流", nil
	case "zbf-iot-ext-lim":
		return s.setIoTExtLimitRules(ctx, filters, iotIf, enabled)
	case "zbf-iot-gw-lim":
		r, ok := findIoTInputDrop(filters, iotIf)
		if !ok {
			return "", errors.New("未找到 RouterOS IoT 网关管理口隔离规则")
		}
		if err := s.patchDisabled(ctx, "filter", r.ID, !enabled); err != nil {
			return "", err
		}
		return "已更新 RouterOS IoT 主路由管理口隔离规则", nil
	case "zbf-iot-int-est", "zbf-vpn-int-ok", "zbf-ext-gw-drop", "zbf-ext-int-drop":
		return "", errors.New("核心防锁死基线规则已锁定，不可关闭")
	default:
		return "", errors.New("未知的内置规则")
	}
}

func (s *Service) setIoTHARule(ctx context.Context, filters []restFirewallRule, iotIf string, enabled bool) (string, error) {
	existing, found := findByComment(filters, zbfHARuleComment)
	if !enabled {
		if found {
			if err := s.deleteByID(ctx, "filter", existing.ID); err != nil {
				return "", err
			}
		}
		return "已关闭 IoT → Home Assistant 主动推送放行", nil
	}
	if found {
		if err := s.patchDisabled(ctx, "filter", existing.ID, false); err != nil {
			return "", err
		}
		return "已开启 IoT → Home Assistant 主动推送放行", nil
	}
	haIP := s.haHostIP()
	if haIP == "" {
		return "", errors.New("site.json 未配置 routeros.haHostIp")
	}
	anchor, ok := findIoTLocalDrop(filters, iotIf)
	if !ok {
		return "", errors.New("未找到 iot-vlan20 拦截锚点规则")
	}
	body := map[string]string{
		"chain":        "forward",
		"action":       "accept",
		"in-interface": iotIf,
		"dst-address":  haIP,
		"protocol":     "tcp",
		"dst-port":     "8123",
		"comment":      zbfHARuleComment,
		"place-before": anchor.ID,
	}
	if err := s.putFilterRule(ctx, body); err != nil {
		return "", err
	}
	return "已在 RouterOS 放行 IoT → " + haIP + ":8123 (Home Assistant)", nil
}

func (s *Service) setIoTVPNRule(ctx context.Context, filters []restFirewallRule, iotIf string, enabled bool) (string, error) {
	existing, found := findByComment(filters, zbfVPNRuleComment)
	if !enabled {
		if found {
			if err := s.deleteByID(ctx, "filter", existing.ID); err != nil {
				return "", err
			}
		}
		if localDrop, ok := findIoTLocalDrop(filters, iotIf); ok && localDrop.enabled() {
			return "提示：IoT → LOCAL 总隔离仍开启，Tailscale 网段仍受保护", nil
		}
		return "已关闭 IoT → Tailscale 独立拦截规则", nil
	}
	if found {
		if err := s.patchDisabled(ctx, "filter", existing.ID, false); err != nil {
			return "", err
		}
		return "已启用 IoT → Tailscale 独立拦截规则", nil
	}
	anchor, ok := findIoTLocalDrop(filters, iotIf)
	if !ok {
		anchor, ok = findIoTExtAllowCT(filters, iotIf)
	}
	if !ok {
		return "", errors.New("未找到 IoT 防火墙锚点规则")
	}
	body := map[string]string{
		"chain":        "forward",
		"action":       "drop",
		"in-interface": iotIf,
		"dst-address":  "100.64.0.0/10",
		"comment":      zbfVPNRuleComment,
		"place-before": anchor.ID,
	}
	if err := s.putFilterRule(ctx, body); err != nil {
		return "", err
	}
	return "已在 RouterOS 下发 IoT → Tailscale (100.64.0.0/10) 拦截规则", nil
}

func (s *Service) setIoTExtLimitRules(ctx context.Context, filters []restFirewallRule, iotIf string, enabled bool) (string, error) {
	existing := findByCommentPrefix(filters, zbfExtLimPrefix)
	for _, r := range existing {
		if err := s.deleteByID(ctx, "filter", r.ID); err != nil {
			return "", err
		}
	}
	if !enabled {
		return "已关闭 IoT 外网端口白名单限制", nil
	}
	anchor, ok := findIoTExtAllowCT(filters, iotIf)
	if !ok {
		return "", errors.New("未找到 IoT 外网放行锚点规则")
	}
	specs := []map[string]string{
		{
			"chain": "forward", "action": "accept", "in-interface": iotIf,
			"dst-address-list": "!LOCAL", "protocol": "tcp", "dst-port": "443,8883",
			"comment": zbfExtLimPrefix + "tcp", "place-before": anchor.ID,
		},
		{
			"chain": "forward", "action": "accept", "in-interface": iotIf,
			"dst-address-list": "!LOCAL", "protocol": "udp", "dst-port": "53,123,443",
			"comment": zbfExtLimPrefix + "udp", "place-before": anchor.ID,
		},
		{
			"chain": "forward", "action": "drop", "in-interface": iotIf,
			"dst-address-list": "!LOCAL",
			"comment": zbfExtLimPrefix + "drop", "place-before": anchor.ID,
		},
	}
	for _, sp := range specs {
		if err := s.putFilterRule(ctx, sp); err != nil {
			return "", err
		}
	}
	return "已在 RouterOS 启用 IoT 外网端口白名单 (TCP 443,8883 / UDP 53,123,443)", nil
}

func parseSpecProtoPort(raw string) (proto, port string, err error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" || s == "ALL" {
		return "", "", nil
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return "", "", nil
	}
	switch fields[0] {
	case "TCP", "UDP", "ICMP":
		proto = strings.ToLower(fields[0])
	default:
		return "", "", errors.New("协议仅支持 ALL / TCP / UDP / ICMP")
	}
	if len(fields) >= 2 && proto != "icmp" {
		pClean := strings.ReplaceAll(fields[1], " ", "")
		for _, tok := range strings.Split(pClean, ",") {
			bounds := strings.Split(tok, "-")
			if len(bounds) > 2 {
				return "", "", errors.New("端口格式错误")
			}
			for _, b := range bounds {
				n, convErr := strconv.Atoi(b)
				if convErr != nil || n < 1 || n > 65535 {
					return "", "", errors.New("端口范围需在 1-65535")
				}
			}
		}
		port = pClean
	}
	return proto, port, nil
}

func validateIPOrCIDR(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if strings.Contains(s, "/") {
		if _, _, err := net.ParseCIDR(s); err != nil {
			return "", fmt.Errorf("无效网段 %s", s)
		}
		return s, nil
	}
	if ip := net.ParseIP(s); ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("无效 IPv4 地址 %s", s)
	}
	return s, nil
}

// AddCustomZoneRule validates and inserts a custom homelab-zbf filter rule on RouterOS.
func (s *Service) AddCustomZoneRule(ctx context.Context, spec CustomZoneRuleSpec) (string, string, error) {
	filters, err := s.listFirewallRules(ctx, "filter")
	if err != nil {
		return "", "", err
	}
	if len(findByCommentPrefix(filters, zbfCustomPrefix)) >= maxCustomZoneRules {
		return "", "", errors.New("自定义 RouterOS 安全域规则已达上限 (32)")
	}
	proto, port, err := parseSpecProtoPort(spec.ProtoPort)
	if err != nil {
		return "", "", err
	}
	srcIP, err := validateIPOrCIDR(spec.SourceIP)
	if err != nil {
		return "", "", err
	}
	dstIP, err := validateIPOrCIDR(spec.TargetIP)
	if err != nil {
		return "", "", err
	}
	if spec.Action == "block" && (spec.DstZone == "gateway" || spec.SrcZone == "internal") {
		for _, protected := range []string{s.site.GatewayIP, s.haHostIP()} {
			if protected != "" && dstIP == protected {
				return "", "", errors.New("防锁死保护：禁止拦截主路由或控制台主机地址")
			}
		}
	}
	rosAction := "drop"
	if spec.Action == "allow" || spec.Action == "limit" {
		rosAction = "accept"
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	rid := "zbf-ros-" + hex.EncodeToString(b[:])
	cleanName := strings.ReplaceAll(strings.TrimSpace(spec.Name), "|", " ")
	if len(cleanName) > 64 {
		cleanName = cleanName[:64]
	}
	iotIf, intIf := s.iotIface(), s.internalIface()
	body := map[string]string{
		"chain":   "forward",
		"action":  rosAction,
		"comment": fmt.Sprintf("%s%s|%s|%s|%s|%s", zbfCustomPrefix, rid, spec.SrcZone, spec.DstZone, spec.Action, cleanName),
	}
	if spec.DstZone == "gateway" {
		body["chain"] = "input"
	}
	switch spec.SrcZone {
	case "iot":
		body["in-interface"] = iotIf
		if anchor, ok := findIoTLocalDrop(filters, iotIf); ok && body["chain"] == "forward" {
			body["place-before"] = anchor.ID
		} else if anchor, ok := findIoTInputDrop(filters, iotIf); ok && body["chain"] == "input" {
			body["place-before"] = anchor.ID
		}
	case "internal":
		body["in-interface"] = intIf
	case "external":
		body["in-interface-list"] = "WAN"
	}
	if srcIP != "" {
		body["src-address"] = srcIP
	}
	if dstIP != "" {
		body["dst-address"] = dstIP
	} else if spec.DstZone == "vpn" {
		body["dst-address"] = "100.64.0.0/10"
	} else if spec.DstZone == "internal" && spec.SrcZone != "internal" && s.site != nil && s.site.LANSubnet != "" {
		body["dst-address"] = s.site.LANSubnet
	} else if spec.DstZone == "external" {
		body["dst-address-list"] = "!LOCAL"
	}
	if proto != "" {
		body["protocol"] = proto
	}
	if port != "" {
		body["dst-port"] = port
	}
	if err := s.putFilterRule(ctx, body); err != nil {
		return "", "", err
	}
	return rid, "已在 RouterOS 新增安全域规则", nil
}

// ToggleCustomZoneRule enables or disables a homelab-zbf custom RouterOS filter rule.
func (s *Service) ToggleCustomZoneRule(ctx context.Context, id string, enabled bool) (string, error) {
	filters, err := s.listFirewallRules(ctx, "filter")
	if err != nil {
		return "", err
	}
	for _, r := range filters {
		rid, _, _, _, _, ok := parseCustomComment(r.Comment)
		if ok && rid == id {
			if err := s.patchDisabled(ctx, "filter", r.ID, !enabled); err != nil {
				return "", err
			}
			return "已更新 RouterOS 自定义规则状态", nil
		}
	}
	return "", errors.New("未找到该 RouterOS 自定义规则")
}

// DeleteCustomZoneRule deletes a homelab-zbf custom RouterOS filter rule.
func (s *Service) DeleteCustomZoneRule(ctx context.Context, id string) (string, error) {
	filters, err := s.listFirewallRules(ctx, "filter")
	if err != nil {
		return "", err
	}
	for _, r := range filters {
		rid, _, _, _, _, ok := parseCustomComment(r.Comment)
		if ok && rid == id {
			if err := s.deleteByID(ctx, "filter", r.ID); err != nil {
				return "", err
			}
			return "已从 RouterOS 删除自定义规则", nil
		}
	}
	return "", errors.New("未找到该 RouterOS 自定义规则")
}
