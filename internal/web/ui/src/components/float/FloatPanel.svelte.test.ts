import { readFileSync } from "node:fs";
import { cleanup, fireEvent, render } from "@testing-library/svelte";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { J } from "../../lib/util";
import { nav } from "../../state/route.svelte";
import { FLOAT_ARM_MS, FLOAT_PEEK_LINGER_MS, FLOAT_PEEK_MS, floatDeps, floatLoad, floatState, itemKey, resetFloat } from "../../state/float.svelte";
import { flushSync } from "svelte";
import { notice, state, tasksState } from "../../state/store.svelte";
import { draftGate, pendingDraft, reviewDraft, taskCatalog } from "../../testing/gates";
import { FakeDaemon, Reply } from "../../testing/fakedaemon";
import { net } from "../../state/api";
import { resetStore } from "../../testing/reset.svelte";
import { settle } from "../../testing/settle";
import Agents from "./Agents.svelte";
import Card from "./Card.svelte";
import FloatPanel from "./FloatPanel.svelte";
import { floatOpenUnit, floatRun, keepRoutes, resetFloatSize } from "./float";
import ReviewCard from "./ReviewCard.svelte";
import { queueDeps } from "../screens/queue";

const saved = { ...floatDeps };
const savedOpen = queueDeps.open;
const savedMatchMedia = window.matchMedia;
let opened: string[] = [];
let posted: J[] = [];
let raw: string[] = [];
let served: J;
const turns = (running: J[] = []) => ({ running, done: [], asked: 0, usual: {} });

const item = (id: number, extra: J = {}): J => ({
  kind: "review-step", word: "step", tone: "me", task: { id: "t-" + id, title: "Ana's change " + id, units: [] },
  gate: { id, kind: "step", status: "open", text: "Review it", intents: [{ id: "approve", label: "Looks good" }] },
  primary: { kind: "gate", id: "approve", label: "Looks good" }, ...extra,
});

beforeEach(() => {
  resetStore();
  resetFloat();
  resetFloatSize();
  tasksState.catalog = taskCatalog();
  posted = [];
  raw = [];
  opened = [];
  queueDeps.open = (url) => opened.push(url);
  floatDeps.openUnit = floatOpenUnit;
  floatDeps.post = (m) => posted.push(m);
  (window as J).webkit = { messageHandlers: { external: { postMessage: (m: string) => raw.push(m) } } };
  served = { title: "Needs you", items: [item(1)] };
  new FakeDaemon({ "/api/queue": () => served, "/api/turns/live": () => turns() });
});

afterEach(() => {
  vi.useRealTimers();
  window.matchMedia = savedMatchMedia;
  document.documentElement.style.removeProperty("--motion-peek-out");
  vi.restoreAllMocks();
  cleanup();
  Object.assign(floatDeps, saved);
  queueDeps.open = savedOpen;
  delete (window as J).webkit;
  resetFloat();
});

const sizes = () => posted.filter((m) => m.type === "float:size");
const closes = () => posted.filter((m) => m.type === "float:close").length;

test("the page says it is closed as it loads, then reports its size with the mode it draws and none while closed", async () => {
  await floatLoad();
  render(FloatPanel);
  await settle();
  expect([closes(), sizes()]).toEqual([1, []]);
  floatState().show("panel");
  await settle();
  expect(sizes().at(-1)).toMatchObject({ type: "float:size", mode: "panel" });
  const before = sizes().length;
  floatState().show("", {});
  await settle();
  expect([sizes().length, closes()]).toEqual([before, 1]);
  floatState().show("panel");
  await settle();
  expect(sizes().length).toBe(before + 1);
});

test("the panel draws a task's two units waiting the same way as two items and moves between them", async () => {
  const thread = (n: number): J => ({
    kind: "answer", word: "thread", task: { id: "t-1", title: "Answer the team", units: [] },
    situation: { provider: "slack", kind: "waits_on_viewer", label: "Waits on you", unit: "slack:C1/" + n },
    primary: { kind: "open", label: "Open" },
  });
  served = { title: "Needs you", items: [thread(1), thread(2)] };
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel");
  await settle();
  expect(c.querySelectorAll(".fl-queue > li")).toHaveLength(2);
  expect(c.querySelector(".fl-queue > li:nth-child(1) .fl-hand")).not.toBeNull();
  floatState().move(1);
  await settle();
  expect(floatState().current).toBe(1);
  expect(c.querySelector(".fl-queue > li:nth-child(2) .fl-hand")).not.toBeNull();
  expect(c.querySelector(".fl-queue > li:nth-child(1) .fl-line")).not.toBeNull();
});

test("the hide menu asks the host to hide the widget and closes the panel", async () => {
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().setPinned(true);
  await settle();
  await fireEvent.click(c.querySelector('[aria-haspopup="menu"]') as HTMLElement);
  const modes = [...c.querySelectorAll("[data-hide]")].map((b) => b.getAttribute("data-hide"));
  expect(modes).toEqual(["quiet", "hour", "tomorrow"]);
  await fireEvent.click(c.querySelector('[data-hide="hour"]') as HTMLElement);
  expect(posted.filter((m) => m.type === "float:hide")).toEqual([{ type: "float:hide", mode: "hour" }]);
  expect([floatState().mode, closes()]).toEqual(["", 2]);
});

test("a link a card draws opens in the cockpit and leaves the float window on its route", async () => {
  nav.hash = "#/float/panel";
  keepRoutes(document);
  const d = pendingDraft();
  const c = render(Card, { props: { f: floatState(), item: { ...item(9), gate: draftGate(d) }, age: "", late: false } }).container;
  const a = [...c.querySelectorAll("a")].find((x) => (x.getAttribute("href") || "").startsWith("#")) as HTMLAnchorElement;
  expect(a).toBeDefined();
  await fireEvent.click(a);
  expect(posted).toEqual([{ type: "float:open", route: a.getAttribute("href")!.slice(1) }]);
  expect(window.location.hash).not.toContain("task=");
});

