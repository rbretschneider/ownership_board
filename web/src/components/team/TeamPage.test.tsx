import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiContext } from "../../api/ApiContext";
import type { BoardApi } from "../../api/boardApi";
import type { BoardEvent } from "../../api/types";
import { teamFixture, ticketDetailFixture, TEAM_NOW } from "./teamFixture";
import { TeamPage } from "./TeamPage";

(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const stream = vi.hoisted(() => ({ onEvent: null as null | ((event: BoardEvent) => void) }));
vi.mock("../../hooks/useEventStream", () => ({
  useEventStream: (onEvent: (event: BoardEvent) => void) => {
    stream.onEvent = onEvent;
    return true;
  },
}));

let host: HTMLDivElement;
let root: Root;
let api: { team: ReturnType<typeof vi.fn>; ticket: ReturnType<typeof vi.fn>; managerFlags: ReturnType<typeof vi.fn> };

beforeEach(async () => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(TEAM_NOW);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  api = {
    team: vi.fn().mockResolvedValue(teamFixture()), ticket: vi.fn().mockResolvedValue(ticketDetailFixture()),
    managerFlags: vi.fn().mockResolvedValue({ flags: [
      { ticket_id: 49, repo_id: 31, title: "Parameters", stage: "build", kind: "cycling", fingerprint: "cycling:49:x", detail: "same failure twice", handler: "worker" },
      { ticket_id: 50, repo_id: 31, title: "Snap", stage: "build", kind: "stalled", fingerprint: "stalled:50:x", detail: "no movement for 3h", handler: "manager" },
    ] }),
  };
  await act(async () => root.render(<ApiContext.Provider value={api as unknown as BoardApi}><TeamPage /></ApiContext.Provider>));
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.useRealTimers();
});

const runner = (name: string) => host.querySelector<HTMLButtonElement>(`[data-runner="${name}"]`)!;
const panel = () => host.querySelector<HTMLElement>('[role="dialog"]');
const press = async (key: string) => act(async () => { window.dispatchEvent(new KeyboardEvent("keydown", { key })); });

it("draws the org chart: manager, runners with their tickets, and build hosts", () => {
  expect(host.querySelector('a[aria-current="page"]')?.textContent).toBe("Team");
  expect(host.textContent).toContain("Board manager");
  expect(host.textContent).toContain("$1.94");
  expect(runner("@worker/7/codex_1").textContent).toContain("codex_1");
  expect(runner("@worker/7/codex_1").textContent).toContain("Working");
  expect(runner("@worker/7/claude_2").textContent).toContain("Idle");
  expect(host.querySelector('[data-ticket="12"]')?.textContent).toContain("Testing on builder-1 slot 1");
  expect(host.textContent).toContain("2 of 2 building");
  // #13 waits for a slot: it shows once, as its own card, not again in the host's queue line.
  expect(host.querySelector('[aria-label="Waiting for a build slot"] [data-ticket="13"]')).not.toBeNull();
  expect(host.textContent).not.toContain("Queue: #13");
});

it("nests each ticket under the runner working it, and a ticket no runner holds in its host slot", () => {
  expect(host.textContent).not.toContain("Tickets in flight");
  const branch = runner("@worker/7/codex_1").closest(".team-branch")!;
  const child = branch.querySelector('[data-ticket="12"]')!;
  expect(child.textContent).toContain("Testing on builder-1 slot 1");
  // The Board card's own signals: the stage stepper with attempt counts, and the token badge.
  expect(child.querySelector(".stepper")).not.toBeNull();
  expect(child.querySelector(".stepper__count")?.textContent).toBe("3");
  expect(child.querySelector(".badge--usage")?.textContent).toContain("1.9M tok");
  expect(runner("@worker/7/claude_2").closest(".team-branch")!.querySelector("[data-ticket]")).toBeNull();
  const slot = host.querySelector('[data-host="builder-1"] [data-ticket="17"]');
  // One card per ticket: #17 (no runner) is drawn inside its own slot, under the slot's head.
  expect(slot?.closest('.team-slot[data-slot="2"]')).not.toBeNull();
  // Each ticket appears once: #12 under its runner, not again in its slot; #13 has no
  // runner and no slot yet, so it waits in the build queue list under the hosts.
  expect(host.querySelectorAll('[data-ticket="12"]')).toHaveLength(1);
  expect(host.querySelectorAll('[data-ticket="13"]')).toHaveLength(1);
  expect(host.querySelector('[data-ticket="13"]')?.closest(".team-queued")).not.toBeNull();
});

