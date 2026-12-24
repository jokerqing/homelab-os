#!/usr/bin/env python3
"""Honk-inspired Clash + Native API bridge for production dae (v2.x) on Linux.

Exposes read-only telemetry, active DNS-enriched connections, node latency probes,
safe group pinning (with backup + dae validate + reload + TCX verification + rollback),
and operational actions (validate, reload, suspend, resume, update_subs, update_geodata).
Never exposes node credentials, UUIDs, or subscription URLs.
"""

from __future__ import annotations

import argparse
import base64
import concurrent.futures
import datetime as dt
import hmac
import http.server
import ipaddress
import json
import os
import pathlib
import re
import select
import shutil
import socket
import struct
import subprocess
import tempfile
import threading
import time
import urllib.parse
from typing import Any

AUTO_OPTION = "AUTO (min_avg10)"
INTERNAL_SPEEDTEST_GROUP = "speedtest"
INTERNAL_PROBE_PREFIX = "probe_"
INTERNAL_SPEEDTEST_DSCP = 49
GROUP_DSCP_BASE = 32


def is_internal_group(name: str) -> bool:
    return name == INTERNAL_SPEEDTEST_GROUP or name.startswith(INTERNAL_PROBE_PREFIX)
DEFAULT_GROUP_DSCP_MAP: dict[str, int] = {
    "jp": 33,
    "tw": 34,
    "hk-o": 35,
    "us": 36,
    "us-o": 37,
    "CF": 38,
    "EMBY": 39,
    "sub_uk": 40,
    "sub_jp": 41,
    "sub_tw": 42,
    "sub_de": 43,
    "sub_kr": 44,
    "sub_ca": 45,
    "sub_au": 46,
    "sub_fr": 47,
    "sub_sg": 48,
    INTERNAL_SPEEDTEST_GROUP: INTERNAL_SPEEDTEST_DSCP,
}


def is_internal_dscp_rule(expr: str) -> bool:
    return "pname(python3)" in expr and "dscp(" in expr


def dae_filter_matches_leaf(gbody: str, leaf_name: str) -> bool:
    for line in gbody.splitlines():
        s = line.strip()
        if not s.startswith("filter:"):
            continue
        f_raw = s.split(":", 1)[1].strip()
        m = re.match(r"^name\(\s*['\"]?([^'\")]+)['\"]?\s*\)$", f_raw)
        if m and m.group(1).strip() == leaf_name:
            return True
    return False


def utc_iso() -> str:
    return dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_latency_ms(raw: str) -> int:
    s = raw.strip().lower()
    m = re.match(r"^(\d+(?:\.\d+)?)\s*(ms|s)$", s)
    if not m:
        return 0
    val = float(m.group(1))
    return int(round(val * 1000)) if m.group(2) == "s" else int(round(val))


def find_matching_brace(text: str, open_idx: int) -> int:
    depth = 0
    quote: str | None = None
    i = open_idx
    while i < len(text):
        ch = text[i]
        if quote:
            if ch == "\\":
                i += 2
                continue
            if ch == quote:
                quote = None
        else:
            if ch in ("'", '"'):
                quote = ch
            elif ch == "#":
                nl = text.find("\n", i)
                if nl == -1:
                    return -1
                i = nl
            elif ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
                if depth == 0:
                    return i
        i += 1
    return -1


def extract_block(text: str, keyword: str) -> tuple[int, int, str] | None:
    m = re.search(rf"(?m)^{re.escape(keyword)}\s*\{{", text)
    if not m:
        return None
    open_idx = text.find("{", m.start())
    close_idx = find_matching_brace(text, open_idx)
    if close_idx == -1:
        return None
    return m.start(), close_idx + 1, text[open_idx + 1 : close_idx]


def parse_node_uri(uri: str, fallback_name: str = "") -> dict[str, Any] | None:
    uri = uri.strip()
    if "://" not in uri:
        return None
    scheme, rest = uri.split("://", 1)
    scheme = scheme.lower()
    name = fallback_name
    if "#" in rest:
        rest, frag = rest.split("#", 1)
        frag_name = urllib.parse.unquote(frag).strip()
        if frag_name:
            name = frag_name
    host = ""
    port = 0
    sni = ""
    if scheme == "vmess":
        try:
            pad = rest.strip() + "=" * (-len(rest.strip()) % 4)
            obj = json.loads(base64.b64decode(pad).decode("utf-8", "ignore"))
            name = name or str(obj.get("ps") or "vmess-node")
            host = str(obj.get("add") or "")
            port = int(obj.get("port") or 0)
            sni = str(obj.get("sni") or host)
        except Exception:
            return None
    else:
        parsed = urllib.parse.urlparse(f"{scheme}://{rest}")
        host = parsed.hostname or ""
        try:
            port = parsed.port or 0
        except ValueError:
            port = 0
        qs = urllib.parse.parse_qs(parsed.query)
        sni = (qs.get("sni") or [""])[0] or host
    if not name:
        return None
    proto_map = {
        "vless": "VLESS",
        "vmess": "VMess",
        "trojan": "Trojan",
        "ss": "Shadowsocks",
        "socks5": "SOCKS5",
        "hysteria2": "Hysteria2",
        "hy2": "Hysteria2",
    }
    return {
        "name": name,
        "type": proto_map.get(scheme, scheme.upper()),
        "scheme": scheme,
        "host": host,
        "port": port,
        "sni": sni,
    }


def load_sub_file(tag: str, raw_path: str, base_dir: pathlib.Path) -> tuple[list[dict[str, Any]], str]:
    p = pathlib.Path(raw_path)
    if not p.is_absolute():
        p = base_dir / p
    if not p.exists():
        return [], ""
    mtime = dt.datetime.fromtimestamp(p.stat().st_mtime, dt.timezone.utc).strftime("%Y-%m-%d %H:%M")
    raw = p.read_text(encoding="utf-8", errors="ignore").strip()
    if not raw:
        return [], mtime
    dec = ""
    if "://" in raw:
        dec = raw
    else:
        cleaned = re.sub(r"\s+", "", raw)
        pad = cleaned + "=" * (-len(cleaned) % 4)
        for fn in (base64.b64decode, base64.urlsafe_b64decode):
            try:
                t = fn(pad).decode("utf-8", "ignore")
                if "://" in t:
                    dec = t
                    break
            except Exception:
                continue
    nodes: list[dict[str, Any]] = []
    for line in dec.splitlines():
        line = line.strip()
        if "://" not in line:
            continue
        info = parse_node_uri(line)
        if info:
            info["subtag"] = tag
            info["selfHosted"] = False
            nodes.append(info)
    return nodes, mtime


def match_filter_expr(expr: str, node: dict[str, Any]) -> bool:
    parts = [p.strip() for p in expr.split("&&") if p.strip()]
    for part in parts:
        negate = False
        if part.startswith("!"):
            negate = True
            part = part[1:].strip()
        ok = False
        m_sub = re.match(r"^subtag\(\s*['\"]?([^'\")]+)['\"]?\s*\)$", part)
        m_kw = re.match(r"^name\(\s*keyword\s*:\s*['\"]([^'\"]+)['\"]\s*\)$", part)
        m_re = re.match(r"^name\(\s*regex\s*:\s*['\"]([^'\"]+)['\"]\s*\)$", part)
        m_nm = re.match(r"^name\(\s*([^)]+)\s*\)$", part)
        if m_sub:
            ok = node.get("subtag", "") == m_sub.group(1).strip()
        elif m_kw:
            ok = m_kw.group(1).lower() in node["name"].lower()
        elif m_re:
            try:
                ok = re.search(m_re.group(1), node["name"]) is not None
            except re.error:
                ok = False
        elif m_nm:
            wanted = [x.strip().strip("'\"") for x in m_nm.group(1).split(",") if x.strip()]
            ok = node["name"] in wanted
        else:
            ok = False
        if negate:
            ok = not ok
        if not ok:
            return False
    return bool(parts)


