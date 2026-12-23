import { Camera, ImagePlus, RotateCcw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import {
  formatHumanAvatarToneLabel,
  HUMAN_AVATAR_EMOJI_PRESETS,
  HUMAN_AVATAR_TONES,
  parseHumanAvatar,
  resizeImageToHumanAvatarDataURL,
} from "../lib/humanAvatar";
import { useI18n } from "../lib/i18n";
import { AVATAR_SIZE } from "./AgentAvatar";
import { HumanAvatar } from "./HumanAvatar";

export interface HumanAvatarPickerProps {
  name?: string;
  avatar?: string;
  seed?: string;
  size?: number;
  align?: "left" | "right";
  disabled?: boolean;
  onChangeAvatar: (nextAvatar: string) => Promise<void> | void;
}

interface HumanAvatarPopoverPanelProps {
  name?: string;
  avatar?: string;
  seed?: string;
  align: "left" | "right";
  uploading: boolean;
  customEmoji: string;
  errorText: string;
  onCustomEmojiChange: (v: string) => void;
  onApplyCustomEmoji: () => void;
  onSelectAvatar: (next: string) => void;
  onTriggerUpload: () => void;
}

function HumanAvatarPopoverPanel({
  name,
  avatar,
  seed,
  align,
  uploading,
  customEmoji,
  errorText,
  onCustomEmojiChange,
  onApplyCustomEmoji,
  onSelectAvatar,
  onTriggerUpload,
}: HumanAvatarPopoverPanelProps) {
  const { L } = useI18n();
  const parsed = parseHumanAvatar(avatar, name, seed);

  return (
    <div
      className={`human-avatar-pop${align === "right" ? " is-right" : ""}`}
      role="dialog"
      aria-label={L("选择人类头像", "Choose human avatar")}
    >
      <div className="human-avatar-pop-sec">
        <div className="human-avatar-pop-label">{L("首字彩底", "Initial & Tone")}</div>
        <div className="human-avatar-tone-row">
          {HUMAN_AVATAR_TONES.map((toneId) => {
            const active = parsed.kind === "mono" && parsed.tone === toneId;
            const label = formatHumanAvatarToneLabel(toneId);
            return (
              <button
                key={toneId}
                type="button"
                className={`human-avatar-tone-btn${active ? " is-active" : ""}`}
                title={label}
                aria-label={label}
                aria-pressed={active}
                onClick={() => onSelectAvatar(`mono:${toneId}`)}
              >
                <HumanAvatar name={name} avatar={`mono:${toneId}`} size={24} />
              </button>
            );
          })}
        </div>
      </div>

      <div className="human-avatar-pop-sec">
        <div className="human-avatar-pop-label">{L("Emoji", "Emoji")}</div>
        <div className="human-avatar-emoji-grid">
          {HUMAN_AVATAR_EMOJI_PRESETS.map((em) => {
            const active = parsed.kind === "emoji" && parsed.emoji === em;
            return (
              <button
                key={em}
                type="button"
                className={`human-avatar-emoji-btn${active ? " is-active" : ""}`}
                aria-pressed={active}
                onClick={() => onSelectAvatar(`emoji:${em}`)}
              >
                {em}
              </button>
            );
          })}
        </div>
        <div className="human-avatar-custom-emoji">
          <input
            type="text"
            value={customEmoji}
            maxLength={12}
            placeholder={L("输入任意 Emoji…", "Type any emoji…")}
            onChange={(e) => onCustomEmojiChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                onApplyCustomEmoji();
              }
            }}
          />
          <button type="button" disabled={!customEmoji.trim()} onClick={onApplyCustomEmoji}>
            {L("使用", "Use")}
          </button>
        </div>
      </div>

      <div className="human-avatar-pop-div" />

      <button
        type="button"
        className="human-avatar-pop-action"
        disabled={uploading}
        onClick={onTriggerUpload}
      >
        <ImagePlus size={14} />
        <span>
          {uploading
            ? L("正在裁剪压缩…", "Compressing…")
            : L("上传自定义图片…", "Upload custom image…")}
        </span>
      </button>

      {(avatar ?? "").trim() !== "" && (
        <button
          type="button"
          className="human-avatar-pop-action"
          onClick={() => onSelectAvatar("")}
        >
          <RotateCcw size={13} />
          <span>{L("恢复默认首字头像", "Reset to default initial")}</span>
        </button>
      )}

      {errorText && <div className="human-avatar-pop-err">{errorText}</div>}
    </div>
  );
}

export function HumanAvatarPicker({
  name,
  avatar,
  seed,
  size = AVATAR_SIZE.hero,
  align = "left",
  disabled = false,
  onChangeAvatar,
}: HumanAvatarPickerProps) {
  const { L } = useI18n();
  const [open, setOpen] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [customEmoji, setCustomEmoji] = useState("");
  const [errorText, setErrorText] = useState("");
  const anchorRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent) => {
      if (anchorRef.current && !anchorRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  const applyAvatar = async (next: string, closeAfter = true) => {
    setErrorText("");
    try {
      await onChangeAvatar(next);
      if (closeAfter) setOpen(false);
    } catch (err) {
      setErrorText(
        err instanceof Error && err.message.trim()
          ? err.message.trim()
          : L("头像保存失败，请重试", "Failed to save avatar"),
      );
    }
  };

  const handleFileChange = async (file: File | null) => {
    if (!file) return;
    setUploading(true);
    setErrorText("");
    try {
      const dataUrl = await resizeImageToHumanAvatarDataURL(file);
      await applyAvatar(dataUrl, true);
    } catch (err) {
      setErrorText(
        err instanceof Error && err.message.trim()
          ? err.message.trim()
          : L("图片处理失败，请更换图片重试", "Failed to process image"),
      );
    } finally {
      setUploading(false);
    }
  };

  const handleApplyCustomEmoji = () => {
    const val = customEmoji.trim();
    if (!val) return;
    setCustomEmoji("");
    void applyAvatar(`emoji:${val}`, true);
  };

  return (
    <div ref={anchorRef} className="human-avatar-pop-anchor">
      <button
        type="button"
        className="human-avatar-trigger"
        disabled={disabled}
        aria-haspopup="dialog"
        aria-expanded={open}
        title={L("点击更换头像", "Click to change avatar")}
        onClick={() => {
          setErrorText("");
          setOpen((v) => !v);
        }}
      >
        <HumanAvatar name={name} avatar={avatar} seed={seed} size={size} />
        <span className="human-avatar-edit-badge" aria-hidden="true">
          <Camera size={11} strokeWidth={2.1} />
        </span>
      </button>

      <input
        ref={fileInputRef}
        type="file"
        accept="image/png,image/jpeg,image/webp"
        style={{ display: "none" }}
        onChange={(e) => {
          const file = e.target.files?.[0] ?? null;
          e.target.value = "";
          void handleFileChange(file);
        }}
      />

      {open && (
        <HumanAvatarPopoverPanel
          name={name}
          avatar={avatar}
          seed={seed}
          align={align}
          uploading={uploading}
          customEmoji={customEmoji}
          errorText={errorText}
          onCustomEmojiChange={setCustomEmoji}
          onApplyCustomEmoji={handleApplyCustomEmoji}
          onSelectAvatar={(next) => void applyAvatar(next, true)}
          onTriggerUpload={() => fileInputRef.current?.click()}
        />
      )}
    </div>
  );
}
