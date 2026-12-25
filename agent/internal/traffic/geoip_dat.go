package traffic

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"homelab-agent/internal/config"
)

const maxGeoIPDatBytes = 48 << 20

type geoIPv4Range struct {
	start  uint32
	end    uint32
	maxEnd uint32
	code   [2]byte
}

type geoIPv6Range struct {
	startHi  uint64
	startLo  uint64
	endHi    uint64
	endLo    uint64
	maxEndHi uint64
	maxEndLo uint64
	code     [2]byte
}

func isValidISO2(code string) bool {
	if len(code) != 2 {
		return false
	}
	a, b := code[0], code[1]
	if a < 'A' || a > 'Z' || b < 'A' || b > 'Z' {
		return false
	}
	switch code {
	case "ZZ", "XX", "EU", "AP", "UN", "AC", "CP", "DG", "EA", "IC", "TA":
		return false
	}
	return true
}

func cmpU128(aHi, aLo, bHi, bLo uint64) int {
	if aHi < bHi {
		return -1
	}
	if aHi > bHi {
		return 1
	}
	if aLo < bLo {
		return -1
	}
	if aLo > bLo {
		return 1
	}
	return 0
}

func readGeoIPDat(path string) *countryResolver {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > maxGeoIPDatBytes {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return readGeoIPDatBytes(data)
}

func readGeoIPDatBytes(data []byte) *countryResolver {
	if len(data) == 0 || len(data) > maxGeoIPDatBytes {
		return nil
	}
	var v4 []geoIPv4Range
	var v6 []geoIPv6Range
	pos := 0
	for pos < len(data) {
		tag, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return nil
		}
		pos += n
		fieldNum, wireType := tag>>3, tag&7
		if fieldNum == 1 && wireType == 2 {
			ln, lnBytes := binary.Uvarint(data[pos:])
			if lnBytes <= 0 || int(ln) < 0 || pos+lnBytes+int(ln) > len(data) {
				return nil
			}
			pos += lnBytes
			if !parseGeoIPEntry(data[pos:pos+int(ln)], &v4, &v6) {
				return nil
			}
			pos += int(ln)
			continue
		}
		next, ok := skipProtoField(data, pos, wireType)
		if !ok {
			return nil
		}
		pos = next
	}
	if len(v4) == 0 && len(v6) == 0 {
		return nil
	}
	buildV4Index(v4)
	buildV6Index(v6)
	return &countryResolver{
		lookup: func(ip netip.Addr) string {
			ip = ip.Unmap()
			if ip.Is4() {
				b := ip.As4()
				return lookupV4(v4, binary.BigEndian.Uint32(b[:]))
			}
			if ip.Is6() {
				b := ip.As16()
				return lookupV6(v6, binary.BigEndian.Uint64(b[:8]), binary.BigEndian.Uint64(b[8:]))
			}
			return ""
		},
	}
}

func skipProtoField(data []byte, pos int, wireType uint64) (int, bool) {
	switch wireType {
	case 0:
		_, n := binary.Uvarint(data[pos:])
		if n <= 0 {
			return 0, false
		}
		return pos + n, true
	case 1:
		if pos+8 > len(data) {
			return 0, false
		}
		return pos + 8, true
	case 2:
		ln, n := binary.Uvarint(data[pos:])
		if n <= 0 || int(ln) < 0 || pos+n+int(ln) > len(data) {
			return 0, false
		}
		return pos + n + int(ln), true
	case 5:
		if pos+4 > len(data) {
			return 0, false
		}
		return pos + 4, true
	default:
		return 0, false
	}
}

