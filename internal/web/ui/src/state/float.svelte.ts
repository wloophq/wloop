import { KIND } from "../lib/routes";
import { bounded, stretched, type Bounds } from "../lib/resize";
import type { J } from "../lib/util";
import { APIError, getJSON } from "./api";
import { state } from "./store.svelte";
import { CONN_CLOSED, DEBOUNCE_MS, timer, type Follow } from "./sync.svelte";

// The floating widget's state, which each of its two pages keeps on its own: the queue of every decision kind in the
// daemon's order, narrowed by the widget's filter, and the live turns, which both read; where the tab sits; and, in
// the panel's page, which item is current and whether it shows a peek, the full panel or nothing. Nothing is drawn
// here.

export const FLOAT_QUEUE = "/api/queue";
export const FLOAT_TURNS = "/api/turns/live";
// FLOAT_PEEK_MS is how long a peek shows; FLOAT_FOCUS_MS how long the peeked item stays the one the panel opens on.
export const FLOAT_PEEK_MS = 4500;
export const FLOAT_FOCUS_MS = 12000;
// FLOAT_PEEK_LINGER_MS is how long a peek stays after the pointer leaves its card.
export const FLOAT_PEEK_LINGER_MS = 1500;
// FLOAT_QUIET_MS is how long arrivals must stop before the next one peeks again, so a burst peeks once.
export const FLOAT_QUIET_MS = 10000;
// FLOAT_RETRY_MS is the first wait before a failed read is retried, doubling up to FLOAT_RETRY_MAX_MS.
export const FLOAT_RETRY_MS = 2000;
export const FLOAT_RETRY_MAX_MS = 60000;
// FLOAT_STATE_EVERY_MS is how often the tab tells the host how its read went, well within the host's
// FloatSilentAfter, past which a quiet tab no longer stands in for the menu bar's banners.
export const FLOAT_STATE_EVERY_MS = 5000;
// FLOAT_HOVER_OPEN_MS is how long the pointer rests on the tab before it asks for the panel; the host closes it.
export const FLOAT_HOVER_OPEN_MS = 120;
// FLOAT_ARM_MS is how long the panel shows, from when the host says it showed it, before its actions take a click:
// a panel the pointer opened by resting on the tab must not take, as a decision, a click meant for what was under it.
// The click itself makes the window key, so having the keyboard says nothing about a click.
export const FLOAT_ARM_MS = 600;

// FloatMode is what the panel's page shows: nothing while its window is hidden, a peek, or the full panel.
export type FloatMode = "" | "peek" | "panel";
export const FLOAT_MODES: readonly FloatMode[] = ["", "peek", "panel"];

// FloatHide is how long the host hides the widget: until something new arrives, for an hour, or until tomorrow.
export type FloatHide = "quiet" | "hour" | "tomorrow";

// FloatPlace is where the host keeps the tab: docked on a side edge, which stands it upright, or free; and the
// filter the host keeps.
export interface FloatPlace {
  edge: "" | "left" | "right";
  filter?: FloatFilter;
}

// FloatFilter narrows the queue the widget shows: q is a lens query, as the cockpit's, and kinds the decision kinds it
// keeps, every kind when none.
export interface FloatFilter {
  q: string;
  kinds: string[];
}

// filterOf reads a filter the host sent; null when it sent none.
function filterOf(raw: unknown): FloatFilter | null {
  if (!raw || typeof raw !== "object") return null;
  const r = raw as J;
  const kinds: string[] = [];
  for (const k of Array.isArray(r.kinds) ? r.kinds : []) if (typeof k === "string" && k.trim() && !kinds.includes(k.trim())) kinds.push(k.trim());
  return { q: typeof r.q === "string" ? r.q.trim() : "", kinds };
}

const filterOn = (f: FloatFilter): boolean => !!f.q || f.kinds.length > 0;
const sameFilter = (a: FloatFilter, b: FloatFilter): boolean => a.q === b.q && a.kinds.join(" ") === b.kinds.join(" ");

