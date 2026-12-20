import type { TFunction } from "i18next";

import { localizedError } from "./errors";
import { scheduleRuntimeText } from "./schedule-runtime";

const messages: Record<string, string> = {
  "The request body is too large": "taskUI.runtime.requestTooLarge",
  "Task name cannot be empty": "taskUI.runtime.nameRequired",
  "The task is being deleted and cannot be controlled": "taskUI.runtime.deleting",
  "The final task cannot be suspended": "taskUI.runtime.terminalPause",
  "The task has been suspended": "taskUI.runtime.alreadyPaused",
  "The number of Worker runs cannot be negative.": "taskUI.runtime.workerNegative",
  "Template name already exists": "taskUI.runtime.templateExists",
  "The task is performing other archiving or deletion operations": "taskUI.runtime.archiveBusy",
  "The task still has a running Agent, please pause it first and then try archiving again.": "taskUI.runtime.agentsRunning",
  "Task exploration records changed during archive snapshot": "taskUI.runtime.snapshotChanged",
  "Archive package path is empty": "taskUI.runtime.emptyArchivePath",
  "Archive path is not within a managed directory": "taskUI.runtime.archivePathOutside",
  "Archive id is invalid": "taskUI.runtime.invalidArchiveId",
  "Archive does not exist": "taskUI.runtime.archiveNotFound",
  "Task id is invalid": "taskUI.runtime.invalidTaskId",
  "task_ids cannot be empty": "taskUI.runtime.taskIdsRequired",
  "Work on up to 100 tasks at a time": "taskUI.runtime.taskBatchLimit",
  "archive_ids cannot be empty": "taskUI.runtime.archiveIdsRequired",
  "Process up to 100 archives at a time": "taskUI.runtime.archiveBatchLimit",
  "Category name cannot be empty": "taskUI.runtime.categoryRequired",
  "Category name can be up to 80 characters": "taskUI.runtime.categoryLimit",
  "Category name already exists": "taskUI.runtime.categoryExists",
  "Task category id is invalid": "taskUI.runtime.invalidCategoryId",
  "action must be block or allow": "taskUI.runtime.invalidRuleAction",
};
const patterns: [RegExp, string][] = [
  [/^Task name can be up to (\d+) characters$/, "taskUI.runtime.nameLimit"],
  [/^Remarks can be up to (\d+) characters$/, "taskUI.runtime.remarkLimit"],
  [/^Worker has the largest number of runs (\d+)$/, "taskUI.runtime.workerLimit"],
  [/^task_ids quantity must be 1-(\d+)$/, "taskUI.runtime.taskIdCount"],
];
export function taskError(error: unknown, translate: TFunction): string {
  const value = scheduleRuntimeText(localizedError(error, translate), translate);
  if (messages[value]) return translate(messages[value]);
  for (const [pattern, key] of patterns) {
    const match = pattern.exec(value);
    if (match) return translate(key, { limit: match[1] });
  }
  return value;
}
