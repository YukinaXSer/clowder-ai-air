import "katex/dist/katex.min.css";
import {
  AlertCircle,
  AlertTriangle,
  FileText,
  Flame,
  Hash,
  Info,
  Lightbulb,
  Users,
} from "lucide-react";
import React, {
  Children,
  isValidElement,
  memo,
  useMemo,
  useRef,
  useState,
  type MutableRefObject,
  type ReactNode,
} from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import rehypeKatex from "rehype-katex";
import rehypeRaw from "rehype-raw";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { topicFileRawUrl, type Agent } from "../../lib/api";
import {
  buildMentionAliasTable,
  findInlineTokensInText,
  GROUP_DISPLAY_LABELS,
  MODE_DISPLAY_LABELS,
  type MentionAliasEntry,
} from "../../lib/composerHighlight";
import { useUIStyle } from "../../lib/uiStyle";
import { AVATAR_SIZE, AgentAvatar } from "../AgentAvatar";
import { CodeBlock } from "./CodeBlock";
import { ImageLightbox } from "./FilePreviewModal";
import { HtmlVisualFrame } from "./HtmlVisualFrame";
import { TableBlock } from "./TableBlock";
import { parseCodePathRef, preprocessMarkdown } from "./preprocess";

export interface MarkdownContentProps {
  content: string;
  topicId?: string;
  agents?: Agent[];
  streaming?: boolean;
  compact?: boolean;
  onOpenFile?: (fileRef: string) => void;
  onFillComposer?: (text: string) => void;
  onSendPrompt?: (text: string) => void;
}

// Allow safe rich HTML elements (details/summary/kbd/mark/sub/sup/task checkbox) and math classes
// before rehype-katex transforms math nodes into KaTeX DOM.
const sanitizeSchema = {
  ...defaultSchema,
  tagNames: [
    ...(defaultSchema.tagNames ?? []),
    "details",
    "summary",
    "kbd",
    "mark",
    "sub",
    "sup",
    "ins",
    "del",
  ],
  protocols: {
    ...defaultSchema.protocols,
    href: ["http", "https", "mailto", "file"],
    src: ["http", "https", "file", "data"],
  },
  attributes: {
    ...defaultSchema.attributes,
    code: [
      ...(defaultSchema.attributes?.code ?? []),
      ["className", /^(language-.+|math-inline|math-display)$/],
    ],
    span: [
      ...(defaultSchema.attributes?.span ?? []),
      ["className", /^(math|math-inline|math-display)$/],
    ],
    div: [
      ...(defaultSchema.attributes?.div ?? []),
      ["className", /^(math|math-inline|math-display)$/],
    ],
    details: ["open"],
    input: ["type", "checked", "disabled"],
  },
};

type AlertKind = "note" | "tip" | "important" | "warning" | "caution";

const ALERT_META: Record<AlertKind, { label: string; Icon: typeof Info }> = {
  note: { label: "说明", Icon: Info },
  tip: { label: "提示", Icon: Lightbulb },
  important: { label: "重要", Icon: AlertCircle },
  warning: { label: "注意", Icon: AlertTriangle },
  caution: { label: "警告", Icon: Flame },
};

const ALERT_MARKER_RE = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(?:\n|$)/i;

function extractGitHubAlert(children: ReactNode): { kind: AlertKind; body: ReactNode } | null {
  const arr = Children.toArray(children).filter(
    (c) => !(typeof c === "string" && c.trim() === ""),
  );
  if (arr.length === 0) return null;
  const first = arr[0];
  if (!isValidElement<{ children?: ReactNode }>(first)) {
    return null;
  }
  const pChildren = Children.toArray(first.props.children);
  if (pChildren.length === 0 || typeof pChildren[0] !== "string") {
    return null;
  }
  const match = pChildren[0].match(ALERT_MARKER_RE);
  if (!match) return null;

  const kind = match[1].toLowerCase() as AlertKind;
  const remainderFirstText = pChildren[0].slice(match[0].length);
  const newPChildren: ReactNode[] = [];
  if (remainderFirstText) newPChildren.push(remainderFirstText);
  for (let i = 1; i < pChildren.length; i++) {
    newPChildren.push(pChildren[i]);
  }
  // Drop leading <br> left after "[!NOTE]\n"
  if (newPChildren.length > 0 && isValidElement(newPChildren[0]) && newPChildren[0].type === "br") {
    newPChildren.shift();
  }

  const nextNodes: ReactNode[] = [];
  if (newPChildren.length > 0) {
    nextNodes.push(React.cloneElement(first, { key: "alert-p0" }, ...newPChildren));
  }
  for (let i = 1; i < arr.length; i++) {
    nextNodes.push(arr[i]);
  }
  return { kind, body: nextNodes };
}