it("draws each runner as its family's worker sprite, swinging only while it works", () => {
  const codex = runner("@worker/7/codex_1").querySelector(".team-runner__figure")!;
  expect(codex.getAttribute("data-figure")).toBe("codex");
  expect(codex.classList.contains("team-runner__figure--working")).toBe(true);
  const claude = runner("@worker/7/claude_2").querySelector(".team-runner__figure")!;
  expect(claude.getAttribute("data-figure")).toBe("claude");
  expect(claude.classList.contains("team-runner__figure--idle")).toBe(true);
  expect(runner("@worker/7/codex_1").querySelector(".team-dot")).toBeNull();
});

it("shows one card per build host with its slots in a row, a status dot each and no progress bar", () => {
  const card = host.querySelector('[data-host="builder-1"]')!;
  expect(card.querySelector(".team-host__name .team-dot--busy")).not.toBeNull();
  const slots = [...card.querySelectorAll(".team-slot")];
  expect(slots).toHaveLength(2);
  expect(card.querySelector<HTMLElement>(".team-slots")?.style.gridTemplateColumns).toBe("repeat(2, minmax(0, 1fr))");
  // A building slot shows the engine spinner instead of a dot.
  expect(slots[0]!.querySelector(".team-slot__matrix .engine-spinner")?.getAttribute("width")).toBe("22");
  expect(slots[0]!.querySelector(".team-dot")).toBeNull();
  expect(slots[0]!.querySelector(".team-slot__job")?.textContent).toBe("#12 · testing · 1h 36m");
  // Slot 1 builds codex_1's ticket, so it names the runner; #17 has no runner.
  expect(slots[0]!.querySelector(".team-slot__owner")?.textContent).toBe("codex_1");
  expect(slots[1]!.querySelector(".team-slot__owner")).toBeNull();
  expect(card.querySelector(".team-slot__bar")).toBeNull();
  // CI runners use the same scale: busy, idle, offline.
  const dots = [...host.querySelectorAll(".team-ci__item .team-dot")].map((d) => d.className);
  expect(dots).toEqual(["team-dot team-dot--busy", "team-dot team-dot--idle", "team-dot team-dot--problem"]);
});

it("pairs a runner's ticket with the slot building it on hover, focus or tap", async () => {
  const card = () => host.querySelector<HTMLElement>('.team-runners [data-ticket="12"]')!;
  const slot = () => host.querySelector<HTMLElement>('[data-slot-ticket="12"]')!;
  expect(slot().getAttribute("aria-pressed")).toBe("false");
  expect(host.querySelector('[data-testid="pair-line"]')).toBeNull();

  await act(async () => { slot().focus(); });
  expect(card().classList.contains("team-card--linked")).toBe(true);
  expect(slot().classList.contains("team-card--linked")).toBe(true);
  expect(host.querySelector('[data-testid="pair-line"]')).not.toBeNull();
  await act(async () => { slot().blur(); });
  expect(host.querySelector('[data-testid="pair-line"]')).toBeNull();

  // A tap on the card pins the pairing until the next tap.
  await act(async () => { card().querySelector<HTMLElement>(".team-ticket__title")!.click(); });
  expect(slot().getAttribute("aria-pressed")).toBe("true");
  expect(host.querySelector('[data-testid="pair-line"]')).not.toBeNull();
  await act(async () => { slot().click(); });
  expect(slot().getAttribute("aria-pressed")).toBe("false");
  expect(host.querySelector('[data-testid="pair-line"]')).toBeNull();
});

