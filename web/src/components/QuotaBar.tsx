import type { CSSProperties } from "react";
import type { QuotaPaceResult, QuotaPaceStatus } from "../lib/quotaPace";
import "./QuotaBar.css";

export type QuotaBarTone = "ok" | "warn" | "danger";

const FILL_TONE_CLASS: Record<QuotaBarTone, string> = {
  ok: "quota-bar-fill is-ok",
  warn: "quota-bar-fill is-warn",
  danger: "quota-bar-fill is-danger",
};

const PACE_SLIDER_CLASS: Record<QuotaPaceStatus, string> = {
  fast: "quota-bar-slider is-fast",
  slow: "quota-bar-slider is-slow",
  even: "quota-bar-slider is-even",
};

const PACE_TAG_CLASS: Record<QuotaPaceStatus, string> = {
  fast: "quota-pace-tag is-fast",
  slow: "quota-pace-tag is-slow",
  even: "quota-pace-tag is-even",
};

interface QuotaBarProps {
  fillPct: number;
  tone: QuotaBarTone;
  pace: QuotaPaceResult | null;
  haloColor?: string;
}

export function QuotaBar({ fillPct, tone, pace, haloColor }: QuotaBarProps) {
  const clampedFill = Math.min(100, Math.max(0, fillPct));
  const style = haloColor
    ? ({ "--quota-bar-halo": haloColor } as CSSProperties)
    : undefined;

  return (
    <div className="quota-bar-track" style={style} title={pace?.tooltip}>
      <div className="quota-bar-clip">
        <div
          className={FILL_TONE_CLASS[tone]}
          style={{ width: `${clampedFill}%` }}
        />
      </div>
      {pace && (
        <span
          className={PACE_SLIDER_CLASS[pace.status]}
          style={{ left: `${pace.markerPct}%` }}
          aria-hidden="true"
        />
      )}
    </div>
  );
}

export function QuotaPaceTag({ pace }: { pace: QuotaPaceResult }) {
  return (
    <span className={PACE_TAG_CLASS[pace.status]} title={pace.tooltip}>
      {pace.label}
    </span>
  );
}
