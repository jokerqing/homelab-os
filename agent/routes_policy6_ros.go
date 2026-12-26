package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"homelab-agent/internal/dae"
	"homelab-agent/internal/httpx"
	"homelab-agent/internal/routeros"
)

func (p6 *policy6State) daeBridgeConfig() dae.Config {
	if p6.a == nil || strings.TrimSpace(p6.a.life.cfg.MihomoURL) == "" {
		return dae.Config{}
	}
	return dae.Config{
		BaseURL:    p6.a.life.cfg.MihomoURL,
		Secret:     p6.a.life.cfg.MihomoSecret,
		HTTPClient: &http.Client{Timeout: 25 * time.Second},
	}
}

func (p6 *policy6State) liveROSDAEZoneState(ctx context.Context) (map[string]any, error) {
	site := activeSite()
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	snap, err := p6.a.sub.ros.FetchZoneSnapshot(c)
	if err != nil {
		return nil, err
	}
	rules := make([]ZoneFirewallRule, 0, len(snap.Rules)+6)
	for _, r := range snap.Rules {
		rules = append(rules, ZoneFirewallRule{
			ID:             r.ID,
			SrcZone:        r.SrcZone,
			DstZone:        r.DstZone,
			Name:           r.Name,
			Action:         r.Action,
			ProtoPort:      r.ProtoPort,
			Enabled:        r.Enabled,
			Builtin:        r.Builtin,
			KernelEnforced: r.KernelEnforced,
			Hits:           r.Hits,
			Plane:          r.Plane,
			Locked:         r.Locked,
			SourceIP:       r.SourceIP,
			TargetIP:       r.TargetIP,
		})
	}

	daeCfg := p6.daeBridgeConfig()
	if daeCfg.BaseURL != "" {
		if dRes, code, dErr := dae.FetchPolicyRules(c, daeCfg); dErr == nil && code == http.StatusOK && dRes.OK {
			rules = append(rules, buildDAEZonesFromResponse(dRes)...)
		}
	}

	internalCount, iotCount := p6.a.sub.ros.ZoneClientCounts(c)
	labels := map[string]string{
		"internal": "LAN / Wi-Fi",
		"iot":      "IoT / VLAN 20",
	}
	for k, v := range site.RouterOS.ZoneLabels {
		labels[k] = v
	}
	return map[string]any{
		"rules":         rules,
		"iotCount":      iotCount,
		"internalCount": internalCount,
		"zoneLabels":    labels,
		"engineMode":    "ros+dae",
		"writeEnabled":  site.RouterOS.WriteEnabled,
	}, nil
}

func buildDAEZonesFromResponse(dRes dae.PolicyRulesResponse) []ZoneFirewallRule {
	out := make([]ZoneFirewallRule, 0, len(dRes.Rules)+2)
	out = append(out, ZoneFirewallRule{
		ID:             "zbf-int-ext-dae",
		SrcZone:        "internal",
		DstZone:        "external",
		Name:           "DAE eBPF 透明分流引擎 (OSPF 非 CN)",
		Action:         "allow",
		ProtoPort:      "TCP/DNS (TCX)",
		Enabled:        dRes.DaeOnline,
		Builtin:        true,
		KernelEnforced: dRes.DaeOnline && dRes.TCXEquivalent,
		Plane:          "dae",
		Locked:         true,
	})
	if dRes.QuicRuleFound {
		out = append(out, ZoneFirewallRule{
			ID:             "zbf-int-ext-quic",
			SrcZone:        "internal",
			DstZone:        "external",
			Name:           "DAE 拦截 UDP 443 (QUIC 回退 TCP)",
			Action:         "block",
			ProtoPort:      "UDP 443",
			Enabled:        dRes.QuicBlocked,
			Builtin:        true,
			KernelEnforced: dRes.QuicBlocked && dRes.DaeOnline && dRes.TCXEquivalent,
			Plane:          "dae",
		})
	}
	for _, dr := range dRes.Rules {
		act := "allow"
		if strings.EqualFold(dr.Target, "block") {
			act = "block"
		} else if !strings.Contains(strings.ToLower(dr.Target), "direct") {
			act = "limit"
		}
		name := strings.TrimSpace(dr.Comment)
		if name == "" {
			name = "DAE -> " + dr.Target
		}
		out = append(out, ZoneFirewallRule{
			ID:             dr.ID,
			SrcZone:        "internal",
			DstZone:        "external",
			Name:           name,
			Action:         act,
			ProtoPort:      dr.Expr + " -> " + dr.Target,
			Enabled:        dr.Enabled,
			Builtin:        false,
			KernelEnforced: dr.Enabled && dRes.DaeOnline && dRes.TCXEquivalent,
			Plane:          "dae",
		})
	}
	return out
}

