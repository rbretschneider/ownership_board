import {
  Archive,
  ArrowRightLeft,
  Bot,
  CircleAlert,
  CircleCheck,
  CircleDot,
  CirclePlus,
  CircleSlash,
  DraftingCompass,
  FileText,
  GitMerge,
  GitPullRequest,
  Hand,
  Link2,
  MessageCircleQuestion,
  MessageSquareReply,
  Pencil,
  Play,
  Scale,
  Settings2,
  StepForward,
  Undo2,
  Unlock,
  User,
} from "lucide-react";
import type { ActorKind, Lane, RelationKind, Stage, StageId, TimelineEntry, TimelineType } from "../../api/types";
import { dependenciesMetText, relationLabel } from "../../lib/relations";
import { stageLabel } from "../../lib/stages";
import { relativeTime } from "../../lib/relativeTime";
import { Markdown } from "../common/Markdown";
import { RunnerNameTag } from "../common/RunnerNameTag";

const EVENT_ICONS: Record<Exclude<TimelineType, "comment">, typeof Bot> = {
  created: CirclePlus,
  moved: ArrowRightLeft,
  spec: FileText,
  questions: MessageCircleQuestion,
  answers: MessageSquareReply,
  edited: Pencil,
  claimed: Hand,
  released: Unlock,
  work_link: GitPullRequest,
  decision: Scale,
  relation: Link2,
  stage: StepForward,
  approved: CircleCheck,
  changes_requested: Undo2,
  blocked: CircleAlert,
  unblocked: Play,
  design: DraftingCompass,
  dependencies_met: GitMerge,
  archived: Archive,
  ci: CircleSlash,
};

/** Event types whose body is shown under the line, as plain text. */
const DETAIL_TYPES: ReadonlySet<TimelineType> = new Set(["questions", "decision", "approved", "changes_requested", "blocked", "unblocked", "ci"]);

const ACTOR_ICONS: Record<ActorKind, typeof Bot> = { agent: Bot, human: User, system: Settings2 };

/** One timeline entry: a comment bubble or a compact event line. */
export function TimelineItem({ entry, lanes, stages }: { entry: TimelineEntry; lanes: Lane[]; stages: Stage[] }) {
  const ActorIcon = ACTOR_ICONS[entry.actor.kind];
  const when = <time dateTime={entry.at} title={new Date(entry.at).toLocaleString()}>{relativeTime(entry.at)}</time>;

  if (entry.type === "comment") {
    return (
      <li className={`comment comment--${entry.actor.kind}`}>
        <div className="comment__meta">
          <ActorIcon size={14} aria-hidden="true" />
          <span className="comment__author"><ActorName actor={entry.actor} /></span>
          {entry.actor.kind === "agent" && <span className="visually-hidden">(AI)</span>}
          {when}
        </div>
        <div className="comment__body"><Markdown source={entry.body} /></div>
      </li>
    );
  }

  const EventIcon = EVENT_ICONS[entry.type as keyof typeof EVENT_ICONS] ?? CircleDot;
  return (
    <li className={`event event--${entry.actor.kind}`}>
      <EventIcon size={14} aria-hidden="true" />
      <span className="event__text">
        <strong><ActorName actor={entry.actor} /></strong> {describe(entry, lanes, stages)} · {when}
        {DETAIL_TYPES.has(entry.type) && entry.body !== "" && <span className="event__detail">{entry.body}</span>}
      </span>
    </li>
  );
}