// queueURL is the queue f narrows.
function queueURL(f: FloatFilter): string {
  const p = new URLSearchParams();
  if (f.q) p.set("q", f.q);
  for (const k of f.kinds) p.append(KIND, k);
  const qs = p.toString();
  return qs ? FLOAT_QUEUE + "?" + qs : FLOAT_QUEUE;
}

// PanelPlace is where the host puts the panel's window: on which side of the tab, the room it may fill there, 0 until
// the host names one, and the free corner, the one that moves as the panel's size changes.
export interface PanelPlace {
  side: "" | "left" | "right" | "above" | "below";
  maxW: number;
  maxH: number;
  free: "" | "tl" | "tr" | "bl" | "br";
}

// PanelSize is the size the person gave the full panel, which the host keeps: its width, and the height it may grow to
// with its content; 0 for the default.
export interface PanelSize {
  w: number;
  h: number;
}

// The full panel's width until the person gives it one, and the least each side may measure.
export const PANEL_W = 460;
export const PANEL_MIN: PanelSize = { w: 360, h: 240 };
// PANEL_MARGIN is what the page draws around the panel, inside its window, on both sides of each axis.
const PANEL_MARGIN = 16;

// floatDeps are what the widget reaches beyond its state: resolving an item's gate, running any other primary,
// opening an item's unit at its source, posting a message to the window that hosts it, asking for a peek at an
// item that arrived, which only the tab's page does, and whether the page's window has the keyboard. The page wires
// them; each is inert until then.
export const floatDeps = {
  resolve: async (_item: J, _intent: string, _option?: string): Promise<unknown> => null,
  run: async (_item: J): Promise<unknown> => null,
  openUnit: (_item: J): void => {},
  post: (_message: J): void => {},
  peek: (_item: J): void => {},
  focused: (): boolean => false,
};

// FloatRead is how the last read went: answered, the daemon unreachable, or the queue refused by a daemon that answers.
export type FloatRead = "ok" | "offline" | "failed";

const fresh = () => ({
  items: [] as J[],
  // total counts the whole queue, of which the filter shows items; present are the kinds it holds, and kinds every
  // kind the daemon names, in its order.
  total: 0,
  present: [] as string[],
  kinds: [] as J[],
  filter: { q: "", kinds: [] } as FloatFilter,
  current: 0,
  title: "",
  empty: "",
  turns: null as J,
  mode: "" as FloatMode,
  shownAt: 0,
  peekKey: "",
  peeking: false,
  pinned: false,
  place: { edge: "" } as FloatPlace,
  room: { side: "", maxW: 0, maxH: 0, free: "" } as PanelPlace,
  size: { w: 0, h: 0 } as PanelSize,
  grip: "",
  read: "ok" as FloatRead,
  turnsFailed: false,
  loaded: false,
  busy: false,
  failed: { key: "", text: "" },
  picked: {} as Record<string, string>,
});

const fl = $state(fresh());

type Timer = ReturnType<typeof setTimeout> | undefined;
interface Reads {
  queue: boolean;
  turns: boolean;
}

// Drag is a resize handle held: the edges it moves outward, the size drawn and the size chosen as it was pressed, and
// whether the window lost the keyboard since.
interface Drag {
  edges: string[];
  drawn: PanelSize;
  from: PanelSize;
  blurred: boolean;
}

const marks = {
  seen: new Set<string>(),
  focus: "",
  burst: false,
  retries: 0,
  timers: { peek: undefined as Timer, focus: undefined as Timer, quiet: undefined as Timer, sync: undefined as Timer, retry: undefined as Timer },
  queued: null as Reads | null,
  chain: Promise.resolve(),
  idle: false,
  missed: null as Reads | null,
  refiltered: false,
  drag: null as Drag | null,
  sized: false,
};