function resolveImageSrc(src: string | undefined, topicId?: string): string | undefined {
  if (!src) return undefined;
  const s = src.trim();
  if (!s) return undefined;
  if (
    s.startsWith("http://") ||
    s.startsWith("https://") ||
    s.startsWith("data:") ||
    s.startsWith("blob:") ||
    s.startsWith("/api/")
  ) {
    return s;
  }
  if (topicId) {
    return topicFileRawUrl(topicId, s);
  }
  return s;
}

function decorateMentions(node: ReactNode, aliasTable: readonly MentionAliasEntry[]): ReactNode {
  return Children.map(node, (child, idx) => {
    if (typeof child !== "string" || (!child.includes("@") && !child.includes("#"))) {
      return child;
    }
    const matches = findInlineTokensInText(child, aliasTable);
    if (matches.length === 0) return child;

    const parts: ReactNode[] = [];
    let lastIndex = 0;
    for (const m of matches) {
      if (m.start > lastIndex) {
        parts.push(child.slice(lastIndex, m.start));
      }
      const rawToken = child.slice(m.start, m.end);
      if (m.kind === "mention" && m.agent) {
        parts.push(
          <span
            key={`m-${idx}-${m.start}`}
            className="md-mention-chip"
            title={rawToken}
            style={
              m.agent.color
                ? ({ "--mention-color": m.agent.color } as React.CSSProperties)
                : undefined
            }
          >
            <AgentAvatar agent={m.agent} size={AVATAR_SIZE.text} />
            <span>{m.agent.displayName || m.agent.name}</span>
          </span>,
        );
      } else if (m.kind === "group") {
        const key = rawToken.slice(1).toLowerCase();
        parts.push(
          <span key={`g-${idx}-${m.start}`} className="md-mention-chip is-group" title={rawToken}>
            <Users size={11.5} className="md-mention-ico" />
            <span>{GROUP_DISPLAY_LABELS[key] ?? rawToken}</span>
          </span>,
        );
      } else {
        const key = rawToken.slice(1).toLowerCase();
        parts.push(
          <span key={`t-${idx}-${m.start}`} className="md-mode-chip" title={rawToken}>
            <Hash size={11} className="md-mention-ico" />
            <span>{MODE_DISPLAY_LABELS[key] ?? rawToken.slice(1)}</span>
          </span>,
        );
      }
      lastIndex = m.end;
    }
    if (lastIndex < child.length) parts.push(child.slice(lastIndex));
    return parts;
  });
}

interface MarkdownRenderContext {
  topicId?: string;
  streaming: boolean;
  mentionAliasTable: readonly MentionAliasEntry[];
  onOpenFile?: (fileRef: string) => void;
  onFillComposer?: (text: string) => void;
  onSendPrompt?: (text: string) => void;
  setLightboxImg: (img: { src: string; alt?: string } | null) => void;
}

const REMARK_PLUGINS = [remarkGfm, remarkMath];
const REHYPE_PLUGINS: React.ComponentProps<typeof ReactMarkdown>["rehypePlugins"] = [
  rehypeRaw,
  [rehypeSanitize, sanitizeSchema],
  [rehypeKatex, { throwOnError: false, strict: false }],
];

