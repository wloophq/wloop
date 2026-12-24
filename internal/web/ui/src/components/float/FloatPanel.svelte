<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { fromAction } from "svelte/attachments";
  import { fmtNumber, t, tn } from "../../lib/i18n.svelte";
  import { typing, type J } from "../../lib/util";
  import { floatState, type FloatHide } from "../../state/float.svelte";
  import { notice } from "../../state/store.svelte";
  import Separator from "../common/Separator.svelte";
  import Agents from "./Agents.svelte";
  import { floatSize, hovered, peekLeaveMS, resetFloatSize } from "./float";
  import Peek from "./Peek.svelte";
  import Queue from "./Queue.svelte";

  // The floating widget's panel page, in a window the host places beside the tab: the panel with its filter, the
  // agents and the queue, or a peek's card of what arrived, or nothing while the window is hidden. It reports its size
  // and mode, so the window fits what it draws, and asks the host to hide the window as it closes, which it says once
  // as it loads.
  const f = floatState();
  const open = $derived(f.mode === "panel");
  const n = $derived(f.items.length);
  const title = $derived.by(() => {
    if (f.read === "offline") return t("Offline");
    if (f.read === "failed") return t("Could not read the queue.");
    if (!f.loaded) return t("Loading the queue...");
    if (f.filtered) return tn("{n} of {total} wait on you", n, { total: fmtNumber(f.total) });
    return n ? tn("{n} wait on you", n) : t("Nothing waits on you");
  });
  const peeked: J = $derived(f.mode === "peek" ? f.peeked : null);
  const maxW = $derived(f.room.maxW || window.screen.availWidth);
  const maxH = $derived(f.room.maxH || window.screen.availHeight);

  // leaving says the peek ended and its card fades out; the page closes once it is gone, so the fade is not clipped.
  let leaving = $state(false);
  let gone: ReturnType<typeof setTimeout> | undefined;

  let root: HTMLElement | undefined = $state();
  let menu = $state(false);

  // The edges that move as the panel's size changes, which carry its resize handles, and the corner between them.
  const free = $derived(f.room.free);
  const across = $derived(free.endsWith("l") ? "left" : "right");
  const along = $derived(free.startsWith("t") ? "top" : "bottom");
  let panel: HTMLElement | undefined = $state();
  const height = () => Math.round(panel ? panel.getBoundingClientRect().height : 0);

  function press(e: PointerEvent, grip: string, edges: string[]): void {
    if (e.button === 0) f.press(grip, edges, height());
  }

  // query is the filter's field as typed; it narrows the queue once committed, and follows the filter the host sends.
  let query = $state("");
  $effect(() => {
    query = f.filter.q;
  });

  function commit(): void {
    f.setFilter({ q: query, kinds: f.filter.kinds });
  }

  function toggleKind(kind: string): void {
    const kinds = f.filter.kinds.includes(kind) ? f.filter.kinds.filter((k) => k !== kind) : [...f.filter.kinds, kind];
    f.setFilter({ q: f.filter.q, kinds });
  }

  const HIDES: { mode: FloatHide; label: () => string }[] = [
    { mode: "quiet", label: () => t("Hide until something new") },
    { mode: "hour", label: () => t("Hide for 1 hour") },
    { mode: "tomorrow", label: () => t("Hide until tomorrow") },
  ];

  const report = (force = false) => {
    if (f.mode === "panel" || peeked) floatSize(root, f.mode, force);
  };

  $effect(() => {
    const peek = f.mode === "peek";
    const peeking = f.peeking;
    untrack(() => {
      clearTimeout(gone);
      leaving = false;
      if (!peek || peeking) return;
      const ms = peekLeaveMS();
      if (!ms) return f.close();
      leaving = true;
      gone = setTimeout(() => f.close(), ms);
    });
  });

  $effect(() => {
    if (!f.mode) {
      menu = false;
      resetFloatSize();
    }
  });

  $effect(() => {
    void [f.mode, f.peeked, f.items.length, f.read, f.loaded, maxW, maxH, menu, f.turns, f.kinds.length, f.size];
    queueMicrotask(() => report());
  });

  function hide(mode: FloatHide): void {
    menu = false;
    f.hide(mode);
  }

  // unarmed drops a pointer's click on an action of a panel that is not armed for a click yet (FloatState.clickArmed);
  // a keyboard's activation (detail 0) goes through, as Enter does, since only a window that has the keyboard hears it.
  function unarmed(e: MouseEvent): void {
    const t = e.target as Element | null;
    if (f.clickArmed || e.detail === 0 || !t || !t.closest || !t.closest(".act")) return;
    e.preventDefault();
    e.stopPropagation();
  }

  function keydown(e: KeyboardEvent): void {
    if (e.key === "Escape") {
      e.preventDefault();
      f.close();
      return;
    }
    if (!open || e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || typing(e.target as Element)) return;
    const moves: Record<string, number> = { ArrowUp: -1, ArrowDown: 1, k: -1, j: 1 };
    if (e.key in moves) {
      e.preventDefault();
      f.move(moves[e.key]);
    } else if (e.key === "Enter" && !(e.target instanceof HTMLButtonElement)) {
      e.preventDefault();
      void f.act();
    } else if (e.key === "o") {
      e.preventDefault();
      f.open();
    } else if (e.key === "u") {
      e.preventDefault();
      f.openUnit();
    }
  }

  onMount(() => {
    document.documentElement.classList.add("float-page");
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(() => report());
    if (ro && root) ro.observe(root);
    f.close();
    return () => {
      if (ro) ro.disconnect();
      clearTimeout(gone);
      document.documentElement.classList.remove("float-page");
    };
  });
