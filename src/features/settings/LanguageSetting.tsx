import { useState } from "react";
import {
  currentLang,
  readLangPreference,
  resolveLang,
  saveLangPreference,
  tr,
  type LangPreference,
} from "../../i18n/index.ts";
import { CapsuleSeg, OutlineSeg } from "../../components/v5/UniFiPrimitives";

// Each language is written in itself, so it can be found from the other one.
const OPTIONS: Array<{ id: LangPreference; label: string }> = [
  { id: "zh", label: "中文" },
  { id: "en", label: "English" },
  { id: "auto", label: tr("自动") },
];

export function LanguageSetting({ compact }: { compact: boolean }) {
  const [pref, setPref] = useState(readLangPreference);
  const change = (next: LangPreference) => {
    if (!saveLangPreference(next)) return;
    setPref(next);
    if (resolveLang(next, navigator.languages) !== currentLang()) window.location.reload();
  };
  return (
    <div className="flex flex-wrap items-center justify-between gap-3">
      <span className="text-[length:var(--u5-fs-base)] font-medium text-[var(--u5-ink)]">{tr("语言")}</span>
      {compact ? (
        <div className="w-full">
          <OutlineSeg ariaLabel={tr("语言")} value={pref} onChange={change} options={OPTIONS} />
        </div>
      ) : (
        <CapsuleSeg value={pref} onChange={change} options={OPTIONS} />
      )}
    </div>
  );
}

export function LanguageToggleButton({ variant = "topbar" }: { variant?: "topbar" | "glass" }) {
  const lang = currentLang();
  const toggle = () => {
    const next: LangPreference = lang === "zh" ? "en" : "zh";
    if (saveLangPreference(next)) window.location.reload();
  };
  if (variant === "glass") {
    return (
      <button
        type="button"
        onClick={toggle}
        title={tr("切换中英文")}
        aria-label={tr("切换中英文")}
        className="text-[length:var(--u5-fs-xs)] font-semibold tracking-tight text-[var(--u5-ink)]"
      >
        {lang === "zh" ? "EN" : "中文"}
      </button>
    );
  }
  return (
    <button
      type="button"
      onClick={toggle}
      title={tr("切换中英文")}
      aria-label={tr("切换中英文")}
      className="inline-flex h-7 items-center gap-1 rounded-full border border-[var(--u5-hairline)] bg-[var(--u5-subtle)] px-2.5 text-[length:var(--u5-fs-xs)] font-semibold text-[var(--u5-ink-2)] transition-colors hover:bg-[var(--u5-hover)] hover:text-[var(--u5-ink)]"
    >
      <span className={lang === "zh" ? "text-[var(--u5-blue)]" : "text-[var(--u5-ink-3)]"}>{"中文"}</span>
      <span className="text-[var(--u5-ink-3)]">/</span>
      <span className={lang === "en" ? "text-[var(--u5-blue)]" : "text-[var(--u5-ink-3)]"}>EN</span>
    </button>
  );
}
