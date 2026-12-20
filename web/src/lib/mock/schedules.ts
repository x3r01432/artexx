import type { TaskSchedule } from "../types";

// Preview CRUD only: no timer, task execution or external side effects.
export function createMockSchedules() {
  let nextID = 1;
  let nextHistoryID = 1;
  const schedules = new Map<number, TaskSchedule>();
  const record = (item: TaskSchedule, action: string) => {
    const now = new Date().toISOString();
    item.last_transition_at = now;
    item.history = [
      { id: nextHistoryID++, action, success: true, message: "", created_at: now },
      ...(item.history ?? []),
    ];
  };
  return (method: string, path: string, body: Record<string, unknown>, validTaskIDs: Set<number>, q?: URLSearchParams) => {
    if (path === "/schedules" && method === "GET") {
      const keyword = (q?.get("q") ?? "").trim().toLowerCase();
      const all = [...schedules.values()].filter(
        (item) =>
          !keyword ||
          item.name.toLowerCase().includes(keyword) ||
          (item.remark ?? "").toLowerCase().includes(keyword) ||
          String(item.id) === keyword ||
          item.task_ids.some((id) => String(id) === keyword),
      );
      const page = Math.max(1, Number(q?.get("page")) || 1);
      const limit = Math.min(200, Math.max(1, Number(q?.get("limit") || q?.get("size")) || 50));
      const start = (page - 1) * limit;
      const pageItems = structuredClone(all.slice(start, start + limit));
      return {
        schedules: pageItems,
        total: all.length,
        page,
        page_size: limit,
        has_more: start + pageItems.length < all.length,
      };
    }
    if (path === "/schedules" && method === "POST") {
      const input = normalize(body, validTaskIDs);
      const item: TaskSchedule = {
        ...input,
        id: nextID++,
        status: input.enabled ? "waiting" : "paused",
        run_count: 0,
        history: [],
      };
      schedules.set(item.id, item);
      return structuredClone(item);
    }
    const match = /^\/schedules\/(\d+)(?:\/(metadata|remark|pause|resume|run-now))?$/.exec(path);
    const item = match ? schedules.get(Number(match[1])) : undefined;
    if (!item) throw new Error("Plan does not exist");
    const action = match?.[2];
    if (!action && method === "GET") return structuredClone(item);
    if (!action && method === "DELETE") {
      schedules.delete(item.id);
      return { ok: true };
    }
    if (!action && method === "PATCH") {
      const input = normalize(body, validTaskIDs);
      Object.assign(item, input, { status: input.enabled ? "waiting" : "paused" });
      return structuredClone(item);
    }
    if (action === "metadata" && method === "PATCH") {
      const name = String(body.name ?? "").trim();
      if (!name) throw new Error("Plan name cannot be empty");
      item.name = name;
      return structuredClone(item);
    }
    if (action === "remark" && method === "PATCH") {
      item.remark = String(body.remark ?? "").trim();
      return structuredClone(item);
    }
    if ((action === "pause" || action === "resume") && method === "POST") {
      item.enabled = action === "resume";
      item.status = item.enabled ? "waiting" : "paused";
      record(item, item.status);
      return { ok: true, enabled: item.enabled };
    }
    if (action === "run-now" && method === "POST") throw new Error("Demo mode will not execute scheduled tasks, please run it in actual deployment");
    throw new Error("Plan does not exist");
  };
}

function normalize(body: Record<string, unknown>, validTaskIDs: Set<number>): Omit<TaskSchedule, "id" | "status"> {
  const name = String(body.name ?? "").trim();
  if (!name) throw new Error("Plan name cannot be empty");
  const timezone_mode = body.timezone_mode ?? "beijing";
  if (timezone_mode !== "beijing" && timezone_mode !== "system") throw new Error("The time zone must be Beijing time or the current time zone of the system.");
  const schedule_type = body.schedule_type;
  if (schedule_type !== "once" && schedule_type !== "weekly") throw new Error("Rules must be selected as one-time or weekly");
  const start_time = String(body.start_time ?? "");
  const end_time = String(body.end_time ?? "");
  const clock = /^([01]\d|2[0-3]):[0-5]\d$/;
  if (!clock.test(start_time)) throw new Error("Start time format is incorrect, please use HH:MM");
  if (end_time && end_time !== "24:00" && !clock.test(end_time)) throw new Error("End time format is incorrect, please use HH:MM");
  const run_date = schedule_type === "once" ? String(body.run_date ?? "") : "";
  const end_date = schedule_type === "once" ? String(body.end_date ?? "") : "";
  const weekdays = schedule_type === "weekly" && Array.isArray(body.weekdays) ? [...body.weekdays] : [];
  if (schedule_type === "once") {
    if (!validDate(run_date)) throw new Error("Start date format is incorrect");
    if (end_date && !validDate(end_date)) throw new Error("Due date format is incorrect");
    if (end_date && end_date < run_date) throw new Error("End date cannot be earlier than start date");
    if (end_date === run_date && end_time && end_time !== "24:00" && end_time <= start_time)
      throw new Error("The end time of the same day must be later than the start time");
  } else {
    if (!weekdays.length) throw new Error("Select at least one day for weekly planning");
    if (
      weekdays.some((day) => !Number.isInteger(day) || day < 1 || day > 7) ||
      new Set(weekdays).size !== weekdays.length
    )
      throw new Error("Weekday selection must be from Monday to Sunday and cannot be repeated");
    weekdays.sort((left, right) => left - right);
  }
  const task_ids = Array.isArray(body.task_ids) ? [...body.task_ids] : [];
  if (task_ids.length > 100) throw new Error("Select up to 100 tasks");
  if (task_ids.some((id) => !Number.isSafeInteger(id) || id < 1) || new Set(task_ids).size !== task_ids.length)
    throw new Error("The bound task number is invalid or duplicate");
  for (const id of task_ids) if (!validTaskIDs.has(id)) throw new Error(`Task #${id} does not exist`);
  return {
    name,
    enabled: body.enabled !== false,
    timezone_mode,
    schedule_type,
    run_date,
    end_date,
    weekdays,
    start_time,
    end_time,
    start_immediately: body.start_immediately === true,
    task_ids,
    timezone: timezone_mode === "beijing" ? "Asia/Shanghai" : Intl.DateTimeFormat().resolvedOptions().timeZone,
  };
}

function validDate(value: string) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return false;
  const parsed = new Date(`${value}T00:00:00Z`);
  return !Number.isNaN(parsed.getTime()) && parsed.toISOString().slice(0, 10) === value;
}