function describe(entry: TimelineEntry, lanes: Lane[], stages: Stage[]): string {
  const label = (id: unknown) => lanes.find((l) => l.id === id)?.label ?? String(id);
  const stage = (id: unknown) => stageLabel(stages, String(id) as StageId);
  const checkpoint = entry.data["checkpoint"] === "design" ? "the design" : "the spec";
  const revision = typeof entry.data["revision"] === "number" ? ` (revision ${entry.data["revision"]})` : "";
  const count = typeof entry.data["count"] === "number" ? entry.data["count"] : 0;
  const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;
  switch (entry.type) {
    case "created":
      return "created this";
    case "moved":
      return `moved this from ${label(entry.data["from"])} to ${label(entry.data["to"])}`;
    case "spec":
      return "updated the spec";
    case "questions":
      return `asked ${plural(count, "question")}`;
    case "answers":
      return `answered ${plural(count, "question")}`;
    case "edited":
      return `edited ${Array.isArray(entry.data["fields"]) ? entry.data["fields"].join(", ") : "this"}`;
    case "claimed":
      return typeof entry.data["action"] === "string" ? `claimed this to ${entry.data["action"]}` : "claimed this";
    case "released":
      return "released this";
    case "work_link":
      return `${isRemoval(entry) ? "removed" : "linked"} ${entry.data["kind"] === "commit" ? "a commit" : "a pull request"}`;
    case "decision":
      return isRemoval(entry) ? "removed a decision" : entry.data["supersedes_id"] !== undefined ? "replaced a decision" : "recorded a decision";
    case "relation":
      return describeRelation(entry);
    case "stage":
      return `moved this from ${stage(entry.data["from"])} to ${stage(entry.data["to"])}`;
    case "approved":
      return `approved ${checkpoint}${revision}`;
    case "changes_requested":
      return `requested changes to ${checkpoint}${revision}`;
    case "blocked":
      return "marked this blocked";
    case "unblocked":
      return "unblocked this";
    case "design":
      return "updated the design";
    case "dependencies_met":
      return dependenciesMetText(entry.data);
    case "archived":
      return "archived this";
    case "ci":
      return describeCIAction(entry);
    default:
      return String(entry.type).replace(/_/g, " ");
  }
}

/** A CI action taken through the board: data {action, run_id, job_id, workflow}. */
function describeCIAction(entry: TimelineEntry): string {
  if (entry.data["action"] === "requeue_build") {
    const os = typeof entry.data["os"] === "string" && entry.data["os"] !== "" ? `${entry.data["os"]} ` : "";
    const sha = typeof entry.data["head_sha"] === "string" ? ` of ${entry.data["head_sha"].slice(0, 7)}` : "";
    return `re-queued the ${os}build job${sha}`;
  }
  const workflow = typeof entry.data["workflow"] === "string" && entry.data["workflow"] !== "" ? ` (${entry.data["workflow"]})` : "";
  const run = `CI run ${String(entry.data["run_id"] ?? "?")}${workflow}`;
  switch (entry.data["action"]) {
    case "cancel_run":
      return `cancelled ${run}`;
    case "rerun_job":
      return `re-ran job ${String(entry.data["job_id"] ?? "?")} of ${run}`;
    default:
      return `re-ran ${run}`;
  }
}

/** Entries for removals carry `removed: true` or `action: "removed"`. */
function isRemoval(entry: TimelineEntry): boolean {
  return entry.data["removed"] === true || entry.data["action"] === "removed";
}

function describeRelation(entry: TimelineEntry): string {
  const other = typeof entry.data["ticket_id"] === "number" ? ` #${entry.data["ticket_id"]}` : " another ticket";
  if (entry.data["deleted"] === true) {
    return `noted that related ticket${other} was deleted`;
  }
  const kind = typeof entry.data["kind"] === "string" ? entry.data["kind"] : "";
  const direction = entry.data["direction"] === "incoming" ? "incoming" : "outgoing";
  const label = kind === "" ? "" : ` (${relationLabel({ kind: kind as RelationKind, direction }).toLowerCase()})`;
  return `${isRemoval(entry) ? "unlinked" : "linked"}${other}${label}`;
}

/** An actor's name; a runner reads "Michael (claude_1)" with its raw identity in the tooltip. */
function ActorName({ actor }: { actor: TimelineEntry["actor"] }) {
  return actor.kind === "agent" ? <RunnerNameTag identity={actor.name} /> : <>{actor.name}</>;
}