test("items and the verdict draw in the tones the daemon serves", async () => {
  const d = { ...reviewDraft(), verdict: "Request changes", verdict_tone: "err" };
  const it = { ...item(3, { kind: "answer", tone: "late" }), options: [{ id: "a", label: "Request changes", recommended: true, draft: { id: 12, kind: "draft", subject: d } }] };
  const c = render(ReviewCard, { props: { f: floatState(), item: it, age: "", late: false } }).container;
  expect(c.querySelector(".fl-hand")!.classList.contains("tone-late")).toBe(true);
  expect(c.querySelector(".fl-verdict")!.classList.contains("tone-err")).toBe(true);
  expect(c.querySelector(".act.primary")!.textContent).toContain("Looks good");
});

test("an agent row names its intent by the label the daemon serves", async () => {
  new FakeDaemon({ "/api/queue": () => served, "/api/turns/live": () => turns([{ seq: 1, intent: "review", label: "Review the change", unit: "acme/widgets#12", started: "2026-11-07T11:55:00Z" }]) });
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().setPinned(true);
  await settle();
  expect(c.querySelector(".fl-what b")!.textContent).toBe("Review the change");
});

vi.setConfig({ testTimeout: 30000 });

test("the primary button says what picking the selected option posts, as the daemon words each one", async () => {
  const it = { ...item(4, { kind: "answer" }), options: [
    { id: "a", label: "Request changes", primary: "Post Request changes" },
    { id: "b", label: "Comment only", recommended: true, primary: "Post Comment" },
  ] };
  const c = render(ReviewCard, { props: { f: floatState(), item: it, age: "", late: false } }).container;
  const label = () => c.querySelector(".act.primary")!.textContent!.trim();
  expect(label()).toBe("↵ Post Comment");
  await fireEvent.click(c.querySelectorAll('[role="tab"]')[0]);
  expect(label()).toBe("↵ Post Request changes");
});

test("a modified or middle click on a card link is left to the page", async () => {
  keepRoutes(document);
  const d = pendingDraft();
  const c = render(Card, { props: { f: floatState(), item: { ...item(9), gate: draftGate(d) }, age: "", late: false } }).container;
  const a = [...c.querySelectorAll("a")].find((x) => (x.getAttribute("href") || "").startsWith("#")) as HTMLAnchorElement;
  let prevented = 0;
  document.addEventListener("click", (e) => { prevented += e.defaultPrevented ? 1 : 0; e.preventDefault(); });
  await fireEvent.click(a, { metaKey: true });
  await fireEvent.click(a, { shiftKey: true });
  await fireEvent.click(a, { button: 1 });
  expect(posted).toEqual([]);
  expect(prevented).toBe(0);
});

test("agents the daemon cannot read say so, and the queue stays as read", async () => {
  new FakeDaemon({ "/api/queue": () => served, "/api/turns/live": () => { throw new Error("busy"); } });
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().setPinned(true);
  await settle();
  expect([floatState().read, floatState().items.length]).toEqual(["ok", 1]);
  expect(c.querySelector(".fl-agents-off")).not.toBeNull();
  expect(c.querySelector(".fl-off")).toBeNull();
});

test("arrow keys typed in a text field of the open panel stay in the field", async () => {
  served = { title: "Needs you", items: [item(1), item(2)] };
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().setPinned(true);
  await settle();
  const field = document.createElement("textarea");
  c.querySelector(".fl-panel")!.appendChild(field);
  field.focus();
  for (const key of ["ArrowDown", "ArrowUp", "j"]) {
    const e = new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true });
    field.dispatchEvent(e);
    expect([key, e.defaultPrevented]).toEqual([key, false]);
  }
  expect(floatState().current).toBe(0);
});

test("a queue line and a hide choice mark the pointer over them, as the host's pointer events reach a float that is not key", async () => {
  served = { title: "Needs you", items: [item(1), item(2)] };
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().setPinned(true);
  await settle();
  await fireEvent.click(c.querySelector('[aria-haspopup="menu"]') as HTMLElement);
  for (const el of [c.querySelector(".fl-line"), c.querySelector("[data-hide]")] as HTMLElement[]) {
    await fireEvent.pointerEnter(el);
    expect(el.hasAttribute("data-hover")).toBe(true);
    await fireEvent.pointerLeave(el);
    expect(el.hasAttribute("data-hover")).toBe(false);
  }
});

test("a retry the daemon refuses says so on the float, and the refusal goes no further", async () => {
  floatDeps.run = floatRun;
  served = { title: "Needs you", items: [item(5, {
    kind: "send-draft", gate: undefined,
    primary: { kind: "verb", id: "retry", task: "draft:5", args: { rev: "3" }, label: "Retry" },
  })] };
  await floatLoad();
  const c = render(FloatPanel).container;
  floatDeps.focused = () => true;
  floatState().setPinned(true);
  await settle();
  await expect(floatState().act()).resolves.toBeUndefined();
  notice.err = false;
  notice.text = "";
  await settle();
  expect(c.querySelector(".fl-err")!.textContent).toBe("Retry failed");
  served = { title: "Needs you", items: [item(6)] };
  await floatLoad();
  await settle();
  expect(c.querySelector(".fl-err")).toBeNull();
});