// itemKey names an item across reads, as the menu bar does: its gate, else its task's decision of its kind and
// its situation's provider, kind and unit.
export function itemKey(it: J): string {
  if (it && it.gate) return "gate:" + it.gate.id;
  const s = (it && it.situation) || {};
  return ["task", it && it.task && it.task.id, it && it.kind, s.provider || "", s.kind || "", s.unit || ""].join(":");
}

// successor is where the current item at, of prev, lands in next: itself, else the first item after it that next
// still holds, else the nearest one before it.
function successor(prev: J[], at: number, next: J[]): number {
  if (!next.length) return 0;
  const index = new Map(next.map((it, i) => [itemKey(it), i]));
  for (let i = at; i < prev.length; i++) {
    const n = index.get(itemKey(prev[i]));
    if (n !== undefined) return n;
  }
  for (let i = Math.min(at, prev.length) - 1; i >= 0; i--) {
    const n = index.get(itemKey(prev[i]));
    if (n !== undefined) return n;
  }
  return Math.min(at, next.length - 1);
}

// endPeek stops a peek showing; the page lets its card leave, then closes.
function endPeek(): void {
  timer.clear(marks.timers.peek);
  fl.peeking = false;
}

// peekAt shows the peek of the item keyed key for FLOAT_PEEK_MS, and makes it the one the panel opens on for
// FLOAT_FOCUS_MS.
function peekAt(key: string): void {
  if (!key || fl.mode === "panel") return;
  Object.assign(fl, { mode: "peek", peekKey: key, peeking: true });
  marks.focus = key;
  timer.clear(marks.timers.peek);
  marks.timers.peek = timer.set(endPeek, FLOAT_PEEK_MS);
  timer.clear(marks.timers.focus);
  marks.timers.focus = timer.set(() => {
    marks.focus = "";
  }, FLOAT_FOCUS_MS);
}

// holdPeek keeps a peek shown while the pointer is on its card, bringing back one that was leaving.
function holdPeek(): void {
  if (fl.mode !== "peek") return;
  timer.clear(marks.timers.peek);
  fl.peeking = true;
}

// releasePeek lets a held peek leave FLOAT_PEEK_LINGER_MS after the pointer left its card.
function releasePeek(): void {
  if (fl.mode !== "peek" || !fl.peeking) return;
  timer.clear(marks.timers.peek);
  marks.timers.peek = timer.set(endPeek, FLOAT_PEEK_LINGER_MS);
}

// arrived asks for a peek at item unless a burst is on; every arrival keeps the burst on until FLOAT_QUIET_MS pass
// without one.
function arrived(item: J): void {
  const quiet = !marks.burst;
  marks.burst = true;
  timer.clear(marks.timers.quiet);
  marks.timers.quiet = timer.set(() => {
    marks.burst = false;
  }, FLOAT_QUIET_MS);
  if (quiet) floatDeps.peek(item);
}

// applyQueue takes q, the queue the filter shows, out of whole, the queue it narrows; what a new filter brings in is no
// arrival.
function applyQueue(q: J, whole: J = q): void {
  const items: J[] = (q && q.items) || [];
  const all: J[] = (whole && whole.items) || [];
  const keys = items.map(itemKey);
  const arrivals = fl.loaded && !marks.refiltered ? items.filter((_, i) => !marks.seen.has(keys[i])) : [];
  marks.refiltered = false;
  fl.total = all.length;
  fl.present = [...new Set(all.map((it) => it.kind as string))];
  fl.kinds = (whole && whole.kinds) || fl.kinds;
  fl.current = successor(fl.items, fl.current, items);
  fl.items = items;
  fl.title = (q && q.title) || "";
  fl.empty = (q && q.empty) || "";
  fl.loaded = true;
  marks.seen = new Set(keys);
  if (marks.focus && !marks.seen.has(marks.focus)) marks.focus = "";
  if (fl.failed.key && !marks.seen.has(fl.failed.key)) fl.failed = { key: "", text: "" };
  if (arrivals.length) arrived(arrivals[0]);
}

