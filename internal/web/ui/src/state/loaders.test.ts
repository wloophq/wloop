import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { J } from "../lib/util";
import { actionStates } from "../lib/actions";
import { lensOf, pipelineOf } from "../lib/lens";
import { taskLensItems } from "../lib/tasks";
import { resetStore } from "../testing/reset.svelte";
import { FakeDaemon } from "../testing/fakedaemon";
import { servedCatalog, task, viewsCatalog } from "../testing/fixtures";
import { applyCatalog } from "../lib/catalog";
import { fieldOf, viewQueryKey } from "../lib/lens";
import { FILTER_COUNT_DELAY_MS, loadFiltered, loadRoundGates, loadTasks, refreshSpecs, viewCounters } from "./loaders.svelte";
import { readHash } from "./route.svelte";
import { state, tasksState } from "./store.svelte";
import { load, resetSync } from "./sync.svelte";

let daemon: FakeDaemon;

beforeEach(() => {
  resetStore();
  resetSync();
  daemon = new FakeDaemon();
});

afterEach(() => {
  resetSync();
  vi.useRealTimers();
});

describe("the task lists", () => {
  test("the first load resolves a core view once its catalog is in", async () => {
    resetStore(undefined, "#view=focus");
    daemon.pages["/api/views"] = viewsCatalog();
    daemon.fallback = () => ({ epoch: "e", rev: 1, full: true, tasks: [], counters: { views: {} } });
    await loadTasks();
    expect(daemon.urls).toEqual(["/api/views", "/api/tasks?view=focus"]);
  });

  test("a views version change rereads the views catalog", async () => {
    const page = (rev: number, specs: string) => ({ epoch: "ep", rev, full: rev === 1, tasks: [], order: [], counters: { views: {} }, specs });
    const pages = [page(1, "v1"), page(2, "v2"), page(3, "v2")];
    const cats = [{ ...viewsCatalog(), version: "v1" }, { ...viewsCatalog(), version: "v2" }];
    daemon.fallback = (c) => (c.url === "/api/views" ? cats.shift() : pages.shift());
    const route = { ...readHash(), view: "inbox", area: "", ctx: [] };
    await loadTasks(route);
    await loadTasks(route);
    await loadTasks(route);
    expect(daemon.urls).toEqual(["/api/views", "/api/tasks?view=inbox", "/api/tasks?view=inbox&since=ep%3A1", "/api/views", "/api/tasks?view=inbox&since=ep%3A2"]);
    expect(tasksState.catalog.version).toBe("v2");
  });

  test("a tasks page since names the units until it is read", async () => {
    let fail = false;
    daemon.fallback = (c) => {
      if (c.url === "/api/views") return viewsCatalog();
      if (fail) throw new Error("down");
      return { epoch: "ep", rev: 1, full: !c.url.includes("since"), tasks: [], order: [], counters: { views: {} } };
    };
    const route = { ...readHash(), view: "inbox", area: "", ctx: [] };
    await loadTasks(route);
    fail = true;
    await loadTasks(route, ["github:a/b#1"]);
    fail = false;
    await loadTasks(route, ["slack:T1/C1/1"]);
    await loadTasks(route);
    const held = "/api/tasks?view=inbox&since=ep%3A1&units=github%3Aa%2Fb%231&units=slack%3AT1%2FC1%2F1";
    expect(daemon.urls).toEqual(["/api/views", "/api/tasks?view=inbox", "/api/tasks?view=inbox&since=ep%3A1&units=github%3Aa%2Fb%231", held, "/api/tasks?view=inbox&since=ep%3A1"]);
  });
});