test("the agents count every turn done today, beyond the ones listed", async () => {
  const done = [1, 2, 3].map((seq) => ({ seq, intent: "review", label: "Review", unit: "acme/widgets#" + seq, ended: "2026-11-07T11:00:00Z", duration_ms: 60000 }));
  const c = render(Agents, { props: { turns: { running: [], done, done_today: 25, asked: 0, usual: {} } } }).container;
  expect(c.querySelector(".fl-sum")!.textContent).toBe("25 done today");
});

const flRoot = (c: Element) => c.querySelector(".fl") as HTMLElement;

test("the panel is bounded by the room the host names beside the tab, never by its window", async () => {
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel", { side: "left", maxW: 1400, maxH: 900 });
  await settle();
  expect(flRoot(c).style.getPropertyValue("--fl-max-w")).toBe("1400px");
  expect(flRoot(c).style.getPropertyValue("--fl-max-h")).toBe("900px");
  expect(flRoot(c).dataset.side).toBe("left");
});

test("before the host names a room the panel is bounded by the screen the page reads", async () => {
  vi.spyOn(window.screen, "availWidth", "get").mockReturnValue(1280);
  vi.spyOn(window.screen, "availHeight", "get").mockReturnValue(760);
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel");
  await settle();
  expect(flRoot(c).style.getPropertyValue("--fl-max-w")).toBe("1280px");
  expect(flRoot(c).style.getPropertyValue("--fl-max-h")).toBe("760px");
});

test("no style of the float reads the viewport, which is the float window sized to its content", () => {
  const css = readFileSync("../static/app.css", "utf8");
  const rules = css.match(/[^{}]*(?:\.fl\b|\.fl-|float-page)[^{}]*\{[^}]*\}/g) || [];
  expect(rules.length).toBeGreaterThan(10);
  for (const rule of rules) expect(rule).not.toMatch(/\d(?:vh|vw|dvh|dvw|svh|svw|lvh|lvw)\b/);
  const panel = rules.find((r) => /\.fl-panel\s*\{/.test(r)) || "";
  expect(panel).toContain("calc(var(--fl-max-w) - 16px)");
  expect(panel).toContain("calc(var(--fl-max-h) - 16px)");
});

test("the host's leave closes a panel that is not pinned, as does the window losing focus", async () => {
  await floatLoad();
  render(FloatPanel);
  floatState().show("panel");
  await settle();
  floatState().leave();
  expect([floatState().mode, closes()]).toEqual(["", 2]);
  floatState().show("panel");
  await fireEvent.blur(window);
  expect([floatState().mode, closes()]).toEqual(["", 3]);
});

test("a pinned panel stays open when the host says leave and when the window loses focus, and Esc closes it", async () => {
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel");
  await settle();
  await fireEvent.click(c.querySelector(".fl-quiet[aria-pressed]")!);
  expect(floatState().pinned).toBe(true);
  floatState().leave();
  await fireEvent.blur(window);
  expect(floatState().mode).toBe("panel");
  await fireEvent.keyDown(window, { key: "Escape" });
  expect([floatState().mode, floatState().pinned, closes()]).toEqual(["", false, 2]);
});

const PR = { provider: "github", key: "acme/widgets#7" };
const LINK = "https://github.com/acme/widgets/pull/7";
const linked = (extra: J = {}, cards: J[] = [{ card: { unit: PR, link: LINK } }]): J =>
  item(7, { task: { id: "t 7", title: "Ana's change 7", units: [PR], unit_labels: ["acme/widgets#7"], cards }, ...extra });
const unitItem = (cards?: J[]) => linked({ kind: "unit", gate: undefined, primary: { kind: "open", id: "open", label: "Open" } }, cards);
const reviewItem = () => linked({ options: [{ id: "a", label: "Option A", primary: "Post A" }], gate: { id: 7, kind: "question", status: "open", text: "Which?", intents: [{ id: "approve", label: "Looks good" }] } });
const shown = async (it: J) => {
  served = { title: "Needs you", items: [it] };
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().setPinned(true);
  floatState().show("panel");
  await settle();
  return c;
};

test.each([["a gate", () => linked()], ["a unit", () => unitItem()], ["a question with drafts", () => reviewItem()]])(
  "the title of %s opens its task in the cockpit and its ref opens the unit at its source",
  async (_name, make) => {
    const c = await shown(make());
    await fireEvent.click(c.querySelector(".fl-card-title button") as HTMLElement);
    expect(posted.filter((m) => m.type === "float:open")).toEqual([{ type: "float:open", route: "task=t%207" }]);
    expect(opened).toEqual([]);
    const ref = c.querySelector(".fl-hand .fl-ref") as HTMLElement;
    expect(ref.tagName).toBe("BUTTON");
    expect(ref.textContent).toBe("acme/widgets#7");
    await fireEvent.click(ref);
    expect(opened).toEqual([LINK]);
  },
);

test("o opens the current task in the cockpit and u its unit at its source", async () => {
  await shown(linked());
  await fireEvent.keyDown(window, { key: "o" });
  expect(posted.filter((m) => m.type === "float:open")).toEqual([{ type: "float:open", route: "task=t%207" }]);
  expect(opened).toEqual([]);
  await fireEvent.keyDown(window, { key: "u" });
  expect(opened).toEqual([LINK]);
});

test("a unit no card links draws its ref as text, and u opens nothing", async () => {
  const c = await shown(unitItem([]));
  const ref = c.querySelector(".fl-hand .fl-ref") as HTMLElement;
  expect([ref.tagName, ref.textContent]).toEqual(["SPAN", "acme/widgets#7"]);
  await fireEvent.keyDown(window, { key: "u" });
  expect(opened).toEqual([]);
  expect(posted.filter((m) => m.type === "float:open")).toEqual([]);
});

test("u typed in a text field stays in the field", async () => {
  const c = await shown(linked());
  const field = document.createElement("input");
  c.appendChild(field);
  field.focus();
  field.dispatchEvent(new KeyboardEvent("keydown", { key: "u", bubbles: true, cancelable: true }));
  expect(opened).toEqual([]);
});