</script>

<svelte:window onkeydown={keydown} onblur={() => f.blur()} />

<div
  class={["fl", !f.online && "offline"]}
  data-mode={f.mode || undefined}
  data-side={f.room.side || undefined}
  style:--fl-max-w="{maxW}px"
  style:--fl-max-h="{maxH}px"
  style:--fl-panel-w="{f.drawn.w}px"
  style:--fl-panel-h={f.size.h ? f.drawn.h + "px" : undefined}
  bind:this={root}
  role="presentation"
>
  {#if peeked}
    <button type="button" class="fl-flyout" data-state={leaving ? "leaving" : "shown"} use:hovered onpointerenter={() => f.holdPeek()} onpointerleave={() => f.releasePeek()} onclick={() => f.openPanel(f.peekKey)}><span class="fl-flyout-text"><Peek item={peeked} /></span></button>
  {/if}
  {#if open}
    <div class="fl-frame">
      <section bind:this={panel} class="fl-panel" aria-label={f.title || undefined} onclickcapture={unarmed}>
        <header class="fl-head">
          <i class="fl-mark" aria-hidden="true"></i>
          <h2>{title}</h2>
          <span class="fl-sp"></span>
          {#if n && f.online}<span class="fl-meta">{t("{n} of {total}", { n: fmtNumber(f.current + 1), total: fmtNumber(n) })}</span>{/if}
          <button type="button" class="fl-quiet" aria-pressed={f.pinned ? "true" : "false"} onclick={() => f.setPinned(!f.pinned)}>{t("Pin")}</button>
          <span class="fl-menu">
            <button type="button" class="fl-quiet" aria-haspopup="menu" aria-expanded={menu ? "true" : "false"} aria-label={t("Hide")} onclick={() => (menu = !menu)}>⋯</button>
            {#if menu}
              <span class="fl-menu-list" role="menu">
                {#each HIDES as h (h.mode)}<button type="button" role="menuitem" data-hide={h.mode} use:hovered onclick={() => hide(h.mode)}>{h.label()}</button>{/each}
              </span>
            {/if}
          </span>
        </header>
        <div class="fl-filter">
          <input type="search" aria-label={t("Filter the queue")} placeholder={t("Filter the queue")} bind:value={query} onchange={commit} onkeydown={(e) => e.key === "Enter" && commit()} />
          {#if f.kinds.length}
            <span class="fl-kinds" role="group" aria-label={t("Decision kinds")}>
              {#each f.kinds as k (k.id)}<button type="button" data-kind={k.id} aria-pressed={f.filter.kinds.includes(k.id) ? "true" : "false"} use:hovered onclick={() => toggleKind(k.id)}>{k.label}</button>{/each}
            </span>
          {/if}
        </div>
        <div class="fl-body">
          {#if f.read === "offline"}
            <p class="fl-off">{t("The daemon is not answering.")}</p>
          {:else if f.read === "failed"}
            <p class="fl-off">{t("Could not read the queue.")}</p>
          {:else if !f.loaded}
            <p class="fl-off">{t("Loading the queue...")}</p>
          {:else}
            <Agents turns={f.turns} failed={f.turnsFailed} />
            <Queue {f} />
          {/if}
        </div>
        {#if f.failed || (notice.err && notice.text)}<p class="fl-err" role="alert">{f.failed || notice.text}</p>{/if}
      </section>
      {#if free}
        <Separator class="fl-grip" data-edge={across} data-dragging={f.grip === across ? "" : undefined} label={t("Resize the panel's width")} value={f.drawn.w} {...f.bounds.w} grow={across === "left" ? "ArrowLeft" : "ArrowRight"} onpress={(e) => press(e, across, [across])} onstep={(px) => f.stepSize("w", px, height())} onreset={() => f.resetSize(["w"])} {@attach fromAction(hovered)} />
        <Separator class="fl-grip" data-edge={along} data-dragging={f.grip === along ? "" : undefined} label={t("Resize the panel's height")} value={f.drawn.h} {...f.bounds.h} grow={along === "top" ? "ArrowUp" : "ArrowDown"} onpress={(e) => press(e, along, [along])} onstep={(px) => f.stepSize("h", px, height())} onreset={() => f.resetSize(["h"])} {@attach fromAction(hovered)} />
        <div
          class="fl-grip" data-edge={free} data-dragging={f.grip === "corner" ? "" : undefined} aria-hidden="true" use:hovered
          onpointerdown={(e) => {
            e.currentTarget.setPointerCapture(e.pointerId);
            press(e, "corner", [across, along]);
            e.preventDefault();
          }}
          ondblclick={() => f.resetSize(["w", "h"])}
        ></div>
      {/if}
    </div>
  {/if}
</div>
