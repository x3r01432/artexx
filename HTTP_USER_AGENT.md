# Troubleshooting HTTP request identifiers

This inspection covers Go HTTP requests, Python/JavaScript scripts, installation scripts, front-end examples, and the actual WebFetch/WebSearch implementation of norma v0.4.3 in the repository. The scope of the investigation includes uppercase and lowercase variations of User-Agent, request header construction, proxy forwarding, redirection, and direct connection retries after proxy failure.

## Processed

| Channel | Troubleshooting results and processing |
|---|---|
| Built-in WebFetch | SDK will write `norma/0.4` in the first launch and retry requests. Worker, planner, main, and chat use local adapters through a unified session entrance; retain the SDK's tool schema, permissions, static resource restrictions, proxy, CA verification, and HTML/RECON output. |
| Asset auto-completion | Remove `artex-enrich/1.0`, use unified strategy for HTTP detection. |
| Egress connectivity detection | Additional discovery of `artex-egress-probe/1.0` has been removed and added to the unified policy. |
| Static collection / same-origin crawler template | Remove `spa-api-recon` / `spa-api-recon spider` to prevent urllib from automatically filling in its own default UA; the same configuration is used for entry, download, redirection and retry. |
| HTTP Customization Tool | Originally there was no ARTEX-specific UA, but the default value was filled in by Go when not set. A unified strategy is now adopted, with template explicit request headers taking precedence. |
| REQUEST REPLAYER | Originally there was no ARTEX exclusive UA. Now a unified strategy is adopted, the user's explicit request header (including null value) is given priority, and the configuration capability of the original request is maintained. |
| Record proxy | When forwarding a request with a missing UA, Go will fill in the default client ID. Explicit omission semantics are now preserved, and the shorts used internally to suppress default values ​​are not shown in the recording. Keep the random or fixed UA that the client has selected. |
| GitHub self-update | Two additional `artex-selfupdate` shared by query version, download checksum and release package were found. have been removed; consistent with other requests using a random browser sample or an explicitly configured non-empty UA without the default ARTEX name. |
| Front-end mock | `ARTEX-worker/1.0` is only a sample HTTP text and will not make a request; this line has been deleted to avoid misleading. |

## Configuration

Using a random UA pool scheme by default, Go comes with the same 20 full browser UA samples built into two independent Python templates, covering the standard desktop formats of Chrome/Edge/Firefox/Safari. Complete samples are randomly selected, repetitions are allowed, random versions are not spliced, and AI services are not called.

2026-11-11 Check and update the sample, using the standard format of recent stable versions of mainstream browsers:

| Browser | Version | Platform | Quantity |
|---|---|---|---|
| Chrome | 154 / 155 / 156 / 157 | Windows / macOS / Linux | 12 |
| Edge | 156 / 157 | Windows / macOS | 4 |
| Firefox | 159 | Windows / macOS / Linux | 3 |
| Safari | 27.1 | macOS | 1 |

Preserve the browser's normal UA shortened fields (such as Chrome's `0.0.0` and macOS's frozen version) and do not add tool names, random device models, extension tags, or custom suffixes. "Common" refers to the standard UA format of major browsers, and does not mean that the usage proportion of these 20 items in the target site has been measured; the browser type and version can still be read from the UA.

Format and version reference:

