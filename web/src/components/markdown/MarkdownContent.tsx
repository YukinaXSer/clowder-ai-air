import "katex/dist/katex.min.css";
import React, {
  Children,
  isValidElement,
  memo,
  useContext,
  useEffect,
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
import type { Agent, Work } from "../../lib/api";
import { buildMentionAliasTable } from "../../lib/composerHighlight";
import { markdownUrlTransform, rehypeNormalizeLocalFileHrefs } from "../../lib/fileRef";
import { useI18n } from "../../lib/i18n";
import type { LightboxImageItem } from "../../lib/topicImages";
import { extractReferencedTopicIdsFromText } from "../../lib/topicLink";
import { useUIStyle } from "../../lib/uiStyle";
import { useFileActions } from "../FileContextMenu";
import type { OpenWork } from "../MessageWorkCard";
import { useTopicLinkContext } from "../TopicLinkContext";
import { CodeBlock } from "./CodeBlock";
import { ImageLightbox } from "./FilePreviewModal";
import { rehypeGithubHeadingSlugs } from "./githubCompat";
import { HtmlVisualFrame } from "./HtmlVisualFrame";
import {
  ALERT_ICONS,
  InsideLinkContext,
  decorateMentions,
  extractGitHubAlert,
  extractText,
  getAlertLabel,
  renderImageNode,
  renderInlineCodeNode,
  renderLinkNode,
  renderSourceNode,
  renderVideoNode,
  type MarkdownRenderContext,
} from "./markdownDecorators";
import { preprocessMarkdown } from "./preprocess";
import { remarkAutolinkBoundary } from "./remarkAutolinkBoundary";
import { TableBlock } from "./TableBlock";

export interface MarkdownContentProps {
  content: string;
  topicId?: string;
  basePath?: string;
  agents?: Agent[];
  works?: readonly Work[];
  streaming?: boolean;
  compact?: boolean;
  disableMentions?: boolean;
  onOpenFile?: (fileRef: string) => void;
  onOpenWork?: OpenWork;
  onFillComposer?: (text: string) => void;
  onSendPrompt?: (text: string) => void;
  onOpenLightbox?: (img: LightboxImageItem) => void;
}

// Allow safe rich HTML elements (details/summary/kbd/mark/sub/sup/task checkbox/video) and math classes
// before rehype-katex transforms math nodes into KaTeX DOM.
// `clobberPrefix: ""` prevents double-prefixing GFM footnote IDs (`user-content-user-content-fn-*`)
// since remark-rehype already prefixes footnote IDs and anchor lookups are scoped to `.md-root`.
const sanitizeSchema = {
  ...defaultSchema,
  clobberPrefix: "",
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
    "video",
  ],
  protocols: {
    ...defaultSchema.protocols,
    href: ["http", "https", "mailto", "file", "clowder"],
    src: ["http", "https", "file", "data"],
    poster: ["http", "https", "file", "data"],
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
    video: [
      "src",
      "poster",
      "controls",
      "loop",
      "muted",
      "playsInline",
      "preload",
      "width",
      "height",
    ],
  },
};

const REMARK_PLUGINS = [remarkGfm, remarkAutolinkBoundary, remarkMath];
const REHYPE_PLUGINS: React.ComponentProps<typeof ReactMarkdown>["rehypePlugins"] = [
  rehypeRaw,
  rehypeNormalizeLocalFileHrefs,
  [rehypeSanitize, sanitizeSchema],
  rehypeGithubHeadingSlugs,
  [rehypeKatex, { throwOnError: false, strict: false }],
];