func buildDAERuleExpr(spec ZoneFirewallRule) (expr, target string, err error) {
	var parts []string
	if s := strings.TrimSpace(spec.SourceIP); s != "" {
		if net.ParseIP(s) == nil {
			if _, _, cidrErr := net.ParseCIDR(s); cidrErr != nil {
				return "", "", fmt.Errorf("无效源地址 %s", s)
			}
		}
		parts = append(parts, fmt.Sprintf("sip(%s)", s))
	}
	if d := strings.TrimSpace(spec.TargetIP); d != "" {
		if net.ParseIP(d) == nil {
			if _, _, cidrErr := net.ParseCIDR(d); cidrErr != nil {
				return "", "", fmt.Errorf("无效目标地址 %s", d)
			}
		}
		parts = append(parts, fmt.Sprintf("dip(%s)", d))
	}
	pp := strings.ToUpper(strings.TrimSpace(spec.ProtoPort))
	if pp != "" && pp != "ALL" {
		fields := strings.Fields(pp)
		switch fields[0] {
		case "TCP", "UDP":
			parts = append(parts, fmt.Sprintf("l4proto(%s)", strings.ToLower(fields[0])))
			if len(fields) >= 2 {
				portSpec := strings.ReplaceAll(fields[1], " ", "")
				for _, tok := range strings.Split(portSpec, ",") {
					for _, b := range strings.Split(tok, "-") {
						n, convErr := strconv.Atoi(b)
						if convErr != nil || n < 1 || n > 65535 {
							return "", "", fmt.Errorf("无效端口 %s", portSpec)
						}
					}
				}
				parts = append(parts, fmt.Sprintf("dport(%s)", portSpec))
			}
		default:
			if strings.Contains(pp, "->") {
				lhs, rhs := strings.SplitN(pp, "->", 2)[0], strings.SplitN(pp, "->", 2)[1]
				return strings.TrimSpace(lhs), strings.ToLower(strings.TrimSpace(rhs)), nil
			}
			return "", "", fmt.Errorf("DAE 协议/端口仅支持 ALL / TCP 端口 / UDP 端口")
		}
	}
	if len(parts) == 0 {
		return "", "", fmt.Errorf("请填写源 IP、目标 IP 或协议/端口")
	}
	switch spec.Action {
	case "block":
		target = "block"
	default:
		target = "must_direct"
	}
	return strings.Join(parts, " && "), target, nil
}

func (h policy6Routes) handlePolicyZonesROS(w http.ResponseWriter, r *http.Request, p6 *policy6State) {
	switch r.Method {
	case http.MethodGet:
		payload, err := p6.liveROSDAEZoneState(r.Context())
		if err != nil {
			writeAPIError(w, http.StatusBadGateway, httpx.CodeBadGateway, "读取 RouterOS/DAE 安全域失败: "+err.Error())
			return
		}
		writeJSON(w, payload)
	case http.MethodPost:
		if !activeSite().RouterOS.WriteEnabled {
			writeAPIError(w, http.StatusServiceUnavailable, httpx.CodeUnavailable, "RouterOS 写入未启用 (site.json routeros.writeEnabled)")
			return
		}
		var req policyZoneMutation
		if err := decodeJSONBody(w, r, &req, 8192); err != nil {
			writeDecodeJSONError(w, err, "无效请求体")
			return
		}
		applied, msg, statusCode, err := p6.applyROSDAEMutation(r.Context(), req)
		if err != nil {
			if statusCode == 0 {
				statusCode = http.StatusBadGateway
			}
			writeAPIError(w, statusCode, apiErrorCodeForStatus(statusCode), err.Error())
			return
		}
		payload, fetchErr := p6.liveROSDAEZoneState(r.Context())
		if fetchErr != nil {
			payload = map[string]any{"rules": []ZoneFirewallRule{}}
		}
		payload["ok"] = true
		payload["nftApplied"] = applied
		payload["nftMessage"] = msg
		h.deps.RecordAudit("operation", "notice", "变更安全域防火墙规则 (ROS+DAE)", map[string]string{
			"action": req.Action,
			"id":     req.ID,
			"plane":  req.Rule.Plane,
			"result": msg,
		})
		writeJSON(w, payload)
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, httpx.CodeMethodNotAllowed, "method not allowed")
	}
}