it("shows the manager's headline, not its raw summary, and no feed bar or profile chips", () => {
  const card = host.querySelector('[aria-label="Board manager: open history"]')!;
  expect(card.textContent).toContain("Directed #12 to fix its brand-scan test.");
  expect(card.textContent).not.toContain("MANAGER SUMMARY");
  expect(card.textContent).not.toContain("cycling");
  expect(host.querySelector(".team-feed")).toBeNull();
  expect(host.textContent).not.toContain("profile not reported");
  // A hint is not a link, so it must not wear the link style.
  expect(card.querySelector(".team-hint")?.textContent).toBe("Tap for history log");
});

it("draws the manager's lines only while it works, to each ticket, its runner and the host", async () => {
  expect(host.querySelector('[data-testid="manager-lines"]')).toBeNull();
  const working = teamFixture();
  working.manager.activity = { state: "working", kind: "flag", ticket_ids: [12], host: "builder-1", started_at: null };
  api.team.mockResolvedValue(working);
  await act(async () => {
    stream.onEvent?.({ type: "ticket_moved", ticket_id: 12 } as unknown as BoardEvent);
    await new Promise((resolve) => setTimeout(resolve, 400));
  });
  const targets = [...host.querySelectorAll('[data-testid="manager-lines"] [data-target]')].map((g) => g.getAttribute("data-target"));
  expect(targets).toEqual(["ticket:12", "runner:@worker/7/codex_1", "host:builder-1"]);
  const manager = host.querySelector('[aria-label="Board manager: open history"]')!;
  expect(manager.textContent).toContain("Working on #12, builder-1");
  // A working manager leads its activity with a 28 px engine spinner.
  expect(manager.querySelector(".team-manager__now .engine-spinner")?.getAttribute("width")).toBe("28");

  api.team.mockResolvedValue(teamFixture());
  await act(async () => {
    stream.onEvent?.({ type: "ticket_moved", ticket_id: 12 } as unknown as BoardEvent);
    await new Promise((resolve) => setTimeout(resolve, 400));
  });
  expect(host.querySelector('[data-testid="manager-lines"]')).toBeNull();
  expect(host.querySelector('[aria-label="Board manager: open history"] .engine-spinner')).toBeNull();
});

it("lists CI runners compactly last: a dot and name, details in the tooltip", async () => {
  const row = (name: string) => host.querySelector(`[data-ci-runner="${name}"]`);
  expect(row("linux-1")?.textContent).toBe("linux-1");
  expect(row("linux-1")?.getAttribute("title")).toBe("linux-1 · busy · linux, X64 · acme/app");
  expect(row("linux-2")?.getAttribute("title")).toContain("idle");
  expect(row("win-old")?.getAttribute("title")).toContain("offline · windows");
  // Order: manager, runners, build hosts, then CI runners.
  const order = [...host.querySelectorAll('[aria-label="Manager"], [aria-label="Build hosts"], [aria-label="Runners"], [aria-label="CI runners"]')]
    .map((el) => el.getAttribute("aria-label"));
  expect(order).toEqual(["Manager", "Runners", "Build hosts", "CI runners"]);
  expect(host.querySelector('[aria-label="CI runners"]')?.textContent).not.toContain("sampled");

  const stale = teamFixture();
  stale.ci_runners = { ...stale.ci_runners!, observed_at: new Date(TEAM_NOW - 40 * 60_000).toISOString() };
  api.team.mockResolvedValue(stale);
  await act(async () => {
    stream.onEvent?.({ type: "ticket_moved", ticket_id: 12 } as unknown as BoardEvent);
    await new Promise((resolve) => setTimeout(resolve, 400));
  });
  expect(host.querySelector('[aria-label="CI runners"]')?.textContent).toContain("sampled 40m ago");
});

it("hides the CI runners card when the server has no sample", async () => {
  const none = teamFixture();
  none.ci_runners = { observed_at: null, runners: [] };
  api.team.mockResolvedValue(none);
  await act(async () => {
    stream.onEvent?.({ type: "ticket_moved", ticket_id: 12 } as unknown as BoardEvent);
    await new Promise((resolve) => setTimeout(resolve, 400));
  });
  expect(host.querySelector('[aria-label="CI runners"]')).toBeNull();
  expect(host.textContent).toContain("builder-1");
});

