// Centralised status → color/label semantics, reused across the whole app.
// Spec §8.3: Intent/Coverage/Task/Severity each have a consistent color set.

export type Tone = "neutral" | "blue" | "green" | "amber" | "red" | "rose" | "violet" | "slate";

export const toneClasses: Record<Tone, string> = {
  neutral: "bg-muted text-muted-foreground border-transparent",
  blue: "bg-blue-500/15 text-blue-600 dark:text-blue-400 border-blue-500/20",
  green: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border-emerald-500/20",
  amber: "bg-amber-500/15 text-amber-600 dark:text-amber-400 border-amber-500/20",
  red: "bg-red-500/15 text-red-600 dark:text-red-400 border-red-500/20",
  // Rose is used for "severe" - solid high emphasis, visually obviously higher than the soft red stroke of "high risk".
  rose: "bg-rose-600 text-white border-rose-600 dark:bg-rose-600 dark:text-white",
  violet: "bg-violet-500/15 text-violet-600 dark:text-violet-400 border-violet-500/20",
  slate: "bg-slate-500/15 text-slate-600 dark:text-slate-400 border-slate-500/20",
};

export const toneDot: Record<Tone, string> = {
  neutral: "bg-muted-foreground",
  blue: "bg-blue-500",
  green: "bg-emerald-500",
  amber: "bg-amber-500",
  red: "bg-red-500",
  rose: "bg-white",
  violet: "bg-violet-500",
  slate: "bg-slate-500",
};

interface StatusMeta {
  label: string;
  tone: Tone;
}

const intent: Record<string, StatusMeta> = {
  open: { label: "Awaiting collection", tone: "slate" },
  running: { label: "Executing", tone: "blue" },
  paused: { label: "Suspended", tone: "amber" },
  done: { label: "Completed", tone: "green" },
  // blocked = model/API/network failure retry is exhausted. This intention is basically not detected (non-target interception).
  blocked: { label: "Execution error", tone: "red" },
  // exhausted = The number of steps/time budget is reached and it is cut off midway, and only partial results are written back (non-direction has been exhausted).
  exhausted: { label: "budget exhausted", tone: "violet" },
  // stopped = historical soft deletion status (retained, historical data).
  stopped: { label: "Stopped", tone: "slate" },
  // deleted = The user has deleted the intent (the node and lineage are retained, and the reason for deletion can be found in the delete_reason field).
  deleted: { label: "Deleted", tone: "slate" },
};

const task: Record<string, StatusMeta> = {
  created: { label: "Created", tone: "slate" },
  queued: { label: "Queuing", tone: "amber" },
  running: { label: "Running", tone: "blue" },
  paused: { label: "Suspended", tone: "amber" },
  done: { label: "Completed", tone: "green" },
  failed: { label: "failed", tone: "red" },
  timeout: { label: "Timed out", tone: "amber" },
};

const severity: Record<string, StatusMeta> = {
  critical: { label: "serious", tone: "rose" },
  high: { label: "high risk", tone: "red" },
  medium: { label: "medium risk", tone: "amber" },
  low: { label: "low risk", tone: "slate" },
};

export const SEVERITY_FILTER_OPTIONS = [
  ["all", "All"],
  ["critical", severity.critical.label],
  ["high", severity.high.label],
  ["medium", severity.medium.label],
  ["low", severity.low.label],
] as const;

const finding: Record<string, StatusMeta> = {
  pending: { label: "Pending", tone: "amber" },
  in_progress: { label: "Processing", tone: "blue" },
  confirmed: { label: "Confirmed", tone: "red" },
  resolved: { label: "Processed", tone: "green" },
  fixed: { label: "Fixed", tone: "green" },
  false_positive: { label: "False positive", tone: "slate" },
  ignored: { label: "ignore", tone: "neutral" },
  duplicate: { label: "Repeat", tone: "neutral" },
  risk_accepted: { label: "risk acceptance", tone: "violet" },
};

const engine: Record<string, StatusMeta> = {
  exploring: { label: "Exploring", tone: "blue" },
  paused: { label: "Suspended", tone: "amber" },
  stalled: { label: "stagnation", tone: "red" },
  idle: { label: "free", tone: "neutral" },
};

const goal: Record<string, StatusMeta> = {
  open: { label: "In progress", tone: "blue" },
  met: { label: "Achieved", tone: "green" },
  abandoned: { label: "Abandoned", tone: "slate" },
};

const audit: Record<string, StatusMeta> = {
  allow: { label: "release", tone: "green" },
  block: { label: "intercept", tone: "red" },
};

const node: Record<string, StatusMeta> = {
  observed: { label: "observation", tone: "slate" },
  confirmed: { label: "Confirm", tone: "green" },
  tombstoned: { label: "abandoned", tone: "neutral" },
};

// Push delivery status. Use blue instead of amber for sending: it's not "problematic",
// It means "has been received and is being sent", which should be distinguished from the waiting semantics of pending.
const delivery: Record<string, StatusMeta> = {
  pending: { label: "To be sent", tone: "amber" },
  sending: { label: "Sending", tone: "blue" },
  sent: { label: "Delivered", tone: "green" },
  failed: { label: "failed", tone: "red" },
  skipped: { label: "skipped", tone: "neutral" },
};

// Intelligence category colors are shared by task, asset and detail views.
const intelligence: Record<string, StatusMeta> = {
  credential: { label: "Credentials", tone: "violet" },
  lead: { label: "important clues", tone: "blue" },
  sensitive_data: { label: "Sensitive data", tone: "amber" },
};

const maps = {
  intelligence,
  intent,
  task,
  severity,
  finding,
  engine,
  goal,
  audit,
  node,
  delivery,
} as const;

export type StatusDomain = keyof typeof maps;

export function statusMeta(domain: StatusDomain, key: string, translate?: (key: string) => string): StatusMeta {
  const meta = maps[domain][key];
  if (!meta) return { label: key, tone: "neutral" };
  return { ...meta, label: translate ? translate(`status.${domain}.${key}`) : meta.label };
}