// lose forgets what the daemon served, so no count outlives it; what was seen stays, so a recovery peeks only at
// what is new.
function lose(read: FloatRead): void {
  Object.assign(fl, { read, items: [], current: 0, turns: null, turnsFailed: false });
}

function retry(): void {
  timer.clear(marks.timers.retry);
  const wait = Math.min(FLOAT_RETRY_MAX_MS, FLOAT_RETRY_MS * 2 ** marks.retries++);
  marks.timers.retry = timer.set(() => (asleep() ? miss({ queue: true, turns: true }) : void floatLoad()), wait);
}

// floatIdleWhileHidden makes the page read nothing while it shows nothing, as the panel's page, whose window stays
// hidden until it shows a peek or the panel: what the events asked for meanwhile is read as it shows.
export function floatIdleWhileHidden(): void {
  marks.idle = true;
}

const asleep = (): boolean => marks.idle && fl.mode === "";

// miss keeps what a read asked for while the page slept.
function miss(what: Reads): void {
  const m = marks.missed || { queue: false, turns: false };
  marks.missed = { queue: m.queue || what.queue, turns: m.turns || what.turns };
}

// wake reads what the page missed while it slept.
function wake(): void {
  const what = marks.missed;
  marks.missed = null;
  if (what) void floatLoad(what);
}

async function read(asked: Reads): Promise<void> {
  const what = fl.read === "ok" ? asked : { queue: true, turns: true };
  const filter = fl.filter;
  const narrowed = what.queue && filterOn(filter);
  const [q, tr, whole] = await Promise.allSettled([what.queue ? getJSON(queueURL(filter)) : null, what.turns ? getJSON(FLOAT_TURNS) : null, narrowed ? getJSON(FLOAT_QUEUE) : null]);
  const failed = [q, whole].find((r) => r.status === "rejected") as PromiseRejectedResult | undefined;
  if (failed) {
    lose(failed.reason instanceof APIError && failed.reason.status > 0 ? "failed" : "offline");
    return retry();
  }
  const stale = what.queue && !sameFilter(filter, fl.filter);
  if (!stale) fl.read = "ok";
  if (what.queue && !stale) applyQueue((q as PromiseFulfilledResult<J>).value, narrowed ? (whole as PromiseFulfilledResult<J>).value : undefined);
  if (tr.status === "rejected") {
    Object.assign(fl, { turns: null, turnsFailed: true });
    return retry();
  }
  if (what.turns) Object.assign(fl, { turns: tr.value, turnsFailed: false });
  timer.clear(marks.timers.retry);
  marks.retries = 0;
}

// floatLoad reads what reads names, after every read already started.
export function floatLoad(what: Reads = { queue: true, turns: true }): Promise<void> {
  marks.chain = marks.chain.then(() => read(what)).catch(() => lose("offline"));
  return marks.chain;
}

function schedule(what: Reads): void {
  if (asleep()) return miss(what);
  const q = marks.queued || { queue: false, turns: false };
  marks.queued = { queue: q.queue || what.queue, turns: q.turns || what.turns };
  timer.clear(marks.timers.sync);
  marks.timers.sync = timer.set(() => void flush(), DEBOUNCE_MS);
}

// flush starts the read an event queued now, instead of after the debounce.
function flush(): Promise<void> {
  timer.clear(marks.timers.sync);
  const next = marks.queued;
  marks.queued = null;
  return next ? floatLoad(next) : marks.chain;
}

// floatChange reads one event of the stream: the queue moves with a gate or a task, the turns only when they say so;
// after a failed read any event reads everything again.
export function floatChange(e: { data: string }): void {
  let c: J;
  try {
    c = JSON.parse(e.data);
  } catch {
    return schedule({ queue: true, turns: true });
  }
  if (fl.read !== "ok") return schedule({ queue: true, turns: true });
  const what = { queue: !!(c.all || c.gates || c.counters), turns: !!(c.all || c.turns) };
  if (what.queue || what.turns) schedule(what);
}

