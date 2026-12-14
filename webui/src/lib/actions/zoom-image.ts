import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
import { createZoomImageWheel } from '@zoom-image/core';

// Minimal touch shape — avoids importing DOM TouchEvent which isn't available in all TS targets.
type TouchEventLike = {
  touches: Iterable<{ clientX: number; clientY: number }> & { length: number };
  targetTouches: ArrayLike<unknown>;
};
const asTouchEvent = (event: Event) => event as unknown as TouchEventLike;

/**
绑定查看器的滚轮、拖动及手势；格式切换时重建缩放实例以应用独立上限。
@param node 查看器交互容器；销毁时撤销本 action 的监听。
@param options zoomTarget 为图层容器，maxZoom 为相对适应窗口的倍数，默认 10。
@returns Svelte action 更新及清理接口；不修改其他查看器状态。
*/
export const zoomImageAction = (node: HTMLElement, options?: { zoomTarget?: HTMLElement; maxZoom?: number }) => {
  let zoomInstance = createZoomImageWheel(node, {
    maxZoom: options?.maxZoom ?? 10,
    initialState: assetViewerManager.zoomState,
    zoomTarget: options?.zoomTarget,
  });

  const listen = () => zoomInstance.subscribe(({ state }) => assetViewerManager.onZoomChange(state));
  let stopListening = listen();
  const rebuild = () => {
    stopListening();
    zoomInstance.cleanup();
    zoomInstance = createZoomImageWheel(node, {
      maxZoom: options?.maxZoom ?? 10,
      initialState: assetViewerManager.zoomState,
      zoomTarget: options?.zoomTarget,
    });
    stopListening = listen();
    node.style.overflow = 'visible';
    node.style.touchAction = 'none';
  };
  const unsubscribe = assetViewerManager.on({
    ZoomChange: (state) => zoomInstance.setState(state),
    // 库的 setState 只围绕中央缩放，指定位置仅在 initialState 中生效。
    ZoomToRegion: (position) => {
      assetViewerManager.cancelZoomAnimation();
      assetViewerManager.onZoomChange({ ...assetViewerManager.zoomState, ...position });
      rebuild();
    },
  });

  const controller = new AbortController();
  const { signal } = controller;

  node.addEventListener('pointerdown', () => assetViewerManager.cancelZoomAnimation(), { capture: true, signal });

  // Intercept events in capture phase to prevent zoom-image from seeing interactions on
  // overlay elements (e.g. OCR text boxes), preserving browser defaults like text selection.
  const isOverlayEvent = (event: Event) => !!(event.target as HTMLElement).closest('[data-overlay-interactive]');
  const isOverlayAtPoint = (x: number, y: number) =>
    !!document.elementFromPoint(x, y)?.closest('[data-overlay-interactive]');

  // Pointer event interception: track pointers that start on overlays and intercept the entire gesture.
  const overlayPointers = new Set<number>();
  const interceptedPointers = new Set<number>();
  const interceptOverlayPointerDown = (event: PointerEvent) => {
    if (isOverlayEvent(event) || isOverlayAtPoint(event.clientX, event.clientY)) {
      overlayPointers.add(event.pointerId);
      interceptedPointers.add(event.pointerId);
      event.stopPropagation();
    } else if (overlayPointers.size > 0) {
      // Split gesture (e.g. pinch with one finger on overlay) — intercept entirely.
      interceptedPointers.add(event.pointerId);
      event.stopPropagation();
    }
  };
  const interceptOverlayPointerEvent = (event: PointerEvent) => {
    if (interceptedPointers.has(event.pointerId)) {
      event.stopPropagation();
    }
  };
  const interceptOverlayPointerEnd = (event: PointerEvent) => {
    overlayPointers.delete(event.pointerId);
    if (interceptedPointers.delete(event.pointerId)) {
      event.stopPropagation();
    }
  };
  node.addEventListener('pointerdown', interceptOverlayPointerDown, { capture: true, signal });
  node.addEventListener('pointermove', interceptOverlayPointerEvent, { capture: true, signal });
  node.addEventListener('pointerup', interceptOverlayPointerEnd, { capture: true, signal });
  node.addEventListener('pointerleave', interceptOverlayPointerEnd, { capture: true, signal });

  // Touch event interception for overlay touches or split gestures (pinch across container boundary).
  // Once intercepted, stays intercepted until all fingers are lifted.
  let touchGestureIntercepted = false;
  const interceptOverlayTouchEvent = (event: Event) => {
    if (touchGestureIntercepted) {
      event.stopPropagation();
      return;
    }
    const { touches, targetTouches } = asTouchEvent(event);
    if (touches && targetTouches) {
      if (touches.length > targetTouches.length) {
        touchGestureIntercepted = true;
        event.stopPropagation();
        return;
      }
      for (const touch of touches) {
        if (isOverlayAtPoint(touch.clientX, touch.clientY)) {
          touchGestureIntercepted = true;
          event.stopPropagation();
          return;
        }
      }
    } else if (isOverlayEvent(event)) {
      event.stopPropagation();
    }
  };
  const resetTouchGesture = (event: Event) => {
    const { touches } = asTouchEvent(event);
    if (touches.length === 0) {
      touchGestureIntercepted = false;
    }
  };
  node.addEventListener('touchstart', interceptOverlayTouchEvent, { capture: true, signal });
  node.addEventListener('touchmove', interceptOverlayTouchEvent, { capture: true, signal });
  node.addEventListener('touchend', resetTouchGesture, { capture: true, signal });

  // Wheel and dblclick interception on overlay elements.
  // Dblclick also intercepted for all touch double-taps (Safari fires synthetic dblclick
  // on double-tap, which conflicts with zoom-image's touch zoom handler).
  let lastPointerWasTouch = false;
  node.addEventListener('pointerdown', (event) => (lastPointerWasTouch = event.pointerType === 'touch'), {
    capture: true,
    signal,
  });
  node.addEventListener(
    'wheel',
    (event) => {
      if (isOverlayEvent(event)) {
        event.stopPropagation();
      }
    },
    { capture: true, signal },
  );
  node.addEventListener(
    'dblclick',
    (event) => {
      if (lastPointerWasTouch || isOverlayEvent(event)) {
        event.stopImmediatePropagation();
      }
    },
    { capture: true, signal },
  );

  node.style.overflow = 'visible';
  node.style.touchAction = 'none';
  return {
    /** @param newOptions 当前图片的目标及缩放上限；仅上限变化才释放旧实例。 */
    update(newOptions?: { zoomTarget?: HTMLElement; maxZoom?: number }) {
      if ((newOptions?.maxZoom ?? 10) !== (options?.maxZoom ?? 10)) {
        // SVG 与普通照片切换时释放旧订阅，避免遗留手势处理器或沿用 50 倍上限。
        options = newOptions;
        rebuild();
      }
      options = newOptions;
      if (newOptions?.zoomTarget !== undefined) {
        zoomInstance.setState({ zoomTarget: newOptions.zoomTarget });
      }
    },
    destroy() {
      controller.abort();
      unsubscribe();
      stopListening();
      zoomInstance.cleanup();
    },
  };
};
