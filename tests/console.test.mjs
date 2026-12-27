import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { Window } from "happy-dom";
import { createServer } from "vite";
import { createLiveBaseSnapshot, mergeLiveTelemetry } from "../src/engine/liveAdapter.ts";

test("desktop keeps its header, mobile keeps navigation, and scrolling stays native", async t => {
  const vite = await createServer({
    configFile: false, appType: "custom", optimizeDeps: { noDiscovery: true }, esbuild: { jsx: "automatic" },
    server: { middlewareMode: true, watch: null, hmr: false, ws: false },
  });
  t.after(() => vite.close());
  const { UniFiShell } = await vite.ssrLoadModule("/src/components/v5/UniFiShell.tsx");
  const snap = createLiveBaseSnapshot();
  const home = renderToStaticMarkup(createElement(UniFiShell, {
    snap,
    activeModule: "overview",
    tabs: [{ id: "overview", label: "概览" }],
    activeTab: "overview",
    onSelectModule: () => {},
    onSelectTab: () => {},
    themePref: "light",
    onCycleTheme: () => {},
    onOpenSearch: () => {},
    children: "正文",
  }));
  assert.match(home, /class="u5-topbar /);
  assert.match(home, /class="u5-rail /);
  assert.doesNotMatch(home, /class="u5-m-dock-wrap /);
  assert.match(home, /aria-label="主导航"/);
  assert.match(home, /aria-label="模块页面"/);
  assert.match(home, /aria-label="切换中英文"/);
  assert.match(home, /<span class="truncate">网络概览<\/span>/);
  assert.match(home, /<span class="truncate">网关设置<\/span>/);

  const dualTempSnap = mergeLiveTelemetry(snap, {
    timestamp: 3000,
    system: { host: "gw", osVersion: "RouterOS", lanIp: "192.0.2.1", tempC: 53, cpuPowerW: 15.3, auxTempC: 47, auxTempLabel: "88.2", auxPowerW: 0.8 },
    ports: [],
    clients: [],
    tailscale: {
      online: true,
      ip: "100.64.0.10",
      subnet: "192.0.2.0/24",
      version: "1.106.4-test",
      hostName: "gw-exit",
      dnsName: "gw-exit.example.ts.net",
      nodeLanIp: "198.51.100.16",
      exitNodeOption: true,
      primaryRoutes: ["192.0.2.0/24"],
      relay: "example-derp",
      peersOnline: 2,
      peersTotal: 3,
      directPeers: 1,
      relayPeers: 1,
    },
  });
  assert.equal(dualTempSnap.router.auxTempC, 47);
  assert.equal(dualTempSnap.router.auxTempLabel, "88.2");
  assert.equal(dualTempSnap.router.auxPowerW, 0.8);
  assert.equal(dualTempSnap.tailscale.exitNodeOption, true);
  assert.equal(dualTempSnap.tailscale.ip, "100.64.0.10");
  assert.equal(dualTempSnap.tailscale.nodeLanIp, "198.51.100.16");
  assert.equal(dualTempSnap.tailscale.peersTotal, 3);
  const dualHome = renderToStaticMarkup(createElement(UniFiShell, {
    snap: dualTempSnap,
    activeModule: "overview",
    tabs: [{ id: "overview", label: "概览" }],
    activeTab: "overview",
    onSelectModule: () => {},
    onSelectTab: () => {},
    onSearchGo: () => {},
    children: "正文",
  }));
  assert.match(dualHome, /2\.1 主路由/);
  assert.match(dualHome, /53°C/);
  assert.match(dualHome, /15\.3W/);
  assert.match(dualHome, /88\.2 旁路由/);
  assert.match(dualHome, /47°C/);
  assert.match(dualHome, /0\.8W/);
  assert.ok(dualHome.indexOf("15.3W") < dualHome.indexOf("88.2 旁路由"));
  const css = readFileSync(new URL("../src/index.css", import.meta.url), "utf8");
  assert.match(css, /\*\s*\{\s*scrollbar-width: none/);
  assert.match(css, /\*::-webkit-scrollbar\s*\{\s*display: none/);
  assert.doesNotMatch(css, /body\s*\{[^}]*overflow-y:\s*hidden/);
});

test("client trends use distinct live samples from the same device and missing signal stays unknown", () => {
  const device = { mac: "02:00:00:00:00:01", ip: "192.168.0.8", hostname: "sample", online: true };
  const sample = (prev, timestamp, props) => mergeLiveTelemetry(prev, {
    timestamp, system: {}, ports: [], clients: [{ ...device, ...props }],
  });
  const one = sample(createLiveBaseSnapshot(), 1000, { rxMbps: 1 });
  assert.equal(one.clients[0].experiencePct, undefined);
  const two = sample(one, 3000, { rxMbps: 2, snr: 35 });
  assert.equal(two.clients[0].experiencePct, 100);
  assert.deepEqual(sample(two, 3000, { rxMbps: 2 }).clients[0].historyRx, [1, 2]);
  assert.deepEqual(sample(two, 5000, { online: false }).clients[0].historyRx, []);
  assert.deepEqual(sample(two, 5000, { mac: "02:00:00:00:00:02", rxMbps: 3 }).clients[0].historyRx, [3]);
});

test("coreNodesForOverview excludes subscription nodes and prioritizes self-hosted core nodes", async (t) => {
  const vite = await createServer({
    configFile: false, appType: "custom", optimizeDeps: { noDiscovery: true }, esbuild: { jsx: "automatic" },
    server: { middlewareMode: true, watch: null, hmr: false, ws: false },
  });
  t.after(() => vite.close());
  const { coreNodesForOverview, isSelfHostedNode, proxyOptionPriority } = await vite.ssrLoadModule("/src/features/proxy/ProxyHelpers.ts");
  const nodes = [
    { id: "sub1", name: "🇭🇰 香港 Reality 01", provider: "VLESS", region: "HK", countryCode: "HK", asn: "VLESS", latencyMs: 12, status: "healthy", role: "VLESS", probeMode: "generate_204", trafficGb: 0, connections: 0, selfHosted: false, subtag: "mesl" },
    { id: "self1", name: "hko_cnix", provider: "VLESS", region: "HK", countryCode: "HK", asn: "VLESS", latencyMs: 25, status: "healthy", role: "VLESS", probeMode: "generate_204", trafficGb: 0, connections: 0, selfHosted: true },
    { id: "self2", name: "us_direct", provider: "VLESS", region: "US", countryCode: "US", asn: "VLESS", latencyMs: 150, status: "healthy", role: "VLESS", probeMode: "generate_204", trafficGb: 0, connections: 0, selfHosted: true },
  ];
  const core = coreNodesForOverview(nodes);
  assert.deepEqual(core.map((n) => n.name), ["hko_cnix", "us_direct"]);
  assert.equal(isSelfHostedNode(nodes[0]), false);
  assert.equal(isSelfHostedNode(nodes[1]), true);
  assert.equal(proxyOptionPriority(nodes[0].name, nodes[0]), 3);
  assert.equal(proxyOptionPriority(nodes[1].name, nodes[1]), 0);
  const { requestPolicyGroupFocus, consumePolicyGroupFocus, sortPolicyGroupsByLatencyAsc } = await vite.ssrLoadModule("/src/features/proxy/ProxyHelpers.ts");
  requestPolicyGroupFocus("us-o");
  assert.equal(consumePolicyGroupFocus(), "us-o");
  assert.equal(consumePolicyGroupFocus(), "");
  const grpList = [
    { id: "hk-o", name: "hk-o", icon: "globe", selected: "hko_cnix", options: ["hko_cnix"], mode: "select" },
    { id: "jp", name: "jp", icon: "globe", selected: "jp_natvps", options: ["jp_natvps"], mode: "select" },
    { id: "direct", name: "direct", icon: "globe", selected: "DIRECT", options: ["DIRECT"], mode: "select" },
    { id: "dead", name: "dead", icon: "globe", selected: "dead_node", options: ["dead_node"], mode: "select" },
    { id: "cf", name: "CF", icon: "globe", selected: "dr_cdn", options: ["dr_cdn"], mode: "select" },
    { id: "tw", name: "tw", icon: "globe", selected: "tw_cnix", options: ["tw_cnix"], mode: "select" },
  ];
  const selMap = new Map(grpList.map((g) => [g.name, g.selected]));
  const nMap = new Map([
    ["hko_cnix", { latencyMs: 37, status: "healthy" }],
    ["jp_natvps", { latencyMs: 233, status: "healthy" }],
    ["dr_cdn", { latencyMs: 193, status: "healthy" }],
    ["tw_cnix", { latencyMs: 55, status: "healthy" }],
    ["dead_node", { latencyMs: undefined, status: "tripped" }],
  ]);
  assert.deepEqual(
    sortPolicyGroupsByLatencyAsc(grpList, selMap, nMap).map((g) => g.id),
    ["hk-o", "tw", "cf", "jp", "dead", "direct"],
  );
});

test("dual-WAN speedtest target matching and live title follow the selected WAN egress", async (t) => {
  const vite = await createServer({
    configFile: false, appType: "custom", optimizeDeps: { noDiscovery: true }, esbuild: { jsx: "automatic" },
    server: { middlewareMode: true, watch: null, hmr: false, ws: false },
  });
  t.after(() => vite.close());
  const { matchesWanHistoryTarget, stripWanTargetPrefix, resolveWanTargetTitle } = await vite.ssrLoadModule("/src/features/speed/useSpeedTestRunner.ts");
  const wanLinks = [
    { id: "WAN1", iface: "pppoe-out1", label: "中国电信", online: true },
    { id: "WAN2", iface: "pppoe-out2-cmcc", label: "中国移动", online: true },
  ];
  const ctHist = "[WAN1 中国电信] Shanghai / China Telecom";
  const cmccHist = "[WAN2 中国移动] Hong Kong / CMHK Mobile Service";
  assert.equal(stripWanTargetPrefix(ctHist), "Shanghai / China Telecom");
  assert.equal(matchesWanHistoryTarget(ctHist, wanLinks[0], wanLinks), true);
  assert.equal(matchesWanHistoryTarget(ctHist, wanLinks[1], wanLinks), false);
  assert.equal(matchesWanHistoryTarget(cmccHist, wanLinks[1], wanLinks), true);
  assert.equal(matchesWanHistoryTarget("Shanghai / China Telecom", wanLinks[1], wanLinks), false);
  assert.equal(matchesWanHistoryTarget("Hong Kong / CMHK Mobile Service", wanLinks[1], wanLinks), true);
  assert.equal(
    resolveWanTargetTitle({ activeWan: wanLinks[1], wanLinks, running: false, latestWanTarget: null }),
    "中国移动 自动优选节点",
  );
  assert.equal(
    resolveWanTargetTitle({ activeWan: wanLinks[1], wanLinks, running: false, latestWanTarget: cmccHist }),
    "Hong Kong / CMHK Mobile Service",
  );
  assert.equal(
    resolveWanTargetTitle({ activeWan: wanLinks[1], wanLinks, running: true, liveTarget: "Hong Kong / CSL", latestWanTarget: cmccHist }),
    "Hong Kong / CSL",
  );
  assert.equal(
    resolveWanTargetTitle({ activeWan: wanLinks[0], wanLinks: [wanLinks[0]], running: false, latestWanTarget: null }),
    "自动优选节点",
  );
});

test("link topology globe math, matrix, probe, and left-rail entry render cleanly", async (t) => {
  const vite = await createServer({
    configFile: false, appType: "custom", optimizeDeps: { noDiscovery: true }, esbuild: { jsx: "automatic" },
    server: { middlewareMode: true, watch: null, hmr: false, ws: false },
  });
  t.after(() => vite.close());
  const { getWorldCoastlineRings, projectPoint, sampleArc3D, layoutCityLabels } = await vite.ssrLoadModule("/src/features/links/globeMath.ts");
  const { UniFiShell } = await vite.ssrLoadModule("/src/components/v5/UniFiShell.tsx");
  const { LinkTopologyV5 } = await vite.ssrLoadModule("/src/components/v5/LinkTopologyV5.tsx");
  const { demoLinkTopology } = await vite.ssrLoadModule("/demo/linkTopology.ts");

  const rings = getWorldCoastlineRings();
  assert.ok(rings.length > 50, "parses world coastline polygons from trafficMap.ts");
  const front = projectPoint(25, 120, 25, 120, 200, 400, 300);
  const back = projectPoint(25, -60, 25, 120, 200, 400, 300);
  assert.ok(front.visible && Math.abs(front.x - 400) < 0.01 && Math.abs(front.y - 300) < 0.01);
  assert.ok(!back.visible);
  const arc = sampleArc3D(28.23, 112.94, 34.05, -118.24, 1, 20);
  assert.equal(arc.length, 21);
  assert.ok(arc[10].alt > 1.05, "great-circle arc lifts above globe surface");
  const placed = layoutCityLabels([
    { id: "a", x: 100, y: 100, width: 64, height: 24 },
    { id: "b", x: 104, y: 102, width: 64, height: 24 },
  ]);
  assert.ok(Math.hypot(placed[0].x - placed[1].x, placed[0].y - placed[1].y) >= 18);

  const shellHtml = renderToStaticMarkup(createElement(UniFiShell, {
    snap: createLiveBaseSnapshot(),
    activeModule: "links",
    tabs: [{ id: "globe", label: "全球地球" }],
    activeTab: "globe",
    onSelectModule: () => {},
    onSelectTab: () => {},
    onSearchGo: () => {},
    children: "body",
  }));
  assert.match(shellHtml, /<span class="truncate">链路拓扑<\/span>/);

  const topoData = demoLinkTopology();
  const globeHtml = renderToStaticMarkup(createElement(LinkTopologyV5, {
    subTab: "globe",
    onSubTabChange: () => {},
    initialData: topoData,
  }));
  assert.match(globeHtml, /全球骨干链路地球视图/);
  assert.match(globeHtml, /专线直连/);
  assert.match(globeHtml, /隧道干线/);

  const matrixHtml = renderToStaticMarkup(createElement(LinkTopologyV5, {
    subTab: "matrix",
    onSubTabChange: () => {},
    initialData: topoData,
  }));
  assert.match(matrixHtml, /同地区多线路横向对比/);
  assert.match(matrixHtml, /节点与出口分段延迟矩阵/);
  assert.match(matrixHtml, /HK IX Relay/);

  const probeHtml = renderToStaticMarkup(createElement(LinkTopologyV5, {
    subTab: "probe",
    onSubTabChange: () => {},
    initialData: topoData,
  }));
  assert.match(probeHtml, /快捷链路/);
  assert.match(probeHtml, /分段诊断/);
  assert.match(probeHtml, /路由追踪/);
  assert.match(probeHtml, /代理端到端/);
});

test("link topology globe rotates and drags smoothly even when OS prefers-reduced-motion is enabled", async (t) => {
  const prevGlobals = {
    window: globalThis.window,
    document: globalThis.document,
    HTMLElement: globalThis.HTMLElement,
    Node: globalThis.Node,
    Event: globalThis.Event,
    MouseEvent: globalThis.MouseEvent,
    PointerEvent: globalThis.PointerEvent,
    ResizeObserver: globalThis.ResizeObserver,
    requestAnimationFrame: globalThis.requestAnimationFrame,
    cancelAnimationFrame: globalThis.cancelAnimationFrame,
    IS_REACT_ACT_ENVIRONMENT: globalThis.IS_REACT_ACT_ENVIRONMENT,
  };
  const win = new Window({ url: "http://192.0.2.1/" });
  const rafQueue = new Map();
  let nextRaf = 1;
  const scheduleRaf = (cb) => {
    const id = nextRaf++;
    rafQueue.set(id, cb);
    return id;
  };
  const cancelRaf = (id) => {
    rafQueue.delete(id);
  };
  const flushRaf = (ts) => {
    const batch = [...rafQueue.values()];
    rafQueue.clear();
    for (const cb of batch) cb(ts);
  };
  win.matchMedia = (q) => ({
    matches: q.includes("prefers-reduced-motion"),
    media: q,
    onchange: null,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent: () => false,
  });
  win.requestAnimationFrame = scheduleRaf;
  win.cancelAnimationFrame = cancelRaf;
  const noop = () => {};
  const grad = { addColorStop: noop };
  const fakeCtx = {
    save: noop, restore: noop, scale: noop, fillRect: noop, beginPath: noop, closePath: noop,
    moveTo: noop, lineTo: noop, arc: noop, fill: noop, stroke: noop, setLineDash: noop,
    drawImage: noop, createRadialGradient: () => grad,
    fillStyle: "", strokeStyle: "", lineWidth: 1,
  };
  const origGetContext = win.HTMLCanvasElement.prototype.getContext;
  win.HTMLCanvasElement.prototype.getContext = function () { return fakeCtx; };
  Object.defineProperty(win.HTMLElement.prototype, "clientWidth", { configurable: true, get: () => 1200 });
  Object.defineProperty(win.HTMLElement.prototype, "clientHeight", { configurable: true, get: () => 800 });

  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = win;
  globalThis.document = win.document;
  globalThis.HTMLElement = win.HTMLElement;
  globalThis.Node = win.Node;
  globalThis.Event = win.Event;
  globalThis.MouseEvent = win.MouseEvent;
  globalThis.PointerEvent = win.PointerEvent ?? win.MouseEvent;
  globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  globalThis.requestAnimationFrame = scheduleRaf;
  globalThis.cancelAnimationFrame = cancelRaf;

  const vite = await createServer({
    configFile: false, appType: "custom", optimizeDeps: { noDiscovery: true }, esbuild: { jsx: "automatic" },
    server: { middlewareMode: true, watch: null, hmr: false, ws: false },
  });
  const container = win.document.createElement("div");
  win.document.body.appendChild(container);
  const root = createRoot(container);
  t.after(async () => {
    await act(async () => { root.unmount(); });
    win.HTMLCanvasElement.prototype.getContext = origGetContext;
    await vite.close();
    for (const [k, v] of Object.entries(prevGlobals)) {
      if (v === undefined) delete globalThis[k];
      else globalThis[k] = v;
    }
  });

  const { LinkTopologyV5 } = await vite.ssrLoadModule("/src/components/v5/LinkTopologyV5.tsx");
  const { demoLinkTopology } = await vite.ssrLoadModule("/demo/linkTopology.ts");

  await act(async () => {
    root.render(createElement(LinkTopologyV5, {
      subTab: "globe",
      onSubTabChange: () => {},
      initialData: demoLinkTopology(),
    }));
  });

  assert.ok(rafQueue.size > 0, "globe must schedule rAF even when prefers-reduced-motion: reduce");
  flushRaf(16);
  assert.ok(rafQueue.size > 0, "globe must keep scheduling rAF frames when prefers-reduced-motion: reduce");
  flushRaf(2000);

  const readPillX = () => {
    for (const btn of container.querySelectorAll("button")) {
      const m = btn.style.transform.match(/translate3d\((-?\d+(?:\.\d+)?)px/);
      const op = Number(btn.style.opacity || "0");
      if (m && op > 0.3) return { text: btn.textContent, x: Number(m[1]), btn };
    }
    return null;
  };
  const before = readPillX();
  assert.ok(before, "expected at least one visible city pill after initial frames");

  const wrap = container.querySelector("[aria-label='全球骨干链路地球视图']").parentElement;
  const origPerfNow = performance.now.bind(performance);
  let fakeNow = 2000;
  performance.now = () => fakeNow;
  t.after(() => { performance.now = origPerfNow; });

  const fire = (type, clientX, clientY) => {
    const Ev = win.PointerEvent ?? win.MouseEvent;
    const ev = new Ev(type, { bubbles: true, cancelable: true, clientX, clientY, button: 0, pointerId: 1, pointerType: "mouse" });
    if (ev.pointerId === undefined) Object.defineProperty(ev, "pointerId", { value: 1 });
    if (ev.pointerType === undefined) Object.defineProperty(ev, "pointerType", { value: "mouse" });
    wrap.dispatchEvent(ev);
  };
  await act(async () => {
    fire("pointerdown", 600, 400);
    fakeNow = 2016;
    fire("pointermove", 720, 400);
    fakeNow = 2032;
    fire("pointermove", 840, 400);
    fire("pointerup", 840, 400);
  });
  flushRaf(2032);
  const readSame = (label) => {
    for (const btn of container.querySelectorAll("button")) {
      if (btn.textContent !== label) continue;
      const m = btn.style.transform.match(/translate3d\((-?\d+(?:\.\d+)?)px/);
      const op = Number(btn.style.opacity || "0");
      if (m && op > 0.2) return Number(m[1]);
    }
    return null;
  };
  const afterDragX = readSame(before.text);
  assert.ok(afterDragX !== null && afterDragX - before.x > 40, `expected city pill ${before.text} to move >40px right on drag (before=${before.x}, after=${afterDragX})`);
  flushRaf(2064);
  const afterInertiaX = readSame(before.text);
  assert.ok(afterInertiaX !== null && afterInertiaX - afterDragX > 2, `expected inertia glide after pointerup (drag=${afterDragX}, inertia=${afterInertiaX})`);
});