// drawsWide makes the page report a wide size while it draws the peek's card, as a browser would.
const drawsWide = () =>
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    const w = this.querySelector(".fl-flyout") ? 380 : 50;
    return { width: w, height: 100, x: 0, y: 0, top: 0, left: 0, right: w, bottom: 100, toJSON: () => ({}) } as DOMRect;
  });
const flyout = (c: Element) => c.querySelector(".fl-flyout") as HTMLElement | null;
const tick = async () => {
  await vi.advanceTimersByTimeAsync(0);
  flushSync();
};

// LEAVE_MS is the peek's leave as the stylesheet's token names it; jsdom loads no stylesheet, so a test sets it.
const LEAVE_MS = 140;
const motion = (reduced = false) => {
  document.documentElement.style.setProperty("--motion-peek-out", LEAVE_MS + "ms");
  window.matchMedia = (q: string) =>
    ({ matches: reduced && q.includes("prefers-reduced-motion: reduce"), media: q, addEventListener() {}, removeEventListener() {} }) as unknown as MediaQueryList;
};
const peekAt = async (side: "left" | "right" | "above" | "below" = "left") => {
  drawsWide();
  served = { title: "Needs you", items: [item(1), linked()] };
  await floatLoad();
  const c = render(FloatPanel).container;
  await settle();
  vi.useFakeTimers();
  floatState().show("peek", { item: itemKey(linked()), side, maxW: 1400, maxH: 900 });
  await tick();
  return c;
};

test.each(["left", "right", "above", "below"] as const)("beside the tab on its %s, a peek shows what arrived, then leaves and closes the window once its card has left", async (side) => {
  motion();
  const c = await peekAt(side);
  const card = flyout(c)!;
  expect(card.dataset.state).toBe("shown");
  expect(flRoot(c).dataset.side).toBe(side);
  expect(card.querySelector("b.tone-me")!.textContent).toBe("step");
  expect(card.textContent).toBe("step · acme/widgets#7 · Review it");
  expect(sizes().at(-1)).toMatchObject({ w: 380, mode: "peek" });
  await vi.advanceTimersByTimeAsync(FLOAT_PEEK_MS);
  await tick();
  expect(flyout(c)!.dataset.state).toBe("leaving");
  await vi.advanceTimersByTimeAsync(LEAVE_MS - 1);
  await tick();
  expect([flyout(c) !== null, closes()]).toEqual([true, 1]);
  await vi.advanceTimersByTimeAsync(1);
  await tick();
  expect([flyout(c), floatState().mode, closes()]).toEqual([null, "", 2]);
});

test("the pointer on the peek's card keeps it shown, and it leaves FLOAT_PEEK_LINGER_MS after the pointer does", async () => {
  motion();
  const c = await peekAt();
  await vi.advanceTimersByTimeAsync(FLOAT_PEEK_MS - 1);
  await fireEvent.pointerEnter(flyout(c)!);
  await vi.advanceTimersByTimeAsync(FLOAT_PEEK_MS * 3);
  await tick();
  expect([flyout(c)!.dataset.state, closes()]).toEqual(["shown", 1]);
  await fireEvent.pointerLeave(flyout(c)!);
  await vi.advanceTimersByTimeAsync(FLOAT_PEEK_LINGER_MS - 1);
  await tick();
  expect(flyout(c)!.dataset.state).toBe("shown");
  await vi.advanceTimersByTimeAsync(1);
  await tick();
  expect(flyout(c)!.dataset.state).toBe("leaving");
});

test("the pointer reaching a leaving peek's card brings it back", async () => {
  motion();
  const c = await peekAt();
  await vi.advanceTimersByTimeAsync(FLOAT_PEEK_MS);
  await tick();
  expect(flyout(c)!.dataset.state).toBe("leaving");
  await fireEvent.pointerEnter(flyout(c)!);
  await tick();
  await vi.advanceTimersByTimeAsync(LEAVE_MS * 2);
  await tick();
  expect([flyout(c)!.dataset.state, closes()]).toEqual(["shown", 1]);
});

test("a peek the host asks for while the last one leaves keeps the card", async () => {
  motion();
  const c = await peekAt();
  await vi.advanceTimersByTimeAsync(FLOAT_PEEK_MS);
  await tick();
  expect(flyout(c)!.dataset.state).toBe("leaving");
  floatState().show("peek", { item: itemKey(item(1)) });
  await tick();
  expect(flyout(c)!.dataset.state).toBe("shown");
  await vi.advanceTimersByTimeAsync(LEAVE_MS);
  await tick();
  expect([flyout(c)!.dataset.state, closes()]).toEqual(["shown", 1]);
});

test("a click on the card, leaving or not, turns it into the panel on what arrived, unpinned", async () => {
  motion();
  const c = await peekAt();
  await vi.advanceTimersByTimeAsync(FLOAT_PEEK_MS);
  await tick();
  await fireEvent.pointerEnter(flyout(c)!);
  expect(flyout(c)!.hasAttribute("data-hover")).toBe(true);
  await fireEvent.click(flyout(c)!);
  await tick();
  expect([floatState().mode, floatState().current, floatState().pinned]).toEqual(["panel", 1, false]);
  expect(flyout(c)).toBeNull();
  await vi.advanceTimersByTimeAsync(LEAVE_MS);
  await tick();
  expect([floatState().mode, closes()]).toEqual(["panel", 1]);
  expect(sizes().at(-1)!.mode).toBe("panel");
});

test("under reduced motion the card leaves and the window closes as the peek ends", async () => {
  motion(true);
  const c = await peekAt();
  await vi.advanceTimersByTimeAsync(FLOAT_PEEK_MS);
  await tick();
  expect([flyout(c), closes()]).toEqual([null, 2]);
});

