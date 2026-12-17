import { afterEach, expect, test } from "vitest";
import { reviewDraft } from "../../testing/gates";
import { draftSummary, duration, FLOAT_BRIDGE, floatDrag, floatPost, installFloat, oldest, progress } from "./float";
import { floatDeps, floatState, resetFloat } from "../../state/float.svelte";

const saved = { ...floatDeps };
afterEach(() => {
  Object.assign(floatDeps, saved);
  resetFloat();
});

test("a review draft reads as the verdict the daemon serves, the comments of the list its plugin names, and their tally", () => {
  const d = { ...reviewDraft(), verdict: "Request changes", verdict_tone: "err", comments_at: "/comments" };
  d.fields[1].fields[0].fields[3].value = "issue (blocking): return the error.";
  const s = draftSummary(d);
  expect([s.verdict, s.tone]).toEqual(["Request changes", "err"]);
  expect(s.comments.map((c) => [c.at, c.label || "", !!c.blocking])).toEqual([["api/handler.go:42", "issue", true], ["api/retry.go:50", "", false]]);
  expect(s.tally).toEqual([{ label: "issue", blocking: true, n: 1 }]);
});

test("a draft reads no verdict nor comments the daemon does not serve, whatever its payload's shape", () => {
  expect(draftSummary({ ...reviewDraft(), verdict: "", comments_at: "" })).toEqual({ verdict: "", tone: "", comments: [], tally: [] });
  expect(draftSummary({ text: "Thanks!" })).toEqual({ verdict: "", tone: "", comments: [], tally: [] });
});

test("durations read in the figure's compact words, and progress stops at the usual", () => {
  expect([duration(42_000), duration(5 * 60_000), duration(90 * 60_000), duration(2 * 3600_000)]).toEqual(["42s", "5m", "1h 30m", "2h"]);
  expect([progress(30, 60), progress(90, 60), progress(5, 0)]).toEqual([0.5, 1, 0]);
  expect(oldest([{ since: "2026-11-20T10:00:00Z" }, { since: "2026-11-19T10:00:00Z" }, {}])).toBe(Date.parse("2026-11-19T10:00:00Z"));
});

test("the tab's bridge takes its place, and the page posts JSON through the Wails handler, nowhere in a browser", () => {
  const sent: string[] = [];
  const win: Record<string, unknown> = { webkit: { messageHandlers: { external: { postMessage: (m: string) => sent.push(m) } } } };
  const bridge = installFloat(win, "tab");
  expect(win[FLOAT_BRIDGE]).toBe(bridge);
  bridge.place({ edge: "right" });
  expect(floatState().place).toEqual({ edge: "right" });
  bridge.place({ edge: "top" as "left" });
  expect(floatState().place).toEqual({ edge: "" });
  floatDeps.post({ type: "float:size", w: 112, h: 32 });
  floatDeps.peek({ gate: { id: 7 } });
  expect(sent).toEqual(['{"type":"float:size","w":112,"h":32}', '{"type":"float:peek","item":"gate:7"}']);
  expect(() => floatPost({ type: "float:hide", mode: "quiet" }, {})).not.toThrow();
});

test("the panel's bridge shows what the host says, and its page never asks for a peek", () => {
  const sent: string[] = [];
  const win: Record<string, unknown> = { webkit: { messageHandlers: { external: { postMessage: (m: string) => sent.push(m) } } } };
  const bridge = installFloat(win, "panel");
  expect(win[FLOAT_BRIDGE]).toBe(bridge);
  bridge.show("panel", { side: "below", maxW: 1512, maxH: 600, free: "br" });
  expect([floatState().mode, floatState().room]).toEqual(["panel", { side: "below", maxW: 1512, maxH: 600, free: "br" }]);
  floatState().press("left", ["left"], 300);
  bridge.resize(-20, 0);
  expect(floatState().size).toEqual({ w: 480, h: 0 });
  bridge.resized();
  expect(floatState().grip).toBe("");
  floatDeps.peek({ gate: { id: 7 } });
  bridge.leave();
  expect([floatState().mode, sent]).toEqual(["", ['{"type":"float:resize"}', '{"type":"float:panelsize","w":480,"h":0}', '{"type":"float:close"}']]);
});

test("a drag whose release never reaches the page drops on the host's next place, and a new drag never piles listeners", () => {
  const listening = new Set<unknown>();
  const win: Record<string, unknown> = {
    webkit: { messageHandlers: { external: { postMessage: () => {} } } },
    addEventListener: (_t: string, fn: unknown) => listening.add(fn),
    removeEventListener: (_t: string, fn: unknown) => listening.delete(fn),
  };
  const bridge = installFloat(win, "tab");
  let drops = 0;
  floatDrag(() => drops++, win);
  floatDrag(() => drops++, win);
  expect(listening.size).toBe(1);
  bridge.place({ edge: "left" });
  expect([listening.size, drops]).toEqual([0, 2]);
});

test("the host's word that the panel lost the keyboard closes it unless it is pinned", () => {
  const bridge = installFloat({}, "panel");
  bridge.show("panel");
  bridge.blur();
  expect(floatState().mode).toBe("");
  bridge.show("panel");
  floatState().setPinned(true);
  bridge.blur();
  expect([floatState().mode, floatState().pinned]).toEqual(["panel", true]);
});