def parse_dae_config(cfg_path: pathlib.Path) -> dict[str, Any]:
    text = cfg_path.read_text(encoding="utf-8", errors="ignore")
    base_dir = cfg_path.parent

    # Global
    global_cfg: dict[str, str] = {}
    gb = extract_block(text, "global")
    if gb:
        for line in gb[2].splitlines():
            s = line.strip()
            if not s or s.startswith("#") or ":" not in s:
                continue
            k, v = s.split(":", 1)
            global_cfg[k.strip()] = v.strip().strip("'\"")

    # Subscriptions
    subs: dict[str, dict[str, Any]] = {}
    sb = extract_block(text, "subscription")
    all_nodes: dict[str, dict[str, Any]] = {}
    sub_nodes: list[dict[str, Any]] = []
    if sb:
        for m in re.finditer(r"(?m)^\s*([\w-]+)\s*:\s*['\"]file://([^'\"]+)['\"]", sb[2]):
            tag, fpath = m.group(1), m.group(2)
            loaded, mtime = load_sub_file(tag, fpath, base_dir)
            subs[tag] = {"id": tag, "count": len(loaded), "updatedAt": mtime}
            sub_nodes.extend(loaded)
            for n in loaded:
                all_nodes.setdefault(n["name"], n)

    # Self-hosted inline nodes
    self_nodes: list[dict[str, Any]] = []
    nb = extract_block(text, "node")
    if nb:
        for line in nb[2].splitlines():
            s = line.strip()
            if not s or s.startswith("#"):
                continue
            m = re.match(r'^([\w.-]+)\s*:\s*[\'"]([^\'"]+)[\'"]', s)
            if not m:
                continue
            n_name, uri = m.group(1), m.group(2)
            info = parse_node_uri(uri, fallback_name=n_name)
            if info:
                info["name"] = n_name
                info["subtag"] = ""
                info["selfHosted"] = True
                self_nodes.append(info)
                all_nodes[n_name] = info

    pool = self_nodes + sub_nodes

    # Groups
    groups: list[dict[str, Any]] = []
    grb = extract_block(text, "group")
    if grb:
        body = grb[2]
        pos = 0
        while pos < len(body):
            m = re.search(r"(?m)^\s*([\w-]+)\s*\{", body[pos:])
            if not m:
                break
            gname = m.group(1)
            open_idx = body.find("{", pos + m.start())
            close_idx = find_matching_brace(body, open_idx)
            if close_idx == -1:
                break
            gbody = body[open_idx + 1 : close_idx]
            pos = close_idx + 1

            filters: list[tuple[str, int]] = []
            policy = "min_avg10"
            orig_policy = ""
            check_interval = global_cfg.get("check_interval", "30s")
            for line in gbody.splitlines():
                s = line.strip()
                if s.startswith("# homelab-orig-policy:"):
                    orig_policy = s.split(":", 1)[1].strip()
                    continue
                if not s or s.startswith("#"):
                    continue
                if s.startswith("filter:"):
                    f_raw = s.split(":", 1)[1].strip()
                    bias = 0
                    mb = re.search(r"\[add_latency\s*:\s*([^\]]+)\]", f_raw)
                    if mb:
                        bias = parse_latency_ms(mb.group(1))
                        f_raw = f_raw[: mb.start()].strip()
                    filters.append((f_raw, bias))
                elif s.startswith("policy:"):
                    policy = s.split(":", 1)[1].strip().strip("'\"")
                elif s.startswith("check_interval:"):
                    check_interval = s.split(":", 1)[1].strip().strip("'\"")

            seen: set[str] = set()
            candidates: list[dict[str, Any]] = []
            for fexpr, bias in filters:
                for n in pool:
                    if n["name"] in seen:
                        continue
                    if match_filter_expr(fexpr, n):
                        seen.add(n["name"])
                        candidates.append({
                            "name": n["name"],
                            "addLatencyMs": bias,
                            "selfHosted": n.get("selfHosted", False),
                        })
            pinned = False
            pinned_idx: int | None = None
            mp = re.match(r"^fixed\(\s*(\d+)\s*\)$", policy)
            if mp:
                pinned = True
                pinned_idx = int(mp.group(1))

            groups.append({
                "name": gname,
                "policy": policy,
                "origPolicy": orig_policy or "min_avg10",
                "pinned": pinned,
                "pinnedIdx": pinned_idx,
                "checkInterval": check_interval,
                "candidates": candidates,
            })

    # Routing rules
    rules: list[dict[str, Any]] = []
    rb = extract_block(text, "routing")
    if rb:
        raw_body = rb[2]
        # Join multi-line expressions until '->'
        buf = ""
        idx = 1
        for line in raw_body.splitlines():
            s = line.strip()
            if not s or s.startswith("#"):
                continue
            buf = f"{buf} {s}".strip() if buf else s
            if "->" in buf:
                lhs, rhs = buf.split("->", 1)
                rules.append({"index": idx, "expr": lhs.strip(), "target": rhs.strip()})
                idx += 1
                buf = ""

    groups_by_name = {g["name"]: g for g in groups}
    node_probe_dscp: dict[str, int] = {}
    for r in rules:
        tgt = r.get("target", "")
        expr = r.get("expr", "")
        if not tgt.startswith(INTERNAL_PROBE_PREFIX) or not is_internal_dscp_rule(expr):
            continue
        md = re.search(r"dscp\(\s*(\d+)\s*\)", expr)
        if not md:
            continue
        g = groups_by_name.get(tgt)
        cands = (g or {}).get("candidates") or []
        if len(cands) == 1:
            node_probe_dscp[cands[0]["name"]] = int(md.group(1))

    return {
        "global": global_cfg,
        "subscriptions": list(subs.values()),
        "selfNodes": self_nodes,
        "allNodes": all_nodes,
        "groups": groups,
        "rules": rules,
        "nodeProbeDscp": node_probe_dscp,
    }


def decode_dns_name(pkt: bytes, offset: int) -> tuple[str, int]:
    labels: list[str] = []
    jumped = False
    orig_next = offset
    seen: set[int] = set()
    while offset < len(pkt):
        if offset in seen:
            break
        seen.add(offset)
        length = pkt[offset]
        if length == 0:
            offset += 1
            break
        if (length & 0xC0) == 0xC0:
            if offset + 1 >= len(pkt):
                break
            ptr = ((length & 0x3F) << 8) | pkt[offset + 1]
            if not jumped:
                orig_next = offset + 2
                jumped = True
            offset = ptr
            continue
        offset += 1
        labels.append(pkt[offset : offset + length].decode("ascii", "ignore"))
        offset += length
    return ".".join(labels), (orig_next if jumped else offset)