// floatFollow is how the widget follows the event stream: a stream that drops shows offline at once, and every
// open while offline reads everything, which alone brings the widget back.
export const floatFollow: Follow = {
  change: floatChange,
  opened: () => {
    if (fl.read !== "ok") schedule({ queue: true, turns: true });
  },
  reopened: () => schedule({ queue: true, turns: true }),
  reconnecting: () => lose("offline"),
  lost: () => lose("offline"),
};

// setPlace keeps where the host says the tab sits, and the filter it keeps.
function setPlace(p: Partial<FloatPlace> | undefined): void {
  if (!p || typeof p !== "object") return;
  fl.place = { edge: p.edge === "left" || p.edge === "right" ? p.edge : "" };
  takeFilter(p.filter);
}

// takeFilter narrows the queue by the filter raw names, reading it again when it changed; a page that sleeps reads it
// as it wakes.
function takeFilter(raw: unknown): boolean {
  const f = filterOf(raw);
  if (!f || sameFilter(f, fl.filter)) return false;
  fl.filter = f;
  marks.refiltered = true;
  if (asleep()) miss({ queue: true, turns: false });
  else void floatLoad({ queue: true, turns: false });
  return true;
}

// setFilter narrows the queue by f and asks the host to keep it, which tells the other page.
function setFilter(f: FloatFilter): void {
  if (takeFilter(f)) floatDeps.post({ type: "float:filter", filter: fl.filter });
}

const SIDES: readonly PanelPlace["side"][] = ["left", "right", "above", "below"];
const CORNERS: readonly PanelPlace["free"][] = ["tl", "tr", "bl", "br"];

// PanelShow is what the host sends with a mode to show: the item, the place, the size it keeps and the filter.
export type PanelShow = Partial<PanelPlace> & { item?: string; size?: PanelSize; filter?: FloatFilter };

// boundsOf is how small and how large each side of the panel may be in the room it has.
function boundsOf(): { w: Bounds; h: Bounds } {
  const w = Math.floor(fl.room.maxW || window.screen.availWidth) - PANEL_MARGIN;
  const h = Math.floor(fl.room.maxH || window.screen.availHeight) - PANEL_MARGIN;
  return { w: { min: Math.min(PANEL_MIN.w, w), max: w }, h: { min: Math.min(PANEL_MIN.h, h), max: h } };
}

// sized is the size s draws in the room: its width, and the most its height may be.
function sized(s: PanelSize): PanelSize {
  const b = boundsOf();
  return { w: bounded(s.w || PANEL_W, b.w), h: s.h ? bounded(s.h, b.h) : b.h.max };
}

// pulled is the size chosen as edges of a panel drawn at drawn move by px outward each, from the size from.
function pulled(from: PanelSize, drawn: PanelSize, w: number, h: number): PanelSize {
  const b = boundsOf();
  const wide = stretched(from.w || PANEL_W, drawn.w, w, b.w);
  const tall = stretched(from.h || Infinity, drawn.h, h, b.h);
  return { w: w && wide !== (from.w || PANEL_W) ? wide : from.w, h: Number.isFinite(tall) ? tall : 0 };
}

// choose takes s as the panel's size and asks the host to keep it unless it was the size already, before.
function choose(s: PanelSize, before = fl.size): void {
  fl.size = s;
  marks.sized = true;
  if (s.w !== before.w || s.h !== before.h) floatDeps.post({ type: "float:panelsize", w: s.w, h: s.h });
}

// drawnOf is the size the panel draws at now, height tall.
const drawnOf = (height: number): PanelSize => ({ w: sized(fl.size).w, h: height });

// press starts a resize by the handle on edges of a panel drawn height tall. The host follows the pointer from here,
// since the window moves under it as the panel grows to the left or up, which the page's own events do not account for.
function press(grip: string, edges: string[], height: number): void {
  marks.drag = { edges, drawn: drawnOf(height), from: fl.size, blurred: false };
  fl.grip = grip;
  floatDeps.post({ type: "float:resize" });
}

