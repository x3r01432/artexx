# Interface internationalization check page by page

Updated: 2026-11-10. Scope: Fixed interface text, labels, auxiliary instructions, checksum and date display. AI prompt words/output, report text, user data, commands and request responses retain the original text.

**Actual clicks from the browser: all pending acceptance. ** The current tool prohibits the use of local browsers; specifying the built-in browser will also return disable. "Passed" below only refers to the automatic rendering of real React components in Node, and does not mean that browser layout, clicks, or data have been verified after loading.

| Page | Fixed UI code migration | English initial rendering and Chinese-English switching | Actual clicks |
| --- | --- | --- | --- |
| Dashboard `/dashboard` | Connected | Passed | Pending acceptance |
| Dialogue `/chat` | Accessed | Passed | Pending acceptance |
| Task `/function/tasks` | Accessed | Passed | Pending acceptance |
| Task details `/function/tasks/detail` | Accessed | Passed initial loading state; passed independent rendering of 11 sub-tags; contains information empty list and list with data | Pending acceptance |
| Planned task `/function/schedules` | Accessed | Passed | Pending acceptance |
| Found `/function/findings` | Accessed | Passed; tables with data are checked separately | Pending acceptance |
| Discovery details `/function/findings/detail` | Connected | Initial loading state passed | Pending acceptance |
| Merger details `/function/findings/case` | Connected | Initial loading state passed | Pending acceptance |
| Traffic `/function/traffic` | Connected | Passed | Pending acceptance |
| Request to resend `/function/repeater` | Connected | Initial loading state, saved draft and navigation are rendered separately | Pending acceptance |
| Tool execution `/function/commands` | Connected | Passed | Pending acceptance |
| LLM recording `/function/llm-records` | Accessed | Passed | Pending acceptance |
| Asset `/function/assets` | Connected | Passed | Pending acceptance |
| Asset synchronization `/function/sync` | Connected | Passed | Pending acceptance |
| Workspace `/function/workspace` | Accessed | Passed | Pending acceptance |
| LLM `/system/llm` | Accessed | Passed | Pending acceptance |
| Agent `/system/agents` | Connected | Passed | Pending acceptance |
| Agent details `/system/agents/detail` | Connected | Passed | Pending acceptance |
| MCP `/system/mcp` | Connected | Passed | Pending acceptance |
| Skill `/system/skills` | Accessed | Passed | Pending acceptance |
| Tool `/system/tools` | Connected | Passed | Pending acceptance |
| Command interception `/system/intercept` | Accessed | Passed | Pending acceptance |
| Approval record `/system/intercept/approvals` | Accessed | Passed; including bypass shortcut questions in Chinese and English and original questions submitted for inspection | To be accepted |
| Asset interception `/system/intercept/assets` | Accessed | Passed | Pending acceptance |
| Log `/system/logs` | Accessed | Passed | Pending acceptance |
| Notification `/system/notify` | Accessed | Passed | Pending acceptance |
| Setting `/system/settings` | Connected | Passed | Pending acceptance |

Task details sub-tabs: session, overview, exploration map, broadcast, discovery, retest, test assets, asset coverage map, interception approval, report, intelligence. Intelligence functions share IntelligencePanel; the real response of the demonstration interface, the list rendering of the injected loading state and the abnormal response prompt check have been supplemented. These checks do not represent actual browser clicks.

Asset overlays also have lifecycle regression checks: using real component effects/callbacks and simulating G6 events, covering viewport initialization events before the first render, leaving during dynamic loading, leaving before the first rendering, and leaving during the centering/resetting process. Only read the viewport after the current instance completes its first rendering; unbind the event and clear the reference when exiting. These inspections do not include visual or interactive acceptance of the actual canvas.

Omissions discovered and fixed by automatic rendering inspection: the severity options of the discovery main page, discovery within tasks, and retest within tasks are still displayed from Chinese constants; the date auxiliary function is fixed in Chinese; the exploration graph edge text is cached after switching; the default grouping of Repeater is retained in Chinese; the default name of the built-in Agent is Chinese. The original data is not rewritten as a result.

Remaining acceptance: one-by-one navigation, filtering, opening details, expanding rows, each new/edit/export/delete confirmation pop-up window, refreshed language memory, narrow screen and long English; browser operation is required to be available. Back-end business errors/system events, CSV/Markdown export fixed column names and default push text need to be completed. The log text remains the original record, and currently only the log interface controls are translated.
