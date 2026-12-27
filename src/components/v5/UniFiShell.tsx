import { tr } from "../../i18n/index.ts";
import { DockGlass } from "./DockGlass";
import React, { useEffect, useRef, useState } from "react";
import {
  IconContainer,
  IconCpu,
  IconHome,
  IconSpeed,
  IconGlobe,
  IconGrid,
  IconHardDrive,
  IconLaptop,
  IconPause,
  IconPlay,
  IconRoute,
  IconSettings,
  IconShieldCheck,
  IconTimeMachine,
  IconTopology,
  type UIIconProps,
} from "./KubaiIcons";
import type { NetworkSnapshot, SnapshotFreshness } from "../../types/network";
import { useCompactLayout } from "../../hooks/useCompactLayout";
import { useShellTelemetry } from "../../store/telemetryStore";
import { GlobalSearch, type SearchTarget } from "../GlobalSearch";
import { HomeLabBrandH } from "./UniFiPrimitives";
import { LanguageToggleButton } from "../../features/settings/LanguageSetting";

export type V5Module =
  | "overview"
  | "topology"
  | "clients"
  | "hardware"
  | "timeline"
  | "proxy"
  | "links"
  | "policy"
  | "speed"
  | "docker"
  | "drive"
  | "settings"
  | "console";

export interface TopTabItem {
  id: string;
  label: string;
}

interface UniFiShellProps {
  snap?: NetworkSnapshot;
  activeModule: V5Module;
  onSelectModule: (mod: V5Module) => void;
  tabs: TopTabItem[];
  activeTab: string;
  onSelectTab: (tabId: string) => void;
  live?: boolean;
  liveOffline?: boolean;
  freshness?: SnapshotFreshness;
  pausedForSpeed?: boolean;
  onToggleLive?: () => void;
  dark?: boolean;
  onToggleTheme?: () => void;
  onSearchGo: (target: SearchTarget) => void;
  unreadAlarms?: number;
  mobileWhiteBg?: boolean;
  statusBar?: React.ReactNode;
  children: React.ReactNode;
}

const RAIL_PRIMARY: Array<{ id: V5Module; label: string; icon: React.ComponentType<UIIconProps> }> = [
  { id: "overview", label: tr("网络概览"), icon: IconHome },
  { id: "topology", label: tr("拓扑与户型"), icon: IconTopology },
  { id: "clients", label: tr("网络终端"), icon: IconLaptop },
  { id: "hardware", label: tr("硬件与射频"), icon: IconCpu },
  { id: "timeline", label: tr("时光机"), icon: IconTimeMachine },
];

const RAIL_SERVICES: Array<{ id: V5Module; label: string; icon: React.ComponentType<UIIconProps> }> = [
  { id: "proxy", label: tr("代理与分流"), icon: IconGlobe },
  { id: "links", label: tr("链路拓扑"), icon: IconRoute },
  { id: "policy", label: tr("安全与策略"), icon: IconShieldCheck },
  { id: "speed", label: tr("网络测速"), icon: IconSpeed },
  { id: "docker", label: tr("容器服务"), icon: IconContainer },
  { id: "drive", label: tr("共享存储"), icon: IconHardDrive },
];

// Mobile 5-Icon Floating Bottom Dock: Overview | Hardware | Clients | Proxy | Console/Settings
const MOBILE_DOCK_TABS: Array<{ id: V5Module; label: string; icon: React.ComponentType<UIIconProps> }> = [
  { id: "overview", label: tr("概览"), icon: IconHome },
  { id: "hardware", label: tr("网关设备"), icon: IconCpu },
  { id: "clients", label: tr("网络终端"), icon: IconLaptop },
  { id: "proxy", label: tr("代理洞察"), icon: IconGlobe },
  { id: "console", label: tr("控制台"), icon: IconGrid },
];

function HalfMoonIcon({ size = 15 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 20 20" fill="none">
      <circle cx="10" cy="10" r="7.5" stroke="currentColor" strokeWidth="1.6" />
      <path d="M10 2.5A7.5 7.5 0 0 1 10 17.5Z" fill="currentColor" />
    </svg>
  );
}