func parseGeoIPEntry(entry []byte, v4 *[]geoIPv4Range, v6 *[]geoIPv6Range) bool {
	var code string
	var cidrs [][]byte
	pos := 0
	for pos < len(entry) {
		tag, n := binary.Uvarint(entry[pos:])
		if n <= 0 {
			return false
		}
		pos += n
		fieldNum, wireType := tag>>3, tag&7
		if wireType == 2 {
			ln, lnBytes := binary.Uvarint(entry[pos:])
			if lnBytes <= 0 || int(ln) < 0 || pos+lnBytes+int(ln) > len(entry) {
				return false
			}
			pos += lnBytes
			chunk := entry[pos : pos+int(ln)]
			pos += int(ln)
			if fieldNum == 1 {
				code = strings.ToUpper(strings.TrimSpace(string(chunk)))
			} else if fieldNum == 2 {
				cidrs = append(cidrs, chunk)
			}
			continue
		}
		next, ok := skipProtoField(entry, pos, wireType)
		if !ok {
			return false
		}
		pos = next
	}
	if !isValidISO2(code) {
		return true
	}
	var cc [2]byte
	cc[0], cc[1] = code[0], code[1]
	for _, raw := range cidrs {
		appendGeoIPCIDR(raw, cc, v4, v6)
	}
	return true
}

func appendGeoIPCIDR(raw []byte, cc [2]byte, v4 *[]geoIPv4Range, v6 *[]geoIPv6Range) {
	var ipBytes []byte
	var prefix uint64
	hasPrefix := false
	pos := 0
	for pos < len(raw) {
		tag, n := binary.Uvarint(raw[pos:])
		if n <= 0 {
			return
		}
		pos += n
		fieldNum, wireType := tag>>3, tag&7
		if fieldNum == 1 && wireType == 2 {
			ln, lnBytes := binary.Uvarint(raw[pos:])
			if lnBytes <= 0 || int(ln) < 0 || pos+lnBytes+int(ln) > len(raw) {
				return
			}
			pos += lnBytes
			ipBytes = raw[pos : pos+int(ln)]
			pos += int(ln)
		} else if fieldNum == 2 && wireType == 0 {
			v, vn := binary.Uvarint(raw[pos:])
			if vn <= 0 {
				return
			}
			prefix = v
			hasPrefix = true
			pos += vn
		} else {
			next, ok := skipProtoField(raw, pos, wireType)
			if !ok {
				return
			}
			pos = next
		}
	}
	if !hasPrefix {
		return
	}
	if len(ipBytes) == 4 && prefix <= 32 {
		ip := binary.BigEndian.Uint32(ipBytes)
		var mask uint32
		if prefix > 0 {
			mask = ^uint32(0) << (32 - prefix)
		}
		start := ip & mask
		*v4 = append(*v4, geoIPv4Range{start: start, end: start | ^mask, code: cc})
	} else if len(ipBytes) == 16 && prefix <= 128 {
		hi := binary.BigEndian.Uint64(ipBytes[:8])
		lo := binary.BigEndian.Uint64(ipBytes[8:])
		var mHi, mLo uint64
		if prefix >= 64 {
			mHi = ^uint64(0)
			if prefix > 64 {
				mLo = ^uint64(0) << (128 - prefix)
			}
		} else if prefix > 0 {
			mHi = ^uint64(0) << (64 - prefix)
		}
		sHi, sLo := hi&mHi, lo&mLo
		*v6 = append(*v6, geoIPv6Range{startHi: sHi, startLo: sLo, endHi: sHi | ^mHi, endLo: sLo | ^mLo, code: cc})
	}
}

func buildV4Index(ranges []geoIPv4Range) {
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].start != ranges[j].start {
			return ranges[i].start < ranges[j].start
		}
		return ranges[i].end < ranges[j].end
	})
	var maxEnd uint32
	for i := range ranges {
		if ranges[i].end > maxEnd {
			maxEnd = ranges[i].end
		}
		ranges[i].maxEnd = maxEnd
	}
}

func lookupV4(ranges []geoIPv4Range, ip uint32) string {
	idx := sort.Search(len(ranges), func(i int) bool { return ranges[i].start > ip }) - 1
	bestSpan := ^uint32(0)
	var found [2]byte
	hit := false
	for i := idx; i >= 0; i-- {
		if ranges[i].maxEnd < ip {
			break
		}
		if ranges[i].start <= ip && ip <= ranges[i].end {
			span := ranges[i].end - ranges[i].start
			if !hit || span < bestSpan {
				bestSpan = span
				found = ranges[i].code
				hit = true
				if span == 0 {
					break
				}
			}
		}
	}
	if !hit {
		return ""
	}
	return string(found[:])
}