- [Chromium UA Reduction](https://www.chromium.org/updates/ua-reduction/)
- [Chrome stable version release record](https://chromereleases.googleblog.com/search/label/Stable%20updates)
- [Edge UA format](https://learn.microsoft.com/en-us/microsoft-edge/web-platform/user-agent-guidance)
- [Edge stable version release record](https://learn.microsoft.com/en-us/deployedge/microsoft-edge-relnote-stable-channel)
- [Firefox UA format](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/User-Agent/Firefox)
- [Firefox 159 Release Record](https://www.firefox.com/en-US/firefox/159.0/releasenotes/)
- [Safari 27.1 Release Notes](https://developer.apple.com/documentation/safari-release-notes/safari-27_1-release-notes)

- Go selects once for each HTTP logical request; WebFetch reselects for each tool call, and reuses the same value for redirects, proxy requests, and direct connection retries after failure.
- The Python script is selected once every time it is run, and the same value is reused for entry, concurrent resource downloads and retries; when `fetch()` is called independently, each call is selected separately.
- `ARTEX_HTTP_USER_AGENT` overwrites the random value when it is not empty and legal; leaving it blank, only spaces or illegal values returns to the random pool. Go uses a system-encrypted random source; if the random source fails, the first non-empty valid sample in the pool is retained.
- Python's `--user-agent VALUE` takes precedence over environment variables, `--user-agent ''` is still explicitly omitted; UA (including null values) explicitly provided by custom HTTP tools/replayers also take precedence, retaining the control ability of the original request.
- Fixed values only accept printable ASCII, with leading and trailing spaces removed; control characters and non-ASCII values fall back to the random pool to prevent header injection.

The Go service uses the new configuration after restarting; Docker rebuilds the container after setting `.env`. Inherit the environment variable with the same name when running the Python template directly. The agent OPSEC prompt has been synchronized to avoid conflicts between old prompts and platform random policies; it will still stop when encountering exceptions such as speed limits, and will not change the UA to continue the current direction.

UA randomization does not synchronously change TLS, cookies, or other browser characteristics, and cannot guarantee that the client will not be recognized; third-party exit proxies may also rewrite request headers again.

## Other channels and boundaries checked

| Channel | Result |
|---|---|
| SDK Internet Search | norma's DDGS backend contains a fixed Firefox 128 browser UA, without an ARTEX / norma name; it is only sent to the search service, which is a dependent compatibility policy, has not been changed, and is not controlled by this environment variable. Brave/Tavily and DeepSeek searches did not find ARTEX exclusive UA. |
| Browser Automation / runtime_harvest.js | Inherit browser request headers; runtime forwarding copies captured request headers, no hard-coded ARTEX UA. |
| LLM Requests / Model List / JEV | No hardcoded ARTEX UA found; there may still be HTTP libraries, SDKs, service protocols and user-defined identifiers that do not apply the target traffic configuration. |
| MCP HTTP/SSE | ARTEX UA not found; explicit custom headers retained. The initialization protocol body still contains `clientInfo.name = artex`, which is the self-reported identity of the protocol for the MCP service configured by the user and will not be changed this time. |
| Webhook / Notification | No hardcoded ARTEX UA found; retain user-defined headers and client default behavior. |
| Installation Script | ARTEX UA not found; curl to get the Docker installation script still uses its native identity. External commands and user-created scripts are not taken over by this policy. |
| phpfinger | The repository does not contain its source code, and the default value cannot be verified; it needs to be configured through `--user-agent` in an independent tool. |

`X-Artex-Auth` in the server response is still used by the front end to identify the Basic Auth unauthenticated status, which belongs to the site's own response protocol to visitors; it is not a request header sent to the target site. There are no changes to the protocol at this time, nor are there any commitments to eliminate server-side pages, APIs, TLS or other traffic characteristics.

## Regression verification

- Go: Check real HTTP line headers, random sample selection / fixed value override / explicit null value, proxy and failed direct connection retry, redirection, CA trust, static resource limit, HTML / RECON parsing, agent session registration, custom tool / replayer override, self-updating query and download and agent recording.
- Python: Local HTTP service validation defaults to random/environment variables/CLI overrides/explicit null values, illegal header values, redirects, cookie retention and product generation; does not access the real target.

Local command:

```sh
go test ./internal/httpidentity ./internal/webfetch ./enrich ./agent ./selfupdate ./traffic
go test ./server -run 'TestProbe|TestRepeater|TestRunHTTPTool|TestHTTPTool|TestTargetHTTPIdentity' -count=1
go test -race ./internal/httpidentity ./internal/webfetch ./enrich ./traffic
python3 -m unittest discover -s skills/api-recon/scripts -p 'test_*.py' -v
```

The above special regression, Go race check and Python 3 tests all passed. The regression after pool expansion also examines exactly 20 unique samples, item-by-item selection, and sample consistency between Go and two Python templates.

2026-11-11 Using the local PostgreSQL provided by the project, `go test ./... -count=1 -p 1 -timeout 180s` was executed in the newly created independent test library. The test library was deleted after use. The complete package did not all pass:

- `TestGraphOverviewExpandsAssociatedCompanyScope`, `TestCaptureApprovalLifecycle` of `agent` and `TestInterceptApprovalFilters`, `TestSideTaskArchiveVersions` of `db` failed; the same failure was reproduced in a separate copy of the original commit `17c2fc5` and in another newly created test library.
- When `server` is run for the first time, three use cases report `directory not empty` during the temporary directory cleanup phase, involving `TestInheritedActivityDetailAndRelationDeletion`, `TestTaskMetadataPatchReturnsRenameAndPin`, and `TestTaskMetadataPatchGlobalAssetSharing`, which are not UA assertion failures. When running the full `server` suite again in the newly created isolation library these 3 items pass, but `TestCoreTaskLifecyclePG` reports `expected goal nodes seeded, got 0`. The original submitted complete `server` kit passed; the modified complete `server` kit still did not receive a full green result.
