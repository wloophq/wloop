<script lang="ts">
  import type { HTMLAttributes } from "svelte/elements";
  import { RESIZE_STEP } from "../../lib/resize";

  // A separator that sizes what is beside it: it captures the pointer that presses it until its release, steps with
  // the arrows and resets with a double click. grow is the arrow that makes it larger, the one it had as the handle took
  // the focus while it keeps it.
  type Arrow = "ArrowLeft" | "ArrowRight" | "ArrowUp" | "ArrowDown";
  interface Props extends HTMLAttributes<HTMLDivElement> {
    label: string;
    value: number;
    min: number;
    max: number;
    grow: Arrow;
    onpress: (e: PointerEvent) => void;
    ondragged?: (e: PointerEvent) => void;
    onrelease?: () => void;
    onstep: (px: number) => void;
    onreset: () => void;
  }
  let { label, value, min, max, grow, onpress, ondragged, onrelease, onstep, onreset, ...rest }: Props = $props();

  const OPPOSITE: Record<Arrow, Arrow> = { ArrowLeft: "ArrowRight", ArrowRight: "ArrowLeft", ArrowUp: "ArrowDown", ArrowDown: "ArrowUp" };
  let handle: HTMLDivElement;
  let held: Arrow | null = $state(null);
  const larger = $derived(held ?? grow);

  function release(e: PointerEvent) {
    if (!handle.hasPointerCapture(e.pointerId)) return;
    handle.releasePointerCapture(e.pointerId);
    onrelease?.();
  }
</script>

<!-- A focusable separator is a widget (WAI-ARIA "separator"), which the checker does not know. -->
<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
<div
  {...rest}
  bind:this={handle}
  role="separator"
  aria-orientation={grow === "ArrowLeft" || grow === "ArrowRight" ? "vertical" : "horizontal"}
  aria-label={label}
  aria-valuenow={value}
  aria-valuemin={min}
  aria-valuemax={max}
  tabindex="0"
  onfocus={() => (held = grow)}
  onblur={() => (held = null)}
  onpointerdown={(e) => {
    handle.setPointerCapture(e.pointerId);
    onpress(e);
    e.preventDefault();
  }}
  onpointermove={(e) => {
    if (handle.hasPointerCapture(e.pointerId)) ondragged?.(e);
  }}
  onpointerup={release}
  onpointercancel={release}
  onkeydown={(e) => {
    const step = e.key === larger ? RESIZE_STEP : e.key === OPPOSITE[larger] ? -RESIZE_STEP : 0;
    if (!step) return;
    e.preventDefault();
    onstep(step);
  }}
  ondblclick={() => onreset()}></div>