test("a peek at an item the page has not read yet reports no size until it has", async () => {
  await floatLoad();
  const c = render(FloatPanel).container;
  await settle();
  floatState().show("peek", { item: itemKey(item(2)) });
  await settle();
  expect([flyout(c), sizes()]).toEqual([null, []]);
  served = { title: "Needs you", items: [item(1), item(2)] };
  await floatLoad();
  await settle();
  expect(flyout(c)).not.toBeNull();
  expect(sizes().at(-1)!.mode).toBe("peek");
});

test("a click on an action of a panel the pointer just opened does nothing, until the panel has shown FLOAT_ARM_MS, though the click made its window key", async () => {
  let now = 1_000_000;
  vi.spyOn(Date, "now").mockImplementation(() => now);
  floatDeps.focused = () => true;
  const daemon = new FakeDaemon({ "/api/queue": () => served, "/api/turns/live": () => turns() });
  daemon.fallback = () => ({});
  const resolved = () => daemon.calls.filter((x) => x.init && x.init.method === "POST").map((x) => x.url);
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel");
  await settle();
  now += FLOAT_ARM_MS;
  floatState().shown();
  const primary = () => c.querySelector<HTMLButtonElement>(".fl-panel .act.primary")!;
  await fireEvent.click(primary(), { detail: 1 });
  await settle();
  expect(resolved()).toEqual([]);
  now += FLOAT_ARM_MS;
  await fireEvent.click(primary(), { detail: 1 });
  await settle();
  expect(resolved()).toEqual(["/api/gates/1/approve"]);
});

test("a keyboard activation of an action runs at once in a panel that has the keyboard, as Enter does", async () => {
  floatDeps.focused = () => true;
  const daemon = new FakeDaemon({ "/api/queue": () => served, "/api/turns/live": () => turns() });
  daemon.fallback = () => ({});
  const resolved = () => daemon.calls.filter((x) => x.init && x.init.method === "POST").map((x) => x.url);
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel");
  floatState().shown();
  await settle();
  await fireEvent.click(c.querySelector<HTMLButtonElement>(".fl-panel .act.primary")!, { detail: 0 });
  await settle();
  expect(resolved()).toEqual(["/api/gates/1/approve"]);
});

test("the panel's header filters the queue by a lens query and by kind, tells the host, and counts what it shows of the whole", async () => {
  const kinds = [{ id: "answer", label: "Agent questions" }, { id: "send-draft", label: "Drafts to send" }, { id: "review-step", label: "Steps to review" }];
  served = { title: "Needs you", kinds, items: [item(1, { kind: "answer" }), item(2)] };
  const daemon = new FakeDaemon({ "/api/queue": () => served, "/api/turns/live": () => turns() });
  daemon.fallback = (call) => {
    const u = new URL(call.url, "http://x");
    if (u.pathname !== "/api/queue") throw new Error("unexpected");
    const ks = u.searchParams.getAll("kind");
    const q = (u.searchParams.get("q") || "").toLowerCase();
    return { ...served, items: served.items.filter((it: J) => (!ks.length || ks.includes(it.kind)) && it.task.title.toLowerCase().includes(q)) };
  };
  const filters = () => posted.filter((m) => m.type === "float:filter").map((m) => m.filter);
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel", { filter: { q: "", kinds: [] } });
  await settle();
  const heading = () => (c.querySelector(".fl-head h2") as HTMLElement).textContent;
  const chips = () => [...c.querySelectorAll(".fl-kinds button")].map((b) => [b.textContent!.trim(), b.getAttribute("aria-pressed")]);
  expect(heading()).toBe("2 wait on you");
  expect(chips()).toEqual([["Agent questions", "false"], ["Steps to review", "false"]]);

  await fireEvent.click(c.querySelector('.fl-kinds button[data-kind="answer"]') as HTMLElement);
  await floatLoad();
  await settle();
  expect(filters()).toEqual([{ q: "", kinds: ["answer"] }]);
  expect(chips()).toEqual([["Agent questions", "true"], ["Steps to review", "false"]]);
  expect(heading()).toBe("1 of 2 wait on you");
  expect(c.querySelectorAll(".fl-queue > li")).toHaveLength(1);

  const field = c.querySelector(".fl-filter input") as HTMLInputElement;
  await fireEvent.input(field, { target: { value: " change 7 " } });
  await fireEvent.keyDown(field, { key: "Enter" });
  await floatLoad();
  await settle();
  expect(filters().at(-1)).toEqual({ q: "change 7", kinds: ["answer"] });
  expect(heading()).toBe("0 of 2 wait on you");

  floatState().show("panel", { filter: { q: "@work", kinds: [] } });
  await settle();
  expect((c.querySelector(".fl-filter input") as HTMLInputElement).value).toBe("@work");
  expect(filters()).toHaveLength(2);
});

// The panel draws 460 by 500 wherever its width is not chosen, since happy-dom lays nothing out.
const drawnPanel = (h = 500) =>
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(() => ({ width: 460, height: h, x: 0, y: 0, top: 0, left: 0, right: 460, bottom: h, toJSON: () => ({}) }) as DOMRect);
const chosen = () => posted.filter((m) => m.type === "float:panelsize").map((m) => [m.w, m.h]);
const pressed = () => posted.filter((m) => m.type === "float:resize").length;
const grip = (c: Element, edge: string) => c.querySelector(`.fl-grip[data-edge="${edge}"]`) as HTMLElement;
const grips = (c: Element) => [...c.querySelectorAll(".fl-grip")].map((g) => (g as HTMLElement).dataset.edge);
const drawn = (c: Element) => ["--fl-panel-w", "--fl-panel-h"].map((v) => flRoot(c).style.getPropertyValue(v));
const PLACE = { side: "left", maxW: 1400, maxH: 900, free: "bl" } as const;
const openAt = async (p: J = {}) => {
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel", { ...PLACE, ...p });
  await settle();
  return c;
};