// outward is how far each side of a panel grows as its edges move by dx and dy.
function outward(edges: string[], dx: number, dy: number): [number, number] {
  return [edges.includes("left") ? -dx : edges.includes("right") ? dx : 0, edges.includes("top") ? -dy : edges.includes("bottom") ? dy : 0];
}

// CORNER_SLACK is how far, in px, the corner moves along a side before it sizes it, so a shaky drag along one side
// leaves the other as it was.
const CORNER_SLACK = 4;

// resize draws the held panel with the pointer dx and dy from where it pressed the handle.
function resize(dx: number, dy: number): void {
  const d = marks.drag;
  if (!d) return;
  const past = (px: number) => (d.edges.length > 1 && Math.abs(px) < CORNER_SLACK ? 0 : px);
  fl.size = pulled(d.from, d.drawn, ...outward(d.edges, past(dx), past(dy)));
}

// resized keeps the size the handle was let go at, then closes a panel that lost the keyboard meanwhile.
function resized(): void {
  const d = marks.drag;
  endDrag();
  if (!d) return;
  choose(fl.size, d.from);
  if (d.blurred) leave();
}

function endDrag(): void {
  marks.drag = null;
  fl.grip = "";
}

// stepSize moves edge by px outward, from a panel drawn height tall.
function stepSize(edge: "w" | "h", px: number, height: number): void {
  choose(pulled(fl.size, drawnOf(height), edge === "w" ? px : 0, edge === "h" ? px : 0));
}

// resetSize gives sides back their default, ending a resize under way.
function resetSize(sides: (keyof PanelSize)[]): void {
  const before = marks.drag ? marks.drag.from : fl.size;
  endDrag();
  choose({ w: sides.includes("w") ? 0 : before.w, h: sides.includes("h") ? 0 : before.h }, before);
}

// show shows m in the panel's page, at the place the host gives: the full panel on item's key, else on the item
// last peeked at, a peek at item, or nothing. The same mode again with no item only takes the new place. The size the
// host kept counts until the person chooses one here, which the host may not have heard of yet.
function show(m: FloatMode, p?: PanelShow): void {
  if (p && typeof p === "object") {
    takeFilter(p.filter);
    const size = (n: unknown) => (typeof n === "number" && n > 0 ? n : 0);
    fl.room = {
      side: SIDES.includes(p.side as PanelPlace["side"]) ? (p.side as PanelPlace["side"]) : "", maxW: size(p.maxW), maxH: size(p.maxH),
      free: CORNERS.includes(p.free as PanelPlace["free"]) ? (p.free as PanelPlace["free"]) : "",
    };
    if (!marks.drag && !marks.sized) fl.size = { w: size(p.size?.w), h: size(p.size?.h) };
  }
  const item = p && typeof p.item === "string" ? p.item : "";
  if (!FLOAT_MODES.includes(m) || (m === fl.mode && !item)) return;
  const waking = asleep() && m !== "";
  if (m === "panel") openPanel(item);
  else if (m === "peek") peekAt(item);
  else shut();
  if (waking) wake();
}

// openPanel shows the full panel on the item keyed key, else on the one last peeked at.
function openPanel(key = ""): void {
  const at = key || marks.focus;
  const i = at ? fl.items.findIndex((it) => itemKey(it) === at) : -1;
  if (i >= 0) fl.current = i;
  endPeek();
  if (fl.mode !== "panel") fl.shownAt = 0;
  Object.assign(fl, { mode: "panel", peekKey: "" });
}

// shown starts the full panel's arming clock as the host says its window shows it.
function shown(): void {
  if (fl.mode === "panel") fl.shownAt = Date.now();
}