def parse_dns_a_answers(b64_answer: str) -> list[str]:
    if not b64_answer:
        return []
    try:
        pkt = base64.b64decode(b64_answer)
        if len(pkt) < 12:
            return []
        qdcount, ancount = struct.unpack("!HH", pkt[4:8])
        pos = 12
        for _ in range(qdcount):
            _, pos = decode_dns_name(pkt, pos)
            pos += 4
        ips: list[str] = []
        for _ in range(ancount):
            if pos >= len(pkt):
                break
            _, pos = decode_dns_name(pkt, pos)
            if pos + 10 > len(pkt):
                break
            rtype, rclass, _ttl, rdlen = struct.unpack("!HHIH", pkt[pos : pos + 10])
            pos += 10
            if pos + rdlen > len(pkt):
                break
            if rtype == 1 and rclass == 1 and rdlen == 4:
                ips.append(socket.inet_ntop(socket.AF_INET, pkt[pos : pos + 4]))
            pos += rdlen
        return ips
    except Exception:
        return []


def run_cmd(cmd: list[str], timeout: int = 30) -> tuple[int, str]:
    try:
        r = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
        out = (r.stdout or "") + (("\n" + r.stderr) if r.stderr else "")
        return r.returncode, out.strip()
    except subprocess.TimeoutExpired:
        return 124, f"command timed out after {timeout}s"
    except Exception as exc:
        return 1, str(exc)


def read_proc_rss_bytes(proc_name: str) -> int:
    for p in pathlib.Path("/proc").iterdir():
        if not p.name.isdigit():
            continue
        try:
            comm = (p / "comm").read_text().strip()
            if comm != proc_name:
                continue
            status = (p / "status").read_text()
            for line in status.splitlines():
                if line.startswith("VmRSS:"):
                    parts = line.split()
                    if len(parts) >= 2:
                        return int(parts[1]) * 1024
        except Exception:
            continue
    return 0


def read_service_uptime_sec(unit: str) -> int:
    rc, out = run_cmd(["systemctl", "show", unit, "--property=ActiveEnterTimestampMonotonic", "--value"], timeout=5)
    if rc != 0 or not out.isdigit():
        return 0
    enter_us = int(out)
    if enter_us <= 0:
        return 0
    try:
        up_s = float(pathlib.Path("/proc/uptime").read_text().split()[0])
        return max(0, int(up_s - enter_us / 1e6))
    except Exception:
        return 0


def read_iface_bytes(iface: str) -> tuple[int, int]:
    base = pathlib.Path("/sys/class/net") / iface / "statistics"
    try:
        rx = int((base / "rx_bytes").read_text().strip())
        tx = int((base / "tx_bytes").read_text().strip())
        return rx, tx
    except Exception:
        return 0, 0


