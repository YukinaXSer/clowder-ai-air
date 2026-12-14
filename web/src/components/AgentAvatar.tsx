import type { Agent } from "../lib/api";

export interface HarnessInfo {
  id: string;
  label: string;
  color: string;
  models: string[];
}

export const HARNESS_LIST: HarnessInfo[] = [
  {
    id: "claude",
    label: "Claude Code",
    color: "#c96442",
    models: ["claude-opus-4-6", "claude-sonnet-4-6", "claude-haiku-4-5"],
  },
  {
    id: "codex",
    label: "Codex CLI",
    color: "#0f7b6c",
    models: ["gpt-5.3-codex", "o3-pro", "o4-mini"],
  },
  {
    id: "gemini",
    label: "Gemini CLI",
    color: "#2383e2",
    models: ["gemini-2.5-pro", "gemini-2.5-flash"],
  },
  {
    id: "mock",
    label: "Mock 离线",
    color: "#6b6962",
    models: [],
  },
];

export const HARNESS_MAP: Record<string, HarnessInfo> = Object.fromEntries(
  HARNESS_LIST.map((h) => [h.id, h]),
);

export function getHarnessInfo(adapter: string): HarnessInfo {
  return (
    HARNESS_MAP[adapter] ?? {
      id: adapter || "custom",
      label: adapter || "CLI",
      color: "#6b6962",
      models: [],
    }
  );
}

export function formatHarnessModel(adapter: string, model?: string): string {
  const h = getHarnessInfo(adapter);
  const m = (model ?? "").trim();
  return m ? `${h.label} × ${m}` : `${h.label} · 默认模型`;
}

export interface AvatarPalette {
  color: string;
  bg: string;
  fg: string;
}

export const AVATAR_PALETTES: AvatarPalette[] = [
  { color: "#c96442", bg: "#f3e6de", fg: "#9a4428" },
  { color: "#0f7b6c", bg: "#e1f0ec", fg: "#0b5c51" },
  { color: "#2383e2", bg: "#e5effa", fg: "#155ba1" },
  { color: "#6b5ce7", bg: "#efedf8", fg: "#5244bf" },
  { color: "#c47f17", bg: "#f5ecd8", fg: "#8a5708" },
  { color: "#52504a", bg: "#ecebe8", fg: "#37352f" },
];

export function paletteForColor(color?: string): AvatarPalette {
  const match = AVATAR_PALETTES.find(
    (p) => p.color.toLowerCase() === (color ?? "").toLowerCase(),
  );
  if (match) return match;
  return {
    color: color || "#52504a",
    bg: "rgba(55, 53, 47, 0.08)",
    fg: color || "#37352f",
  };
}

const svgData = (svg: string) => `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`;

export const PRESET_AVATARS: { id: string; label: string; color: string; url: string }[] = [
  {
    id: "terracotta",
    label: "暖陶肖像",
    color: "#c96442",
    url: svgData(
      `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#f3e6de"/><circle cx="32" cy="26" r="13" fill="#c96442"/><path d="M12 58c4-12 12-17 20-17s16 5 20 17" fill="#37352f"/></svg>`,
    ),
  },
  {
    id: "pine",
    label: "松青极简",
    color: "#0f7b6c",
    url: svgData(
      `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#e1f0ec"/><rect x="18" y="16" width="28" height="28" rx="14" fill="#0f7b6c"/><circle cx="27" cy="29" r="2.6" fill="#fff"/><circle cx="37" cy="29" r="2.6" fill="#fff"/><path d="M27 36c3 2.5 7 2.5 10 0" stroke="#fff" stroke-width="2.4" fill="none" stroke-linecap="round"/></svg>`,
    ),
  },
  {
    id: "sky",
    label: "晴蓝菱徽",
    color: "#2383e2",
    url: svgData(
      `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#e5effa"/><path d="M32 12l16 20-16 20-16-20z" fill="#2383e2"/><circle cx="32" cy="32" r="6" fill="#fff"/></svg>`,
    ),
  },
  {
    id: "slate",
    label: "墨石切面",
    color: "#52504a",
    url: svgData(
      `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#ebeae6"/><polygon points="32,12 52,46 12,46" fill="#37352f"/><circle cx="32" cy="35" r="5" fill="#e6a944"/></svg>`,
    ),
  },
  {
    id: "amber",
    label: "暖琥珀环",
    color: "#c47f17",
    url: svgData(
      `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#f5ecd8"/><circle cx="32" cy="32" r="16" fill="none" stroke="#c47f17" stroke-width="6"/><circle cx="32" cy="32" r="5" fill="#37352f"/></svg>`,
    ),
  },
  {
    id: "violet",
    label: "靛紫双星",
    color: "#6b5ce7",
    url: svgData(
      `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#efedf8"/><circle cx="26" cy="34" r="11" fill="#6b5ce7"/><circle cx="40" cy="24" r="7" fill="#37352f"/></svg>`,
    ),
  },
];

const PRESET_URL_MAP = new Map(PRESET_AVATARS.map((p) => [p.id, p.url]));