function createMarkdownComponents(
  ctxRef: MutableRefObject<MarkdownRenderContext>,
  segmentUnclosedFence: boolean,
): Components {
  return {
    pre({ children }) {
      const ctx = ctxRef.current;
      const child = Children.toArray(children)[0];
      if (isValidElement<{ className?: string; children?: ReactNode }>(child)) {
        const cls = child.props.className ?? "";
        if (!cls.includes("math-display")) {
          return (
            <CodeBlock
              className={cls}
              code={extractText(child.props.children)}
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
    code({ node: _node, ...rest }) {
      const insideLink = useContext(InsideLinkContext);
      return renderInlineCodeNode(rest, insideLink, ctxRef.current);
    },
    p({ node: _node, children, ...rest }) {
      return <p {...rest}>{decorateMentions(children, ctxRef.current)}</p>;
    },
    li({ node: _node, children, ...rest }) {
      return <li {...rest}>{decorateMentions(children, ctxRef.current)}</li>;
    },
    blockquote({ node: _node, children, ...rest }) {
      const alert = extractGitHubAlert(children);
      if (alert) {
        const Icon = ALERT_ICONS[alert.kind];
        return (
          <div className={`md-alert is-${alert.kind}`}>
            <div className="md-alert-title">
              <Icon size={13.5} />
              <span>{getAlertLabel(alert.kind, ctxRef.current.L)}</span>
            </div>
            <div className="md-alert-body">{alert.body}</div>
          </div>
        );
      }
      return <blockquote {...rest}>{children}</blockquote>;
    },
    table({ children }) {
      return <TableBlock>{children}</TableBlock>;
    },
    a(props) {
      return renderLinkNode(props, ctxRef.current);
    },
    source({ node: _node, ...rest }) {
      return renderSourceNode(rest, ctxRef.current);
    },
    video({ node: _node, ...rest }) {
      return renderVideoNode(rest, ctxRef.current);
    },
    img({ node: _node, src, alt, title, width, height, className, ...rest }) {
      const insideLink = useContext(InsideLinkContext);
      return renderImageNode(
        { src, alt, title, width, height, className, ...rest },
        insideLink,
        ctxRef.current,
      );
    },
  };
}

function MarkdownFrontmatterBlock({
  entries,
}: {
  entries: Array<{ key: string; value: string }>;
}) {
  const { L } = useI18n();
  const previewPairs = entries
    .filter((e) => e.value && !e.value.includes("\n"))
    .slice(0, 2)
    .map((e) => `${e.key}: ${e.value.length > 36 ? `${e.value.slice(0, 35)}…` : e.value}`)
    .join(" · ");
  return (
    <details className="md-frontmatter">
      <summary className="md-frontmatter-summary">
        <span className="md-frontmatter-badge">
          {L(`属性 · ${entries.length}`, `Properties · ${entries.length}`)}
        </span>
        {previewPairs && <span className="md-frontmatter-preview">{previewPairs}</span>}
      </summary>
      <dl className="md-frontmatter-list">
        {entries.map((e, ei) => (
          <div key={`${e.key}-${ei}`} className="md-frontmatter-row">
            <dt>{e.key}</dt>
            <dd>{e.value || "—"}</dd>
          </div>
        ))}
      </dl>
    </details>
  );
}

function useMarkdownRenderContext({
  content,
  topicId,
  basePath,
  agents,
  works,
  streaming,
  disableMentions,
  onOpenFile,
  onOpenWork,
  onFillComposer,
  onSendPrompt,
  onOpenLightbox,
  setLightboxImg,
  rootRef,
}: MarkdownContentProps & {
  streaming: boolean;
  disableMentions: boolean;
  setLightboxImg: React.Dispatch<React.SetStateAction<LightboxImageItem | null>>;
  rootRef: React.RefObject<HTMLDivElement | null>;
}) {
  const { L, isEn, resolvedLocale } = useI18n();
  const fileActions = useFileActions();
  const topicLinkCtx = useTopicLinkContext();
  const { presets } = useUIStyle();

  const mentionAliasTable = useMemo(
    () => buildMentionAliasTable(agents ?? [], presets, { includeUnavailable: true }),
    [agents, presets],
  );
  const worksBySlug = useMemo(() => {
    const map = new Map<string, Work>();
    for (const w of works ?? []) {
      if (w.slug) map.set(w.slug, w);
    }
    return map;
  }, [works]);

  useEffect(() => {
    const ensure = topicLinkCtx.onEnsureTopicTitles;
    if (!ensure || !content) return;
    const ids = extractReferencedTopicIdsFromText(content);
    const missing = ids.filter((id) => !topicLinkCtx.topicTitles.has(id));
    if (missing.length > 0) ensure(missing);
  }, [content, topicLinkCtx.topicTitles, topicLinkCtx.onEnsureTopicTitles]);

  const currentCtx: MarkdownRenderContext = {
    topicId,
    basePath,
    streaming,
    disableMentions,
    isEn,
    L,
    mentionAliasTable,
    worksBySlug,
    topicTitles: topicLinkCtx.topicTitles,
    onSelectTopic: topicLinkCtx.onSelectTopic,
    loopTitles: topicLinkCtx.loopTitles,
    onSelectLoop: topicLinkCtx.onSelectLoop,
    onOpenFile,
    onOpenWork,
    onFillComposer,
    onSendPrompt,
    fileActions,
    onOpenLightbox,
    setLightboxImg,
    rootRef,
  };
  const ctxRef = useRef<MarkdownRenderContext>(currentCtx);
  ctxRef.current = currentCtx;

  return useMemo(
    () => ({
      closed: createMarkdownComponents(ctxRef, false),
      unclosed: createMarkdownComponents(ctxRef, true),
    }),
    [resolvedLocale],
  );
}

function MarkdownContentInner(props: MarkdownContentProps) {
  const {
    content,
    topicId,
    streaming = false,
    compact = false,
    disableMentions = false,
    onOpenFile,
    onFillComposer,
    onSendPrompt,
  } = props;
  const [lightboxImg, setLightboxImg] = useState<LightboxImageItem | null>(null);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const preprocessed = useMemo(() => preprocessMarkdown(content, streaming), [content, streaming]);
  const components = useMarkdownRenderContext({
    ...props,
    streaming,
    disableMentions,
    setLightboxImg,
    rootRef,
  });

  if (preprocessed.segments.length === 0) return null;

  return (
    <div ref={rootRef} className={`md-root${compact ? " is-compact" : ""}`}>
      {preprocessed.segments.map((seg, idx) => {
        if (seg.kind === "frontmatter") {
          return <MarkdownFrontmatterBlock key={`fm-${idx}`} entries={seg.entries} />;
        }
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
            urlTransform={markdownUrlTransform}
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
          fileRef={lightboxImg.fileRef}
          onOpenFile={onOpenFile}
          onClose={() => setLightboxImg(null)}
        />
      )}
    </div>
  );
}

export const MarkdownContent = memo(MarkdownContentInner);
