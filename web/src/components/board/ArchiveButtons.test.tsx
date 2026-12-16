import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiContext } from "../../api/ApiContext";
import { createBoardApi } from "../../api/boardApi";
import type { TicketSummary, User } from "../../api/types";
import { CurrentUserContext } from "../../hooks/useCurrentUser";
import { ToastContext } from "../toast/ToastContext";
import { ArchiveAllButton, ArchiveButton } from "./ArchiveButtons";

const user = { id: 1 } as unknown as User;
const ticket = (id: number, lane = "deployed") => ({ id, lane }) as unknown as TicketSummary;

let host: HTMLDivElement;
let root: Root;
const request = vi.fn();
const toast = { error: vi.fn(), success: vi.fn(), info: vi.fn() };
const onArchived = vi.fn();

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.clearAllMocks();
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

function render(node: React.ReactNode, who: User | null = user) {
  act(() => root.render(
    <CurrentUserContext.Provider value={who}>
      <ApiContext.Provider value={createBoardApi({ request })}>
        <ToastContext.Provider value={toast}>{node}</ToastContext.Provider>
      </ApiContext.Provider>
    </CurrentUserContext.Provider>,
  ));
}
const button = (text: string) => [...document.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);

it("archives one ticket and refreshes the board", async () => {
  request.mockResolvedValue(undefined);
  render(<ArchiveButton ticket={ticket(7)} onArchived={onArchived} />);
  await act(async () => button("Archive")!.click());
  expect(request).toHaveBeenCalledWith("POST", "/tickets/archive", { ticket_ids: [7] });
  expect(toast.success).toHaveBeenCalledWith("Archived #7");
  expect(onArchived).toHaveBeenCalledOnce();
});

it("says why archiving failed and lets the person try again", async () => {
  request.mockRejectedValue(new Error("ticket 7 is not deployed"));
  render(<ArchiveButton ticket={ticket(7)} onArchived={onArchived} />);
  await act(async () => button("Archive")!.click());
  expect(toast.error).toHaveBeenCalledWith("Couldn't archive #7: ticket 7 is not deployed");
  expect(onArchived).not.toHaveBeenCalled();
  expect(button("Archive")!.disabled).toBe(false);
});

it("archives everything shown only after the confirmation", async () => {
  request.mockResolvedValue(undefined);
  render(<ArchiveAllButton lane="deployed" tickets={[ticket(7), ticket(8)]} onArchived={onArchived} />);
  act(() => button("Archive all")!.click());
  expect(request).not.toHaveBeenCalled();
  expect(document.body.textContent).toContain("Archive 2 tickets?");
  await act(async () => button("Archive")!.click());
  expect(request).toHaveBeenCalledWith("POST", "/tickets/archive", { ticket_ids: [7, 8] });
  expect(onArchived).toHaveBeenCalledOnce();
});

it("shows nothing outside Deployed, for an empty lane, or when signed out", () => {
  render(<><ArchiveButton ticket={ticket(7, "merged")} onArchived={onArchived} />
    <ArchiveAllButton lane="merged" tickets={[ticket(7, "merged")]} onArchived={onArchived} />
    <ArchiveAllButton lane="deployed" tickets={[]} onArchived={onArchived} /></>);
  expect(document.querySelectorAll("button")).toHaveLength(0);
  render(<ArchiveButton ticket={ticket(7)} onArchived={onArchived} />, null);
  expect(document.querySelectorAll("button")).toHaveLength(0);
});
