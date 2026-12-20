# English Internationalization: Access Progress

Use i18next + react-i18next, retain Next static export and existing URL. The Go service continues to serve the same static files.

Scope update (2026-11-10): As requested by users, AI output and prompt words are not included in internationalization. Continue to process the interface, non-AI system copy, built-in display instructions, export fixed copy and notifications; do not modify the model output text and prompt words.

## Connected

- Login, initialization, usage instructions, account operations, sidebar navigation, page search, theme and layout controls.
- Language selection before login and in the upper right corner of the global top bar; browser memory selection, cross-tab synchronization, and web page lang/title/description update.
- Auxiliary copywriting for general status, paging, date/time controls and some basic components.
- Chinese and English search aliases and display names cited by category nine `@`. New text uses stable kind such as `@[finding#123 Name]`; the front and back ends continue to recognize historical Chinese formats.
- Authentication and HTTP Basic Auth interfaces add `code`/`params` and retain the old `error` field; the front end retains the original error message as a fallback for unknown error codes.
- The system sets fixed interface copywriting for each category and search, version and update, access verification, proxy pool, export IP, runtime switch, shortcut keys, etc.; set the search to accept both Chinese and English. The agent export reminder adds structured code and is compatible with the old reminder string.
- Dashboard fixed title, legend, statistical labels, empty status and relative time; conversation list, create/delete/rename/top, input area, attachment operations, fixed labels for execution records, bypass Q&A, Todo panel and approval positioning prompts.
- List of scheduled tasks pages, create/edit form, date/time zone, run timeline, batch operations, and name/notes editor; known backend prompts and saved history system copy are translated by language when displayed.
- Task list, create task, category management, concurrency settings, archive/restore/delete confirmation, task template control, LLM configuration chain and task-level asset rule editor. The AI ​​description, goals, template body, and upload manifest protocol remain original.
- The six types of channel forms, global settings, filter summary, delivery list, status and time, common verification errors and demonstration mode prompts on the notification push page; the Webhook template syntax and third-party responses retain the original text.
- The English singular and plural of the quantity copy; the setting form will not be reloaded when switching languages, the expanded execution record will display labels in the new language, and the original command and output will remain in the original text.

Chinese is the default language. Static HTML and first client rendering use Chinese, and read `localStorage.artex_locale` after mounting. Users who have saved English preferences may briefly see Chinese when refreshing.

## Page coverage (2026-11-10 this round)

27 main page entrances and task details and 11 tab pages (including information) have been connected to fixed UI copywriting. For details, please see [Page-by-Page Acceptance Checklist](./PAGE-AUDIT.md). The four views of the discovery list, discovery details/merge details, retest, evidence, and export options; assets, traffic, request resend, tool execution, LLM recording, synchronization, and workspace; the interface labels of Agent/MCP/Skill/Tools/LLM editor, command/asset interception, approval records, and system logs have also been migrated.

Supplement about 2,000 paired interface resources `screen-catalog.json`. `useUITranslation()`'s `ui` is updated with the rendering language, and `liveUI` is used for stable polling/request callbacks. Date display, exploration map edge labels, asset map text, built-in Agent default name and description are also updated with the language. The Agent name/description edited by the user remains the original text.

Known fixed validation error with Repeater default grouping which only translates at presentation boundaries, not request body and protocol. Other system events, business errors, fixed titles/column names of exported files, and default notification texts returned by the background still need to be covered, and the internationalization of the entire site cannot be claimed to be completed based on this.

The browser operation tool returned `Local browser use is disabled in Work settings` twice (including specifying the built-in browser). Therefore, this round of actual page-by-page clicks, opening of all pop-up windows, full acceptance after data loading, and narrow screen and long English layouts have not been completed. Automated rendering tests check the splash page, task tags, vulnerability tables with data, and Repeaters; are not a substitute for actual browser acceptance.

## Follow-up development agreement

- Register both Chinese and English in `messages.ts` (or its split module). Call `t` of `useTranslation()` or `useLiveTranslation()` within the component to dynamically derive navigation, status and options to avoid module-level caching of translations. `t` retains the function identity that changes with the language to be compatible with React Compiler; only the life cycle callback uses stable `liveT` to avoid form data reloading caused by language changes.
- Object IDs, enumerations, API fields, tool keys, DSL and reference kinds remain stable. User names, notes, custom templates, historical reports, request responses, and original command output remain in their original text.
- Use `useDateLocale()` to handle display dates; stored dates, API formats, and time zone semantics remain unchanged. Quantity copy uses `count` and plural resources.
- Approval explanations in `intercept/prompt.go` are still parsed according to Chinese fixed phrases, and prompt words and parsing behaviors are retained according to the existing protocol; only fixed labels on the interface are translated. Historical conventions such as `[Model]`, manual approval sources, default "new conversation" and "exceeded" truncation judgments must still be compatible when migrating display copy. The execution record has used the stable `command`/`output` type to replace the `label === "Order"` judgment to avoid English labels affecting command extraction.
- The interface language will not change the AI output language; AI output and prompt words are outside the scope of this time.

## Check

Execute `npm run test:i18n`, `node --test src/lib/api-*.test.cjs`, `npx tsc --noEmit --incremental false`, `npm run build:static` in the `web` directory.

Execute `go test ./server -run 'TestBasicAuth|TestEgress|TestChatMention|TestValidatePassword|TestProductError|TestPasswordValidationCodes' -count=1` in the root directory of the warehouse.

Still need to manually check in the browser: login/settings page switching, navigation search, refresh and cross-tab memory, nine types of references and old Chinese drafts, as well as sidebar collapse and mobile layout. Current automated checks do not cover these actual browser interactions. Added `screen-pages.test.cjs` to cover the English initial rendering of all main pages, switching between Chinese and English, task details labels, data-filled vulnerability tables and Repeaters, fixed copywriting resource existence and user content retention.

2026-11-10 Supplementary check: Add hard-coded text and missing resource key checks to migrated scheduled tasks, task lists, and notification pages; cover planning windows/historical system messages, task archiving and cleanup summaries, notification fields, and Webhook template syntax. Browser automation is currently unavailable, with actual clicks and narrow screen visual acceptance not yet complete.

Local demonstration supplement: Scheduled tasks support creation, editing name/notes, pausing/enabling, deletion and timeline; the plan attached when the task is created will also be saved. The alias of the demonstration task corresponds to the numeric number planned to be used through numeric_id to avoid NaN when selecting. The demo state is only saved in the current runtime memory and does not execute real scheduled tasks.