export function HarnessGlyph({ adapter, size = 12 }: { adapter: string; size?: number }) {
  const color = getHarnessInfo(adapter).color;
  return (
    <svg width={size} height={size} viewBox="0 0 16 16" fill="none" aria-hidden="true">
      {adapter === "claude" && (
        <path
          d="M8 2v12M2.8 5l10.4 6M13.2 5L2.8 11"
          stroke={color}
          strokeWidth="2"
          strokeLinecap="round"
        />
      )}
      {adapter === "codex" && (
        <>
          <rect x="2.2" y="2.2" width="11.6" height="11.6" rx="3" stroke={color} strokeWidth="1.7" />
          <path
            d="M5.6 6.2L7.8 8l-2.2 1.8M9 10h2"
            stroke={color}
            strokeWidth="1.6"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </>
      )}
      {adapter === "gemini" && (
        <path
          d="M8 1.5c.7 3.6 2.9 5.8 6.5 6.5-3.6.7-5.8 2.9-6.5 6.5-.7-3.6-2.9-5.8-6.5-6.5 3.6-.7 5.8-2.9 6.5-6.5z"
          fill={color}
        />
      )}
      {adapter !== "claude" && adapter !== "codex" && adapter !== "gemini" && (
        <path
          d="M5.5 4.2L2.2 8l3.3 3.8M10.5 4.2L13.8 8l-3.3 3.8M9 3.5L7 12.5"
          stroke={color}
          strokeWidth="1.7"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      )}
    </svg>
  );
}

export async function resizeImageToAvatarDataURL(file: File, maxSize = 160): Promise<string> {
  const dataUrl = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () =>
      typeof reader.result === "string" ? resolve(reader.result) : reject(new Error("读取图片失败"));
    reader.onerror = () => reject(new Error("读取图片失败"));
    reader.readAsDataURL(file);
  });

  const img = await new Promise<HTMLImageElement>((resolve, reject) => {
    const el = new Image();
    el.onload = () => resolve(el);
    el.onerror = () => reject(new Error("无法解析该图片格式"));
    el.src = dataUrl;
  });

  const side = Math.min(img.width, img.height);
  const sx = (img.width - side) / 2;
  const sy = (img.height - side) / 2;
  const canvas = document.createElement("canvas");
  canvas.width = maxSize;
  canvas.height = maxSize;
  const ctx = canvas.getContext("2d");
  if (!ctx) return dataUrl;
  ctx.drawImage(img, sx, sy, side, side, 0, 0, maxSize, maxSize);
  try {
    const webp = canvas.toDataURL("image/webp", 0.86);
    if (webp.startsWith("data:image/webp")) return webp;
  } catch {
    // fallback to png
  }
  return canvas.toDataURL("image/png");
}

interface AgentAvatarProps {
  agent?: Pick<Agent, "displayName" | "name" | "avatar" | "color" | "adapter">;
  size?: number;
  showHarnessCorner?: boolean;
}

export function AgentAvatar({
  agent,
  size = 36,
  showHarnessCorner = false,
}: AgentAvatarProps) {
  const displayName = agent?.displayName || agent?.name || "A";
  const avatarVal = (agent?.avatar ?? "").trim();
  const adapter = agent?.adapter || "claude";
  const pal = paletteForColor(agent?.color);

  let imgSrc = "";
  let text = "";
  let isEmoji = false;

  if (avatarVal.startsWith("data:image/") || avatarVal.startsWith("http://") || avatarVal.startsWith("https://")) {
    imgSrc = avatarVal;
  } else if (avatarVal.startsWith("preset:")) {
    imgSrc = PRESET_URL_MAP.get(avatarVal.slice(7)) ?? "";
  } else if (avatarVal.startsWith("emoji:")) {
    text = avatarVal.slice(6).trim() || "✦";
    isEmoji = true;
  } else if (avatarVal.startsWith("mono:")) {
    text = avatarVal.slice(5).trim().slice(0, 2) || displayName.slice(0, 1);
  }

  if (!imgSrc && !text) {
    // Graceful default: crisp first char of displayName
    text = Array.from(displayName.trim()).slice(0, 1).join("").toUpperCase() || "A";
  }

  const radius = Math.max(5, Math.round(size * 0.27));
  const cornerSize = Math.max(14, Math.round(size * 0.44));

  return (
    <span className="agent-avatar-wrap" style={{ width: size, height: size }}>
      <span
        className="agent-avatar"
        style={{
          width: size,
          height: size,
          borderRadius: radius,
          background: imgSrc ? "var(--subtle)" : pal.bg,
          color: pal.fg,
          fontSize: isEmoji ? Math.round(size * 0.54) : Math.round(size * 0.38),
        }}
      >
        {imgSrc ? <img src={imgSrc} alt={displayName} /> : <span>{text}</span>}
      </span>

      {showHarnessCorner && (
        <span
          className="agent-avatar-corner"
          style={{ width: cornerSize, height: cornerSize }}
          title={getHarnessInfo(adapter).label}
        >
          <HarnessGlyph adapter={adapter} size={Math.round(cornerSize * 0.64)} />
        </span>
      )}
    </span>
  );
}
