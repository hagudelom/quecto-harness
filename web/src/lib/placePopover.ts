interface Placement {
  up?: boolean;
  align?: "left" | "right";
  width?: number;
  min?: number;
  gap?: number;
}

const EDGE = 8;

// The top layer clears clipping and stacking contexts without moving the
// element away from its trigger in the DOM.
export function placePopover(node: HTMLElement, options: Placement) {
  const anchor = node.parentElement!;
  node.showPopover();

  function place() {
    const rect = anchor.getBoundingClientRect();
    const viewport = document.documentElement;
    const gap = options.gap ?? 4;
    const above = Math.max(0, rect.top - gap - EDGE);
    const below = Math.max(0, viewport.clientHeight - EDGE - rect.bottom - gap);
    const wanted = options.width ?? Math.max(rect.width, options.min ?? 0);
    const width = Math.min(wanted, viewport.clientWidth - 2 * EDGE);
    const room = Math.min(Math.max(above, below), viewport.clientHeight - 2 * EDGE);

    // Wrapping determines the height. If neither side fits, the longer side
    // sets the scrollable height of the menu.
    node.style.width = width + "px";
    node.style.setProperty("--popover-room", room + "px");
    const height = node.getBoundingClientRect().height;
    const fits = height <= (options.up ? above : below);
    const up = fits ? options.up : above > below;
    const left = options.align === "right" ? rect.right - width : rect.left;
    const top = up ? rect.top - gap - height : rect.bottom + gap;
    node.style.left = Math.max(EDGE, Math.min(left, viewport.clientWidth - EDGE - width)) + "px";
    node.style.top = Math.max(EDGE, Math.min(top, viewport.clientHeight - EDGE - height)) + "px";
  }

  place();
  const size = new ResizeObserver(place);
  size.observe(anchor);
  size.observe(node);
  const visibility = new IntersectionObserver(([entry]) => {
    node.style.visibility = entry.isIntersecting ? "" : "hidden";
  });
  visibility.observe(anchor);
  window.addEventListener("scroll", place, true);
  window.addEventListener("resize", place);
  return {
    update(next: Placement) {
      options = next;
      place();
    },
    destroy() {
      size.disconnect();
      visibility.disconnect();
      window.removeEventListener("scroll", place, true);
      window.removeEventListener("resize", place);
    },
  };
}