class DaeBridgeState:
    def __init__(self, args: argparse.Namespace):
        self.args = args
        self.cfg_path = pathlib.Path(args.dae_config)
        self.lock = threading.Lock()
        self.op_lock = threading.Lock()
        self.suspended = False
        self.parsed: dict[str, Any] = {}
        self.delays: dict[str, dict[str, Any]] = {}
        self.dns_map: dict[str, tuple[str, float]] = {}
        self.dns_offset = 0
        self.version = self._read_version()
        self.tcx: dict[str, Any] = {"tcxEquivalent": False}
        self.reload_parsed()
        self.refresh_tcx()

    def _read_version(self) -> str:
        rc, out = run_cmd(["dae", "--version"], timeout=5)
        if rc == 0 and out:
            m = re.search(r"dae version\s+(v?[\w.-]+)", out)
            if m:
                return f"dae {m.group(1)}"
        return "dae"

    def reload_parsed(self) -> None:
        parsed = parse_dae_config(self.cfg_path)
        with self.lock:
            self.parsed = parsed

    def refresh_tcx(self) -> dict[str, Any]:
        script = pathlib.Path(self.args.verify_tcx)
        if not script.exists():
            return self.tcx
        rc, out = run_cmd([str(script), self.args.iface], timeout=10)
        info: dict[str, Any] = {"tcxEquivalent": False, "tcxInterface": self.args.iface}
        for line in out.splitlines():
            if "=" in line:
                k, v = line.split("=", 1)
                k, v = k.strip(), v.strip()
                if k == "tcx_equivalent":
                    info["tcxEquivalent"] = v.lower() == "true"
                elif k == "tcx_ingress":
                    info["tcxIngress"] = v
                elif k == "tcx_egress":
                    info["tcxEgress"] = v
        if rc != 0:
            info["tcxEquivalent"] = False
        with self.lock:
            self.tcx = info
        return info

    def _read_http_headers(self, sock: socket.socket, leftover: bytes = b"") -> tuple[bytes, bytes]:
        buf = leftover
        while b"\r\n\r\n" not in buf and len(buf) < 16384:
            chunk = sock.recv(4096)
            if not chunk:
                break
            buf += chunk
        if b"\r\n\r\n" not in buf:
            return b"", buf
        head, rest = buf.split(b"\r\n\r\n", 1)
        return head, rest

    def _probe_dscp_http204(self, dscp: int, probe_ip: str) -> int:
        sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        try:
            sock.settimeout(5.0)
            sock.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
            sock.setsockopt(socket.IPPROTO_IP, socket.IP_TOS, (dscp & 0x3F) << 2)
            sock.connect((probe_ip, 80))

            t_cold = time.monotonic()
            sock.sendall(
                b"GET /generate_204 HTTP/1.1\r\n"
                b"Host: cp.cloudflare.com\r\n"
                b"User-Agent: curl/8.5.0\r\n"
                b"Connection: keep-alive\r\n\r\n"
            )
            head1, rest1 = self._read_http_headers(sock)
            status1 = head1.split(b"\r\n", 1)[0]
            if b" 204" not in status1:
                return 0
            cold_ms = max(1, int(round((time.monotonic() - t_cold) * 1000)))

            if b"connection: close" not in head1.lower():
                t0 = time.monotonic()
                sock.sendall(
                    b"GET /generate_204 HTTP/1.1\r\n"
                    b"Host: cp.cloudflare.com\r\n"
                    b"User-Agent: curl/8.5.0\r\n"
                    b"Connection: close\r\n\r\n"
                )
                head2, _ = self._read_http_headers(sock, rest1)
                status2 = head2.split(b"\r\n", 1)[0]
                if b" 204" in status2:
                    return max(1, int(round((time.monotonic() - t0) * 1000)))
            return cold_ms
        except Exception:
            return 0
        finally:
            try:
                sock.close()
            except OSError:
                pass

    def _probe_single_node(
        self,
        node: dict[str, Any],
        node_probe_dscp: dict[str, int] | None = None,
        probe_ip: str = "",
    ) -> int:
        if not self.suspended and node_probe_dscp and probe_ip and node.get("name") in node_probe_dscp:
            return self._probe_dscp_http204(int(node_probe_dscp[node["name"]]), probe_ip)
        scheme = node.get("scheme", "")
        host = node.get("host", "")
        port = int(node.get("port") or 0)
        if scheme == "socks5" and host in ("127.0.0.1", "localhost") and port > 0:
            rc, out = run_cmd([
                "curl", "-sS", "-o", "/dev/null", "-w", "%{http_code} %{time_total}",
                "--max-time", "5", "--socks5-hostname", f"{host}:{port}",
                "http://cp.cloudflare.com/generate_204",
            ], timeout=7)
            if rc == 0:
                parts = out.split()
                if len(parts) == 2 and parts[0] in ("200", "204"):
                    return max(1, int(round(float(parts[1]) * 1000)))
            return 0
        if not host or port <= 0:
            return 0
        t0 = time.monotonic()
        try:
            with socket.create_connection((host, port), timeout=2.5):
                return max(1, int(round((time.monotonic() - t0) * 1000)))
        except Exception:
            return 0

    def probe_nodes(self, names: list[str] | None = None) -> dict[str, int]:
        with self.lock:
            all_nodes = dict(self.parsed.get("allNodes", {}))
            node_probe_dscp = dict(self.parsed.get("nodeProbeDscp", {}))
        if names is None:
            target_names = sorted(n for n, info in all_nodes.items() if info.get("selfHosted"))
        else:
            target_names = [n for n in names if n in all_nodes]
        probe_ip = ""
        if not self.suspended and any(n in node_probe_dscp for n in target_names):
            dh, dp = self.args.dns_addr.rsplit(":", 1)
            probe_ip = resolve_via_dae_dns("cp.cloudflare.com", dh, int(dp)) or "162.159.135.42"
        results: dict[str, int] = {}
        with concurrent.futures.ThreadPoolExecutor(max_workers=12) as ex:
            futs = {
                ex.submit(self._probe_single_node, all_nodes[n], node_probe_dscp, probe_ip): n
                for n in target_names
            }
            for fut in concurrent.futures.as_completed(futs):
                n = futs[fut]
                try:
                    ms = fut.result()
                except Exception:
                    ms = 0
                results[n] = ms
                with self.lock:
                    self.delays[n] = {"delay": ms, "time": utc_iso()}
        return results

    def refresh_dns_map(self) -> None:
        ql = pathlib.Path(self.args.adguard_querylog)
        if not ql.exists():
            return
        try:
            size = ql.stat().st_size
            if size < self.dns_offset:
                self.dns_offset = 0
            start = max(self.dns_offset, size - 1_500_000)
            with ql.open("rb") as f:
                f.seek(start)
                if start > 0:
                    f.readline()  # discard partial line
                chunk = f.read()
                self.dns_offset = f.tell()
        except Exception:
            return
        now = time.time()
        updates: dict[str, tuple[str, float]] = {}
        for line in chunk.splitlines():
            try:
                obj = json.loads(line)
            except Exception:
                continue
            qhost = str(obj.get("QH") or "").strip().rstrip(".")
            ans = str(obj.get("Answer") or "")
            if not qhost or not ans:
                continue
            for ip in parse_dns_a_answers(ans):
                updates[ip] = (qhost, now)
        if updates:
            with self.lock:
                self.dns_map.update(updates)
                if len(self.dns_map) > 10_000:
                    oldest = sorted(self.dns_map.items(), key=lambda kv: kv[1][1])[: len(self.dns_map) - 8_000]
                    for k, _ in oldest:
                        self.dns_map.pop(k, None)

    def _group_winner(self, g: dict[str, Any], delays: dict[str, dict[str, Any]]) -> str:
        cands = g.get("candidates") or []
        if not cands:
            return "DIRECT"
        if g.get("pinned") and g.get("pinnedIdx") is not None:
            idx = int(g["pinnedIdx"])
            if 0 <= idx < len(cands):
                return cands[idx]["name"]
        best_name = cands[0]["name"]
        best_eff = 10**9
        for c in cands:
            d = delays.get(c["name"], {}).get("delay", 0)
            if d > 0:
                eff = d + int(c.get("addLatencyMs", 0))
                if eff < best_eff:
                    best_eff = eff
                    best_name = c["name"]
        return best_name

    def build_proxies_payload(self) -> dict[str, Any]:
        with self.lock:
            parsed = self.parsed
            delays = dict(self.delays)
        proxies: dict[str, Any] = {}
        all_nodes = parsed.get("allNodes", {})
        all_groups = parsed.get("groups", [])
        user_groups = [g for g in all_groups if not is_internal_group(g["name"])]
        group_names = [g["name"] for g in user_groups]
        proxies["GLOBAL"] = {
            "name": "GLOBAL",
            "type": "Selector",
            "now": group_names[0] if group_names else "DIRECT",
            "all": group_names or ["DIRECT"],
            "history": [],
            "udp": True,
        }
        proxies[AUTO_OPTION] = {
            "name": AUTO_OPTION,
            "type": "URLTest",
            "now": "",
            "all": [],
            "history": [],
            "udp": True,
            "hidden": True,
        }
        for n_name, n in all_nodes.items():
            dinfo = delays.get(n_name)
            hist = [{"time": dinfo["time"], "delay": dinfo["delay"]}] if dinfo else []
            proxies[n_name] = {
                "name": n_name,
                "type": n.get("type", "VLESS"),
                "history": hist,
                "udp": True,
                "selfHosted": bool(n.get("selfHosted")),
                "subtag": n.get("subtag", ""),
            }
        for g in user_groups:
            winner = self._group_winner(g, delays)
            dinfo = delays.get(winner)
            hist = [{"time": dinfo["time"], "delay": dinfo["delay"]}] if dinfo else []
            opts = [AUTO_OPTION] + [c["name"] for c in g["candidates"]]
            proxies[g["name"]] = {
                "name": g["name"],
                "type": "Selector",
                "now": winner,
                "all": opts,
                "history": hist,
                "udp": True,
            }
        st_group = next((g for g in all_groups if g["name"] == INTERNAL_SPEEDTEST_GROUP), None)
        if st_group is not None:
            cur_leaf = st_group["candidates"][0]["name"] if st_group.get("candidates") else ""
            ordered_leaves = [k for k, v in all_nodes.items() if v.get("selfHosted")] + [
                k for k, v in all_nodes.items() if not v.get("selfHosted")
            ]
            proxies[INTERNAL_SPEEDTEST_GROUP] = {
                "name": INTERNAL_SPEEDTEST_GROUP,
                "type": "Selector",
                "now": cur_leaf,
                "all": ordered_leaves,
                "history": [],
                "udp": True,
                "hidden": True,
            }
        return {"proxies": proxies}

    def build_connections_payload(self) -> dict[str, Any]:
        self.refresh_dns_map()
        rx, tx = read_iface_bytes(self.args.iface)
        mem = read_proc_rss_bytes("dae")
        conns: list[dict[str, Any]] = []
        with self.lock:
            dns_map = dict(self.dns_map)
            parsed = self.parsed
        all_nodes = dict(parsed.get("allNodes", {}))
        node_to_group: dict[str, str] = {}
        for g in parsed.get("groups", []):
            gname = g.get("name", "")
            if is_internal_group(gname):
                continue
            for c in g.get("candidates") or []:
                cname = c.get("name", "")
                if cname and cname not in node_to_group:
                    node_to_group[cname] = gname
        ep_to_node: dict[tuple[str, int], str] = {}
        sidecar_node = ""
        for n_name, n in all_nodes.items():
            host = str(n.get("host") or "").strip("[]")
            port = int(n.get("port") or 0)
            if n.get("scheme") == "socks5" and host in ("127.0.0.1", "localhost") and not sidecar_node:
                sidecar_node = n_name
            if host and port > 0 and (host, port) not in ep_to_node:
                ep_to_node[(host, port)] = n_name
        rc, out = run_cmd(["ss", "-tnp", "state", "established"], timeout=4)
        if rc == 0:
            for idx, line in enumerate(out.splitlines()[1:]):
                if "dae" not in line and "sing-box" not in line:
                    continue
                cols = line.split()
                if len(cols) < 4:
                    continue
                local_ep, peer_ep = cols[2], cols[3]
                if ":" not in local_ep or ":" not in peer_ep:
                    continue
                src_ip, src_port = local_ep.rsplit(":", 1)
                dst_ip, dst_port = peer_ep.rsplit(":", 1)
                src_ip = src_ip.strip("[]")
                dst_ip = dst_ip.strip("[]")
                if dst_ip in ("127.0.0.1", "::1") or src_ip in ("127.0.0.1", "::1"):
                    continue
                host = dns_map.get(dst_ip, ("", 0.0))[0]
                proc = "sing-box" if "sing-box" in line else "dae"
                matched_node = ep_to_node.get((dst_ip, int(dst_port))) if dst_port.isdigit() else None
                if matched_node is None and proc == "sing-box" and sidecar_node and dst_port in ("443", "8443"):
                    matched_node = sidecar_node
                if matched_node:
                    grp = node_to_group.get(matched_node, "DAE")
                    chains = [matched_node, grp] if matched_node != grp else [grp]
                    rule = f"group({grp})"
                else:
                    grp = "DIRECT" if proc == "dae" else "Sidecar"
                    chains = [grp]
                    rule = "direct" if proc == "dae" else "sidecar"
                conns.append({
                    "id": f"dae-{idx}-{dst_port}",
                    "metadata": {
                        "network": "tcp",
                        "type": "eBPF/TCX" if proc == "dae" else "Sidecar",
                        "sourceIP": src_ip,
                        "sourcePort": src_port,
                        "destinationIP": dst_ip,
                        "destinationPort": dst_port,
                        "host": host,
                        "process": proc,
                    },
                    "upload": 0,
                    "download": 0,
                    "start": utc_iso(),
                    "chains": chains,
                    "rule": rule,
                    "rulePayload": host or dst_ip,
                })
                if len(conns) >= 120:
                    break
        return {
            "downloadTotal": rx,
            "uploadTotal": tx,
            "memory": mem,
            "connections": conns,
        }

    def build_providers_proxies(self) -> dict[str, Any]:
        with self.lock:
            subs = list(self.parsed.get("subscriptions", []))
            all_nodes = dict(self.parsed.get("allNodes", {}))
            delays = dict(self.delays)
        providers: dict[str, Any] = {}
        for sub in subs:
            plist = []
            for n_name, n in all_nodes.items():
                if n.get("subtag") != sub["id"]:
                    continue
                dinfo = delays.get(n_name)
                plist.append({
                    "name": n_name,
                    "type": n.get("type", "Trojan"),
                    "history": [{"time": dinfo["time"], "delay": dinfo["delay"]}] if dinfo else [],
                })
            providers[sub["id"]] = {
                "name": sub["id"],
                "type": "Proxy",
                "vehicleType": "HTTP",
                "proxies": plist,
                "updatedAt": sub.get("updatedAt", ""),
            }
        return {"providers": providers}

    def build_providers_rules(self) -> dict[str, Any]:
        with self.lock:
            rule_count = sum(1 for r in self.parsed.get("rules", []) if not is_internal_dscp_rule(r.get("expr", "")))
        providers: dict[str, Any] = {
            "dae-routing": {
                "name": "dae-routing",
                "behavior": "classical",
                "ruleCount": rule_count,
                "updatedAt": dt.datetime.fromtimestamp(self.cfg_path.stat().st_mtime, dt.timezone.utc).strftime("%Y-%m-%d %H:%M"),
            }
        }
        for fname, label in (("geoip.dat", "dae-geoip"), ("geosite.dat", "dae-geosite")):
            fp = self.cfg_path.parent / fname
            if fp.exists():
                providers[label] = {
                    "name": label,
                    "behavior": "ipcidr" if "geoip" in fname else "domain",
                    "ruleCount": 1,
                    "updatedAt": dt.datetime.fromtimestamp(fp.stat().st_mtime, dt.timezone.utc).strftime("%Y-%m-%d %H:%M"),
                }
        return {"providers": providers}

    def build_status_payload(self) -> dict[str, Any]:
        self.refresh_tcx()
        with self.lock:
            parsed = self.parsed
            delays = dict(self.delays)
            tcx = dict(self.tcx)
            suspended = self.suspended
        quality = {}
        qp = pathlib.Path(self.args.quality_status)
        if qp.exists():
            try:
                quality = json.loads(qp.read_text(encoding="utf-8"))
            except Exception:
                quality = {}
        geo_info: dict[str, Any] = {}
        for fname, key in (("geoip.dat", "geoip"), ("geosite.dat", "geosite")):
            fp = self.cfg_path.parent / fname
            if fp.exists():
                st = fp.stat()
                geo_info[f"{key}SizeMb"] = round(st.st_size / (1024 * 1024), 1)
                geo_info[f"{key}UpdatedAt"] = dt.datetime.fromtimestamp(st.st_mtime, dt.timezone.utc).strftime("%Y-%m-%d %H:%M")

        rc_sb, out_sb = run_cmd(["systemctl", "is-active", "sing-box-sidecar.service"], timeout=4)
        rc_ag, out_ag = run_cmd(["systemctl", "is-active", "adguardhome.service"], timeout=4)
        rc_dae, out_dae = run_cmd(["systemctl", "is-active", "dae.service"], timeout=4)

        groups_out = []
        for g in parsed.get("groups", []):
            if is_internal_group(g["name"]):
                continue
            winner = self._group_winner(g, delays)
            cands = []
            for c in g["candidates"]:
                d = delays.get(c["name"], {}).get("delay", 0)
                bias = int(c.get("addLatencyMs", 0))
                cands.append({
                    "name": c["name"],
                    "delayMs": d if d > 0 else None,
                    "addLatencyMs": bias,
                    "effectiveMs": (d + bias) if d > 0 else None,
                    "selfHosted": bool(c.get("selfHosted")),
                })
            groups_out.append({
                "name": g["name"],
                "policy": g["policy"],
                "pinned": bool(g["pinned"]),
                "selected": winner,
                "checkInterval": g["checkInterval"],
                "candidates": cands,
            })

        return {
            "ok": True,
            "version": self.version,
            "online": rc_dae == 0 and out_dae.strip() == "active",
            "suspended": suspended,
            "datapath": "eBPF/TCX",
            "tcxInterface": tcx.get("tcxInterface", self.args.iface),
            "tcxEquivalent": bool(tcx.get("tcxEquivalent")),
            "tcxIngress": tcx.get("tcxIngress", ""),
            "tcxEgress": tcx.get("tcxEgress", ""),
            "memoryMb": round(read_proc_rss_bytes("dae") / (1024 * 1024), 1),
            "uptimeSec": read_service_uptime_sec("dae.service"),
            "dns": {
                "daeListen": parsed.get("global", {}).get("fallback_resolver", "127.0.0.1:5333"),
                "kixdnsOk": bool(quality.get("kixdns_ok", False)),
                "adguardOk": rc_ag == 0 and out_ag.strip() == "active",
                "egressIp": quality.get("egress_ip", ""),
            },
            "sidecar": {
                "singboxActive": rc_sb == 0 and out_sb.strip() == "active",
                "drCdnPort": 10846,
                "lanV6Socks": 10811,
                "iphoneTproxy": 2500,
            },
            "quality": {
                "ok": bool(quality.get("ok", False)),
                "timestamp": quality.get("timestamp", 0),
                "tcpProbes": quality.get("tcp_probes", {}),
                "e2eProbes": quality.get("e2e_probes", {}),
            },
            "geodata": geo_info,
            "subscriptions": parsed.get("subscriptions", []),
            "groups": groups_out,
            "rules": [r for r in parsed.get("rules", []) if not is_internal_dscp_rule(r.get("expr", ""))],
        }

    def resolve_group_dscp(self, target: str) -> int:
        if not target or target == INTERNAL_SPEEDTEST_GROUP:
            return INTERNAL_SPEEDTEST_DSCP
        with self.lock:
            node_dscp = self.parsed.get("nodeProbeDscp", {}).get(target)
        if node_dscp is not None:
            return int(node_dscp)
        if target in DEFAULT_GROUP_DSCP_MAP:
            return DEFAULT_GROUP_DSCP_MAP[target]
        with self.lock:
            rules = list(self.parsed.get("rules", []))
        for r in rules:
            if r.get("target") == target and is_internal_dscp_rule(r.get("expr", "")):
                md = re.search(r"dscp\(\s*(\d+)\s*\)", r["expr"])
                if md:
                    return int(md.group(1))
        return INTERNAL_SPEEDTEST_DSCP

    def set_speedtest_leaf(self, leaf_name: str) -> tuple[bool, str]:
        with self.op_lock:
            self.reload_parsed()
            if leaf_name not in self.parsed.get("allNodes", {}):
                return False, f"node {leaf_name!r} not found"
            orig_text = self.cfg_path.read_text(encoding="utf-8")
            grb = extract_block(orig_text, "group")
            if not grb:
                return False, "group block not found"
            g_start, g_end, g_body = grb
            m = re.search(rf"(?m)^(\s*){re.escape(INTERNAL_SPEEDTEST_GROUP)}\s*\{{", g_body)
            if not m:
                return False, f"group block {INTERNAL_SPEEDTEST_GROUP!r} not found"
            open_idx = g_body.find("{", m.start())
            close_idx = find_matching_brace(g_body, open_idx)
            if close_idx == -1:
                return False, "unbalanced group braces"
            inner = g_body[open_idx + 1 : close_idx]
            if dae_filter_matches_leaf(inner, leaf_name):
                return True, "unchanged"
            indent = m.group(1) + "  "
            safe_leaf = leaf_name.replace("\\", "\\\\").replace("'", "\\'")
            new_inner = f"\n{indent}filter: name('{safe_leaf}')\n{indent}policy: fixed(0)\n{m.group(1)}"
            new_g_body = g_body[: open_idx + 1] + new_inner + g_body[close_idx:]
            new_text = orig_text[:g_start] + "group {" + new_g_body + "}" + orig_text[g_end:]

            bak_dir = self.cfg_path.parent / "backups"
            bak_dir.mkdir(parents=True, exist_ok=True)
            ts = dt.datetime.now().strftime("%Y%m%d-%H%M%S")
            bak_path = bak_dir / f"config.dae.honk-st-{ts}"
            shutil.copy2(self.cfg_path, bak_path)

            fd, tmp_name = tempfile.mkstemp(prefix="honk-st-", suffix=".dae", dir=str(self.cfg_path.parent))
            os.close(fd)
            tmp_path = pathlib.Path(tmp_name)
            try:
                tmp_path.write_text(new_text, encoding="utf-8")
                os.chmod(tmp_path, 0o640)
                env = dict(os.environ, DAE_LOCATION_ASSET=str(self.cfg_path.parent))
                rc, vout = run_cmd_env(["dae", "validate", "-c", str(tmp_path)], timeout=20, env=env)
                if rc != 0:
                    return False, f"dae validate failed: {vout}"
                os.replace(tmp_path, self.cfg_path)
                rc_r, rout = run_cmd(["systemctl", "reload", "dae.service"], timeout=25)
                if rc_r != 0:
                    shutil.copy2(bak_path, self.cfg_path)
                    run_cmd(["systemctl", "reload", "dae.service"], timeout=25)
                    return False, f"dae reload failed (rolled back): {rout}"
                tcx = self.refresh_tcx()
                if not tcx.get("tcxEquivalent"):
                    shutil.copy2(bak_path, self.cfg_path)
                    run_cmd(["systemctl", "reload", "dae.service"], timeout=25)
                    self.refresh_tcx()
                    return False, "TCX check failed after reload (rolled back)"
                self.reload_parsed()
                return True, f"{INTERNAL_SPEEDTEST_GROUP} -> {leaf_name}"
            finally:
                if tmp_path.exists():
                    tmp_path.unlink()

    def pin_group(self, group_name: str, target_name: str) -> tuple[bool, str]:
        with self.op_lock:
            self.reload_parsed()
            target_group = next((g for g in self.parsed.get("groups", []) if g["name"] == group_name), None)
            if target_group is None:
                return False, f"group {group_name!r} not found"
            if target_name == AUTO_OPTION or target_name.upper().startswith("AUTO"):
                new_policy = target_group.get("origPolicy") or "min_avg10"
                restore_auto = True
            else:
                names = [c["name"] for c in target_group["candidates"]]
                if target_name not in names:
                    return False, f"node {target_name!r} not in group {group_name!r}"
                idx = names.index(target_name)
                new_policy = f"fixed({idx})"
                restore_auto = False

            orig_text = self.cfg_path.read_text(encoding="utf-8")
            grb = extract_block(orig_text, "group")
            if not grb:
                return False, "group block not found"
            g_start, g_end, g_body = grb
            m = re.search(rf"(?m)^(\s*){re.escape(group_name)}\s*\{{", g_body)
            if not m:
                return False, f"group block {group_name!r} not found"
            open_idx = g_body.find("{", m.start())
            close_idx = find_matching_brace(g_body, open_idx)
            if close_idx == -1:
                return False, "unbalanced group braces"
            inner = g_body[open_idx + 1 : close_idx]
            indent = m.group(1) + "  "

            out_lines: list[str] = []
            replaced = False
            orig_comment = f"{indent}# homelab-orig-policy: {target_group.get('origPolicy') or 'min_avg10'}"
            for line in inner.splitlines():
                s = line.strip()
                if s.startswith("# homelab-orig-policy:"):
                    continue
                if s.startswith("policy:"):
                    if not restore_auto:
                        out_lines.append(orig_comment)
                    out_lines.append(f"{indent}policy: {new_policy}")
                    replaced = True
                else:
                    out_lines.append(line)
            if not replaced:
                if not restore_auto:
                    out_lines.append(orig_comment)
                out_lines.append(f"{indent}policy: {new_policy}")

            new_g_body = g_body[: open_idx + 1] + "\n".join(out_lines) + "\n" + m.group(1) + g_body[close_idx:]
            new_text = orig_text[:g_start] + "group {" + new_g_body + "}" + orig_text[g_end:]

            bak_dir = self.cfg_path.parent / "backups"
            bak_dir.mkdir(parents=True, exist_ok=True)
            ts = dt.datetime.now().strftime("%Y%m%d-%H%M%S")
            bak_path = bak_dir / f"config.dae.honk-{ts}"
            shutil.copy2(self.cfg_path, bak_path)

            fd, tmp_name = tempfile.mkstemp(prefix="honk-", suffix=".dae", dir=str(self.cfg_path.parent))
            os.close(fd)
            tmp_path = pathlib.Path(tmp_name)
            try:
                tmp_path.write_text(new_text, encoding="utf-8")
                os.chmod(tmp_path, 0o640)
                rc, vout = run_cmd(["dae", "validate", "-c", str(tmp_path)], timeout=20)
                if rc != 0:
                    return False, f"dae validate failed: {vout}"
                os.replace(tmp_path, self.cfg_path)
                rc_r, rout = run_cmd(["systemctl", "reload", "dae.service"], timeout=25)
                if rc_r != 0:
                    shutil.copy2(bak_path, self.cfg_path)
                    run_cmd(["systemctl", "reload", "dae.service"], timeout=25)
                    return False, f"dae reload failed (rolled back): {rout}"
                tcx = self.refresh_tcx()
                if not tcx.get("tcxEquivalent"):
                    shutil.copy2(bak_path, self.cfg_path)
                    run_cmd(["systemctl", "reload", "dae.service"], timeout=25)
                    self.refresh_tcx()
                    return False, "TCX check failed after reload (rolled back)"
                self.suspended = False
                self.reload_parsed()
                return True, f"{group_name} -> {new_policy}"
            finally:
                if tmp_path.exists():
                    tmp_path.unlink()

    def run_action(self, action: str) -> dict[str, Any]:
        with self.op_lock:
            if action == "validate":
                rc, out = run_cmd(["dae", "validate", "-c", str(self.cfg_path)], timeout=20)
                tcx = self.refresh_tcx()
                return {"ok": rc == 0, "output": out or "OK", "tcxEquivalent": bool(tcx.get("tcxEquivalent"))}
            if action == "suspend":
                rc, out = run_cmd(["dae", "suspend"], timeout=15)
                if rc == 0:
                    self.suspended = True
                return {"ok": rc == 0, "output": out or "suspended", "tcxEquivalent": False}
            if action in ("reload", "resume"):
                rc, out = run_cmd(["systemctl", "reload", "dae.service"], timeout=25)
                tcx = self.refresh_tcx()
                if rc == 0:
                    self.suspended = False
                    self.reload_parsed()
                return {"ok": rc == 0 and bool(tcx.get("tcxEquivalent")), "output": out or "reloaded", "tcxEquivalent": bool(tcx.get("tcxEquivalent"))}
            if action == "update_subs":
                rc, out = run_cmd(["/usr/local/sbin/update-dae-subs"], timeout=90)
                tcx = self.refresh_tcx()
                self.reload_parsed()
                return {"ok": rc == 0, "output": out or "subscriptions updated", "tcxEquivalent": bool(tcx.get("tcxEquivalent"))}
            if action == "update_geodata":
                rc, out = run_cmd(["/usr/local/sbin/update-geo-data"], timeout=120)
                tcx = self.refresh_tcx()
                return {"ok": rc == 0, "output": out or "geodata updated", "tcxEquivalent": bool(tcx.get("tcxEquivalent"))}
            return {"ok": False, "output": f"unsupported action: {action}", "tcxEquivalent": False}