func buildV6Index(ranges []geoIPv6Range) {
	sort.Slice(ranges, func(i, j int) bool {
		if c := cmpU128(ranges[i].startHi, ranges[i].startLo, ranges[j].startHi, ranges[j].startLo); c != 0 {
			return c < 0
		}
		return cmpU128(ranges[i].endHi, ranges[i].endLo, ranges[j].endHi, ranges[j].endLo) < 0
	})
	var mHi, mLo uint64
	for i := range ranges {
		if cmpU128(ranges[i].endHi, ranges[i].endLo, mHi, mLo) > 0 {
			mHi, mLo = ranges[i].endHi, ranges[i].endLo
		}
		ranges[i].maxEndHi, ranges[i].maxEndLo = mHi, mLo
	}
}

func lookupV6(ranges []geoIPv6Range, hi, lo uint64) string {
	idx := sort.Search(len(ranges), func(i int) bool {
		return cmpU128(ranges[i].startHi, ranges[i].startLo, hi, lo) > 0
	}) - 1
	for i := idx; i >= 0; i-- {
		if cmpU128(ranges[i].maxEndHi, ranges[i].maxEndLo, hi, lo) < 0 {
			break
		}
		if cmpU128(ranges[i].startHi, ranges[i].startLo, hi, lo) <= 0 &&
			cmpU128(hi, lo, ranges[i].endHi, ranges[i].endLo) <= 0 {
			return string(ranges[i].code[:])
		}
	}
	return ""
}

// SyncDAEGeoIP fetches geoip.dat from the DAE bridge using If-Modified-Since,
// verifies it parses as a valid V2Ray GeoIPList, and atomically replaces destPath.
func SyncDAEGeoIP(
	ctx context.Context,
	destPath string,
	fetch func(ctx context.Context, ifModifiedSince string) ([]byte, time.Time, int, error),
) error {
	var ims string
	if st, err := os.Stat(destPath); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		ims = st.ModTime().UTC().Format(httpTimeFormat)
	}
	data, lastMod, status, err := fetch(ctx, ims)
	if err != nil {
		return err
	}
	if status == 304 {
		return nil
	}
	if status != 200 {
		return fmt.Errorf("geoip sync status %d", status)
	}
	if len(data) == 0 || len(data) > maxGeoIPDatBytes || readGeoIPDatBytes(data) == nil {
		return fmt.Errorf("geoip payload invalid")
	}
	if existing, err := os.ReadFile(destPath); err == nil && bytes.Equal(existing, data) {
		return nil
	}
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".geoip-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if !lastMod.IsZero() {
		_ = os.Chtimes(tmpName, lastMod, lastMod)
	}
	return os.Rename(tmpName, destPath)
}

const httpTimeFormat = "Mon, 02 Jan 2006 15:04:05 GMT"

// inferProxyExitCountry maps a proxy egress or chain label to an ISO-2 exit country code.
// Priority: 1) explicit Unicode flag pair, 2) site linkTopology.nodes proxyNodes -> countryCode,
// 3) unambiguous DAE policy group / subscription group names.
func inferProxyExitCountry(egress, chain string, site *config.SiteConfig) string {
	if c := extractFlagCountry(egress); c != "" {
		return c
	}
	if c := extractFlagCountry(chain); c != "" {
		return c
	}
	key := strings.ToLower(strings.TrimSpace(egress))
	if key == "" {
		return ""
	}
	if site != nil {
		for _, node := range site.LinkTopology.Nodes {
			if !isValidISO2(node.CountryCode) {
				continue
			}
			for _, pn := range node.ProxyNodes {
				if strings.EqualFold(strings.TrimSpace(pn), key) {
					return strings.ToUpper(node.CountryCode)
				}
			}
		}
	}
	switch key {
	case "hk-o", "hk":
		return "HK"
	case "us-o", "us", "cf", "emby":
		return "US"
	case "jp", "sub_jp":
		return "JP"
	case "tw", "sub_tw":
		return "TW"
	case "sg", "sub_sg":
		return "SG"
	case "sub_uk":
		return "GB"
	case "sub_de":
		return "DE"
	case "sub_kr":
		return "KR"
	case "sub_ca":
		return "CA"
	case "sub_au":
		return "AU"
	case "sub_fr":
		return "FR"
	}
	return ""
}
