import type { TFunction } from "i18next";

import { localizedError } from "./errors";

// Only recognize messages owned by ARTEX. Provider responses remain verbatim.
const messages: Record<string, string> = {
  "Invalid channel type": "notify.runtime.invalidKind",
  "Missing channel name": "notify.runtime.nameMissing",
  "Channel name cannot be empty": "notify.runtime.emptyName",
  "Notification channel does not exist": "notify.runtime.notFound",
  "Channel id is invalid": "notify.runtime.invalidChannelId",
  "Invalid delivery id": "notify.runtime.invalidDeliveryId",
  "Push mode is invalid, optional: realtime/digest": "notify.runtime.invalidMode",
  "The current limit value cannot be negative": "notify.runtime.negativeRate",
  "The notification configuration response is incomplete, please refresh and try again.": "notify.runtime.invalidMeta",
  "Demo mode will not send real notifications, please test in actual deployment": "notify.runtime.demoTest",
  "There is no corresponding notification record in demo mode": "notify.runtime.demoRecord",
  "Missing webhook address": "notify.runtime.webhookRequired",
  "Missing SMTP server address": "notify.runtime.smtpRequired",
  "Invalid SMTP port (should be 1-65535)": "notify.runtime.smtpPort",
  "Missing sender address": "notify.runtime.senderRequired",
  "At least one recipient address is required": "notify.runtime.recipientRequired",
  "Missing Bot Token": "notify.runtime.botTokenRequired",
  "Missing Chat ID": "notify.runtime.chatIdRequired",
  "Destination URL missing": "notify.runtime.targetRequired",
  "The request body template rendering result is not legal JSON": "notify.runtime.invalidTemplateJson",
  "Missing hostname": "notify.runtime.hostRequired",
  "Too many redirects": "notify.runtime.redirectLimit",
};
const prefixes: [string, string][] = [
  ["Invalid channel type, optional:", "notify.runtime.kindOptions"],
  ["Invalid webhook address: ", "notify.runtime.webhookInvalid"],
  ["Invalid API address: ", "notify.runtime.apiInvalid"],
  ["Invalid target URL: ", "notify.runtime.targetInvalid"],
  ["Request body template syntax error: ", "notify.runtime.templateSyntax"],
  ["Failed to render request body template: ", "notify.runtime.templateRender"],
  ["The request body is not valid JSON: ", "notify.runtime.requestJson"],
];
export function notificationError(error: unknown, translate: TFunction): string {
  const value = localizedError(error, translate);
  if (messages[value]) return translate(messages[value]);
  for (const [prefix, key] of prefixes) {
    if (value.startsWith(prefix)) return translate(key, { detail: value.slice(prefix.length) });
  }
  return value;
}