def make_handler(state: DaeBridgeState, token: str, allowed_ips: set[str]):
    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, format: str, *args: Any) -> None:
            return

        def _send_json(self, status: int, obj: Any) -> None:
            body = json.dumps(obj, ensure_ascii=False).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def _authorized(self) -> bool:
            client_ip = self.client_address[0]
            if allowed_ips and client_ip not in allowed_ips:
                self._send_json(403, {"message": "forbidden client ip"})
                return False
            if token:
                auth = self.headers.get("Authorization", "")
                expected = f"Bearer {token}"
                if not hmac.compare_digest(auth, expected):
                    self._send_json(401, {"message": "unauthorized"})
                    return False
            return True

        def _read_json(self) -> dict[str, Any]:
            length = int(self.headers.get("Content-Length") or 0)
            if length <= 0 or length > 65536:
                return {}
            return json.loads(self.rfile.read(length).decode("utf-8"))

        def do_GET(self) -> None:
            parsed_url = urllib.parse.urlparse(self.path)
            path = parsed_url.path
            if path == "/healthz":
                self._send_json(200, {"ok": True})
                return
            if not self._authorized():
                return
            if path == "/version":
                self._send_json(200, {"version": state.version, "dae": True})
            elif path == "/configs":
                mode = "direct" if state.suspended else "rule"
                self._send_json(200, {"mode": mode, "tun": {"enable": not state.suspended, "stack": f"eBPF/TCX ({state.args.iface})"}})
            elif path == "/proxies":
                self._send_json(200, state.build_proxies_payload())
            elif path.startswith("/proxies/") and path.endswith("/delay"):
                name = urllib.parse.unquote(path[len("/proxies/") : -len("/delay")])
                if name == AUTO_OPTION:
                    self._send_json(200, {"delay": 0})
                    return
                res = state.probe_nodes([name])
                delay = res.get(name, 0)
                if delay > 0:
                    self._send_json(200, {"delay": delay})
                else:
                    self._send_json(504, {"message": "timeout"})
            elif path == "/providers/proxies":
                self._send_json(200, state.build_providers_proxies())
            elif path == "/providers/rules":
                self._send_json(200, state.build_providers_rules())
            elif path == "/connections":
                self._send_json(200, state.build_connections_payload())
            elif path == "/dae/v1/status":
                self._send_json(200, state.build_status_payload())
            else:
                self._send_json(404, {"message": "not found"})

        def do_PATCH(self) -> None:
            if not self._authorized():
                return
            if urllib.parse.urlparse(self.path).path != "/configs":
                self._send_json(404, {"message": "not found"})
                return
            body = self._read_json()
            mode = str(body.get("mode") or "").lower()
            if mode == "global":
                self._send_json(400, {"message": "DAE uses per-group pinning instead of global mode"})
                return
            if mode == "direct":
                res = state.run_action("suspend")
                self._send_json(200 if res["ok"] else 500, res)
                return
            if mode == "rule":
                res = state.run_action("resume")
                self._send_json(200 if res["ok"] else 500, res)
                return
            self._send_json(400, {"message": "invalid mode"})

        def do_PUT(self) -> None:
            if not self._authorized():
                return
            path = urllib.parse.urlparse(self.path).path
            if path.startswith("/proxies/"):
                gname = urllib.parse.unquote(path[len("/proxies/") :])
                body = self._read_json()
                target = str(body.get("name") or "").strip()
                if not target:
                    self._send_json(400, {"message": "missing name"})
                    return
                if gname == INTERNAL_SPEEDTEST_GROUP:
                    ok, msg = state.set_speedtest_leaf(target)
                else:
                    ok, msg = state.pin_group(gname, target)
                self._send_json(200 if ok else 400, {"ok": ok, "message": msg})
                return
            if path.startswith("/providers/proxies/"):
                res = state.run_action("update_subs")
                self._send_json(200 if res["ok"] else 502, res)
                return
            if path.startswith("/providers/rules/"):
                res = state.run_action("reload")
                self._send_json(200 if res["ok"] else 502, res)
                return
            self._send_json(404, {"message": "not found"})

        def do_POST(self) -> None:
            if not self._authorized():
                return
            if urllib.parse.urlparse(self.path).path != "/dae/v1/action":
                self._send_json(404, {"message": "not found"})
                return
            body = self._read_json()
            action = str(body.get("action") or "").strip()
            res = state.run_action(action)
            self._send_json(200 if res["ok"] else 500, res)

    return Handler


