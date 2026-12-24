<script lang="ts">
  import { onMount } from "svelte";
  import { t } from "../../lib/i18n.svelte";
  import Separator from "../common/Separator.svelte";
  import { clampDetailWidth, defaultDetailWidth, DETAIL_WIDTH_MIN, maxDetailWidth, saveDetailWidth, storedDetailWidth } from "./width";

  // The separator that sizes the detail panel: dragged, moved with the arrows, or reset with a double click; the
  // width the person chose is kept and clamped again to every viewport.
  let preferred = storedDetailWidth(window.innerWidth);
  let width = $state(preferred);
  let viewport = $state(window.innerWidth);

  function layout() {
    viewport = window.innerWidth;
    width = clampDetailWidth(preferred, viewport);
    document.documentElement.style.setProperty("--detail-width", width + "px");
  }

  function choose(px: number) {
    preferred = clampDetailWidth(px, window.innerWidth);
    layout();
  }

  onMount(layout);

  function release() {
    document.body.classList.remove("resizing");
    saveDetailWidth(preferred);
  }
</script>

<svelte:window onresize={layout} />

<Separator
  id="detail-resize"
  label={t("Resize the detail panel")}
  value={width}
  min={DETAIL_WIDTH_MIN}
  max={maxDetailWidth(viewport)}
  grow="ArrowLeft"
  onpress={() => document.body.classList.add("resizing")}
  ondragged={(e) => choose(window.innerWidth - e.clientX)}
  onrelease={release}
  onstep={(px) => {
    choose(width + px);
    saveDetailWidth(preferred);
  }}
  onreset={() => {
    document.documentElement.style.removeProperty("--detail-width");
    choose(defaultDetailWidth());
    saveDetailWidth(null);
  }}
/>