describe("a tasks page since a position", () => {
  const route = () => ({ ...readHash(), view: "inbox", area: "", ctx: [] });
  const ids = () => tasksState.tasks.map((e: J) => e.id);
  const full = { epoch: "ep", rev: 1, full: true, tasks: [task("a", "inbox"), task("b", "inbox"), task("c", "inbox")], counters: { views: {} } };

  test("places the tasks in the daemon's order: one whose due moved, one new, and one gone", async () => {
    const delta = { epoch: "ep", rev: 2, full: false, tasks: [task("c", "inbox", { title: "Due sooner" }), task("d", "inbox")], order: ["c", "a", "d"], counters: { views: {} } };
    const pages = [full, delta];
    daemon.fallback = (c) => (c.url === "/api/views" ? viewsCatalog() : pages.shift());
    await loadTasks(route());
    await loadTasks(route());
    expect(daemon.urls).toEqual(["/api/views", "/api/tasks?view=inbox", "/api/tasks?view=inbox&since=ep%3A1"]);
    expect(ids()).toEqual(["c", "a", "d"]);
    expect(tasksState.tasks[0].title).toBe("Due sooner");
  });

  test("reads the list whole when the order names a task it holds nowhere", async () => {
    const delta = { epoch: "ep", rev: 2, full: false, tasks: [], order: ["b", "z"], counters: { views: {} } };
    const whole = { epoch: "ep", rev: 2, full: true, tasks: [task("b", "inbox"), task("z", "inbox")], counters: { views: {} } };
    const pages = [full, delta, whole];
    daemon.fallback = (c) => (c.url === "/api/views" ? viewsCatalog() : pages.shift());
    await loadTasks(route());
    await loadTasks(route());
    expect(daemon.urls).toEqual(["/api/views", "/api/tasks?view=inbox", "/api/tasks?view=inbox&since=ep%3A1", "/api/tasks?view=inbox"]);
    expect(ids()).toEqual(["b", "z"]);
  });
});

describe("the round gates", () => {
  test("the countdowns ask for the open plan gates only", async () => {
    daemon.pages["/api/gates?status=open&kind=plan"] = [
      { id: 1, kind: "plan", unit: "github:acme/api#1", deadline: "2026-10-30T12:00:00Z" },
      { id: 2, kind: "plan", unit: "github:acme/api#2", deadline: "0001-01-01T00:00:00Z" },
      { id: 3, kind: "plan", unit: "", deadline: "2026-10-30T12:00:00Z" },
    ];
    await loadRoundGates();
    expect(daemon.urls).toEqual(["/api/gates?status=open&kind=plan"]);
    expect([...state.roundGates.keys()]).toEqual(["github:acme/api#1"]);
  });
});

describe("the filtered counters", () => {
  const whole = { views: { focus: 1, inbox: 3, outbox: 0, "fits-now": 3, waiting: 0, projects: 0, someday: 0, logbook: 4 }, areas: { OSS: 2, Hiring: 1 }, contexts: { "@decide": 1, "@reply": 2 } };
  const narrowed = { views: { focus: 0, inbox: 1, outbox: 0, "fits-now": 2, waiting: 0, projects: 0, someday: 0, logbook: 1 }, areas: { OSS: 2 }, contexts: { "@reply": 2 } };

  test("the filter narrows the view counts, the latest read wins and an area's counts are its own", async () => {
    vi.useFakeTimers();
    let answer: unknown = null;
    daemon.fallback = () => answer;
    tasksState.catalog = viewsCatalog();
    tasksState.counters = whole;
    const route = { view: "fits-now", area: "", ctx: [] as string[], task: "", q: "invoice" };
    const settle = async (p: Promise<void>) => {
      await vi.advanceTimersByTimeAsync(FILTER_COUNT_DELAY_MS);
      await p;
    };
    expect(viewCounters(route)).toBeNull();
    answer = narrowed;
    await settle(loadFiltered(route));
    expect(viewCounters(route)).toEqual(narrowed);
    answer = whole;
    const slow = loadFiltered({ ...route, q: "invoic" });
    answer = narrowed;
    await loadFiltered(route);
    await settle(slow);
    expect(viewCounters(route)).toEqual(narrowed);
    expect(viewCounters({ ...route, q: "" })).toEqual(whole);
    await settle(loadFiltered({ ...route, area: "OSS", q: 'invoice "the client"' }));
    expect(daemon.urls[0]).toBe("/api/counters?q=invoice");
    expect(daemon.urls[daemon.urls.length - 1]).toBe("/api/counters?area=OSS&q=invoice+%22the+client%22");
    expect(tasksState.filtered.area).toBe("OSS");
    expect(viewCounters(route)).toBeNull();
  });

  test("the filter keeps the tasks the daemon counts", () => {
    applyCatalog(servedCatalog(), fieldOf);
    tasksState.catalog = viewsCatalog();
    tasksState.key = viewQueryKey("fits-now", "", []);
    tasksState.tasks = [
      task("n1", "next", { title: "Invoice the client", props: { area: "OSS", contexts: ["@reply"] } }),
      task("n2", "next", { title: "Review invoice terms", props: { area: "OSS", contexts: ["@reply"] } }),
      task("n3", "next", { title: "Call Bob", props: { contexts: ["@decide"] } }),
    ];
    const lens = lensOf({ ...readHash(), view: "fits-now", q: "invoice" });
    const res = pipelineOf(taskLensItems(), lens, null);
    expect([res.shown, res.total]).toEqual([2, 3]);
    expect(res.group).toBe("");
  });

  test("a failed read leaves the rail without counts", async () => {
    vi.useFakeTimers();
    let fail = false;
    daemon.fallback = () => {
      if (fail) throw new Error("HTTP 500");
      return { views: { "fits-now": 2 } };
    };
    tasksState.catalog = viewsCatalog();
    const read = async (q: string) => {
      const p = loadFiltered({ area: "", q });
      await vi.advanceTimersByTimeAsync(FILTER_COUNT_DELAY_MS);
      await p;
    };
    await read("invoice");
    expect(viewCounters({ area: "", q: "invoice" }).views["fits-now"]).toBe(2);
    fail = true;
    await read("invoices");
    expect(viewCounters({ area: "", q: "invoices" })).toBeNull();
  });
});

