import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { Message } from "../../lib/api";
import { BOTTOM_PIN_THRESHOLD, JUMP_BTN_THRESHOLD } from "./mobileTypes";

export interface UseMobileTimelineScrollOptions {
  activeTopicId: string;
  messagesTopicId: string;
  messages: Message[];
  hasMoreMessages: boolean;
  loadingOlder: boolean;
  onLoadOlder: () => Promise<void>;
}

function useTimelineViewportObservers({
  timelineRef,
  timelineInnerRef,
  topSentinelRef,
  scrolledTopicRef,
  isPinnedBottomRef,
  activeTopicId,
  hasMoreMessages,
  loadingOlder,
  onLoadOlder,
}: {
  timelineRef: React.MutableRefObject<HTMLElement | null>;
  timelineInnerRef: React.MutableRefObject<HTMLDivElement | null>;
  topSentinelRef: React.MutableRefObject<HTMLDivElement | null>;
  scrolledTopicRef: React.MutableRefObject<string>;
  isPinnedBottomRef: React.MutableRefObject<boolean>;
  activeTopicId: string;
  hasMoreMessages: boolean;
  loadingOlder: boolean;
  onLoadOlder: () => Promise<void>;
}) {
  useEffect(() => {
    const root = timelineRef.current;
    const sentinel = topSentinelRef.current;
    if (!root || !sentinel || !hasMoreMessages || loadingOlder) return;
    if (typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting) && scrolledTopicRef.current === activeTopicId) {
          void onLoadOlder();
        }
      },
      { root, rootMargin: "160px 0px 0px 0px" },
    );
    io.observe(sentinel);
    return () => io.disconnect();
  }, [timelineRef, topSentinelRef, scrolledTopicRef, hasMoreMessages, loadingOlder, activeTopicId, onLoadOlder]);

  useEffect(() => {
    const inner = timelineInnerRef.current;
    if (!inner || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      const el = timelineRef.current;
      if (!el || scrolledTopicRef.current !== activeTopicId) return;
      if (isPinnedBottomRef.current) {
        el.scrollTop = el.scrollHeight;
      }
    });
    ro.observe(inner);
    return () => ro.disconnect();
  }, [timelineRef, timelineInnerRef, scrolledTopicRef, isPinnedBottomRef, activeTopicId]);
}

function useTimelineLayoutScrollSync({
  timelineRef,
  scrolledTopicRef,
  lastTailIdRef,
  isPinnedBottomRef,
  prependAnchorRef,
  activeTopicId,
  messagesTopicId,
  messages,
  setShowJumpToBottom,
  setHasUnreadBelow,
}: {
  timelineRef: React.MutableRefObject<HTMLElement | null>;
  scrolledTopicRef: React.MutableRefObject<string>;
  lastTailIdRef: React.MutableRefObject<string>;
  isPinnedBottomRef: React.MutableRefObject<boolean>;
  prependAnchorRef: React.MutableRefObject<{ scrollHeight: number; scrollTop: number } | null>;
  activeTopicId: string;
  messagesTopicId: string;
  messages: Message[];
  setShowJumpToBottom: React.Dispatch<React.SetStateAction<boolean>>;
  setHasUnreadBelow: React.Dispatch<React.SetStateAction<boolean>>;
}) {
  useLayoutEffect(() => {
    const el = timelineRef.current;
    if (!el) return;
    const anchor = prependAnchorRef.current;
    if (anchor) {
      prependAnchorRef.current = null;
      const delta = el.scrollHeight - anchor.scrollHeight;
      if (delta > 0) el.scrollTop = anchor.scrollTop + delta;
      return;
    }
    if (!activeTopicId || messagesTopicId !== activeTopicId || messages.length === 0) return;
    const tailMsg = messages[messages.length - 1];
    const tailId = tailMsg?.id ?? "";
    if (scrolledTopicRef.current !== activeTopicId) {
      scrolledTopicRef.current = activeTopicId;
      lastTailIdRef.current = tailId;
      isPinnedBottomRef.current = true;
      setShowJumpToBottom(false);
      setHasUnreadBelow(false);
      el.scrollTop = el.scrollHeight;
      const raf = window.requestAnimationFrame(() => {
        if (timelineRef.current && scrolledTopicRef.current === activeTopicId) {
          timelineRef.current.scrollTop = timelineRef.current.scrollHeight;
        }
      });
      return () => window.cancelAnimationFrame(raf);
    }
    if (tailId && lastTailIdRef.current !== tailId) {
      lastTailIdRef.current = tailId;
      if (isPinnedBottomRef.current) {
        el.scrollTop = el.scrollHeight;
      } else if (tailMsg && tailMsg.channel !== "dm") {
        setHasUnreadBelow(true);
      }
    }
  }, [
    timelineRef, scrolledTopicRef, lastTailIdRef, isPinnedBottomRef, prependAnchorRef,
    activeTopicId, messagesTopicId, messages, setShowJumpToBottom, setHasUnreadBelow,
  ]);
}

