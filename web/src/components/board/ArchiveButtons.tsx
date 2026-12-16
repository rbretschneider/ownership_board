import { Archive } from "lucide-react";
import { useRef, useState } from "react";
import { useApi } from "../../api/ApiContext";
import type { LaneId, TicketSummary } from "../../api/types";
import { useCurrentUser } from "../../hooks/useCurrentUser";
import { ConfirmDialog } from "../common/ConfirmDialog";
import { Spinner } from "../common/Spinner";
import { useToast } from "../toast/ToastContext";

/** Takes one deployed ticket off the board. Nothing for other lanes or signed-out viewers. */
export function ArchiveButton({ ticket, onArchived }: { ticket: TicketSummary; onArchived: () => void }) {
  const api = useApi();
  const toast = useToast();
  const user = useCurrentUser();
  const pending = useRef(false);
  const [isPending, setPending] = useState(false);
  if (user === null || ticket.lane !== "deployed") return null;
  const archive = async () => {
    if (pending.current) return;
    pending.current = true;
    setPending(true);
    try {
      await api.archiveTickets([ticket.id]);
      toast.success(`Archived #${ticket.id}`);
      onArchived();
    } catch (cause) {
      toast.error(`Couldn't archive #${ticket.id}: ${cause instanceof Error ? cause.message : String(cause)}`);
    } finally {
      pending.current = false;
      setPending(false);
    }
  };
  return (
    <button type="button" className="archive-button" aria-label={`Archive #${ticket.id}`} disabled={isPending} onClick={() => void archive()}>
      {isPending ? <Spinner label="Archiving" /> : <Archive size={14} aria-hidden="true" />}
      Archive
    </button>
  );
}

/** Takes every ticket shown in the Deployed lane off the board, after a confirmation. */
export function ArchiveAllButton({ lane, tickets, onArchived }: { lane: LaneId; tickets: TicketSummary[]; onArchived: () => void }) {
  const api = useApi();
  const toast = useToast();
  const user = useCurrentUser();
  // The tickets on screen when the dialog opened: what it counts is what it archives.
  const [confirming, setConfirming] = useState<number[] | null>(null);
  if (user === null || lane !== "deployed" || (tickets.length === 0 && confirming === null)) return null;
  const count = confirming?.length ?? 0;
  const noun = count === 1 ? "1 ticket" : `${count} tickets`;
  return (
    <>
      <button type="button" className="archive-button archive-button--all" onClick={() => setConfirming(tickets.map((t) => t.id))}>
        <Archive size={14} aria-hidden="true" />
        Archive all
      </button>
      {confirming !== null && (
        <ConfirmDialog
          title={`Archive ${noun}?`}
          message="This clears the Deployed column as it's filtered now, including tickets folded under “See more”. Nothing is deleted: each ticket's own link still opens it."
          confirmLabel="Archive"
          onConfirm={async () => {
            await api.archiveTickets(confirming);
            toast.success(`Archived ${noun}`);
            setConfirming(null);
            onArchived();
          }}
          onCancel={() => setConfirming(null)}
        />
      )}
    </>
  );
}