test.each([
  ["left", "bl", ["left", "bottom", "bl"]],
  ["left", "tl", ["left", "top", "tl"]],
  ["right", "br", ["right", "bottom", "br"]],
  ["right", "tr", ["right", "top", "tr"]],
  ["above", "tl", ["left", "top", "tl"]],
  ["above", "tr", ["right", "top", "tr"]],
  ["below", "bl", ["left", "bottom", "bl"]],
  ["below", "br", ["right", "bottom", "br"]],
])("on the tab's %s with the %s corner free, the panel is sized from the edges that move", async (side, free, want) => {
  const c = await openAt({ side, free });
  expect(grips(c)).toEqual(want);
});

test("a peek, and a panel the host names no free corner of, have no handle", async () => {
  const c = await openAt({ free: "" });
  expect(grips(c)).toEqual([]);
  floatState().show("");
  floatState().show("peek", { item: itemKey(item(1)), ...PLACE });
  await settle();
  expect(grips(c)).toEqual([]);
});

test.each([
  ["left", "bl", -100, 30, ["560px", ""]],
  ["right", "br", 100, 30, ["560px", ""]],
  ["bottom", "bl", -100, -30, ["460px", "470px"]],
  ["top", "tl", -100, 30, ["460px", "470px"]],
  ["bl", "bl", -100, -30, ["560px", "470px"]],
  ["tr", "tr", -40, 30, ["420px", "470px"]],
])("the %s handle follows the pointer the host reads and tells the host the size once let go", async (edge, free, dx, dy, want) => {
  drawnPanel();
  const c = await openAt({ free });
  await fireEvent.pointerDown(grip(c, edge), { button: 0, pointerId: 1 });
  expect([pressed(), grip(c, edge).hasAttribute("data-dragging")]).toEqual([1, true]);
  floatState().resize(dx / 2, dy / 2);
  floatState().resize(dx, dy);
  await settle();
  expect(drawn(c)).toEqual(want);
  expect(chosen()).toEqual([]);
  floatState().resized();
  await settle();
  expect(chosen()).toEqual([want.map((v) => (v === "460px" ? 0 : parseInt(v) || 0))]);
  expect(grip(c, edge).hasAttribute("data-dragging")).toBe(false);
  floatState().resize(-300, -300);
  await settle();
  expect(drawn(c)).toEqual(want);
});

test("a press that goes nowhere, or of another button, keeps the size as it was", async () => {
  drawnPanel();
  const c = await openAt();
  await fireEvent.pointerDown(grip(c, "left"), { button: 0, pointerId: 1 });
  floatState().resized();
  await fireEvent.pointerDown(grip(c, "bl"), { button: 2, pointerId: 1 });
  floatState().resize(-50, 50);
  await settle();
  expect([pressed(), chosen(), drawn(c)]).toEqual([1, [], ["460px", ""]]);
});

test("the handle keeps the direction it was pressed in when the free corner changes under it, and a place told meanwhile does not undo the drag", async () => {
  drawnPanel();
  const c = await openAt({ size: { w: 500, h: 600 } });
  await fireEvent.pointerDown(grip(c, "bl"), { button: 0, pointerId: 1 });
  floatState().resize(-100, -100);
  floatState().show("panel", { ...PLACE, free: "tl", size: { w: 500, h: 600 } });
  floatState().resize(-110, -110);
  await settle();
  expect(drawn(c)).toEqual(["610px", "390px"]);
  floatState().resized();
  expect(chosen()).toEqual([[610, 390]]);
});

test("the size the host kept is drawn inside the room, the room winning over the least size, and is not told back", async () => {
  const c = await openAt({ size: { w: 5000, h: 5000 } });
  expect(drawn(c)).toEqual(["1384px", "884px"]);
  for (const [room, size, want] of [
    [{ maxW: 1000, maxH: 700 }, { w: 5000, h: 5000 }, ["984px", "684px"]],
    [{ maxW: 1000, maxH: 700 }, { w: 100, h: 100 }, ["360px", "240px"]],
    [{ maxW: 300, maxH: 200 }, { w: 600, h: 600 }, ["284px", "184px"]],
    [{ maxW: 1000, maxH: 700 }, { w: 0, h: 0 }, ["460px", ""]],
    [{ maxW: 1000, maxH: 700 }, { w: "wide", h: -4 }, ["460px", ""]],
  ] as [J, J, string[]][]) {
    floatState().show("panel", { ...PLACE, ...room, size });
    await settle();
    expect(drawn(c)).toEqual(want);
  }
  expect(chosen()).toEqual([]);
});

test("pulling a panel the room already holds back outward keeps the larger size chosen, and sizing one side keeps the other", async () => {
  drawnPanel(684);
  const c = await openAt({ maxW: 700, maxH: 700, size: { w: 900, h: 800 } });
  await fireEvent.pointerDown(grip(c, "bl"), { button: 0, pointerId: 1 });
  floatState().resize(-50, 50);
  floatState().resized();
  expect(chosen()).toEqual([]);
  await fireEvent.pointerDown(grip(c, "left"), { button: 0, pointerId: 1 });
  floatState().resize(84, 0);
  floatState().resized();
  await settle();
  expect(chosen()).toEqual([[600, 800]]);
});