it("nests every ticket a runner holds or waits on under it", async () => {
  const two = teamFixture();
  // #13 waits on a host queue after codex_1 released it: it is codex_1's too.
  two.tickets = two.tickets.map((t) => (t.id === 13 ? { ...t, holder: "@worker/7/codex_1" } : t));
  api.team.mockResolvedValue(two);
  await act(async () => {
    stream.onEvent?.({ type: "ticket_moved", ticket_id: 13 } as unknown as BoardEvent);
    await new Promise((resolve) => setTimeout(resolve, 400));
  });
  const branch = runner("@worker/7/codex_1").closest(".team-branch")!;
  expect([...branch.querySelectorAll("[data-ticket]")].map((el) => el.getAttribute("data-ticket"))).toEqual(["12", "13"]);
  expect(branch.querySelector('[data-ticket="13"]')?.textContent).toContain("1st in builder-1 queue");
});

it("highlights a hovered or focused runner's branch without drawing a line", async () => {
  await act(async () => { runner("@worker/7/codex_1").dispatchEvent(new MouseEvent("mouseover", { bubbles: true })); });
  expect(runner("@worker/7/codex_1").className).toContain("team-card--active");
  expect(host.querySelector('[data-ticket="12"]')?.className).toContain("team-card--linked");
  expect(host.querySelector(".team-wire")).toBeNull();
  await act(async () => { runner("@worker/7/codex_1").dispatchEvent(new MouseEvent("mouseout", { bubbles: true })); });
  expect(host.querySelector('[data-ticket="12"]')?.className).not.toContain("team-card--linked");
  await act(async () => { runner("@worker/7/claude_2").focus(); });
  expect(runner("@worker/7/claude_2").className).toContain("team-card--active");
});

it("opens a runner's details with its ticket's activity, and closes with ×, Escape or a tap outside", async () => {
  await act(async () => runner("@worker/7/codex_1").click());
  expect(api.ticket).toHaveBeenCalledWith(12);
  expect(panel()?.getAttribute("aria-label")).toBe("codex_1");
  expect(panel()?.textContent).toContain("Recent activity");
  expect(panel()?.textContent).toContain("#12 Windows x64 build queued (gpt-test)");
  expect(panel()?.closest(".team-modal")).not.toBeNull();
  expect(document.activeElement?.getAttribute("aria-label")).toBe("Close details");

  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="Close details"]')!.click());
  expect(panel()).toBeNull();

  await act(async () => runner("@worker/7/codex_1").click());
  await press("Escape");
  expect(panel()).toBeNull();

  await act(async () => runner("@worker/7/claude_2").click());
  expect(panel()?.textContent).toContain("No ticket held");
  await act(async () => host.querySelector<HTMLElement>('[data-testid="team-backdrop"]')!.click());
  expect(panel()).toBeNull();
});

it("shows the manager's history as headlines, the newest expanded as markdown and older ones behind a toggle", async () => {
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="Board manager: open history"]')!.click());
  const items = [...panel()!.querySelectorAll(".team-history__item")];
  expect(items).toHaveLength(2);
  const [newest, older] = items;
  expect(newest!.querySelector(".team-history__headline")?.textContent).toBe("Directed #12 to fix its brand-scan test.");
  expect(newest!.querySelector(".team-chip")?.textContent).toBe("$0.10 · sonnet");
  // happy-dom's sanitizer drops the first element's tag, so check the text and a later heading.
  expect(newest!.querySelector(".markdown")?.textContent).toContain("#12 Release pipeline");
  expect([...newest!.querySelectorAll(".markdown h3")].map((h) => h.textContent)).toContain("Owner");
  expect(newest!.querySelector(".markdown strong")?.textContent).toBe("Found:");
  expect(newest!.textContent).not.toContain("MANAGER SUMMARY");
  expect(newest!.textContent).not.toContain("HEADLINE:");

  expect(older!.querySelector(".team-history__headline")?.textContent).toBe("Held #13 for a scope split.");
  expect(older!.querySelector(".team-history__body")).toBeNull();
  const toggle = older!.querySelector<HTMLButtonElement>(".team-history__toggle")!;
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  await act(async () => toggle.click());
  // A legacy summary is plain text, its " | " parts on their own lines.
  expect(older!.querySelector(".team-history__plain")?.textContent).toBe("why: too large\naction: parked\nexpect: a follow-up ticket");
  await press("Escape");
  expect(panel()).toBeNull();
});