describe("the action specs", () => {
  test("are read again when the version changes", async () => {
    let served = { version: "v1", specs: [{ id: "run_now", label: "Run now" }] };
    daemon.fallback = (c) => {
      if (c.url !== "/api/actions") throw new Error(c.url);
      return served;
    };
    const versions: string[] = [];
    await refreshSpecs([{ specs_version: "v1" }, { specs_version: "v1" }]);
    versions.push(state.specs.version);
    await refreshSpecs([{ specs_version: "v1" }]);
    versions.push(state.specs.version);
    served = { version: "v2", specs: [{ id: "run_now", label: "Go now" }] };
    await refreshSpecs([{ specs_version: "v2" }]);
    versions.push(state.specs.version);
    await refreshSpecs([]);
    expect(daemon.urls).toHaveLength(2);
    expect(versions).toEqual(["v1", "v1", "v2"]);
    expect(state.specs.byId.run_now.label).toBe("Go now");
  });

  const boot = (listed: () => string, actionsFail: () => boolean, rows: () => unknown[]) => {
    daemon.fallback = (c) => {
      if (c.url === "/api/rows") return { rows: rows() };
      if (c.url === "/api/health") return {};
      if (c.url === "/api/actions") {
        if (actionsFail()) throw new Error("boom");
        return { version: listed(), specs: [{ id: "open", label: "Open", surfaces: ["row"] }] };
      }
      if (c.url === "/api/plugins") return [];
      if (c.url === "/api/catalog") return { views: [], facets: [], situations: [] };
      if (c.url === "/api/views") return { views: [] };
      if (c.url.startsWith("/api/plan")) return { items: [] };
      if (c.url.startsWith("/api/gates")) return [];
      if (c.url.startsWith("/api/counters")) return { views: {} };
      throw new Error(c.url);
    };
  };

  test("a load refreshes them and keeps them when the read fails", async () => {
    let listed = "v1";
    let fail = false;
    const row = (v: string) => ({ label: "a/b#1", unit: { provider: "github", key: "a/b#1" }, specs_version: v, actions: [{ id: "open", enabled: true }] });
    boot(() => listed, () => fail, () => [row(listed)]);
    const versions: string[] = [];
    await load();
    versions.push(state.specs.version);
    listed = "v2";
    fail = true;
    await load();
    versions.push(state.specs.version);
    expect(daemon.urls.filter((u) => u === "/api/actions")).toHaveLength(2);
    expect(versions).toEqual(["v1", "v1"]);
    expect(actionStates(state.rows[0], "row").map(([st, sp]) => st.label || sp.label)).toEqual(["Open"]);
    expect(state.error).toContain("Could not load the actions: boom");
  });

  test("load with an empty inventory still reads them, once", async () => {
    boot(() => "v1", () => false, () => []);
    await load();
    await load();
    expect(daemon.urls.filter((u) => u === "/api/actions")).toHaveLength(1);
    expect(state.specs.version).toBe("v1");
  });
});