function createMarkdownComponents(
  ctxRef: MutableRefObject<MarkdownRenderContext>,
  segmentUnclosedFence: boolean,
): Components {
  return {
    // Pass fenced code blocks cleanly to CodeBlock (bypassing default <pre> wrapper).
    pre({ children }) {
      const ctx = ctxRef.current;
      const child = Children.toArray(children)[0];
      if (isValidElement<{ className?: string; children?: ReactNode }>(child)) {
        const cls = child.props.className ?? "";
        if (!cls.includes("math-display")) {
          const rawCode = extractText(child.props.children);
          return (
            <CodeBlock
              className={cls}
              code={rawCode}
              topicId={ctx.topicId}
              streaming={ctx.streaming && segmentUnclosedFence}
              onFillComposer={ctx.onFillComposer}
              onSendPrompt={ctx.onSendPrompt}
            />
          );
        }
      }
      return <pre className="md-code-pre">{children}</pre>;
    },

    code({ node: _node, className, children, ...rest }) {
      const ctx = ctxRef.current;
      const text = extractText(children);
      // Inline code: detect workspace file paths & line numbers -> clickable chip!
      if (!className && ctx.onOpenFile && ctx.topicId && !text.includes("\n")) {
        const ref = parseCodePathRef(text);
        if (ref) {
          return (
            <button
              type="button"
              className="md-file-ref"
              title={`点击预览 ${ref.raw}`}
              onClick={() => ctx.onOpenFile?.(ref.raw)}
            >
              <FileText size={11.5} className="md-file-ref-icon" />
              <span>{text}</span>
            </button>
          );
        }
      }
      return (
        <code className={className ? `md-inline-code ${className}` : "md-inline-code"} {...rest}>
          {children}
        </code>
      );
    },

    p({ children }) {
      return <p>{decorateMentions(children, ctxRef.current.mentionAliasTable)}</p>;
    },

    li({ children, className }) {
      return (
        <li className={className}>
          {decorateMentions(children, ctxRef.current.mentionAliasTable)}
        </li>
      );
    },

    blockquote({ children }) {
      const alert = extractGitHubAlert(children);
      if (alert) {
        const { label, Icon } = ALERT_META[alert.kind];
        return (
          <div className={`md-alert is-${alert.kind}`}>
            <div className="md-alert-title">
              <Icon size={13.5} />
              <span>{label}</span>
            </div>
            <div className="md-alert-body">{alert.body}</div>
          </div>
        );
      }
      return <blockquote>{children}</blockquote>;
    },

    table({ children }) {
      return <TableBlock>{children}</TableBlock>;
    },

    a({ href, children, title }) {
      const ctx = ctxRef.current;
      if (href && href.startsWith("file://") && ctx.onOpenFile && ctx.topicId) {
        return (
          <button
            type="button"
            className="md-file-ref is-link"
            title={title || `预览 ${href}`}
            onClick={() => ctx.onOpenFile?.(href)}
          >
            <FileText size={11.5} className="md-file-ref-icon" />
            <span>{children}</span>
          </button>
        );
      }
      return (
        <a href={href} title={title} target="_blank" rel="noopener noreferrer">
          {children}
        </a>
      );
    },

    img({ src, alt, title }) {
      const ctx = ctxRef.current;
      const resolved = resolveImageSrc(src, ctx.topicId);
      if (!resolved) return null;
      return (
        <img
          src={resolved}
          alt={alt ?? ""}
          title={title}
          loading="lazy"
          className="md-img"
          onClick={() => ctx.setLightboxImg({ src: resolved, alt: alt ?? title })}
        />
      );
    },
  };
}

function MarkdownContentInner({
  content,
  topicId,
  agents,
  streaming = false,
  compact = false,
  onOpenFile,
  onFillComposer,
  onSendPrompt,
}: MarkdownContentProps) {
  const [lightboxImg, setLightboxImg] = useState<{ src: string; alt?: string } | null>(null);

  const { presets } = useUIStyle();
  const preprocessed = useMemo(
    () => preprocessMarkdown(content, streaming),
    [content, streaming],
  );
  const mentionAliasTable = useMemo(
    () => buildMentionAliasTable(agents ?? [], presets, { includeUnavailable: true }),
    [agents, presets],
  );

  const ctxRef = useRef<MarkdownRenderContext>({
    topicId,
    streaming,
    mentionAliasTable,
    onOpenFile,
    onFillComposer,
    onSendPrompt,
    setLightboxImg,
  });
  ctxRef.current = {
    topicId,
    streaming,
    mentionAliasTable,
    onOpenFile,
    onFillComposer,
    onSendPrompt,
    setLightboxImg,
  };

  const components = useMemo(
    () => ({
      closed: createMarkdownComponents(ctxRef, false),
      unclosed: createMarkdownComponents(ctxRef, true),
    }),
    [],
  );

  if (preprocessed.segments.length === 0) return null;

  return (
    <div className={`md-root${compact ? " is-compact" : ""}`}>
      {preprocessed.segments.map((seg, idx) => {
        if (seg.kind === "visual") {
          return (
            <HtmlVisualFrame
              key={`vis-${idx}-${seg.file}`}
              file={seg.file}
              title={seg.title}
              topicId={topicId}
              streaming={streaming}
              onFillComposer={onFillComposer}
              onSendPrompt={onSendPrompt}
            />
          );
        }
        return (
          <ReactMarkdown
            key={`md-${idx}`}
            remarkPlugins={REMARK_PLUGINS}
            rehypePlugins={REHYPE_PLUGINS}
            components={seg.unclosedFence ? components.unclosed : components.closed}
          >
            {seg.text}
          </ReactMarkdown>
        );
      })}

      {lightboxImg && (
        <ImageLightbox
          src={lightboxImg.src}
          alt={lightboxImg.alt}
          onClose={() => setLightboxImg(null)}
        />
      )}
    </div>
  );
}

function extractText(node: ReactNode): string {
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(extractText).join("");
  if (isValidElement<{ children?: ReactNode }>(node)) {
    return extractText(node.props.children);
  }
  return "";
}

export const MarkdownContent = memo(MarkdownContentInner);