export function useMobileTimelineScroll({
  activeTopicId,
  messagesTopicId,
  messages,
  hasMoreMessages,
  loadingOlder,
  onLoadOlder,
}: UseMobileTimelineScrollOptions) {
  const timelineRef = useRef<HTMLElement | null>(null);
  const timelineInnerRef = useRef<HTMLDivElement | null>(null);
  const topSentinelRef = useRef<HTMLDivElement | null>(null);
  const scrolledTopicRef = useRef("");
  const lastTailIdRef = useRef("");
  const isPinnedBottomRef = useRef(true);
  const prependAnchorRef = useRef<{ scrollHeight: number; scrollTop: number } | null>(null);
  const [showJumpToBottom, setShowJumpToBottom] = useState(false);
  const [hasUnreadBelow, setHasUnreadBelow] = useState(false);

  const capturePrependAnchor = useCallback(() => {
    const el = timelineRef.current;
    if (el) {
      prependAnchorRef.current = { scrollHeight: el.scrollHeight, scrollTop: el.scrollTop };
    }
  }, []);

  const clearPrependAnchor = useCallback(() => {
    prependAnchorRef.current = null;
  }, []);

  const pinToBottomNext = useCallback(() => {
    isPinnedBottomRef.current = true;
  }, []);

  const resetScrollForTopic = useCallback(() => {
    scrolledTopicRef.current = "";
    lastTailIdRef.current = "";
    isPinnedBottomRef.current = true;
    setShowJumpToBottom(false);
    setHasUnreadBelow(false);
  }, []);

  const handleTimelineScroll = useCallback(() => {
    const el = timelineRef.current;
    if (!el) return;
    const dist = Math.max(0, el.scrollHeight - el.scrollTop - el.clientHeight);
    const pinned = dist <= BOTTOM_PIN_THRESHOLD;
    isPinnedBottomRef.current = pinned;
    if (pinned) {
      setShowJumpToBottom(false);
      setHasUnreadBelow(false);
    } else {
      setShowJumpToBottom(dist > JUMP_BTN_THRESHOLD);
    }
  }, []);

  const jumpToBottom = useCallback((smooth = true) => {
    const el = timelineRef.current;
    if (!el) return;
    isPinnedBottomRef.current = true;
    setShowJumpToBottom(false);
    setHasUnreadBelow(false);
    el.scrollTo({ top: el.scrollHeight, behavior: smooth ? "smooth" : "auto" });
  }, []);

  useTimelineViewportObservers({
    timelineRef, timelineInnerRef, topSentinelRef, scrolledTopicRef, isPinnedBottomRef,
    activeTopicId, hasMoreMessages, loadingOlder, onLoadOlder,
  });

  useTimelineLayoutScrollSync({
    timelineRef, scrolledTopicRef, lastTailIdRef, isPinnedBottomRef, prependAnchorRef,
    activeTopicId, messagesTopicId, messages, setShowJumpToBottom, setHasUnreadBelow,
  });

  return {
    timelineRef, timelineInnerRef, topSentinelRef, showJumpToBottom, hasUnreadBelow,
    handleTimelineScroll, jumpToBottom, capturePrependAnchor, clearPrependAnchor,
    pinToBottomNext, resetScrollForTopic,
  };
}