// shut shows nothing, unpinned, as the host hid the window.
function shut(): void {
  endPeek();
  endDrag();
  Object.assign(fl, { mode: "", peekKey: "", pinned: false });
}

// close shows nothing and asks the host to hide the panel's window.
function close(): void {
  shut();
  floatDeps.post({ type: "float:close" });
}

// leave closes a full panel that is neither pinned nor held by a resize handle, as the pointer has left both windows.
function leave(): void {
  if (fl.mode === "panel" && !fl.pinned && !marks.drag) close();
}

// blur closes it as the window loses the keyboard, once a handle held is let go.
function blur(): void {
  if (marks.drag) marks.drag.blurred = true;
  else leave();
}

function move(delta: number): void {
  const n = fl.items.length;
  if (!n) return;
  fl.current = (((fl.current + delta) % n) + n) % n;
}

// optionOf is the option item's card has selected: the person's pick, else the recommended one, else the first.
export function optionOf(item: J): string {
  const opts: J[] = (item && item.options) || [];
  const picked = fl.picked[itemKey(item)];
  if (picked && opts.some((o) => o.id === picked)) return picked;
  return (opts.find((o) => o.recommended) || opts[0] || { id: "" }).id;
}

function pick(item: J, option: string): void {
  fl.picked[itemKey(item)] = option;
}

// clickArmed says the host has shown the panel for FLOAT_ARM_MS, so its actions take a click.
const clickArmed = (): boolean => fl.shownAt > 0 && Date.now() - fl.shownAt >= FLOAT_ARM_MS;

// armed says the panel's actions run: it is armed for a click, or its window has the keyboard, as for a key.
const armed = (): boolean => clickArmed() || floatDeps.focused();

// act runs the primary of the item keyed key, the current one when none, as its card drew it: its gate's intent,
// with the selected option when it offers options, or any other primary; then the queue reads again, so the item
// leaves. It waits for the reads under way, and for one an event queued, first and sends nothing when the item is no
// longer served, or while the panel is not armed. A primary that fails says so in failed until the item leaves or the
// next act.
async function act(key = "", intent?: string): Promise<void> {
  const current = fl.items[fl.current];
  key = key || (current ? itemKey(current) : "");
  if (!key || fl.busy || !armed()) return;
  fl.busy = true;
  fl.failed = { key: "", text: "" };
  try {
    await flush();
    const item = fl.items.find((it) => itemKey(it) === key);
    if (!item) return;
    const p = item.primary || {};
    if (item.gate && (p.kind === "gate" || intent)) await floatDeps.resolve(item, intent || p.id, (item.options || []).length ? optionOf(item) : undefined);
    else await floatDeps.run(item);
    if (!item.gate && p.kind !== "action" && p.kind !== "verb") return;
  } catch (err) {
    fl.failed = { key, text: (err as Error).message };
    return;
  } finally {
    fl.busy = false;
  }
  await floatLoad({ queue: true, turns: false });
}

// openRoute asks the host to show route in the cockpit's main window.
export function openRoute(route: string): void {
  if (route) floatDeps.post({ type: "float:open", route });
}

// taskRoute is the cockpit's route of task id.
export const taskRoute = (id: string): string => (id ? "task=" + encodeURIComponent(id) : "");

function open(): void {
  const item = fl.items[fl.current];
  if (item && item.task) openRoute(taskRoute(item.task.id));
}

function openUnit(): void {
  const item = fl.items[fl.current];
  if (item) floatDeps.openUnit(item);
}

// hide asks the host to hide the widget for mode, closing the panel.
function hide(mode: FloatHide): void {
  if (fl.mode) close();
  floatDeps.post({ type: "float:hide", mode });
}

function setPinned(on: boolean): void {
  fl.pinned = on;
  if (on && fl.mode !== "panel") openPanel();
}

// askPanel asks the host for the full panel beside the tab, or, on a click, to close it when it shows.
function askPanel(toggle = false): void {
  floatDeps.post(toggle ? { type: "float:panel", toggle } : { type: "float:panel" });
}

