import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type Dispatch,
  type ReactNode,
  type RefObject,
  type SetStateAction,
} from "react";
import { ChevronDown, ChevronUp } from "lucide-react";
import { useI18n } from "../lib/i18n";
import {
  DEFAULT_REPLY_FOLD_MODE,
  FOLD_HEIGHT,
  getSessionFoldOverride,
  messageFold,
  setSessionFoldOverride,
  type ReplyFoldMode,
} from "../lib/messageFold";
import "./CollapsibleMessageBody.css";

interface Props {
  blockKey: string;
  foldMode?: ReplyFoldMode;
  settled: boolean;
  streaming: boolean;
  currentTurn: boolean;
  firstView?: boolean;
  searchHit: boolean;
  onToggle: () => void;
  children: ReactNode;
}

const FOLD_THRESHOLD_PX = 340;
const heightListeners = new WeakMap<Element, (height: number) => void>();
let sharedHeightObserver: ResizeObserver | null = null;

function getEntryHeight(entry: ResizeObserverEntry): number {
  const borderBox = entry.borderBoxSize?.[0];
  if (borderBox && Number.isFinite(borderBox.blockSize)) {
    return borderBox.blockSize;
  }
  return entry.contentRect.height;
}

function getSharedHeightObserver(): ResizeObserver | null {
  if (typeof ResizeObserver === "undefined") return null;
  if (!sharedHeightObserver) {
    sharedHeightObserver = new ResizeObserver((entries) => {
      if (document.body.classList.contains("is-col-resizing")) return;
      for (const entry of entries) {
        heightListeners.get(entry.target)?.(getEntryHeight(entry));
      }
    });
  }
  return sharedHeightObserver;
}

function updateHeightAcrossThreshold(
  setHeight: Dispatch<SetStateAction<number>>,
  nextHeight: number,
) {
  const rounded = Math.round(nextHeight);
  setHeight((prev) => {
    const prevExceeds = prev > FOLD_THRESHOLD_PX;
    const nextExceeds = rounded > FOLD_THRESHOLD_PX;
    if (prevExceeds === nextExceeds) return prev;
    return rounded;
  });
}

function useMeasuredContentHeight(
  clipRef: RefObject<HTMLDivElement | null>,
  contentRef: RefObject<HTMLDivElement | null>,
  settled: boolean,
  syncMeasureBeforePaint: boolean,
  blockKey: string,
): number {
  const [height, setHeight] = useState(0);

  // Measure synchronously before paint for replies that default to collapsed so entering
  // a topic or prepending history in "first-only" mode never flashes expanded prose or
  // inflates parent useLayoutEffect scrollHeight / anchor measurements before Render 2.
  useLayoutEffect(() => {
    if (!settled || !syncMeasureBeforePaint) return;
    const el = contentRef.current;
    if (!el || document.body.classList.contains("is-col-resizing")) return;
    const rounded = Math.round(el.offsetHeight);
    if (rounded > FOLD_THRESHOLD_PX) {
      const clip = clipRef.current;
      if (clip) {
        clip.classList.add("reply-clipped");
        clip.style.maxHeight = `${FOLD_HEIGHT}px`;
      }
    }
    updateHeightAcrossThreshold(setHeight, rounded);
  }, [blockKey, clipRef, contentRef, settled, syncMeasureBeforePaint]);

  useEffect(() => {
    if (!settled) return;
    const el = contentRef.current;
    if (!el) return;
    const observer = getSharedHeightObserver();
    if (!observer) {
      updateHeightAcrossThreshold(setHeight, el.offsetHeight);
      return;
    }
    const onHeight = (nextHeight: number) => {
      updateHeightAcrossThreshold(setHeight, nextHeight);
    };
    heightListeners.set(el, onHeight);
    observer.observe(el);
    return () => {
      observer.unobserve(el);
      heightListeners.delete(el);
    };
  }, [contentRef, settled]);

  return height;
}

function keepCollapsedRowVisible(el: HTMLDivElement | null) {
  if (!el) return;
  const row = el.closest("[data-scroll-anchor]") ?? el;
  const timeline = el.closest(".timeline");
  if (!timeline) return;
  const offset = row.getBoundingClientRect().top - timeline.getBoundingClientRect().top - 12;
  if (offset < 0) timeline.scrollTop += offset;
}

export function CollapsibleMessageBody({
  blockKey,
  foldMode = DEFAULT_REPLY_FOLD_MODE,
  settled,
  streaming,
  currentTurn,
  firstView = false,
  searchHit,
  onToggle,
  children,
}: Props) {
  const { L } = useI18n();
  const id = useId();
  const clip = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const [override, setOverride] = useState(() => getSessionFoldOverride(blockKey));
  const [keepOpen, setKeepOpen] = useState(streaming || firstView);

  const prevSyncRef = useRef({ blockKey, foldMode });
  useLayoutEffect(() => {
    if (prevSyncRef.current.blockKey === blockKey && prevSyncRef.current.foldMode === foldMode) {
      return;
    }
    prevSyncRef.current = { blockKey, foldMode };
    setOverride(getSessionFoldOverride(blockKey));
  }, [blockKey, foldMode]);

  useLayoutEffect(() => {
    if (streaming || firstView) setKeepOpen(true);
    else if (!currentTurn) setKeepOpen(false);
  }, [currentTurn, firstView, streaming]);

  useLayoutEffect(() => {
    if (searchHit) {
      setSessionFoldOverride(blockKey, true);
      setOverride(true);
    }
  }, [searchHit, blockKey]);

  const effectiveOverride = searchHit ? true : override;
  const effectiveKeepOpen = (keepOpen || streaming || firstView) && currentTurn;
  const defaultCollapsed =
    settled &&
    foldMode === "first-only" &&
    !effectiveKeepOpen &&
    effectiveOverride !== true;
  const height = useMeasuredContentHeight(clip, content, settled, defaultCollapsed, blockKey);
  const mode = messageFold(height, settled, effectiveKeepOpen, effectiveOverride, foldMode);
  const folded = mode === "collapsed";
  const expanded = mode === "expanded";
  const toggle = () => {
    onToggle();
    setSessionFoldOverride(blockKey, folded);
    setOverride(folded);
    if (!folded) keepCollapsedRowVisible(content.current);
  };

  return (
    <div className="reply-fold">
      <div
        ref={clip}
        id={id}
        className={folded ? "reply-clipped" : undefined}
        style={folded ? { maxHeight: FOLD_HEIGHT } : undefined}
        onFocusCapture={(event) => {
          // Reveal clipped links and controls reached by keyboard navigation.
          if (
            folded &&
            event.target.matches(":focus-visible") &&
            event.target.getBoundingClientRect().bottom >
              event.currentTarget.getBoundingClientRect().bottom - 44
          ) {
            toggle();
          }
        }}
      >
        <div ref={content} className="reply-natural">{children}</div>
      </div>
      {(folded || expanded) && (
        <button
          type="button"
          className={folded ? "reply-fade-zone" : "reply-collapse-pill"}
          aria-expanded={expanded}
          aria-controls={id}
          onClick={toggle}
        >
          <span className="reply-toggle-pill">
            {folded ? <ChevronDown size={13.5} /> : <ChevronUp size={13.5} />}
            <span>{folded ? L("展开全部", "Expand all") : L("收起", "Collapse")}</span>
          </span>
        </button>
      )}
    </div>
  );
}