function shortenIpForPill(ip?: string, referenceLabel?: string): string {
  const trimmed = (ip ?? "").trim();
  const parts = trimmed.split(".");
  if (parts.length !== 4 || parts.some((p) => !/^\d+$/.test(p))) return "";
  const refIp = (referenceLabel ?? "").trim().match(/^\d+(?:\.\d+){0,3}/)?.[0] ?? "";
  const refOctets = refIp ? refIp.split(".").length : 2;
  if (refOctets >= 4) return trimmed;
  if (refOctets === 3) return parts.slice(1).join(".");
  if (refOctets === 1) return parts[3];
  return `${parts[2]}.${parts[3]}`;
}

function formatMainRouterLabel(gatewayIp?: string, auxLabel?: string): string {
  const shortIp = shortenIpForPill(gatewayIp, auxLabel);
  return shortIp ? tr("{0} 主路由", shortIp) : tr("主路由");
}

function formatAuxTempLabel(raw?: string): string {
  const label = (raw ?? "").trim();
  if (!label) return tr("旁路由");
  if (/路由|bypass|host|pve/i.test(label)) return label;
  return tr("{0} 旁路由", label);
}

function DesktopLeftRail({
  activeModule,
  onSelectModule,
}: {
  activeModule: V5Module;
  onSelectModule: (mod: V5Module) => void;
}) {
  return (
    <aside className="u5-rail hidden md:flex" aria-label={tr("主导航")}>
      {RAIL_PRIMARY.map((item) => {
        const Icon = item.icon;
        const on = activeModule === item.id;
        return (
          <button
            key={item.id}
            type="button"
            onClick={() => onSelectModule(item.id)}
            title={item.label}
            aria-label={item.label}
            aria-current={on ? "page" : undefined}
            className={`u5-rail-btn ${on ? "on" : ""}`}
          >
            <Icon size={18} strokeWidth={1.75} variant={on ? "fill" : "outline"} className="shrink-0" />
            <span className="truncate">{item.label}</span>
          </button>
        );
      })}

      <div className="u5-rail-sep" />

      {RAIL_SERVICES.map((item) => {
        const Icon = item.icon;
        const on = activeModule === item.id;
        return (
          <button
            key={item.id}
            type="button"
            onClick={() => onSelectModule(item.id)}
            title={item.label}
            aria-label={item.label}
            aria-current={on ? "page" : undefined}
            className={`u5-rail-btn ${on ? "on" : ""}`}
          >
            <Icon size={18} strokeWidth={1.75} variant={on ? "fill" : "outline"} className="shrink-0" />
            <span className="truncate">{item.label}</span>
          </button>
        );
      })}

      <div className="flex-1" />

      <button
        type="button"
        onClick={() => onSelectModule("settings")}
        title={tr("网关设置")}
        aria-label={tr("网关设置")}
        aria-current={activeModule === "settings" ? "page" : undefined}
        className={`u5-rail-btn ${activeModule === "settings" ? "on" : ""}`}
      >
        <IconSettings size={18} strokeWidth={1.75} variant={activeModule === "settings" ? "fill" : "outline"} className="shrink-0" />
        <span className="truncate">{tr("网关设置")}</span>
      </button>
    </aside>
  );
}