def run_cmd_env(cmd: list[str], timeout: int = 30, env: dict[str, str] | None = None) -> tuple[int, str]:
    try:
        r = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout, env=env)
        out = (r.stdout or "") + (("\n" + r.stderr) if r.stderr else "")
        return r.returncode, out.strip()
    except subprocess.TimeoutExpired:
        return 124, f"command timed out after {timeout}s"
    except Exception as exc:
        return 1, str(exc)


def resolve_via_dae_dns(host: str, dns_host: str = "127.0.0.1", dns_port: int = 5353) -> str:
    try:
        ipaddress.IPv4Address(host)
        return host
    except ValueError:
        pass
    try:
        txid = int(time.monotonic_ns()) & 0xFFFF
        hdr = struct.pack("!HHHHHH", txid, 0x0100, 1, 0, 0, 0)
        qname = b"".join(bytes([len(p)]) + p.encode("idna") for p in host.strip(".").split(".")) + b"\x00"
        pkt = hdr + qname + struct.pack("!HH", 1, 1)
        sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        sock.settimeout(2.5)
        try:
            sock.sendto(pkt, (dns_host, dns_port))
            data, _ = sock.recvfrom(4096)
        finally:
            sock.close()
        if len(data) < 12:
            return ""
        qdcount, ancount = struct.unpack("!HH", data[4:8])
        pos = 12
        for _ in range(qdcount):
            _, pos = decode_dns_name(data, pos)
            pos += 4
        for _ in range(ancount):
            if pos >= len(data):
                break
            _, pos = decode_dns_name(data, pos)
            if pos + 10 > len(data):
                break
            rtype, rclass, _ttl, rdlen = struct.unpack("!HHIH", data[pos : pos + 10])
            pos += 10
            if pos + rdlen > len(data):
                break
            if rtype == 1 and rclass == 1 and rdlen == 4:
                return socket.inet_ntop(socket.AF_INET, data[pos : pos + 4])
            pos += rdlen
    except Exception:
        return ""
    return ""


