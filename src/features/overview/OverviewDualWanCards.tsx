import { tr } from "../../i18n/index.ts";
import type { WanLinkInfo } from "../../types/network";
import { IspCarrierLogo } from "../../components/IspCarrierLogo";
import { fmtMbps } from "../../components/v5/UniFiPrimitives";

export function OverviewWanLinkDetail({ link }: { link: WanLinkInfo }) {
  return (
    <div className="flex flex-col text-[length:var(--u5-fs-sm)]">
      <div className="flex items-center justify-between gap-3 py-[3px]">
        <span className="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap text-[var(--u5-ink-2)]">
          <IspCarrierLogo carrierId={link.carrierId} size={14} />
          <span>{link.label}</span>
        </span>
        <span className={`u5-mono whitespace-nowrap font-medium ${link.online ? "text-[var(--u5-ok)]" : "text-[var(--u5-bad)]"}`}>
          {link.online ? tr("在线") : tr("离线")}
        </span>
      </div>
      <div className="flex items-center justify-between gap-3 py-[3px]">
        <span className="shrink-0 whitespace-nowrap text-[var(--u5-ink-2)]">WAN IPv4</span>
        <span className="u5-mono truncate text-right font-medium text-[var(--u5-ink)]">{link.ipv4 || "-"}</span>
      </div>
      {link.gateway && (
        <div className="flex items-center justify-between gap-3 py-[3px]">
          <span className="shrink-0 whitespace-nowrap text-[var(--u5-ink-2)]">{tr("网关地址")}</span>
          <span className="u5-mono truncate text-right font-medium text-[var(--u5-ink)]">{link.gateway}</span>
        </div>
      )}
      {link.ipv6Prefix && (
        <div className="flex items-center justify-between gap-3 py-[3px]">
          <span className="shrink-0 whitespace-nowrap text-[var(--u5-ink-2)]">{tr("IPv6 前缀")}</span>
          <span className="u5-mono truncate text-right text-[length:var(--u5-fs-xs)] font-medium text-[var(--u5-ink)]">
            {link.ipv6Prefix}
          </span>
        </div>
      )}
      <div className="flex items-center justify-between gap-3 py-[3px]">
        <span className="shrink-0 whitespace-nowrap text-[var(--u5-ink-2)]">{tr("实时速率")}</span>
        <span className="u5-mono inline-flex items-center gap-2 whitespace-nowrap font-medium">
          <span className="text-[var(--rate-up)]">↑ {fmtMbps(link.txMbps)}</span>
          <span className="text-[var(--rate-down)]">↓ {fmtMbps(link.rxMbps)}</span>
        </span>
      </div>
      {link.portId && (
        <div className="flex items-center justify-between gap-3 py-[3px]">
          <span className="shrink-0 whitespace-nowrap text-[var(--u5-ink-2)]">{tr("物理接口")}</span>
          <span className="u5-mono whitespace-nowrap font-medium text-[var(--u5-ink)]">
            {link.portId}
            {link.upLimitMbps ? ` / CAKE ${link.upLimitMbps}M` : ""}
          </span>
        </div>
      )}
    </div>
  );
}

export function OverviewDualWanSummary({ links }: { links: WanLinkInfo[] }) {
  return (
    <div className="flex flex-col gap-2">
      {links.map((link) => (
        <div
          key={link.id}
          className="flex flex-col gap-1 rounded-[var(--u5-r-sm)] border border-[var(--u5-hairline)] bg-[var(--u5-subtle)] px-2.5 py-2 text-[length:var(--u5-fs-xs)]"
        >
          <div className="flex items-center justify-between gap-2">
            <span className="inline-flex min-w-0 items-center gap-1.5 font-semibold text-[var(--u5-ink)]">
              <IspCarrierLogo carrierId={link.carrierId} size={14} />
              <span className="truncate">{link.id} {link.label}</span>
            </span>
            <span
              className={`h-2 w-2 shrink-0 rounded-full ${
                link.online ? "bg-[var(--u5-ok)]" : "bg-[var(--u5-bad)]"
              }`}
            />
          </div>
          <div className="u5-mono flex items-center justify-between gap-2 text-[var(--u5-ink-2)]">
            <span className="truncate">{link.ipv4 || "—"}</span>
            <span className="inline-flex shrink-0 items-center gap-1.5 font-medium">
              <span className="text-[var(--rate-up)]">↑ {fmtMbps(link.txMbps)}</span>
              <span className="text-[var(--rate-down)]">↓ {fmtMbps(link.rxMbps)}</span>
            </span>
          </div>
          {(link.ipv6Prefix || link.upLimitMbps) && (
            <div className="u5-mono flex items-center justify-between gap-2 text-[var(--u5-ink-3)]">
              <span className="truncate">{link.ipv6Prefix || link.iface}</span>
              {link.upLimitMbps && <span className="shrink-0">CAKE {link.upLimitMbps}M</span>}
            </div>
          )}
        </div>
      ))}
    </div>
  );
}
