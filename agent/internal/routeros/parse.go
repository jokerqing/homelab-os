package routeros

import (
	"strconv"
	"strings"
)

func parseBool(s string) bool {
	return strings.EqualFold(strings.TrimSpace(s), "true") || strings.TrimSpace(s) == "yes"
}

func parseUint64(s string) (uint64, bool) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(s), " ", "")
	if cleaned == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(cleaned, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseFloat(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func stripCIDR(addr string) string {
	s := strings.TrimSpace(addr)
	if ip, _, ok := strings.Cut(s, "/"); ok {
		return strings.TrimSpace(ip)
	}
	return s
}

// parseDurationSec parses RouterOS duration strings like "1w6h24m53s", "3d21h37m45s", or "45s".
func parseDurationSec(raw string) int64 {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "never" || s == "none" {
		return 0
	}
	var total int64
	var num int64
	hasNum := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= '0' && ch <= '9' {
			num = num*10 + int64(ch-'0')
			hasNum = true
			continue
		}
		if !hasNum {
			continue
		}
		switch ch {
		case 'w':
			total += num * 7 * 86400
		case 'd':
			total += num * 86400
		case 'h':
			total += num * 3600
		case 'm':
			total += num * 60
		case 's':
			total += num
		}
		num = 0
		hasNum = false
	}
	return total
}

// parseLinkRateMbps parses RouterOS rate strings such as "2.5Gbps", "1Gbps", "100Mbps", or "2.5G-baseT".
func parseLinkRateMbps(raw string) (int, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "none" || s == "unknown" {
		return 0, false
	}
	if idx := strings.IndexByte(s, '-'); idx > 0 {
		s = s[:idx]
	}
	switch {
	case strings.HasSuffix(s, "gbps"):
		val, err := strconv.ParseFloat(strings.TrimSuffix(s, "gbps"), 64)
		if err != nil || val <= 0 {
			return 0, false
		}
		return int(val*1000 + 0.5), true
	case strings.HasSuffix(s, "g"):
		val, err := strconv.ParseFloat(strings.TrimSuffix(s, "g"), 64)
		if err != nil || val <= 0 {
			return 0, false
		}
		return int(val*1000 + 0.5), true
	case strings.HasSuffix(s, "mbps"):
		val, err := strconv.ParseFloat(strings.TrimSuffix(s, "mbps"), 64)
		if err != nil || val <= 0 {
			return 0, false
		}
		return int(val + 0.5), true
	case strings.HasSuffix(s, "m"):
		val, err := strconv.ParseFloat(strings.TrimSuffix(s, "m"), 64)
		if err != nil || val <= 0 {
			return 0, false
		}
		return int(val + 0.5), true
	case strings.HasSuffix(s, "kbps"):
		val, err := strconv.ParseFloat(strings.TrimSuffix(s, "kbps"), 64)
		if err != nil || val <= 0 {
			return 0, false
		}
		if val < 1000 {
			return 1, true
		}
		return int(val/1000 + 0.5), true
	default:
		return 0, false
	}
}

func splitAddrPort(addrField, portField string) (string, uint16) {
	p := uint16(0)
	if strings.TrimSpace(portField) != "" {
		if v, ok := parseUint64(portField); ok && v <= 65535 {
			p = uint16(v)
		}
	}
	s := strings.TrimSpace(addrField)
	if s == "" {
		return "", p
	}
	if p == 0 && strings.Count(s, ":") == 1 {
		host, pStr, ok := strings.Cut(s, ":")
		if ok {
			if v, vok := parseUint64(pStr); vok && v <= 65535 {
				return strings.TrimSpace(host), uint16(v)
			}
		}
	}
	return s, p
}