export function UniFiShell({
  snap,
  activeModule,
  onSelectModule,
  tabs,
  activeTab,
  onSelectTab,
  live = true,
  liveOffline = false,
  freshness,
  pausedForSpeed = false,
  onToggleLive,
  dark = false,
  onToggleTheme,
  onSearchGo,
  unreadAlarms,
  mobileWhiteBg = false,
  statusBar,
  children,
}: UniFiShellProps) {
  // Mobile scroll-to-collapse floating bottom dock (collapses cleanly to compact bottom-center orb)
  const compact = useCompactLayout();
  const shellTelemetry = useShellTelemetry();
  const [scrollCollapsed, setDockCollapsed] = useState(false);
  const activeDockId: V5Module = MOBILE_DOCK_TABS.some((tab) => tab.id === activeModule)
    ? activeModule
    : "console";
  const dockCollapsed = scrollCollapsed;
  const lastScrollRef = useRef(0);
  const mainRef = useRef<HTMLElement>(null);

  useEffect(() => {
    setDockCollapsed(false);
    lastScrollRef.current = window.scrollY;
    if (!compact) {
      mainRef.current?.scrollTo({ top: 0 });
    }
  }, [activeModule, activeTab, compact]);

  const handleBrandReload = () => {
    if ("serviceWorker" in navigator) {
      void navigator.serviceWorker
        .getRegistration()
        .then((reg) => reg?.update())
        .catch((err: unknown) => {
          if (!(err instanceof DOMException && err.name === "AbortError")) {
            console.warn("[UniFiShell] SW update failed:", err);
          }
        });
    }
    window.location.reload();
  };

  useEffect(() => {
    if (!compact) return;
    const onScroll = () => {
      const y = window.scrollY;
      const delta = y - lastScrollRef.current;
      if (y < 40) {
        setDockCollapsed(false);
      } else if (delta > 18) {
        setDockCollapsed(true);
      } else if (delta < -14) {
        setDockCollapsed(false);
      }
      lastScrollRef.current = y;
    };
    const onRestore = () => {
      lastScrollRef.current = window.scrollY;
      setDockCollapsed(false);
    };
    window.addEventListener("homelab:scroll-restored", onRestore);
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      window.removeEventListener("homelab:scroll-restored", onRestore);
      window.removeEventListener("scroll", onScroll);
    };
  }, [compact]);

  const rawGatewayIp = snap ? snap.router.gatewayIp : shellTelemetry.gatewayIp;
  const rawTempC = snap ? snap.router.tempC : shellTelemetry.routerTempC;
  const rawAuxTempC = snap ? snap.router.auxTempC : shellTelemetry.auxTempC;
  const rawAuxTempLabel = snap ? snap.router.auxTempLabel : shellTelemetry.auxTempLabel;
  const rawPowerW = snap ? snap.router.cpuPowerW : shellTelemetry.powerWatts;
  const rawAuxPowerW = snap ? snap.router.auxPowerW : shellTelemetry.auxPowerWatts;
  const tempStr =
    typeof rawTempC === "number" && Number.isFinite(rawTempC) && rawTempC > 0
      ? `${Math.round(rawTempC)}°C`
      : "";
  const auxTempStr =
    typeof rawAuxTempC === "number" && Number.isFinite(rawAuxTempC) && rawAuxTempC > 0
      ? `${Math.round(rawAuxTempC)}°C`
      : "";
  const mainRouterText = formatMainRouterLabel(rawGatewayIp, rawAuxTempLabel);
  const auxTempText = formatAuxTempLabel(rawAuxTempLabel);
  const powerStr =
    typeof rawPowerW === "number" && Number.isFinite(rawPowerW) && rawPowerW >= 0
      ? `${rawPowerW.toFixed(1)}W`
      : "";
  const auxPowerStr =
    typeof rawAuxPowerW === "number" && Number.isFinite(rawAuxPowerW) && rawAuxPowerW >= 0
      ? `${rawAuxPowerW.toFixed(1)}W`
      : "";
  const showMainPill = Boolean(tempStr || powerStr);
  const showAuxPill = Boolean(auxTempStr || auxPowerStr);
  const resolvedUnreadAlarms =
    unreadAlarms ??
    (snap
      ? snap.systemEvents.filter((e) => e.severity === "warning" || e.severity === "critical").length
      : shellTelemetry.unreadAlarms);
  const resolvedFreshness: SnapshotFreshness = freshness ?? (snap ? snap.freshness : shellTelemetry.freshness);
  const freshnessBanner =
    !liveOffline && !pausedForSpeed && (!live || resolvedFreshness === "paused" || resolvedFreshness === "stale")
      ? !live || resolvedFreshness === "paused"
        ? { text: tr("实时刷新已暂停，当前显示为历史快照"), canResume: Boolean(onToggleLive) }
        : { text: tr("遥测数据已过期，正在重连…"), canResume: false }
      : null;

  return (
    <div
      className={`${compact ? "min-h-dvh" : "flex h-dvh flex-col overflow-hidden"} w-full ${
        mobileWhiteBg
          ? "bg-[var(--u5-canvas)]"
          : "bg-[var(--u5-m-bg)] md:bg-[var(--u5-canvas)]"
      }`}
    >
      {/* ==================== DESKTOP TOP BAR (44px, Pure UniFi 11 — Desktop ONLY!) ==================== */}
      {!compact && (
      <header className="u5-topbar hidden md:flex">
        <div className="flex min-w-0 items-center">
          <button
            type="button"
            onClick={handleBrandReload}
            className="u5-brand-cell"
            title={tr("点击刷新页面")}
            aria-label={tr("刷新页面")}
          >
            <HomeLabBrandH size={23} />
          </button>

          <nav className="flex items-center gap-5 pl-4" aria-label={tr("模块页面")}>
            {tabs.map((tab) => (
              <button
                key={tab.id}
                type="button"
                onClick={() => onSelectTab(tab.id)}
                className={`u5-top-tab ${activeTab === tab.id ? "on" : ""}`}
                aria-current={activeTab === tab.id ? "page" : undefined}
              >
                {tab.label}
              </button>
            ))}
          </nav>
        </div>

        <div className="pointer-events-none absolute left-1/2 -translate-x-1/2 text-[length:var(--u5-fs-base)] font-medium tracking-tight text-[var(--u5-ink-3)]">
          HomeLab
        </div>

        <div className="flex shrink-0 items-center gap-1.5 pr-3">
          {(showMainPill || showAuxPill) && (
            <button
              type="button"
              onClick={() => onSelectModule("hardware")}
              className="u5-mono mr-1.5 hidden items-center gap-2 rounded-full border border-[var(--u5-hairline)] bg-[var(--u5-subtle)] px-2.5 py-1 text-[length:var(--u5-fs-xs)] text-[var(--u5-ink-2)] transition-colors hover:bg-[var(--u5-hover)] hover:text-[var(--u5-ink)] md:inline-flex"
              title={tr("查看硬件与温控")}
            >
              {showMainPill && (
                <span className="inline-flex items-center gap-1 whitespace-nowrap">
                  <span className="text-[var(--u5-ink-3)]">{mainRouterText}</span>
                  {tempStr && <span className="font-semibold text-[var(--u5-ink)]">{tempStr}</span>}
                  {powerStr && <span className="text-[var(--u5-ink-3)]">{powerStr}</span>}
                </span>
              )}
              {showMainPill && showAuxPill && <span className="h-3 w-px bg-[var(--u5-hairline)]" aria-hidden="true" />}
              {showAuxPill && (
                <span className="inline-flex items-center gap-1 whitespace-nowrap">
                  <span className="text-[var(--u5-ink-3)]">{auxTempText}</span>
                  {auxTempStr && <span className="font-semibold text-[var(--u5-ink)]">{auxTempStr}</span>}
                  {auxPowerStr && <span className="text-[var(--u5-ink-3)]">{auxPowerStr}</span>}
                </span>
              )}
            </button>
          )}

          <GlobalSearch snap={snap} onGo={onSearchGo} />

          <button
            type="button"
            onClick={onToggleLive}
            title={live ? tr("暂停实时刷新") : tr("恢复实时刷新")}
            aria-label={live ? tr("暂停实时刷新") : tr("恢复实时刷新")}
            className="inline-flex h-8 w-8 items-center justify-center rounded-full text-[var(--u5-ink-2)] transition-colors hover:bg-[var(--u5-hover)] hover:text-[var(--u5-ink)]"
          >
            {live ? <IconPause size={14} variant="outline" /> : <IconPlay size={14} variant="fill" />}
          </button>

          <LanguageToggleButton variant="topbar" />

          <button
            type="button"
            onClick={onToggleTheme}
            title={dark ? tr("切换浅色模式") : tr("切换深色模式")}
            aria-label={tr("切换明暗主题")}
            className="inline-flex h-8 w-8 items-center justify-center rounded-full text-[var(--u5-ink-2)] transition-colors hover:bg-[var(--u5-hover)] hover:text-[var(--u5-ink)]"
          >
            <HalfMoonIcon size={15.5} />
          </button>
        </div>
      </header>
      )}

      {/* Offline Banner */}
      {liveOffline && (
        <div className="shrink-0 bg-[var(--u5-warn-soft)] px-4 py-1.5 text-center text-[length:var(--u5-fs-sm)] font-medium text-[var(--u5-warn)]">
          {tr("与主路由的实时遥测暂时中断，正在自动重连...")}
        </div>
      )}

      {/* Global Freshness Banner (Paused / Stale) */}
      {freshnessBanner && (
        <div
          role="status"
          className="flex shrink-0 items-center justify-center gap-2.5 border-b border-[var(--u5-hairline)] bg-[var(--u5-warn-soft)] px-4 py-1.5 text-[length:var(--u5-fs-sm)] font-medium text-[var(--u5-warn)]"
        >
          <span>{freshnessBanner.text}</span>
          {freshnessBanner.canResume && (
            <button
              type="button"
              onClick={onToggleLive}
              className="inline-flex items-center gap-1 rounded-full bg-[var(--u5-surface)] px-2.5 py-0.5 text-[length:var(--u5-fs-xs)] font-semibold text-[var(--u5-ink)] shadow-[var(--u5-shadow-seg)] transition-colors hover:bg-[var(--u5-hover)]"
            >
              <IconPlay size={10} variant="fill" />
              <span>{tr("恢复")}</span>
            </button>
          )}
        </div>
      )}

      {/* ==================== SHELL BODY (Desktop Left Rail + Fluid Main Workspace) ==================== */}
      <div className={`flex w-full ${compact ? "min-h-dvh" : "min-h-0 flex-1 overflow-hidden"}`}>
        {!compact && <DesktopLeftRail activeModule={activeModule} onSelectModule={onSelectModule} />}

        {compact ? (
          <main
            aria-label={tabs.find((tab) => tab.id === activeTab)?.label}
            className="u5-mobile-main min-w-0 flex-1 pt-[env(safe-area-inset-top)] pb-[calc(88px+env(safe-area-inset-bottom))]"
          >
            <GlobalSearch snap={snap} onGo={onSearchGo} headless />
            {statusBar}
            {children}
          </main>
        ) : (
          <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
            {statusBar}
            <main ref={mainRef} className="u5-main-scroll flex min-h-0 min-w-0 flex-1 flex-col">
              {children}
            </main>
          </div>
        )}
      </div>

      {/* ==================== MOBILE FLOATING COLLAPSIBLE 5-ICON BOTTOM DOCK ==================== */}
      {compact && (
        <nav className="u5-m-dock-wrap md:hidden" data-collapsed={dockCollapsed ? "true" : "false"}>
          <div
            role="tablist"
            data-glass-host=""
            className="u5-m-dock-pill"
            data-collapsed={dockCollapsed ? "true" : "false"}
            aria-label={tr("底部主导航")}
            onClick={() => {
              if (dockCollapsed) setDockCollapsed(false);
            }}
          >
            <DockGlass value={activeDockId} collapsed={dockCollapsed} />
            {MOBILE_DOCK_TABS.map((item) => {
              const Icon = item.icon;
              const on = activeDockId === item.id;
              const showBadge =
                resolvedUnreadAlarms > 0 && (dockCollapsed ? on : item.id === "console");
              return (
                <button
                  key={item.id}
                  type="button"
                  role="tab"
                  aria-selected={on}
                  onClick={(e) => {
                    if (dockCollapsed) {
                      e.stopPropagation();
                      setDockCollapsed(false);
                      return;
                    }
                    onSelectModule(item.id);
                  }}
                  className={`u5-m-dock-btn ${on ? "on" : ""}`}
                  aria-label={item.label}
                  title={item.label}
                  aria-current={on ? "page" : undefined}
                  aria-hidden={dockCollapsed && !on ? true : undefined}
                  tabIndex={dockCollapsed && !on ? -1 : 0}
                >
                  {on && <span aria-hidden="true" data-glass-highlight="" className="u5-m-dock-highlight" />}
                  {/* Keyed: the lens keeps a picture of each icon element. */}
                  <Icon key={on ? "on" : "off"} size={21} strokeWidth={1.9} variant={on ? "fill" : "outline"} />
                  {showBadge && <span className="u5-m-dock-badge" />}
                </button>
              );
            })}
          </div>
        </nav>
      )}
    </div>
  );
}
