import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import type { DeliveryMode } from "../../lib/api";
import type { HarnessLoginRequest } from "../../ui/HarnessLoginModal";
import type { OpenWork } from "../../ui/MessageWorkCard";

export function useSceneOverlayInset(
  chatColRef: RefObject<HTMLElement | null>,
  sceneOpen: boolean,
  topicId: string,
): number {
  const [sceneOverlayInset, setSceneOverlayInset] = useState(0);

  // Measure narrow-layout overlay overlap from DOM geometry so the topbar stays reachable.
  useEffect(() => {
    const col = chatColRef.current;
    const parent = col?.parentElement;
    if (!col || !parent) return;
    const sceneEl = parent.querySelector<HTMLElement>(":scope > .scene-col");
    let raf = 0;
    const measure = () => {
      raf = 0;
      const colRect = col.getBoundingClientRect();
      let inset = 0;
      if (sceneEl && !sceneEl.classList.contains("is-expanded")) {
        const sceneRect = sceneEl.getBoundingClientRect();
        const overlap = Math.round(colRect.right - sceneRect.left);
        if (sceneRect.width > 0 && overlap > 0) {
          inset = Math.min(overlap, Math.max(0, Math.round(colRect.width) - 240));
        }
      }
      setSceneOverlayInset((prev) => (prev === inset ? prev : inset));
    };
    const schedule = () => {
      if (raf) return;
      raf = window.requestAnimationFrame(measure);
    };
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(schedule) : null;
    ro?.observe(col);
    ro?.observe(parent);
    if (sceneEl) ro?.observe(sceneEl);
    window.addEventListener("resize", schedule);
    measure();
    return () => {
      window.removeEventListener("resize", schedule);
      if (raf) window.cancelAnimationFrame(raf);
      ro?.disconnect();
    };
  }, [chatColRef, sceneOpen, topicId]);

  return sceneOpen ? sceneOverlayInset : 0;
}

export function useChatStableCallbacks(
  props: {
    onOpenFileTab: (fileRef: string) => void;
    onSend: (content: string, attachmentIds: string[], delivery?: DeliveryMode) => Promise<void>;
    onResolveApproval?: (
      approvalId: string,
      body: { decision: "approve" | "reject" | "choose"; option?: string; reason?: string },
    ) => Promise<void>;
    onOpenWork: OpenWork;
    onSelectTopic?: (topicId: string) => void;
    onRequestHarnessLogin?: (req: HarnessLoginRequest) => void;
  },
  pinBottomForSend: () => void,
) {
  const callbacksRef = useRef({
    onOpenFileTab: props.onOpenFileTab,
    onSend: props.onSend,
    onResolveApproval: props.onResolveApproval,
    onOpenWork: props.onOpenWork,
    onSelectTopic: props.onSelectTopic,
    onRequestHarnessLogin: props.onRequestHarnessLogin,
  });
  callbacksRef.current = {
    onOpenFileTab: props.onOpenFileTab,
    onSend: props.onSend,
    onResolveApproval: props.onResolveApproval,
    onOpenWork: props.onOpenWork,
    onSelectTopic: props.onSelectTopic,
    onRequestHarnessLogin: props.onRequestHarnessLogin,
  };

  const handleOpenFile = useCallback((ref: string) => {
    callbacksRef.current.onOpenFileTab(ref);
  }, []);

  const handleSendWithScroll = useCallback(
    async (content: string, attachmentIds: string[], delivery?: DeliveryMode) => {
      pinBottomForSend();
      await callbacksRef.current.onSend(content, attachmentIds, delivery);
    },
    [pinBottomForSend],
  );

  const handleSendFromVisual = useCallback(
    (text: string) => {
      void handleSendWithScroll(text, []);
    },
    [handleSendWithScroll],
  );

  const handleResolveApprovalStable = useCallback(
    (
      approvalId: string,
      body: { decision: "approve" | "reject" | "choose"; option?: string; reason?: string },
    ) => {
      return callbacksRef.current.onResolveApproval?.(approvalId, body) ?? Promise.resolve();
    },
    [],
  );

  const handleOpenWorkStable = useCallback<OpenWork>((...args) => {
    callbacksRef.current.onOpenWork(...args);
  }, []);

  const handleSelectTopicStable = useCallback((tid: string) => {
    callbacksRef.current.onSelectTopic?.(tid);
  }, []);

  const handleRequestHarnessLoginStable = useCallback((req: HarnessLoginRequest) => {
    callbacksRef.current.onRequestHarnessLogin?.(req);
  }, []);

  return {
    handleOpenFile,
    handleSendWithScroll,
    handleSendFromVisual,
    handleResolveApprovalStable,
    handleOpenWorkStable,
    handleSelectTopicStable,
    handleRequestHarnessLoginStable,
  };
}