it("lists the manager's incidents apart from the flags the tickets' workers handle", async () => {
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="Board manager: open history"]')!.click());
  const text = panel()!.textContent ?? "";
  expect(api.managerFlags).toHaveBeenCalled();
  expect(text).toContain("Incidents the manager wakes for");
  expect(text).toContain("#50 Stalled: no movement for 3h");
  expect(text.indexOf("#50 Stalled")).toBeLessThan(text.indexOf("Handled by the ticket's worker"));
  expect(text.indexOf("#49 Cycling")).toBeGreaterThan(text.indexOf("Handled by the ticket's worker"));
  expect(panel()!.querySelector('a[href="#/t/50"]')).not.toBeNull();
});

it("keeps focus inside the modal", async () => {
  await act(async () => host.querySelector<HTMLButtonElement>('[aria-label="Board manager: open history"]')!.click());
  const dialog = panel()!;
  const focusable = [...dialog.querySelectorAll<HTMLElement>("button")];
  const last = focusable[focusable.length - 1]!;
  last.focus();
  await act(async () => { dialog.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true })); });
  expect(document.activeElement?.getAttribute("aria-label")).toBe("Close details");
  await act(async () => { dialog.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", shiftKey: true, bubbles: true })); });
  expect(document.activeElement).toBe(last);
});

it("refreshes from the board's event stream", async () => {
  const next = teamFixture();
  next.runners = next.runners.slice(1);
  api.team.mockResolvedValue(next);
  await act(async () => {
    stream.onEvent?.({ type: "ticket_moved", ticket_id: 12 } as unknown as BoardEvent);
    // The refetch is debounced, like the board's.
    await new Promise((resolve) => setTimeout(resolve, 400));
  });
  expect(api.team).toHaveBeenCalledTimes(2);
  expect(runner("@worker/7/codex_1")).toBeNull();
});

const refreshWith = async (next: ReturnType<typeof teamFixture>) => {
  api.team.mockResolvedValue(next);
  await act(async () => {
    stream.onEvent?.({ type: "ticket_moved", ticket_id: 12 } as unknown as BoardEvent);
    await new Promise((resolve) => setTimeout(resolve, 400));
  });
};

it("lists standby runners in one compact row, not as cards, and a free runner shows only its pool", async () => {
  const next = teamFixture();
  next.runners.push({ name: "@worker/7/codex_4", state: "standby", model: "", doing: "", ticket_id: null, last_seen: null, profile_version: "" });
  // claude_2 holds nothing; its last reported model came from another family's escalation.
  next.runners[1]!.model = "gpt-6-astra";
  await refreshWith(next);
  const row = host.querySelector('[aria-label="Runners on standby"]');
  expect(row?.querySelector('[data-runner="@worker/7/codex_4"]')?.textContent).toBe("codex_4");
  expect(host.querySelector('.team-runner[data-runner="@worker/7/codex_4"]')).toBeNull();
  const idle = runner("@worker/7/claude_2");
  expect(idle.textContent).toContain("Claude runner");
  expect(idle.textContent).not.toContain("escalated");
  expect(idle.textContent).not.toContain("gpt-6-astra");
});

it("says there is no daily cap on the manager card when the budget is off", async () => {
  const next = teamFixture();
  next.manager.budget_off = true;
  await refreshWith(next);
  const card = host.querySelector('[aria-label="Manager"]')!;
  expect(card.textContent).toContain("no daily cap");
  expect(card.textContent).not.toContain("of $10");
});