def pump_sockets(a: socket.socket, b: socket.socket) -> None:
    socks = [a, b]
    try:
        while socks:
            readable, _, _ = select.select(socks, [], [], 30.0)
            if not readable:
                break
            for src in readable:
                dst = b if src is a else a
                try:
                    buf = src.recv(65536)
                except OSError:
                    return
                if not buf:
                    try:
                        dst.shutdown(socket.SHUT_WR)
                    except OSError:
                        pass
                    if src in socks:
                        socks.remove(src)
                    continue
                try:
                    dst.sendall(buf)
                except OSError:
                    return
    finally:
        for s in (a, b):
            try:
                s.close()
            except OSError:
                pass


def handle_connect_client(
    conn: socket.socket,
    addr: tuple[str, int],
    state: DaeBridgeState,
    token: str,
    allowed_ips: set[str],
    dns_addr: tuple[str, int],
) -> None:
    try:
        if allowed_ips and addr[0] not in allowed_ips:
            conn.sendall(b"HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n")
            conn.close()
            return
        conn.settimeout(10.0)
        raw = b""
        while b"\r\n\r\n" not in raw and len(raw) < 16384:
            chunk = conn.recv(4096)
            if not chunk:
                conn.close()
                return
            raw += chunk
        header_bytes, _, leftover = raw.partition(b"\r\n\r\n")
        lines = header_bytes.decode("latin-1", "ignore").split("\r\n")
        if not lines:
            conn.close()
            return
        parts = lines[0].split()
        if len(parts) < 2 or parts[0].upper() != "CONNECT":
            conn.sendall(b"HTTP/1.1 405 Method Not Allowed\r\nConnection: close\r\n\r\n")
            conn.close()
            return
        target_group = ""
        proxy_auth = ""
        for line in lines[1:]:
            if ":" in line:
                k, v = line.split(":", 1)
                if k.strip().lower() == "proxy-authorization":
                    proxy_auth = v.strip()
        if token:
            ok = False
            if proxy_auth.lower().startswith("basic "):
                try:
                    decoded = base64.b64decode(proxy_auth[6:].strip()).decode("utf-8", "ignore")
                    if ":" in decoded:
                        user, pw = decoded.split(":", 1)
                        if hmac.compare_digest(pw, token):
                            target_group = urllib.parse.unquote(user).strip()
                            ok = True
                except Exception:
                    ok = False
            if not ok:
                conn.sendall(b'HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm="dae"\r\nConnection: close\r\n\r\n')
                conn.close()
                return
        hp = parts[1].strip()
        if ":" not in hp:
            conn.sendall(b"HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
            conn.close()
            return
        dst_host, dst_port_str = hp.rsplit(":", 1)
        dst_host = dst_host.strip("[]")
        if not dst_port_str.isdigit():
            conn.sendall(b"HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
            conn.close()
            return
        dst_port = int(dst_port_str)
        if not (1 <= dst_port <= 65535):
            conn.sendall(b"HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
            conn.close()
            return
        dst_ip = resolve_via_dae_dns(dst_host, dns_addr[0], dns_addr[1])
        if not dst_ip:
            infos = socket.getaddrinfo(dst_host, dst_port, socket.AF_INET, socket.SOCK_STREAM)
            if not infos:
                conn.sendall(b"HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n")
                conn.close()
                return
            dst_ip = str(infos[0][4][0])
        ip_obj = ipaddress.ip_address(dst_ip)
        if not ip_obj.is_global:
            conn.sendall(b"HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n")
            conn.close()
            return
        dscp = state.resolve_group_dscp(target_group)
        upstream = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        upstream.settimeout(8.0)
        upstream.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
        upstream.setsockopt(socket.IPPROTO_IP, socket.IP_TOS, (dscp & 0x3F) << 2)
        try:
            upstream.connect((dst_ip, dst_port))
        except OSError:
            upstream.close()
            conn.sendall(b"HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n")
            conn.close()
            return
        upstream.settimeout(30.0)
        conn.settimeout(30.0)
        conn.sendall(b"HTTP/1.1 200 Connection Established\r\n\r\n")
        if leftover:
            upstream.sendall(leftover)
        pump_sockets(conn, upstream)
    except Exception:
        try:
            conn.close()
        except OSError:
            pass


def start_connect_proxy(
    listen_addr: str,
    state: DaeBridgeState,
    token: str,
    allowed_ips: set[str],
    dns_addr: tuple[str, int],
) -> None:
    host, port_str = listen_addr.rsplit(":", 1)
    srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    srv.bind((host, int(port_str)))
    srv.listen(64)
    while True:
        conn, addr = srv.accept()
        threading.Thread(
            target=handle_connect_client,
            args=(conn, addr, state, token, allowed_ips, dns_addr),
            daemon=True,
        ).start()


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--listen", default="127.0.0.1:9090")
    parser.add_argument("--proxy-listen", default="")
    parser.add_argument("--dns-addr", default="127.0.0.1:5353")
    parser.add_argument("--allow-ips", default="127.0.0.1")
    parser.add_argument("--token-file", default="")
    parser.add_argument("--dae-config", default="/etc/dae/config.dae")
    parser.add_argument("--quality-status", default="/var/lib/proxy-quality/status.json")
    parser.add_argument("--adguard-querylog", default="/opt/AdGuardHome/data/querylog.json")
    parser.add_argument("--verify-tcx", default="/usr/local/libexec/dae-cutover/verify-tcx.py")
    parser.add_argument("--iface", default="ens18")
    args = parser.parse_args()

    token = ""
    if args.token_file:
        token = pathlib.Path(args.token_file).read_text(encoding="utf-8").strip()
    allowed_ips = {ip.strip() for ip in args.allow_ips.split(",") if ip.strip()}
    host, port_str = args.listen.rsplit(":", 1)

    state = DaeBridgeState(args)

    def probe_loop() -> None:
        while True:
            try:
                state.probe_nodes()
                state.refresh_tcx()
            except Exception:
                pass
            time.sleep(60)

    threading.Thread(target=probe_loop, daemon=True).start()
    if args.proxy_listen:
        dh, dp = args.dns_addr.rsplit(":", 1)
        threading.Thread(
            target=start_connect_proxy,
            args=(args.proxy_listen, state, token, allowed_ips, (dh, int(dp))),
            daemon=True,
        ).start()
    srv = http.server.ThreadingHTTPServer((host, int(port_str)), make_handler(state, token, allowed_ips))
    srv.serve_forever()


if __name__ == "__main__":
    main()
