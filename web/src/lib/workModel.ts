/**
 * The model part of a ticket's work_model signal ("<model> · <signal> · ...").
 * A worker that moved a repeatedly rejected story onto a stronger model tags
 * it as "<model> [escalated:<rejections>]".
 */
export interface WorkModel {
  name: string;
  /** Rejected code passes that triggered the stronger model; absent when not escalated. */
  escalatedAfter?: number;
}

export function parseWorkModel(workModel: string | undefined): WorkModel | undefined {
  const head = workModel?.split(" · ")[0]?.trim();
  if (!head) return undefined;
  const tagged = head.match(/^(.+?)\s*\[escalated:(\d+)\]$/);
  if (tagged && tagged[1] && tagged[2]) return { name: tagged[1], escalatedAfter: Number(tagged[2]) };
  return { name: head };
}

/** "local" is an open-weights model the board's own hardware runs (Qwen, Llama, ...). */
export type ModelFamily = "claude" | "codex" | "local";

const LOCAL_MODEL = /\b(qwen|llama|codellama|mistral|mixtral|devstral|deepseek|gemma|phi|starcoder|granite|ollama|vllm|local)/i;

/** Which model family a reported model name belongs to, or undefined when unknown. */
export function modelFamily(name: string | undefined): ModelFamily | undefined {
  if (!name) return undefined;
  if (/\b(claude|opus|sonnet|haiku|fable)\b/i.test(name)) return "claude";
  if (/\b(codex|gpt)\b|^gpt-|^o\d/i.test(name)) return "codex";
  if (LOCAL_MODEL.test(name)) return "local";
  return undefined;
}

/** The family as people read it: "Claude", "Codex" or "Local". */
export function familyLabel(family: ModelFamily | undefined): string {
  return family === "claude" ? "Claude" : family === "codex" ? "Codex" : family === "local" ? "Local" : "";
}

/** "Windows x64" reads as "Win x64" inside a compact status pill. */
export function shortTarget(target: string): string {
  return target.replace(/^Windows\b/, "Win");
}