test("a panel shorter than it may grow shrinks from the height it draws, and grows only its limit", async () => {
  drawnPanel(300);
  const c = await openAt({ size: { w: 0, h: 600 } });
  await fireEvent.pointerDown(grip(c, "bottom"), { button: 0, pointerId: 1 });
  floatState().resize(0, 50);
  expect(floatState().size.h).toBe(600);
  floatState().resize(0, -20);
  expect(floatState().size.h).toBe(280);
});

test.each([
  ["content shorter than the least height", 150, { size: { w: 0, h: 800 } }, "bottom", 0, -5],
  ["content shorter than the least height, with no height chosen", 150, {}, "bottom", 0, -5],
  ["a room smaller than the least size", 184, { maxW: 300, maxH: 200, size: { w: 800, h: 700 } }, "bl", 20, -20],
])("a pull inward that cannot shrink what is drawn keeps the size chosen: %s", async (_, h, at, edge, dx, dy) => {
  drawnPanel(h as number);
  const c = await openAt(at as J);
  await fireEvent.pointerDown(grip(c, edge as string), { button: 0, pointerId: 1 });
  floatState().resize(dx as number, dy as number);
  floatState().resized();
  expect(chosen()).toEqual([]);
});

test("a drag of the corner along one side leaves the other as it was, however the hand shakes", async () => {
  drawnPanel();
  const c = await openAt();
  await fireEvent.pointerDown(grip(c, "bl"), { button: 0, pointerId: 1 });
  floatState().resize(-40, -3);
  floatState().resized();
  expect(chosen()).toEqual([[500, 0]]);
  await fireEvent.pointerDown(grip(c, "bl"), { button: 0, pointerId: 1 });
  floatState().resize(3, -40);
  floatState().resized();
  expect(chosen().at(-1)).toEqual([500, 460]);
});

test("a held handle keeps the panel open: a leave is dropped, and a lost keyboard closes it once the size is kept", async () => {
  drawnPanel();
  const c = await openAt();
  await fireEvent.pointerDown(grip(c, "left"), { button: 0, pointerId: 1 });
  floatState().resize(-100, 0);
  floatState().leave();
  floatState().resized();
  expect([floatState().mode, chosen()]).toEqual(["panel", [[560, 0]]]);
  await settle();
  await fireEvent.pointerDown(grip(c, "left"), { button: 0, pointerId: 1 });
  floatState().resize(-40, 0);
  await fireEvent.blur(window);
  expect(floatState().mode).toBe("panel");
  floatState().resized();
  expect([floatState().mode, chosen().at(-1)]).toEqual(["", [600, 0]]);
});

test("a pinned panel that loses the keyboard under a held handle stays", async () => {
  drawnPanel();
  const c = await openAt();
  floatState().setPinned(true);
  await fireEvent.pointerDown(grip(c, "left"), { button: 0, pointerId: 1 });
  floatState().resize(-100, 0);
  floatState().blur();
  floatState().resized();
  expect([floatState().mode, chosen()]).toEqual(["panel", [[560, 0]]]);
});

test("a place told late does not undo the size the person chose since", async () => {
  drawnPanel();
  const c = await openAt();
  for (const w of [0, 476]) {
    await fireEvent.keyDown(grip(c, "left"), { key: "ArrowLeft" });
    floatState().show("panel", { ...PLACE, size: { w, h: 0 } });
    await settle();
  }
  expect(chosen()).toEqual([[476, 0], [492, 0]]);
  expect(floatState().size.w).toBe(492);
});

test("the arrow that grows the panel keeps growing it when the free corner changes under a focused handle", async () => {
  drawnPanel();
  const c = await openAt({ size: { w: 0, h: 500 } });
  grip(c, "bottom").focus();
  await fireEvent.keyDown(grip(c, "bottom"), { key: "ArrowDown" });
  floatState().show("panel", { ...PLACE, free: "tl" });
  await settle();
  drawnPanel(516);
  await fireEvent.keyDown(grip(c, "top"), { key: "ArrowDown" });
  expect(chosen()).toEqual([[0, 516], [0, 532]]);
  grip(c, "top").blur();
  grip(c, "top").focus();
  await fireEvent.keyDown(grip(c, "top"), { key: "ArrowDown" });
  expect(chosen().at(-1)).toEqual([0, 500]);
});

test("the arrows size the panel from its focused handle in 16px steps and move no item of the queue", async () => {
  served = { title: "Needs you", items: [item(1), item(2)] };
  drawnPanel();
  const c = await openAt({ free: "tl" });
  const value = (edge: string) => Number(grip(c, edge).getAttribute("aria-valuenow"));
  expect([value("left"), value("top")]).toEqual([460, 884]);
  for (const key of ["ArrowLeft", "ArrowLeft", "ArrowRight", "ArrowUp"]) await fireEvent.keyDown(grip(c, "left"), { key });
  expect(chosen()).toEqual([[476, 0], [492, 0], [476, 0]]);
  expect(floatState().current).toBe(1);
  await fireEvent.keyDown(grip(c, "top"), { key: "ArrowDown" });
  expect(chosen().at(-1)).toEqual([476, 484]);
  expect(value("top")).toBe(484);
  expect(floatState().current).toBe(1);
});

test("a double click gives back the default of the sides its handle sizes", async () => {
  const c = await openAt({ size: { w: 600, h: 500 } });
  await fireEvent.pointerDown(grip(c, "left"), { button: 0, pointerId: 1 });
  floatState().resize(-3, 0);
  await fireEvent.dblClick(grip(c, "left"));
  floatState().resize(-3, 0);
  floatState().resized();
  expect(chosen()).toEqual([[0, 500]]);
});

test.each([
  ["bottom", [600, 0], ["600px", ""]],
  ["bl", [0, 0], ["460px", ""]],
])("a double click on the %s handle of a sized panel gives back its default", async (edge, want, draws) => {
  const c = await openAt({ size: { w: 600, h: 500 } });
  await fireEvent.dblClick(grip(c, edge));
  await settle();
  expect(chosen()).toEqual([want]);
  expect(drawn(c)).toEqual(draws);
});

