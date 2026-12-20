// Parsing tool for channel field tables and configuration values.
//
// It is separated from the page because this one is **data** rather than a view: it describes what fields each channel has,
// What controls should be used for each, and the two-way conversion of form text to configuration value (JSON).
// After placing a separate file, you only need to move here to add a new channel, and the page itself does not need to be changed.
// The display name and introduction of the channel type. It is placed on the front end because it only affects the copywriting and the back end does not need to know.
export const KIND_LABEL: Record<string, string> = {
  dingtalk: "notify.kinds.dingtalk",
  feishu: "notify.kinds.feishu",
  wecom: "notify.kinds.wecom",
  webhook: "notify.kinds.webhook",
  telegram: "Telegram",
  email: "notify.kinds.email",
};

// Configuration field definitions for each channel.
//
// Here we deliberately keep a front-end field table instead of letting the back-end issue the schema: the back-end is only responsible for
// Validate (required/format), the UI needs layout and control type, and the two are not concerned with the same thing.
// The only coupling point is secret_keys - which fields should be rendered into password boxes are given by the backend,
// Because only the channel implementation knows which values count as credentials (the entire Webhook of Enterprise WeChat is the credentials,
// And Dingding is only one of the secrets). When adding a new channel, missing an entry here will only make the form blank.
// There will be no silent error (hasFields below will prompt).
export type FieldKind = "text" | "password" | "number" | "select" | "textarea" | "switch" | "kv" | "list";
export interface FieldDef {
  key: string;
  label: string;
  kind: FieldKind;
  placeholder?: string;
  help?: string;
  options?: { value: string; label: string }[];
}
export const CHANNEL_FIELDS: Record<string, FieldDef[]> = {
  dingtalk: [
    {
      key: "webhook",
      label: "notify.fields.webhook",
      kind: "text",
      placeholder: "https://oapi.dingtalk.com/robot/send?access_token=...",
    },
    {
      key: "secret",
      label: "notify.fields.signingSecret",
      kind: "password",
      help: "notify.fields.dingtalkSecretHelp",
    },
  ],
  feishu: [
    {
      key: "webhook",
      label: "notify.fields.webhook",
      kind: "text",
      placeholder: "https://open.feishu.cn/open-apis/bot/v2/hook/...",
    },
    {
      key: "secret",
      label: "notify.fields.verificationSecret",
      kind: "password",
      help: "notify.fields.feishuSecretHelp",
    },
  ],
  wecom: [
    {
      key: "webhook",
      label: "notify.fields.webhook",
      kind: "text",
      placeholder: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...",
    },
  ],
  webhook: [
    {
      key: "url",
      label: "notify.fields.targetUrl",
      kind: "text",
      placeholder: "https://your-endpoint.example.com/hook",
    },
    {
      key: "method",
      label: "notify.fields.method",
      kind: "select",
      options: [
        { value: "POST", label: "notify.fields.post" },
        { value: "PUT", label: "notify.fields.put" },
        { value: "PATCH", label: "notify.fields.patch" },
        { value: "GET", label: "notify.fields.get" },
      ],
    },
    { key: "headers", label: "notify.fields.headers", kind: "kv", help: "notify.fields.headersHelp" },
    {
      key: "body_template",
      label: "notify.fields.bodyTemplate",
      kind: "textarea",
      help: "notify.fields.bodyTemplateHelp",
    },
  ],
  telegram: [
    { key: "bot_token", label: "Bot Token", kind: "password", placeholder: "123456:ABC-DEF..." },
    { key: "chat_id", label: "Chat ID", kind: "text", placeholder: "-1001234567890" },
    {
      key: "base_url",
      label: "notify.fields.apiUrl",
      kind: "text",
      placeholder: "https://api.telegram.org",
      help: "notify.fields.apiUrlHelp",
    },
  ],
  email: [
    { key: "host", label: "notify.fields.smtpHost", kind: "text", placeholder: "smtp.example.com" },
    {
      key: "port",
      label: "notify.fields.port",
      kind: "number",
      placeholder: "587",
      help: "notify.fields.portHelp",
    },
    { key: "username", label: "notify.fields.username", kind: "text" },
    { key: "password", label: "notify.fields.password", kind: "password" },
    { key: "from", label: "notify.fields.from", kind: "text", placeholder: "artex@example.com" },
    { key: "to", label: "notify.fields.to", kind: "list", help: "notify.fields.toHelp" },
    { key: "tls", label: "notify.fields.tls", kind: "switch", help: "notify.fields.tlsHelp" },
  ],
};

export const SEVERITY_OPTIONS = [
  { value: "", label: "notify.severity.any" },
  { value: "low", label: "notify.severity.low" },
  { value: "medium", label: "notify.severity.medium" },
  { value: "high", label: "notify.severity.high" },
  { value: "critical", label: "notify.severity.critical" },
];

export type ChannelForm = {
  name: string;
  kind: string;
  mode: "realtime" | "digest";
  enabled: boolean;
  ratePerMin: string;
  config: Record<string, unknown>;
  minSeverity: string;
  includeText: string;
  excludeText: string;
  taskIDsText: string;
  assetIDsText: string;
  onStatusChange: boolean;
};

export const emptyForm = (kind: string): ChannelForm => ({
  name: "",
  kind,
  mode: "realtime",
  enabled: true,
  ratePerMin: "",
  config: {},
  minSeverity: "",
  includeText: "",
  excludeText: "",
  taskIDsText: "",
  assetIDsText: "",
  onStatusChange: false,
});

// parseKV parses the text field of "KEY=VALUE per line".
export function parseKV(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    const t = line.trim();
    if (!t) continue;
    const i = t.indexOf("=");
    if (i > 0) out[t.slice(0, i).trim()] = t.slice(i + 1).trim();
  }
  return out;
}
// parseIDs Parses a comma/whitespace separated list of ids.
export function parseIDs(text: string): number[] {
  return text
 .split(/[\s,, ]+/)
    .map((s) => s.trim())
    .filter(Boolean)
    .map((s) => Number(s))
    .filter((n) => Number.isFinite(n) && n > 0);
}
// parseKeywords parses a line/comma-separated list of keywords (the vulnerability type name may contain spaces, so cut by line or comma).
export function parseKeywords(text: string): string[] {
  return text
 .split(/[\n,, ]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}