// floatState is the widget's state and what moves it.
export function floatState() {
  return {
    get items(): J[] {
      return fl.items;
    },
    // total counts the whole queue the filter narrows.
    get total(): number {
      return fl.total;
    },
    get filter(): FloatFilter {
      return fl.filter;
    },
    get filtered(): boolean {
      return filterOn(fl.filter);
    },
    // kinds are the kinds a filter may keep: those the whole queue holds, and those the filter keeps, in the daemon's
    // order, each with its label.
    get kinds(): J[] {
      const named: J[] = fl.kinds.length ? fl.kinds : fl.present.map((id) => ({ id, label: id }));
      return named.filter((k) => fl.present.includes(k.id) || fl.filter.kinds.includes(k.id));
    },
    get current(): number {
      return fl.current;
    },
    get turns(): J {
      return fl.turns;
    },
    // turnsFailed says the daemon answers but refused the live turns, which the queue does not wait on.
    get turnsFailed(): boolean {
      return fl.turnsFailed;
    },
    get title(): string {
      return fl.title;
    },
    get empty(): string {
      return fl.empty;
    },
    get mode(): FloatMode {
      return fl.mode;
    },
    // peeked is the item the peek shows, null until the queue holds it.
    get peeked(): J {
      return fl.peekKey ? fl.items.find((it) => itemKey(it) === fl.peekKey) || null : null;
    },
    get peekKey(): string {
      return fl.peekKey;
    },
    // peeking says the peek still shows; once it ends the page lets its card leave, then closes.
    get peeking(): boolean {
      return fl.peeking;
    },
    get pinned(): boolean {
      return fl.pinned;
    },
    get place(): FloatPlace {
      return fl.place;
    },
    get room(): PanelPlace {
      return fl.room;
    },
    // size is the size the person gave the panel, drawn the one it has in its room, and bounds what each side may be.
    get size(): PanelSize {
      return fl.size;
    },
    get drawn(): PanelSize {
      return sized(fl.size);
    },
    get bounds(): { w: Bounds; h: Bounds } {
      return boundsOf();
    },
    // grip is the resize handle held, "" for none.
    get grip(): string {
      return fl.grip;
    },
    get busy(): boolean {
      return fl.busy;
    },
    get armed(): boolean {
      return armed();
    },
    get clickArmed(): boolean {
      return clickArmed();
    },
    // failed is how the last primary run from the widget failed, "" when it did not.
    get failed(): string {
      return fl.failed.text;
    },
    get loaded(): boolean {
      return fl.loaded;
    },
    // read is "offline" while the daemon or its stream is down, "failed" while it answers but refuses a read.
    get read(): FloatRead {
      return fl.read === "ok" && (state.conn === "reconnecting" || state.conn === CONN_CLOSED) ? "offline" : fl.read;
    },
    get online(): boolean {
      return this.read === "ok";
    },
    setPlace,
    setFilter,
    holdPeek,
    releasePeek,
    show,
    shown,
    press,
    resize,
    resized,
    stepSize,
    resetSize,
    openPanel,
    close,
    leave,
    blur,
    askPanel,
    setPinned,
    move,
    select: (i: number) => {
      if (i >= 0 && i < fl.items.length) fl.current = i;
    },
    pick,
    act,
    open,
    openUnit,
    hide,
  };
}

export type FloatState = ReturnType<typeof floatState>;

// resetFloat puts the widget back as the page starts; tests call it between cases.
export function resetFloat(): void {
  for (const id of Object.values(marks.timers)) timer.clear(id);
  Object.assign(marks, { seen: new Set<string>(), focus: "", burst: false, retries: 0, queued: null, chain: Promise.resolve(), idle: false, missed: null, refiltered: false, drag: null, sized: false });
  marks.timers = { peek: undefined, focus: undefined, quiet: undefined, sync: undefined, retry: undefined };
  Object.assign(fl, fresh());
}
