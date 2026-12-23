import { tr } from "./i18n.ts";

/**
 * Human avatar palette, parsing, and lightweight client-side image compression.
 * Mirrors backend `store.SanitizeUserAvatar` formats:
 *   - "" (deterministic pastel tone + initial)
 *   - "mono:<tone>" (explicit pastel tone + initial)
 *   - "emoji:<emoji>"
 *   - "data:image/(webp|jpeg|png);base64,..." (<= 24 KiB target, <= 32 KiB server cap)
 */

export const HUMAN_AVATAR_TONES = [
  "blue",
  "sage",
  "amber",
  "rose",
  "violet",
  "teal",
  "terracotta",
  "slate",
] as const;

export type HumanAvatarTone = (typeof HUMAN_AVATAR_TONES)[number];

export function formatHumanAvatarToneLabel(tone: HumanAvatarTone): string {
  switch (tone) {
    case "blue":
      return tr("晴蓝", "Sky");
    case "sage":
      return tr("青苔", "Sage");
    case "amber":
      return tr("暖杏", "Apricot");
    case "rose":
      return tr("绯樱", "Rose");
    case "violet":
      return tr("丁香", "Lilac");
    case "teal":
      return tr("海青", "Teal");
    case "terracotta":
      return tr("陶土", "Terracotta");
    case "slate":
      return tr("石青", "Slate");
  }
}

export const HUMAN_AVATAR_EMOJI_PRESETS: readonly string[] = [
  "🧑‍💻", "👩‍💻", "🧑‍🎨", "🧑‍🚀", "🧙", "🕵️",
  "😎", "🙂", "🤓", "🥳", "😴", "🤔",
  "🐱", "🐶", "🦊", "🐼", "🦉", "🐙",
  "☕", "🍵", "🌿", "🌙", "⚡", "✨",
];

const TONE_SET = new Set<string>(HUMAN_AVATAR_TONES);

/** Deterministic hash mapping a stable seed (deviceId or name) to one of the 8 pastel tones. */
export function pickHumanAvatarTone(seed: string): HumanAvatarTone {
  const s = seed.trim().toLowerCase();
  if (!s) return "blue";
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return HUMAN_AVATAR_TONES[(h >>> 0) % HUMAN_AVATAR_TONES.length];
}

/** Extracts a crisp single-grapheme initial from a display name. */
export function extractHumanInitial(name?: string, fallback?: string): string {
  const fb = fallback ?? tr("我", "M");
  const clean = (name ?? "").trim();
  if (!clean) return fb;
  const first = Array.from(clean)[0] ?? fb;
  return /^[a-z]$/.test(first) ? first.toUpperCase() : first;
}

export type ParsedHumanAvatar =
  | { kind: "image"; src: string }
  | { kind: "emoji"; emoji: string }
  | { kind: "mono"; initial: string; tone: HumanAvatarTone; explicitTone: boolean };

export function parseHumanAvatar(
  avatar?: string,
  name?: string,
  seed?: string,
  fallbackInitial?: string,
): ParsedHumanAvatar {
  const raw = (avatar ?? "").trim();
  if (
    raw.startsWith("data:image/webp;base64,") ||
    raw.startsWith("data:image/jpeg;base64,") ||
    raw.startsWith("data:image/png;base64,")
  ) {
    return { kind: "image", src: raw };
  }
  if (raw.startsWith("emoji:")) {
    const emoji = raw.slice(6).trim();
    if (emoji) return { kind: "emoji", emoji };
  }
  const initial = extractHumanInitial(name, fallbackInitial);
  if (raw.startsWith("mono:")) {
    const tone = raw.slice(5).trim().toLowerCase();
    if (TONE_SET.has(tone)) {
      return { kind: "mono", initial, tone: tone as HumanAvatarTone, explicitTone: true };
    }
  }
  return {
    kind: "mono",
    initial,
    tone: pickHumanAvatarTone(seed?.trim() || name?.trim() || "me"),
    explicitTone: false,
  };
}

const TARGET_MAX_AVATAR_BYTES = 24 * 1024;
const SERVER_MAX_AVATAR_BYTES = 31 * 1024;

/**
 * Center-crops and compresses an uploaded image file to a crisp 128×128 square data URL
 * (WebP preferred, JPEG fallback) well within the 32 KiB cross-machine sync budget.
 */
export async function resizeImageToHumanAvatarDataURL(file: File): Promise<string> {
  if (!file.type.startsWith("image/") || file.type === "image/svg+xml") {
    throw new Error(tr("请选择 PNG、JPG 或 WebP 格式的图片", "Please choose a PNG, JPG, or WebP image"));
  }
  const img = await new Promise<HTMLImageElement>((resolve, reject) => {
    const url = URL.createObjectURL(file);
    const el = new Image();
    el.onload = () => {
      URL.revokeObjectURL(url);
      resolve(el);
    };
    el.onerror = () => {
      URL.revokeObjectURL(url);
      reject(new Error(tr("图片读取失败，请更换图片重试", "Failed to read image, please try another")));
    };
    el.src = url;
  });

  const srcSize = Math.min(img.naturalWidth || img.width, img.naturalHeight || img.height);
  const sx = Math.max(0, Math.floor(((img.naturalWidth || img.width) - srcSize) / 2));
  const sy = Math.max(0, Math.floor(((img.naturalHeight || img.height) - srcSize) / 2));

  const tryEncode = (dim: number, mime: string, quality: number): string => {
    const canvas = document.createElement("canvas");
    canvas.width = dim;
    canvas.height = dim;
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error(tr("浏览器不支持图片裁剪", "Browser canvas is unavailable"));
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(img, sx, sy, srcSize, srcSize, 0, 0, dim, dim);
    return canvas.toDataURL(mime, quality);
  };

  for (const dim of [128, 96]) {
    for (const mime of ["image/webp", "image/jpeg"]) {
      for (const q of [0.84, 0.72, 0.58]) {
        try {
          const out = tryEncode(dim, mime, q);
          if (out.startsWith(`data:${mime};base64,`) && out.length <= TARGET_MAX_AVATAR_BYTES) {
            return out;
          }
          if (out.startsWith(`data:${mime};base64,`) && dim === 96 && q === 0.58 && out.length <= SERVER_MAX_AVATAR_BYTES) {
            return out;
          }
        } catch {
          // try next format/quality
        }
      }
    }
  }
  throw new Error(tr("图片压缩后仍超出大小限制，请换一张更简单的图片", "Image is still too large after compression, please try a simpler one"));
}
