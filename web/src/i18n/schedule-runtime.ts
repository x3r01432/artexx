import type { TFunction } from "i18next";

// Recognize existing server-owned schedule messages, including stored history.
// Unknown details and user content are preserved verbatim.
const messages: Record<string, string> = {
  "Demo mode will not execute scheduled tasks, please run it in actual deployment": "schedule.runtime.demoNoExecution",
  "Invalid plan number": "schedule.runtime.invalidId",
  "Plan does not exist": "schedule.runtime.notFound",
  "Unable to start scheduled task": "schedule.runtime.cannotStart",
  "Plan name cannot be empty": "schedule.runtime.nameRequired",
  "The time zone must be Beijing time or the current time zone of the system": "schedule.runtime.timezoneRequired",
  "The rule must be selected as one-time or weekly": "schedule.runtime.ruleRequired",
  "Start time format is incorrect, please use HH:MM": "schedule.runtime.startTimeInvalid",
  "End time format is incorrect, please use HH:MM": "schedule.runtime.endTimeInvalid",
  "Start date format is incorrect": "schedule.runtime.startDateInvalid",
  "Due date format is incorrect": "schedule.runtime.endDateInvalid",
  "End date cannot be earlier than start date": "schedule.runtime.endDateBeforeStart",
  "The end time of the same day must be later than the start time": "schedule.runtime.endTimeBeforeStart",
  "The week selection must be from Monday to Sunday and cannot be repeated": "schedule.runtime.weekdaysInvalid",
  "Select at least one day from the weekly schedule": "schedule.runtime.weekdaysRequired",
  "The bound task number is invalid or duplicate": "schedule.runtime.taskIdsInvalid",
  "Select up to 100 tasks": "schedule.runtime.tooManyTasks",
  "task_id is invalid": "schedule.runtime.taskIdInvalid",
  "Run now manually": "schedule.runtime.manualRun",
  "Status read failed": "schedule.runtime.stateFailed",
  "Manual pause priority": "schedule.runtime.manualPause",
  "Run now": "schedule.runtime.runNow",
  "Run immediately (explicitly resume manual pause)": "schedule.runtime.forceResume",
  "Planning window": "schedule.runtime.window",
  "There are currently no available nodes in the proxy pool. Please add and enable nodes in the proxy settings first.": "error.proxy_pool_no_available_nodes",
};
const taskMessages: [RegExp, string][] = [
  [/^Task #(\d+) not found$/, "schedule.runtime.taskNotFound"],
  [/^Task #(\d+) does not exist$/, "schedule.runtime.taskMissing"],
  [/^Task #(\d+) has ended and cannot be run immediately$/, "schedule.runtime.taskEnded"],
  [/^Task #(\d+) Status reading failed$/, "schedule.runtime.taskStateFailed"],
  [/^Task #(\d+) is manually suspended, and the plan cannot be forcibly resumed$/, "schedule.runtime.taskManualPause"],
];
export function scheduleRuntimeText(value: string, translate: TFunction): string {
  const key = messages[value];
  if (key) return translate(key);
  for (const [pattern, message] of taskMessages) {
    const match = pattern.exec(value);
    if (match) return translate(message, { id: match[1] });
  }
  // Scheduler summaries join several task failures with semicolons.
  if (value.includes("; ") && value.startsWith("Task #"))
    return value
      .split("; ")
      .map((part) => scheduleRuntimeText(part, translate))
      .join("; ");
  const taskError = /^task #(\d+)[::]\s*([\s\S]*)$/.exec(value);
  if (taskError)
    return translate("schedule.runtime.taskError", {
      id: taskError[1],
      message: scheduleRuntimeText(taskError[2], translate),
    });
  return value;
}