func (p6 *policy6State) applyROSDAEMutation(ctx context.Context, req policyZoneMutation) (bool, string, int, error) {
	c, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	switch req.Action {
	case "toggle":
		switch req.ID {
		case "zbf-iot-int-est", "zbf-vpn-int-ok", "zbf-ext-gw-drop", "zbf-ext-int-drop", "zbf-int-ext-dae":
			return false, "", http.StatusForbidden, fmt.Errorf("核心防锁死基线规则已锁定，不可关闭")
		case "zbf-int-ext-quic":
			res, code, err := dae.MutatePolicyRule(c, p6.daeBridgeConfig(), map[string]any{
				"action":  "toggle_quic",
				"enabled": req.Enabled,
			})
			if err != nil || !res.OK || code >= 400 {
				return false, "", http.StatusBadGateway, fmt.Errorf("DAE QUIC 切换失败: %s", firstNonEmpty(res.Message, res.Error, errStr(err)))
			}
			return true, "DAE QUIC (UDP 443) 拦截已更新", 0, nil
		}
		if strings.HasPrefix(req.ID, "zbf-dae-") {
			res, code, err := dae.MutatePolicyRule(c, p6.daeBridgeConfig(), map[string]any{
				"action":  "toggle",
				"id":      req.ID,
				"enabled": req.Enabled,
			})
			if err != nil || !res.OK || code >= 400 {
				return false, "", http.StatusBadGateway, fmt.Errorf("DAE 规则切换失败: %s", firstNonEmpty(res.Message, res.Error, errStr(err)))
			}
			return true, "DAE 自定义规则已更新", 0, nil
		}
		if strings.HasPrefix(req.ID, "zbf-ros-") {
			msg, err := p6.a.sub.ros.ToggleCustomZoneRule(c, req.ID, req.Enabled)
			if err != nil {
				return false, "", http.StatusBadRequest, err
			}
			return true, msg, 0, nil
		}
		msg, err := p6.a.sub.ros.ToggleBuiltinZoneRule(c, req.ID, req.Enabled)
		if err != nil {
			return false, "", http.StatusBadRequest, err
		}
		return true, msg, 0, nil

	case "add":
		nr := req.Rule
		nr.SrcZone = strings.ToLower(strings.TrimSpace(nr.SrcZone))
		nr.DstZone = strings.ToLower(strings.TrimSpace(nr.DstZone))
		nr.Action = strings.ToLower(strings.TrimSpace(nr.Action))
		nr.Name = strings.TrimSpace(nr.Name)
		nr.Plane = strings.ToLower(strings.TrimSpace(nr.Plane))
		if !validZones[nr.SrcZone] || !validZones[nr.DstZone] || !validZbfActs[nr.Action] || nr.Name == "" {
			return false, "", http.StatusBadRequest, fmt.Errorf("无效的区域或规则参数")
		}
		if nr.Plane == "dae" {
			expr, target, err := buildDAERuleExpr(nr)
			if err != nil {
				return false, "", http.StatusBadRequest, err
			}
			var b [4]byte
			_, _ = rand.Read(b[:])
			rid := "zbf-dae-" + hex.EncodeToString(b[:])
			res, code, mErr := dae.MutatePolicyRule(c, p6.daeBridgeConfig(), map[string]any{
				"action":  "upsert",
				"id":      rid,
				"expr":    expr,
				"target":  target,
				"comment": nr.Name,
				"enabled": true,
			})
			if mErr != nil || !res.OK || code >= 400 {
				return false, "", http.StatusBadRequest, fmt.Errorf("DAE 新增规则失败: %s", firstNonEmpty(res.Message, res.Error, errStr(mErr)))
			}
			return true, "已在 DAE 新增规则并校验重载", 0, nil
		}
		_, msg, err := p6.a.sub.ros.AddCustomZoneRule(c, routeros.CustomZoneRuleSpec{
			SrcZone:   nr.SrcZone,
			DstZone:   nr.DstZone,
			Name:      nr.Name,
			Action:    nr.Action,
			ProtoPort: nr.ProtoPort,
			SourceIP:  nr.SourceIP,
			TargetIP:  nr.TargetIP,
		})
		if err != nil {
			return false, "", http.StatusBadRequest, err
		}
		return true, msg, 0, nil

	case "delete":
		if strings.HasPrefix(req.ID, "zbf-dae-") {
			res, code, err := dae.MutatePolicyRule(c, p6.daeBridgeConfig(), map[string]any{
				"action": "delete",
				"id":     req.ID,
			})
			if err != nil || !res.OK || code >= 400 {
				return false, "", http.StatusBadRequest, fmt.Errorf("DAE 删除规则失败: %s", firstNonEmpty(res.Message, res.Error, errStr(err)))
			}
			return true, "已从 DAE 删除自定义规则", 0, nil
		}
		if strings.HasPrefix(req.ID, "zbf-ros-") {
			msg, err := p6.a.sub.ros.DeleteCustomZoneRule(c, req.ID)
			if err != nil {
				return false, "", http.StatusBadRequest, err
			}
			return true, msg, 0, nil
		}
		return false, "", http.StatusForbidden, fmt.Errorf("内置基础规则不可删除，可关闭开关停用")
	default:
		return false, "", http.StatusBadRequest, fmt.Errorf("未知操作")
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