test("the edges are separators a person reads and reaches by keyboard, and the corner is the pointer's alone", async () => {
  const c = await openAt({ maxW: 1000 });
  const attrs = (edge: string) => ["role", "aria-orientation", "aria-label", "aria-valuemin", "aria-valuemax", "tabindex"].map((a) => grip(c, edge).getAttribute(a));
  expect(attrs("left")).toEqual(["separator", "vertical", "Resize the panel's width", "360", "984", "0"]);
  expect(attrs("bottom")).toEqual(["separator", "horizontal", "Resize the panel's height", "240", "884", "0"]);
  expect([grip(c, "bl").getAttribute("aria-hidden"), grip(c, "bl").hasAttribute("tabindex")]).toEqual(["true", false]);
});

test("every handle marks the pointer over it, as the host's pointer events reach a float that is not key", async () => {
  const c = await openAt();
  for (const edge of ["left", "bottom", "bl"]) {
    await fireEvent.pointerEnter(grip(c, edge));
    expect(grip(c, edge).hasAttribute("data-hover")).toBe(true);
    await fireEvent.pointerLeave(grip(c, edge));
    expect(grip(c, edge).hasAttribute("data-hover")).toBe(false);
  }
});

test("a panel closed under a held handle ends the drag and keeps the size it had", async () => {
  drawnPanel();
  const c = await openAt({ size: { w: 600, h: 0 } });
  await fireEvent.pointerDown(grip(c, "left"), { button: 0, pointerId: 1 });
  floatState().resize(-40, 0);
  await fireEvent.keyDown(window, { key: "Escape" });
  floatState().show("panel", { ...PLACE, size: { w: 600, h: 0 } });
  floatState().resize(-90, 0);
  floatState().resized();
  await settle();
  expect([drawn(c), chosen()]).toEqual([["600px", ""], []]);
});

const LOADING = "Loading the queue...";
const heading = (c: Element) => c.querySelector(".fl-head h2")!.textContent;
const body = (c: Element) => c.querySelector(".fl-body")!.textContent!.trim();

// heldQueue holds every answer of the queue until the test releases them.
const heldQueue = () => {
  let release: () => void = () => {};
  const held = new Promise<void>((r) => (release = r));
  new FakeDaemon({ "/api/queue": () => held.then(() => served), "/api/turns/live": () => new Reply(503, { error: "busy" }) });
  return release;
};

test.each([
  ["an empty queue", [] as J[], "Nothing waits on you"],
  ["a queue", [item(1)], "1 wait on you"],
])("until the first read answers the panel says the queue is loading, then draws %s and reports its size again", async (_name, items, title) => {
  served = { title: "Needs you", items };
  const release = heldQueue();
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    const h = this.textContent!.includes(LOADING) ? 100 : 240;
    return { width: 460, height: h, x: 0, y: 0, top: 0, left: 0, right: 460, bottom: h, toJSON: () => ({}) } as DOMRect;
  });
  const c = render(FloatPanel).container;
  floatState().show("panel");
  const reading = floatLoad();
  await settle();
  expect([heading(c), body(c)]).toEqual([LOADING, LOADING]);
  expect(sizes().at(-1)).toMatchObject({ h: 100, mode: "panel" });
  release();
  await reading;
  await settle();
  expect(heading(c)).toBe(title);
  expect(c.querySelector(".fl-clear") !== null).toBe(!items.length);
  expect(body(c)).not.toContain(LOADING);
  expect(sizes().at(-1)).toMatchObject({ h: 240, mode: "panel" });
});

test("a filter the host keeps counts nothing until the first read answers", async () => {
  heldQueue();
  const c = render(FloatPanel).container;
  floatState().show("panel", { filter: { q: "@work", kinds: [] } });
  await settle();
  expect([heading(c), body(c)]).toEqual([LOADING, LOADING]);
});

test("a first read that fails says so, in the title too, instead of loading or an empty queue", async () => {
  new FakeDaemon({ "/api/queue": () => new Reply(503, { error: "busy" }), "/api/turns/live": () => turns() });
  const c = render(FloatPanel).container;
  floatState().show("panel");
  await floatLoad();
  await settle();
  expect([heading(c), body(c)]).toEqual(["Could not read the queue.", "Could not read the queue."]);
  net.fetch = () => Promise.reject(new TypeError("refused"));
  await floatLoad();
  await settle();
  expect([heading(c), body(c)]).toEqual(["Offline", "The daemon is not answering."]);
});

test("a daemon lost after the queue was read titles the panel offline, never an empty queue", async () => {
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel", { filter: { q: "", kinds: [] } });
  net.fetch = () => Promise.reject(new TypeError("refused"));
  await floatLoad();
  await settle();
  expect(heading(c)).toBe("Offline");
});

test("a later read keeps the queue on screen until it answers", async () => {
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel");
  await settle();
  heldQueue();
  void floatLoad();
  await settle();
  expect(heading(c)).toBe("1 wait on you");
  expect(c.querySelectorAll(".fl-queue > li")).toHaveLength(1);
});

test("a stream that drops keeps no position in the queue beside the offline title", async () => {
  served = { title: "Needs you", items: [item(1), item(2)] };
  await floatLoad();
  const c = render(FloatPanel).container;
  floatState().show("panel");
  await settle();
  expect(c.querySelector(".fl-meta")!.textContent).toBe("1 of 2");
  state.conn = "reconnecting";
  await settle();
  expect([heading(c), c.querySelector(".fl-meta")]).toEqual(["Offline", null]);
});
