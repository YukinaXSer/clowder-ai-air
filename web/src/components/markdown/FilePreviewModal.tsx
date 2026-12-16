import { Check, Copy, Download, ExternalLink, FileCode2, FolderOpen, X } from "lucide-react";
import { useEffect, useState } from "react";
import { openExternalLink } from "../../lib/externalLink";
import { useFileActions } from "../FileContextMenu";

interface ImageLightboxProps {
  src: string;
  alt?: string;
  fileRef?: string;
  onOpenFile?: (fileRef: string) => void;
  onClose: () => void;
}

export function ImageLightbox({ src, alt, fileRef, onOpenFile, onClose }: ImageLightboxProps) {
  const [copied, setCopied] = useState(false);
  const fileActions = useFileActions();

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const handleCopyImage = async () => {
    try {
      if (typeof ClipboardItem === "undefined" || !navigator.clipboard?.write) return;
      const resp = await fetch(src);
      const blob = await resp.blob();
      const pngBlob =
        blob.type === "image/png"
          ? blob
          : await new Promise<Blob>((resolve, reject) => {
              const img = new Image();
              img.crossOrigin = "anonymous";
              img.onload = () => {
                const canvas = document.createElement("canvas");
                canvas.width = img.naturalWidth;
                canvas.height = img.naturalHeight;
                const ctx = canvas.getContext("2d");
                if (!ctx) {
                  reject(new Error("canvas unavailable"));
                  return;
                }
                ctx.drawImage(img, 0, 0);
                canvas.toBlob((out) => (out ? resolve(out) : reject(new Error("toBlob failed"))), "image/png");
              };
              img.onerror = () => reject(new Error("image load failed"));
              img.src = URL.createObjectURL(blob);
            });
      await navigator.clipboard.write([new ClipboardItem({ "image/png": pngBlob })]);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    } catch {
      // Fallback: copy image URL or name silently ignored if clipboard blocked
    }
  };

  const downloadHref = src.includes("?") ? `${src}&download=1` : `${src}?download=1`;

  return (
    <div className="md-lightbox-backdrop" onClick={onClose}>
      <div className="md-lightbox-panel" onClick={(e) => e.stopPropagation()}>
        <div className="md-lightbox-bar">
          <span className="md-lightbox-title">{alt || "图片预览"}</span>
          <div className="md-lightbox-controls">
            {fileRef && onOpenFile && (
              <button
                type="button"
                className="md-head-btn"
                onClick={() => {
                  onClose();
                  onOpenFile(fileRef);
                }}
                title="在标签页中打开"
              >
                <FileCode2 size={12} />
                <span>标签页</span>
              </button>
            )}
            {fileRef && fileActions && (
              <>
                <button
                  type="button"
                  className="md-head-btn"
                  onClick={() => void fileActions.revealInFileManager(fileRef)}
                  title={fileActions.revealLabel}
                >
                  <FolderOpen size={12} />
                  <span>{fileActions.revealLabel}</span>
                </button>
                <button
                  type="button"
                  className="md-head-btn"
                  onClick={() => void fileActions.openInDefaultApp(fileRef)}
                  title="用默认应用打开"
                >
                  <ExternalLink size={12} />
                  <span>外部打开</span>
                </button>
              </>
            )}
            {!fileRef && /^https?:\/\//i.test(src) && (
              <button
                type="button"
                className="md-head-btn"
                onClick={() => void openExternalLink(src)}
                title="在浏览器中打开原图"
              >
                <ExternalLink size={12} />
                <span>浏览器打开</span>
              </button>
            )}
            {typeof ClipboardItem !== "undefined" && (
              <button
                type="button"
                className={`md-head-btn${copied ? " is-copied" : ""}`}
                onClick={() => void handleCopyImage()}
                title="复制图片"
              >
                {copied ? <Check size={12} /> : <Copy size={12} />}
                <span>{copied ? "已复制" : "复制"}</span>
              </button>
            )}
            <a
              href={downloadHref}
              download={alt || "image"}
              className="md-head-btn"
              title="下载图片"
            >
              <Download size={12} />
              <span>下载</span>
            </a>
            <button
              type="button"
              className="md-head-btn"
              onClick={onClose}
              title="关闭 (Esc)"
            >
              <X size={14} />
            </button>
          </div>
        </div>
        <div className="md-lightbox-stage">
          <img
            src={src}
            alt={alt || ""}
            className="md-lightbox-img"
            onContextMenu={(e) => {
              if (!fileRef || !fileActions) return;
              fileActions.openContextMenu(e, {
                fileRef,
                label: alt,
                imageSrc: src,
              });
            }}
          />
        </div>
      </div>
    </div>
  );
}
