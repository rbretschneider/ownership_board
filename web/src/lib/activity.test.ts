import { describe, expect, it } from "vitest";
import type { TicketSummary } from "../api/types";
import { cardActivity, cardTone, holdTitle } from "./activity";
const ticket = { stage: "build", lane: "in_progress", blocked_reason: "", waiting_on: [], needs_owner: false, open_questions: 0, lease: {holder: "codex_1", expires_at: "2099-01-01"}, work_model: "gpt-6.1-sol" } as unknown as TicketSummary;
describe("card activity", () => {
  it("separates queued and active target builds from agent work", () => {
    const offload = (phase: string) => ({...ticket, work_model: `gpt-6.1-sol · build-server:${phase}:Windows x64 · awaiting Windows`});
    expect(cardActivity(offload("queued"))).toMatchObject({label: "Queued · Windows x64", working: false, activeBuild: false});
    expect(cardTone(offload("queued"))).toBe(" card--idle");
    expect(cardActivity(offload("building"))).toMatchObject({label: "Building · Windows x64", working: false, activeBuild: true});
    expect(cardTone(offload("building"))).toBe(" card--build-server");
    expect(cardActivity(offload("testing")).label).toBe("Testing · Windows x64");
    expect(cardActivity({...offload("building"), lease: null}).activeBuild).toBe(false);
    expect(cardActivity({...offload("paused"), lease: null}).label).toBe("Paused · Windows x64");
    expect(cardActivity({...offload("paused"), lease: {holder: "old", expires_at: "2000-01-01"}}).activeBuild).toBe(false);
    expect(cardTone({...offload("building"), blocked_reason: "Missing access"})).toBe(" card--blocked");
  });
  it("shows actual work and explicit fresh review activity", () => {
    expect(cardActivity({...ticket, work_model:"gpt-6.1-sol preparing workspace"})).toMatchObject({label:"Preparing",working:true});
    expect(cardActivity(ticket)).toMatchObject({label: "Building", working: true});
    expect(cardActivity({...ticket, stage: "refine"}).label).toBe("Refining");
    expect(cardActivity({...ticket, work_model: "gpt-6.1-sol � adversarial review"}).label).toBe("Reviewing");
    expect(cardActivity({...ticket, work_model: "gpt-6.1-sol � awaiting review"})).toMatchObject({label: "Awaiting review", working: false});
  });
  it("gives blockers priority over an active claim", () => {
    expect(cardTone({...ticket, blocked_reason: "Access needed"})).toBe(" card--blocked");
    expect(cardTone({...ticket, waiting_on: [12]})).toBe(" card--blocked");
    expect(cardTone(ticket)).toBe(" card--working");
  });
  it("never animates queued work or an inactive reviewer model", () => {
    expect(cardActivity({...ticket, lease: null, work_model: "gpt-6.1-sol � adversarial review"})).toMatchObject({label: "Waiting for a worker", working: false});
    expect(cardActivity({...ticket, stage: "pr", lease: null})).toMatchObject({label: "Awaiting review", working: false});
    expect(cardTone({...ticket, stage: "ready", lane: "todo", lease: null})).toBe("");
    expect(cardTone({...ticket, lease: null})).toBe(" card--idle");
    expect(cardTone({...ticket, stage: "done"})).toBe("");
  });
});

// 2026-12-09, Ryan on a bare "Queued" pill: "what the fuck are those tasks doing??"
it("says which tickets a held build waits for, and why", () => {
 const held = {...ticket, lease: null, hold: "its build shares files with a build under way", held_by: [318, 423]};
 expect(cardActivity(held)).toMatchObject({label: "Shares files with #318, #423", held: true, working: false, blocked: false});
 expect(holdTitle(held)).toBe("Agents cannot start this yet: its build shares files with a build under way. It starts once #318, #423 merge, so the changes never conflict.");
 expect(holdTitle({...held, held_by: [318]})).toContain("once #318 merges");
 expect(cardActivity({...held, held_by: [], hold: "its repo has every autonomous slot in use"}).label).toBe("Held");
 // A live claim wins: the hold only explains an idle card.
 expect(cardActivity({...held, lease: ticket.lease}).label).toBe("Building");
});

it("labels completed work Merged", () => {
 expect(cardActivity({...ticket, stage: "done"}).label).toBe("Merged");
});

it("keeps deployed work completed even if old worker metadata remains", () => {
 expect(cardActivity({...ticket, lane: "deployed", stage: "deployed"})).toEqual({label: "Deployed", working: false, blocked: false});
 expect(cardTone({...ticket, lane: "deployed", stage: "deployed"})).toBe("");
});

it("renders leased deployment with the generic activity indicator", () => {
 expect(cardActivity({...ticket, stage: "deploying", lane: "merged"})).toMatchObject({label: "Deploying", working: true});
 expect(cardActivity({...ticket, stage: "deploying", lane: "merged", lease: null})).toMatchObject({label: "Deploying", working: false});
});

it("keeps deployment independent of stale worker signals and live lease status", () => {
 const deployment = {...ticket, stage: "deploying" as const, lane: "merged" as const};
 for (const work_model of ["model · preparing workspace", "model · awaiting review", "model · adversarial review"]) {
  expect(cardActivity({...deployment, work_model})).toEqual({label: "Deploying", working: true, blocked: false});
 }
 expect(cardActivity({...deployment, lease: {holder: "runner", expires_at: "2000-01-01"}})).toEqual({label: "Deploying", working: false, blocked: false});
 expect(cardActivity({...deployment, blocked_reason: "Deployment failed"}).label).toBe("Blocked");
 expect(cardActivity({...deployment, waiting_on: [2]}).label).toBe("Waiting");
});
