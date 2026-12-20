# Change log

Important changes of this project are recorded in this file, and the format refers to [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/).

## [Unreleased]

## [0.3.42] - 2026-12-20

### Bug fixes

- **The global agent abnormally pauses the task by mistake and interrupts the tool prompt incorrectly**: Remove the tool output keyword trigger and change it to the structured transport layer error determination; add detection merging (singleflight + cooling time), isolate according to the task agent route without interrupting the main dialogue, and accurately display the interrupt tool status.
- **`artex-perms` initialization container fails to start due to insufficient permissions (#291)**: Add the `DAC_OVERRIDE` capability to `artex-perms`, and fix the problem that the `0700` data directory `.artex-owner` mark cannot be read and written when newly installed or upgraded from v0.3.41.
- **Background loop idling and high-frequency library check when idle or viewing historical tasks (#290)**: Stop the planner/worker loop after the task enters the final state, start the recovery and switch to view the paused/final state tasks, no longer start the loop, and determine the task status before looping to parse the LLM, while adding cache for agent and agent pool configuration queries.
- **Transparent proxy gateway MITM forwarding loses original destination address and port (#288)**: Keep the original transfer destination `origIP:dstPort`, no longer re-resolve DNS as `Host`/SNI or lose non-standard ports when forwarding HTTP/HTTPS traffic.
- **Script review in sandbox mode cannot read the `/workspace` path (#294)**: Safely map the container `/workspace` script path back to the host workspace through the restricted host root directory (`os.Root`) to avoid frequent manual approval and maintain anti-symlink/path crossing isolation.

### Function changes

- **Remove 2026 Annual Summary Report**: Clean up the back-end aggregation logic, HTTP interface, front-end pop-up export and international copywriting related to the 2026 Annual Summary Report.

### Upgrade instructions

- For Docker deployment, please execute it in the host deployment directory: `./update.sh --upgrade --tag v0.3.42`.
- **Non-git deployment** must first overwrite the local file with `docker-compose.yml` of v0.3.42 (including the `DAC_OVERRIDE` fix of `artex-perms`), and then execute the above upgrade command.

## [0.3.41] - 2026-12-16

### Security fixes (sandbox escape, strongly recommended to upgrade)

Repair a complete exploit chain that can escape from the task sandbox to the host root: the agent obtains the control plane container root through the interactive shell in the control plane process, then uses the symbolic link mounting of docker-socket-proxy to bypass any GID exec, and finally creates a privileged container to control the host.

- **The control plane no longer gives the agent a local shell**: In Docker sandbox mode, interactive shell tools such as `shell_open` / `shell_send` executed within the control plane process are no longer injected, and `Monitor` automatically injected by the SDK is disabled through session-level `DisallowedTools` (this policy takes effect before bypass mode).
- **docker-socket-proxy mount verification and resolution of symbolic links**: The bind source is level-by-level `Lstat` under `ARTEX_HOST_DATA_DIR`, rejecting symbolic links, non-existent paths and files that do not match the type; `docker-socket-proxy` needs to read-only mount the data directory (compose has been configured, and the read-only traversal capability `DAC_READ_SEARCH` is granted).
- **docker-socket-proxy only allows fixed sandbox users**: container creation and exec only allow `ARTEX_SANDBOX_USER` (default `1000:1000`), and no longer accept any non-zero uid/gid (such as borrowing the host docker group GID).
- **File tools changed to kernel-level directory constraints**: Read, Write, Edit, MultiEdit, LS, Glob, and Grep in the sandbox/task workspace are all executed by `os.Root`. Symbolic links preset in the sandbox or replaced by race conditions cannot allow the control plane to read and write files outside the workspace (previously `Grep` could read `jwt.key` through symbolic links). Attachment copying and attachment reading are also changed to `os.Root`.
- **Control plane direct connection outbound execution SSRF policy**: WebFetch (direct connection fallback without proxy or proxy failure) and custom HTTP tool without proxy configuration, verify the resolved IP according to the SSRF rules of the recording proxy on a per-connection basis, covering redirection and DNS rebinding.
- **Child processes no longer inherit infrastructure credentials**: Removed `ARTEX_PG_DSN`, `ARTEX_DOCKER_PROXY_TOKEN`, `ARTEX_GATEWAY_TOKEN`, `POSTGRES_PASSWORD`, `ARTEX_PG_APP_PASSWORD` from the child process environment of local Bash, local MCP stdio, custom command tools.

### Defense in depth (deployment changes)

- **Control plane container runs as non-root**: `artex` service runs as `ARTEX_RUN_AS` (default `1000:1000`, must be consistent with `ARTEX_SANDBOX_USER`), and enables `cap_drop: ALL` and `no-new-privileges`; add one-time service `artex-perms` and add `./data` and `./skills` before starting The owner of the directory is migrated to this user (the data directory is only migrated as a whole when the owner changes). `/app` in the image belongs to `1000:1000`, and the "one-click update" of the page can still be used.
- **Postgres application account changed to non-super user**: Add one-time service `postgres-roles` to create non-super user `ARTEX_PG_APP_USER` (default `artex_app`), and transfer the table, sequence, view, function and type owner under public to it; the control plane only takes the DSN of the account, and the super user password no longer enters the control plane container. The `pg_dump` of the snapshot backup is changed to `--no-owner --no-privileges`.

### Upgrade instructions

- For Docker deployment, please execute it in the host deployment directory: `./update.sh --upgrade --tag v0.3.41`. `update.sh` automatically generates `ARTEX_PG_APP_PASSWORD` in `.env`.
- **Non-git deployment** must first overwrite the local files with v0.3.41 `docker-compose.yml`, `update.sh`, and `scripts/deploy-lib.sh`, and then execute the above upgrade command; when only updating the image and using the old compose, the above deployment layer protection will not take effect.
- The first startup will change the owner of `./data` to `ARTEX_RUN_AS` (usually corresponding to the user with uid 1000 on the host).
- For deployments that have run untrusted tasks, after upgrading it is recommended to rotate `POSTGRES_PASSWORD`, `ARTEX_DOCKER_PROXY_TOKEN`, `ARTEX_GATEWAY_TOKEN` in `.env`, and delete `data/jwt.key` and let it regenerate (all login sessions will be invalid).

## [0.3.40] - 2026-12-15

### Bug fixes

- **Export evidence ZIP missing task screenshots (#279, PR #280)**: When the exporter parses `findings/screenshots/...` in the report, it also looks under `data/tasks/*/` in addition to the session directory, and the screenshots produced by the task are no longer missing from the ZIP.
- **Markdown ZIP Chinese file name is garbled (#234, #226, PR #211)**: The vulnerability report file name is truncated according to UTF-8 character boundaries. Multi-byte characters are no longer cut off, causing the zip to lose the UTF-8 flag and the entire string of garbled characters after decompression.
- **Source code installation `cp: server/webui/dist: No such file or directory` (#142, #117, PR #219)**: `install.sh` creates a directory before copying the front-end product.
- **Sandbox fails to start on Docker 25+ (#283, PR #267)**: The built-in Docker client uses Engine API 1.44 by default (1.43 is rejected starting with Docker 25), and can be overridden via `ARTEX_DOCKER_API_VERSION`.
- **Task/agent behavior fix**: The worker system prompts to inform the wall clock budget of this round (PR #268); the quality rules for goal disassembly are changed to be built-in code and are not lost when editing the prompt word (PR #266); record the reasons for the exhaustion of the intention (number of steps / wall clock / ending interruption) and display it to the planner (PR #261); refuse to use the overall goal or task description as a sub-goal (PR #259); `set_goals` The same target is no longer written repeatedly (PR #249); the seed intent is changed to describe the first step of reconnaissance instead of the entire target (PR #258); when writing reports, the vulnerability row ID is compatible and an error is reported if none of them match (PR #256); `wget` trusts the packet capture agent CA in local mode (PR #255).
- **Tool Process Cleanup (PR #248)**: Clean up the descendant processes that call `setsid` out of the process group when canceled/timed out.

### Function optimization

- **Dashboard and tool history query download (PR #265)**: Tool history is paged to get the ID first and then associated with the results. The count and asset type statistics are merged and cached for 5 seconds. The list page pauses polling in the background tab; two partial indexes of the `activity` table are added.
- **Task details display triggered agent sessions (PR #254)**: Triggered sessions such as supervisor / verifier / reporter record the tasks they belong to, and are listed in the session tab of task details.
- **Reproducible front-end build (PR #123)**: Fixed `BUILD_ID` (the short hash of the current submission is taken by default and can be overwritten with `ARTEX_BUILD_ID`; fallback to `artex` when there is no `.git`; the coverage value is limited to letters, numbers, dots, underscores and hyphens), and the front-end products built repeatedly by the same submission are consistent byte by byte, which facilitates reconciliation with the source code.

### Upgrade instructions

- For Docker deployment, please execute in the host deployment directory (including `update.sh` and `docker-compose.yml`):
  - `./update.sh --upgrade --tag v0.3.40` (If you need a proxy, you can add the proxy environment variable in front of the page generation command)
- The first startup will create two indexes on the `activity` table. If the amount of historical data is large, the startup will take more time.
- When the host Docker is earlier than 25 (Engine API is lower than 1.44), please set `ARTEX_DOCKER_API_VERSION=1.43` in `.env`.

## [0.3.39] - 2026-12-09

### Function optimization

- **The "Version and Update" host upgrade command explicitly brings the latest official version `--tag`**: The host upgrade command generated under Docker deployment no longer omits the target version when `ARTEX_TAG` is empty or `latest`, but uniformly uses the latest official version that the program has queried from GitHub (normalized to the `v` prefix, and does not reuse `.env` old tags in the file, do not hard-code the version number), and generate `./update.sh --upgrade --tag vX.Y.Z` (the `HTTP_PROXY` / `HTTPS_PROXY` / `ALL_PROXY` environment variables are automatically spelled in when configuring the update agent and support one-click copying). When the latest official version number has not been found, the version number will not be fabricated, and the copyable upgrade command will not be displayed for the time being. It will be displayed after the query is completed. The security boundary of only generating fixed upgrade commands and not opening the web page to execute arbitrary commands on the host will continue to be maintained, and corresponding front-end unit tests will be added.

### Upgrade instructions

- For Docker deployment, please execute in the host deployment directory (including `update.sh` and `docker-compose.yml`):
  - `./update.sh --upgrade --tag v0.3.39` (If you need a proxy, you can add the proxy environment variable in front of the page generation command)

## [0.3.38] - 2026-12-08

### Function optimization

- **Docker upgrade skips pulling unchanged images based on remote manifest summary**: `scripts/deploy-lib.sh` first compares each deployment image (`artex`, `artex-gateway`, `postgres` and `ARTEX_SANDBOX_IMAGE`) when executing `./update.sh --upgrade` Sandbox image) remote manifest summary and local image summary; if the summary is consistent, skip pulling the image, and only execute `docker pull` when the summary changes, the local machine is missing, or cannot be checked. When only changing `docker-compose.yml`, `update.sh`, `scripts/deploy-lib.sh`, firewall scripts or `.env` templates, the unchanged image will no longer be downloaded repeatedly, and the containers that need to be updated will still be rebuilt according to the new configuration; `--skip-pull` parameters will be retained and `scripts/deploy_test.sh` regression testing will be completed.
- **Docker host upgrade guidance and agent integration on the "Version and Update" page**: Under Docker deployment, promote "Execute complete upgrade command in the host deployment directory" to the main operation (clearly prompt to execute in the host deployment directory, do not enter the running container), press `.env` to automatically generate `ARTEX_TAG` or bring `--tag` The upgrade command (gives a stagnation reminder for the hard-coded version number); the update agent is directly used and editable in the same area, and a fixed upgrade command with agent environment variables is generated in real time and supports one-click copying (any host Shell execution channel is not opened); the button that originally only replaced the main program is retained and reduced to a secondary operation, and its instructions for not updating the agent, gateway, and sandbox image are continued.

### Upgrade instructions

- Starting from this version, for Docker deployment, please perform a complete upgrade in the host deployment directory (including `update.sh` and `docker-compose.yml`):
  - When `ARTEX_TAG` in `.env` is `latest` or left blank: `./update.sh --upgrade`
  - `.env` in `ARTEX_TAG` When the specific version number is hard-coded: `./update.sh --upgrade --tag v0.3.38`

## [0.3.37] - 2026-12-08

### Bug fixes

- **HTTP Basic Auth is compatible with gateway policy synchronization/upgrade health check (#244)**: Release the `/api/internal/*` internal interface that already has independent token authentication from the outer HTTP Basic Auth access control (first clean the path to prevent traversal bypass), while keeping the Basic Auth access control of the rest of the site's routes unchanged, fix the problem of `artex-gateway` policy synchronization continuing 401 after turning on Basic Auth; `scripts/deploy-lib.sh`'s `wait_for_health` recognizes the HTTP 401 returned by `/api/health` as the service is ready (continues to reject 403/5xx/timeout) to avoid triggering a 60-second false rollback when executing `update.sh` after Basic Auth is turned on.
- **Post-upgrade `docker-socket-proxy` DNS resolution and internal network self-healing (#242)**: Explicitly declare `artex-internal` alias for `docker-socket-proxy` in `docker-compose.yml` with `/_ping` health check with token check, and have `artex` in `docker-socket-proxy` Start after it is ready (keep the existing authentication and sandbox restrictions from being relaxed); `scripts/deploy-lib.sh` automatically detects the network drift of the old fixed label and `artex-internal`/agent container, and after the upgrade, `docker-socket-proxy:2375/_ping` connectivity is measured from the `artex` container, and it automatically rebuilds, repairs and cleans up the legacy orphan network when abnormal; adds a short retry of sandbox reconciliation when the main service starts.
- **Task-level temporary directory is isolated from the local running site (#239)**: Create an independent private `.tmp` directory for each task/conversation, and pass the deduplicated `TMPDIR` / `TEMP` / `TMP` / to Bash, background commands, custom script tools and stdio MCP `ARTEX_TMPDIR`; The built-in file tools (Read/Write/Edit/MultiEdit/LS/Glob/Grep) in local mode are strictly limited to the task/session root directory and intercept symbolic link escapes; the Docker sandbox container explicitly sets `TMPDIR` / `TEMP` / `TMP=/tmp` to ensure that task A cannot read the temporary files of task B.
- **Task list and full table list interface server-side paging (#237)**: `GET /api/tasks` supports server-side search, status/category filtering, sorting and paging (aggregation of indicators by page scope, old calls without paging parameters will return to the homepage by default and maintain compatible structures, and will not become an empty list); synchronized for `GET /api/conversations`, `GET /api/schedules` and `GET /api/companies` (retaining old call naked array compatibility) completes server-side paging, and accesses paging pull in the front-end of tasks, dashboards, scheduled tasks, conversations, enterprise assets and vulnerability dialogues.

### Upgrade instructions

- For Docker sandbox deployment involving changes to `docker-compose.yml` and `scripts/deploy-lib.sh`, it is recommended to execute it in the host deployment directory:
  - **git clone deployment**: `git pull --ff-only && ./update.sh --upgrade --tag v0.3.37 --skip-git-pull`
  - **Non-git deployment**: synchronize `docker-compose.yml`, `update.sh`, `scripts/deploy-lib.sh`, `scripts/artex-sandbox-firewall.sh` of `v0.3.37` and then execute `./update.sh --upgrade --tag v0.3.37 --skip-git-pull`

## [0.3.36] - 2026-12-07

### Security reinforcement

- **Docker agent authentication and minimum privilege reconstruction (#235)**: Remove the unauthenticated `tecnativa/docker-socket-proxy` and instead reuse the built-in `artex docker-proxy` service in the control plane image (only join the `artex-internal` internal network, do not map ports to the host, `cap_drop: ALL`, `no-new-privileges:true`, `read_only: true`). All Docker API requests are forced to verify the shared key `X-Artex-Docker-Token`, only the minimum set of interfaces actually used by the ARTEX sandbox life cycle are released, strict structure verification and reserialization are implemented for container creation and command execution request bodies (forcing non-root, managed naming and labels, prohibiting privileges/host namespace/any path mounting), and unused images, restarts, information and the entire set of `POST`/`EXEC` are released.
- **Sandbox to internal network deep isolation and host upgrade automation**: The main service automatically resolves the internal service IP and `artex-internal` network segment and synchronizes it to the packet capture agent and `artex-gateway` (explicitly blocking access to the internal network segment before the `ARTEX_GW_FWD` release rule); `install.sh` and `update.sh` are automatically generated `ARTEX_DOCKER_PROXY_TOKEN`, intercepts legacy unauthenticated agent orchestration, automatically handles legacy internal network migration and automatically writes `scripts/artex-sandbox-firewall.sh` host firewall rules after installation/upgrade/rollback.
- **Secure upgrade guide for old agent host**: If an old user upgrades the main program through the "One-click Update" on the page but has not yet switched to the certified agent on the host, the console will automatically pop up a prompt pop-up window (and a permanent prompt on the "System → Sandbox Container" page) to provide two sets of git/non-git one-click copy upgrade commands; the prompt will automatically disappear after the host executes `./update.sh --upgrade`.

### New features

- **2026 ARTEX Annual Summary Report (#229)**: Added pure counting annual summary (`GET /api/reports/annual?year=2026`, `POST /api/reports/annual/seen`), directly aggregated by the PostgreSQL server to 2026 full-year vulnerability results, number of consecutive active days, most productive month, effective exploration time, asset coverage, tools/Skill/LLM Token With cache hit rate and total number of optional traffic records, **does not include any domain name, IP, company name, task name or vulnerability title**.
- **8-screen contrasting color review and local high-definition image storage**: The console has added an 8-screen page-turning annual summary pop-up window (supports Chinese and English, keyboard page turning and the top bar "2026 Summary" permanent review entrance), the browser's native Canvas 2D sharing card studio is built into the last screen, and supports **Contrast Color Pop/Dark Night Glass/Geek Terminal** 3 skins × **Horizontal version 16:9 / Vertical version 9:16** 2 Save 2x HD PNGs and pure count Markdown summaries locally with one click. Instances with 2026 data will automatically pop up once after completing the upgrade (the server persists the read status, and automatically politely allows the host agent security upgrade pop-up window to not overlap). Instances with empty data will be silent and not disturbed.

### Upgrade instructions (must read for Docker sandbox deployment users)

- This version includes `docker-socket-proxy` certification hardening and host firewall rule changes. **You cannot replace the agent container or write to the host firewall by simply clicking "One-click update" on the page**. Please execute the following command in the original deployment directory of the host to complete the entire upgrade at once (retaining all data):
  - **git clone deployment**: `git pull --ff-only && ./update.sh --upgrade --tag v0.3.36 --skip-git-pull`
  - **Non-git deployment**: First synchronize `docker-compose.yml`, `update.sh`, `scripts/deploy-lib.sh`, `scripts/artex-sandbox-firewall.sh` of `v0.3.36` and then execute `./update.sh --upgrade --tag v0.3.36 --skip-git-pull`

## [0.3.35] - 2026-12-04

### Core architecture highlights (containerized sandbox and transparent proxy gateway)

- **Task/session-level container sandbox isolation (`artex-sandbox`)**: Each task and session runs Bash, scripts and Playwright browser in an independent non-root Docker container; the master manages the container through `docker-socket-proxy` minimum privileges, the sandbox bridge disables inter-container communication (`enable_icc=false`), and supports memory/CPU/PIDs/SHM quotas and idle/completion automatic shutdown.
- **Full-traffic transparent proxy gateway (`artex-gateway`)**: Uses TUN + gVisor netstack (including policy routing self-healing) to uniformly take over the sandbox TCP / DNS / UDP / ICMP traffic at the host network layer, and hard-block the sandbox's direct connection to the external network NAT; after enabling the proxy or proxy pool, it will automatically forward the original TCP and DNS-over-TCP through the upstream proxy, and block direct UDP/ICMP by default to prevent leakage of the real exit IP.
- **Agent pool and single-container level routing control**: Supports scheduled rotation of the agent pool, health check cooling, failover, and automatic pause and continuation of the entire pool exception, and supports independent setting of exit policies according to the task/conversation/scheduled task container dimensions (inheriting the global agent pool, binding designated agent nodes, custom agents, or direct connection).

### New additions and improvements in this version

- **Host sandbox upgrade command improvement and old arrangement interception**: Sandbox container page and system settings sandbox card are displayed separately in local mode. **git clone deployment** (`git pull --ff-only && ./update.sh --upgrade --tag <version> --skip-git-pull`) and **non-git deployment** (automatically back up the old `docker-compose.yml` and synchronize the corresponding version arrangement and script) two sets of one-click copy commands; `scripts/deploy-lib.sh` adds `validate_sandbox_compose` verification and intercepts missing `docker-socket-proxy` / Legacy 2 of `artex-gateway` / `ARTEX_SANDBOX_MODE` serves `docker-compose.yml` and synchronizes backups and rollbacks of `docker-compose.yml` in the deployment snapshot.
- **Shell script automatically switches between Chinese and English according to the system time zone**: `install.sh`, `update.sh`, `scripts/deploy-lib.sh`, `start.sh`, `build.sh`, `dev.sh`, `reset-password.sh` automatically selects Chinese or English output according to the host time zone (Greater China time zone outputs Chinese, other time zones output English, and supports `ARTEX_LANG=zh|en` explicit override).
- **Update pop-up window and release note optimization**: The "Single Container Edition → Sandbox Isolated Edition" non-rollback prompt in the system settings "Version and Update" pop-up window is changed to only be displayed in Docker non-sandbox mode to avoid users who are already sandbox isolated versions from seeing misleading prompts during subsequent regular upgrades; the GitHub Release workflow automatically extracts the corresponding version notes of `CHANGELOG.md` and attaches them to `artex` / `artex-gateway` / `artex-sandbox` Three sets of multi-architecture image information.
- **Sandbox Image Slimming (`artex-sandbox`)**: Change to copy the Node.js runtime from the official `node:22-bookworm-slim` (NodeSource header files and gnupg are no longer introduced), replace the Xvfb/Mesa/LLVM/multilingual fonts pulled in by `playwright install --with-deps` with the Chromium minimum runtime + Chinese fonts, skip the unused `chromium-headless-shell`, and crop WidevineCdm and non-Chinese and English language packages and clean npm cache; uncompressed volume is about 2.38 GB → 1.29 GB (-46%), compressed volume is about 614 MB → 339 MB (-45%), Playwright MCP / CLI screenshots (including Chinese pages) are verified to be normal.
- **Fix the external inaccessibility when the deployment directory is named `ARTEX`, and the upgrade health check returns 403 and automatically rolls back**: The main service is connected to both the internal network and the sandbox network, and Docker selects the default network and port publishing target in alphabetical order of network names; `artex_artex-internal` automatically generated by compose is ranked after `artex-sandbox`, resulting in `8787/8788` Forwarded to the sandbox bridge - access from other machines times out, host local access (`update.sh` health check, `artex-gateway` policy synchronization) is misjudged as a sandbox source and returns 403. The internal network is now fixedly named `artex-internal` (always ranked before the sandbox network), and a warning is given when the customized `ARTEX_SANDBOX_NETWORK` is ranked first; as a safety net, the main service automatically reads all gateway addresses (IPv4/IPv6) of the sandbox network when it starts and no longer treats it as a sandbox source. There is no need for users to modify any configuration.
- **Automatic detection of sandbox network segment conflicts**: `install.sh` / `update.sh`. Before creating a sandbox network, check whether the default network segment `172.30.0.0/16` overlaps with the local network card, routing (including VPN) or other Docker networks. In case of conflict, the free alternative network segment (from `10.230.0.0/16`) will be automatically used and written `.env`; The existing sandbox network uses the original network segment, and the network segment manually specified by the user remains unchanged; `artex-sandbox-firewall.sh` reads the actual network segment directly from Docker when the network segment variable is not set.
- **Fixed the rollback error after failing to upgrade from an old version without a gateway**: When there is no gateway image in the snapshot, the rollback will use the existing target version of the machine, `latest` or any local `artex-gateway` image in turn, and `--no-build` will be added to the rollback startup. `Dockerfile.gateway` will no longer be built because the snapshot tag cannot be found.
- **`update.sh` automatically switches to the new script after pulling the new code**: The script and `scripts/deploy-lib.sh` were read into the memory before `git pull`. In the past, after pulling to the new version, this upgrade was still executed according to the old logic; now if there are changes in these two files after pulling, the new version of the script will be automatically re-executed (with original parameters, skipping the second pull, and no loop). The old `update.sh` that comes with v0.3.32 and earlier versions cannot be retroactively modified. After pulling the new code, it will stop at the compose verification point and prompt "Please run `./update.sh --upgrade` again." The second run will use the new script to complete the upgrade.

## [0.3.34] - 2026-12-04

### New additions and improvements

- The sandbox container page and the settings page sandbox card have added a host upgrade guide in local mode: display the one-click copy command of `git pull` and `./update.sh --upgrade --tag <version>`, indicating that the web page update only replaces the main control program in the container, and the prompt card is automatically hidden after switching to Docker sandbox mode.
- An English version [README_EN.md](README_EN.md) has been added to the warehouse homepage (the Chinese version is `README.md` by default and supports top switching), and the chain reaction "Open Source Guardian Plan" description and application link are added before the screenshot preview.

## [0.3.33] - 2026-12-04

### New additions and improvements

- Container-level sandbox isolation and full-traffic transparent proxy gateway (#217, #218): Workers and dialogue tools are executed in independent non-root Docker containers (`artex-sandbox`) by default, and independent transparent gateways (`artex-gateway`, TUN/gVisor netstack + 15 seconds policy routing self-healing) uniformly take over the sandbox TCP/DNS/UDP Traffic and export blacklists support task/conversation/scheduled task routing to designated agents or agent pools at container granularity.
- Unify Docker deployment into a single sandbox isolation architecture: remove the single container version image and dual version maintenance branch, the upgrade script (`install.sh` / `update.sh`) supports automatic calibration of old version workspace permissions and automatic snapshot rollback; the settings page upgrade button adds a `Single container version(standalone)→ Sandbox Isolated Edition(sandbox)` migration and non-rollback security prompt pop-up window.
- Scheduled task calendar workbench and `@schedule` / `@task` dialogue reference: Reconstruct scheduled tasks into a month/week/day/year multi-view interactive calendar (month view swim lane, week/day fixed scrolling time grid, year view pop-up layer and server clock), support direct reference of tasks and scheduled tasks in the dialogue for arrangement.
- Modular upgrade of dashboard and settings page: new vulnerability, container environment and life cycle trend charts are added to the dashboard; the settings page is split into modular configuration cards by category; the discovery page restores the scrollable packet viewer and optimizes toolbar wrapping.

### Fix

- Fixed sandbox command output truncation, scan dial slot leakage, TCP/53 false positives, conversation sandbox status display misalignment and `spawn_task` polling issues, and added an abnormal traffic storage switch.

## [0.3.32] - 2026-11-27

### New additions and improvements

- Vulnerability merging is changed to be automatically judged and completed directly by AI (#189): Cancel the manual check and recommended steps to be confirmed, deactivate the `suggest_finding_merge` tool and remove the "suspected duplicate grouping · pending confirmation" manual confirmation card; Reporter directly merges or remains independent based on root cause evidence, and the `complete_finding_case_review` acceptance conclusion converges to `merged` / `independent`. The "Discovery" tab of the discovery page and task details provides a one-click "AI automatic merge" entrance. `POST /api/exploration/finding-case-review` supports automatic batch queuing and sorting by filtering/task without the need to manually input `finding_ids`.
- Enable screenshots and evidence-related settings by default and fix the Playwright MCP screenshot failure in the container (#188): enable browser screenshots, screenshot time stamps, Agent automatic binding traffic and automatic recording of task intelligence by default when not explicitly saved (retaining the user's manual shutdown value); automatically complete `--browser chromium`, align the Dockerfile browser installation version, prioritize local `playwright-mcp`, and align the stdio MCP working directory to the current session/task directory.
- Added vulnerability manual notes and editing functions (#198): Extended `PATCH /api/exploration/findings/{id}` to support modification of title, classification, severity, status, summary, evidence, report and notes; added note card and editing pop-up window on the vulnerability details page, discovery list and task discovery tab display note preview, notes are synchronized into full-text search, task archiving and Markdown/CSV/JSON export.
- Support in-place recovery and continued booting of closed or suspended tasks (#196): Added `resume_task`, `set_task_goals`, `add_task_intent` orchestration tools and `POST /api/tasks/{id}/resume` (including MCP `resume_task`) to resume suspended tasks or reactivate final tasks by adding targets/intents while retaining the original task map, vulnerability and asset context.

### Fix

- Limit the memory usage of ARTEX containers and tools (#194): Compose default configuration is 4 GiB memory, container swap is disabled, 512 processes/threads (supports `.env` coverage); front-end/back-end Bash, custom commands and Python scripts are unified to access tool resource protection (default 2048 MiB / 120s), Linux can be entrusted to cgroup v2 Go down kernel limits and roll back process tree sampling under regular containers; `/api/system/metrics` adds container and tool limit information.
- Fixed the performance problem of interception approval list full history polling and full table `COUNT(*)` (#186): Added partial coverage index and lightweight interface `GET /api/intercept/pending/summary`, large table paging uses directory approximate estimation or bounded counting, the front end is unified changed to lightweight polling and supports hidden tab pause and anti-reentrancy.
- Fixed an issue where OpenCode Go usage window exhaustion did not trigger multi-account rotation (#184): Added `GoUsageLimitError`, `usage limit reached`, `usage_limit_reached` flags in quota exhaustion recognition.
- Fixed an issue where task archive packaging encountered an error and was interrupted when it encountered non-ordinary files such as Unix Domain Socket (#199): the packaging phase skipped special entries of non-directories and non-ordinary files and recorded path logs.

## [0.3.31] - 2026-11-23

### New additions and improvements

- Added one-click backup and migration (#160): Download a single backup file containing database, task workspace, session, traffic, evidence, archive package, MITM certificate and skills in the system configuration, and upload and restore it in another instance. During recovery, the backup is verified first and then replaced as a whole during restart; the original data is retained when the database replacement fails, and the file replacement is continued at the next startup after an interruption.
- Added native Google Gemini API (`gemini`) protocol support (#170): it can be directly connected to Google AI Studio or native compatible gateway, supports streaming and non-streaming calls, automatic base URL normalization and model list pulling, and completes the corresponding configuration instructions in the settings page and type definition.
- Added one-click cleaning function for discovered page historical vulnerabilities (#157): Supports pressing the "All/Current filtering/Checked" range to delete vulnerability records and their source exploration nodes, retest records and merge relationships through `DELETE /api/exploration/findings` atomic deletion. Automatically intercept and return 409 when archiving or soft deletion tasks are hit.
- Support Worker concurrency for hot updates of running tasks (#171): task details can be set to 0 (following the global) or 1–50; global work concurrency and Worker pool changes will be synchronized to tasks that follow the global. The expansion will immediately replenish the workers, and the reduction will wait until the current intention is completed and then exit without interrupting the work being executed; the details show the actual number of surviving workers and the target number. The configuration is persisted and will be used during restart and recovery.
- `PATCH /api/tasks/{id}` adds `worker_count`; the task interface returns `worker_actual_count` (survival pool cycle, including Workers waiting for shrinkage) and `worker_target_count` (number of valid targets), which are distinguished from `in_flight` (number of targets in execution).
- Updated README to add ChainReactors brand logo, upstream `Autumn-27/ARTEX` branch description and commercial licensing and contribution agreement tips.

### Fix

- Fixed the problem that running tasks still use the old Worker pool model configuration (#141): Even if the concurrency number and slot name remain unchanged, saving the new profile binding will replace the running Worker; the idle Worker with the old configuration unavailable will exit immediately, and the executing Worker will switch after completing the current intention, and the new intention will no longer be claimed by the old binding. The task model chain does not override explicit Worker pool binding, and historical blocked intents are not automatically rerun.
- Fixed the issue where the request repeater (Repeater) re-parses the original request target and normalizes the URL (#163): the front-end and back-end split the scheme/authority and the original request-target to avoid automatic percent sign encoding of special characters in the query string or folding of the `../` path segment.

## [0.3.30] - 2026-11-14

### New additions and improvements

- Added MCP server: external agents can view tasks and vulnerabilities, create tasks, pause/resume tasks and supplementary prompts through `/mcp` (Streamable HTTP). Provides access token permission scope, enterprise restrictions, task quotas, validity period and revocation, as well as call auditing, source IP/CIDR whitelisting and trusted proxy configuration. Off by default; this endpoint uses standalone access token authentication and does not use HTTP Basic Auth.
- Unified outbound HTTP request identification: Go requests with two Python collection templates are randomly selected from 20 standard desktop browser User-Agents, environment variables and explicit request header overrides are preserved, and redirects and retries of the same request reuse selected values. This change only involves HTTP request headers.

### Fix

- In addition to matching the original tool input JSON, command interception also matches the decoded nested string value, fixes the problem that newlines, tabs, and escaped quotes cause dangerous commands to be missed; retains the original JSON rules and the compatible behavior of non-JSON input.
- Upgrade `go-mitmproxy` v1.9.2 → v1.9.5, fix the null pointer panic when the upstream SOCKS5 handshake fails; return 502 when it fails, and trigger the proxy failure callback normally.
- Modify the copy command of the front-end build product in README to avoid directory nesting and create a target directory.

## [0.3.29] - 2026-11-11

### New additions and improvements

- Added optional "Stop without results": a check is made based on the actual running time, the number of independent vulnerabilities and the lowest level. If the standards are not met, it will automatically end and display "Stop without results"; pauses, queues and outside the planning window will not be timed, and the time will be restarted after resurrection. It is closed by default. The stop state reuses `timeout`, and the existing `on_task_timeout` trigger will still execute and may consume tokens.
- Added read-only file browsing for task details, which supports directory navigation, recent files, text and image previews, single file downloads and directory ZIP downloads; displays the title and status corresponding to the intended directory, and provides a Chinese and English interface.

### Fix

- No-result check and vulnerability writing are serialized, and the number of independent vulnerabilities is recalculated within the same transaction to prevent tasks that have reached the result requirements at critical moments from being accidentally stopped.
- When the bypass Q&A summary is empty, truncated, or too long, it will automatically retry once and break down the reasons for the failure; the failure summary will not be written to the cache, and the retry will count into the original number of calls, usage, and timeout limits.

## [0.3.28] - 2026-11-10

### New additions and improvements

- Added English interface and language switching, covering pages such as tasks, approvals, settings, notifications, and scheduled tasks, and unified the translation of commonly used statuses, dates, and error prompts.
- The traffic page displays the complete traffic ID and supports searching by ID and copying in the HTTP environment; Agent can directly use the ID to read existing traffic.
- Vulnerability statistics and lists use the same filtering conditions to distinguish between independent vulnerabilities and the number of original reported records.

### Fix

- When the Basic Auth session expires, authentication is restored on the current tab, preventing background requests from repeatedly popping up the browser authentication box, and retaining the application login status.
- Fixed English interface preview, coverage map life cycle and some page runtime errors, and added translatable error codes for authentication, outbound detection and other errors.

## [0.3.18] - 2026-10-12

### Approval review

- Added a new script review snapshot to provide the review model with the path, size, SHA-256 and source code of the direct reference script; when the snapshot is incomplete, manual review is forced.
- A new approval bypass question and answer session is added to support continuous questioning based on the approval context, and the bypass model cannot execute tools or change the approval status.
- Newly added full-text search of approval records, precise positioning of approval numbers, date range filtering and status, and judgment source combination filtering.
- Fixed the issues with cropping of the approval details script area, display of script expansion status, and chat layout issues after the bypass panel is closed.

## [0.3.17] - 2026-10-10

### Scheduled tasks

- Added calendar-style scheduled tasks, supporting creation, editing, starting, stopping, and deleting tasks according to time rules.
- The task list supports viewing the plan status and next running time, and supplements the planned task management page.
- Supports filtering scheduled tasks by date range, calendar running timeline and batch selection operations.
- Optimize the display of immediate run, pause source and status colors, and refresh the timeline after the plan status changes.

## [0.3.16] - 2026-10-09

### Access control

- Added optional HTTP Basic Auth access control, which can be configured in system settings, and fixed the problem of configuration persistence occupying request locks.

### Merge duplicate reports of the same vulnerability

- After generating an independent report, the Reporter will judge the same actual defect based on the candidate evidence of the same task, merge it when it is clear that there are duplicates, and submit manual confirmation suggestions when the evidence is insufficient.
- Added expandable vulnerability folders, unified reports, original grade distribution, independent vulnerability/report record statistics and merge history; each original report, evidence and traffic will continue to be retained.
- Supports manual sorting of selected history records, removal of members and prevention of automatic re-merging. Inherited tasks remain read-only.
- The unified report uses evidence version verification; the default unified report is exported, which can include the original sub-report. If it is not generated or expires, it will be clearly prompted and the raw materials will be retained.

## [0.3.15] - 2026-10-07

### Deployment and release maintenance

- Migrate to an independent `RuoJi6/ARTEX` warehouse, retaining the original submission history and branches.
- The online update source of the page is `RuoJi6/ARTEX`; GitHub Actions builds five platform packages and SHA256 verification files.
- Build Docker Hub image on native AMD64, ARM64 runner and verify program startup, database connection and embedded front end.
- After the two architectures are verified, the `v0.3.15` and `latest` images and corresponding packages will be released.
- Compose and deployment instructions use the image of this warehouse to supplement the migration method of retaining data in existing deployments.

### Interception

#### New features

- **New built-in interception rule "Delete class interface path"**: The previously built-in HTTP destructive rules only recognized the DELETE **method**, and the deletion interface of most applications can be triggered by GET/POST. Calls such as `curl 'http://t/api/user/delete?id=1'` will actually delete the target data. Now add a `deny` rule to cover `/delete /del /remove /unlink /erase /destroy` (the verb must be followed by a separator, `/delivery`, `/details`, `/delta` will not be blocked by mistake). Existing instances will also get it after upgrading, and can be deactivated or deleted in "System → Command Interception".
- **The token consumption of model approval can be viewed separately**: There was no independent measurement and attribution for approval calls before, so you can only guess how much it costs. Now it is measured separately. A new usage card is added under the "Model Approval" switch in "System → Command Interception" - five cumulative statistics of call times, input, output, cache read and write, plus a mini column chart of daily consumption in the past 30 days.

### Vulnerability push

#### New features

- **Vulnerability discovery supports pushing to IM**: Added "System → Notification Push" page, which can push scanned findings to six channels: DingTalk, Feishu, Enterprise WeChat, general Webhook, Telegram, and email**. Any number of instances of the same type can be configured, and each instance can independently set start and stop, current limiting and filtering rules.
- **Push timing is divided into two modes: real-time and summary mode**: in real-time mode, the messages are sent one by one; in summary mode, they are merged into one message according to the global cycle (default 30 minutes), and the number and level distribution of new additions are given at the beginning. If you want to do "high-risk real-time, other summary", you can create two channels and configure them separately.
- **Filtering rules support four dimensions**: lowest severity level, limited task/asset scope, vulnerability type keyword inclusion and exclusion (exclusion priority), and whether to accept changes in disposition status (default off). The message has a "View Details" button, and the target address is configured by the global "Return Address". If left blank, there will be no button.
- **Delivery history and manual resend**: Lists the status, number of attempts, failure reasons and channels of each delivery. You can filter by channel and status; failed items can be resent with one click (resending will clear the retry count).
- **Channel Credential Mask Echo**: Webhook address, signing key, Bot Token, SMTP password, etc. only echo the mask value with the tail number prompt; when submitting, return it as it is to indicate "no modification", and clear the input box to delete the field.

#### Fixed issues

> This section is the conclusion of a round of security audits after the first version of the function was completed. Each item was reproduced first, then repaired, and then regression tested.

- **Fix mask can be bypassed by "Change target address, keep credentials" (critical)**: Configuration merge will keep the original value in the library for "unmentioned keys", so just changing the address and avoiding the credentials will allow the server to send the real credentials in the library to any address, completely silently. It is now stipulated that once the target address changes, each credential field must be explicitly stated - give a new value, or explicitly leave it blank to indicate that it is no longer needed.
- **Fix markdown-based channels to zero-escape untrusted content**: The vulnerability title and summary come from the model output, and the asset URL comes from the scan result. The constructed title will be rendered as a clickable external link in DingTalk/Business WeChat/Feishu, and the image syntax will be pulled by the client during rendering and the reader IP will be leaked. Now unified single-line + markdown metacharacter escaping is performed, and the escaping occurs in the rendering exit of each channel rather than the shared title function.
- **Fix SSRF aspect of delivery address**: Previously, loopback, intranet, and cloud metadata addresses were all deliverable, but the first 200 bytes of the failed response body were entered into `last_error` and echoed by the delivery history, forming a semi-blind reading primitive. Now the defense is set in the **dial-up phase**, covering DNS rebinding, and rejecting cross-host redirection; loopback and link local addresses need to be explicitly set to `ARTEX_NOTIFY_ALLOW_LOCAL=1`, and RFC1918 private networks are still allowed (it is common for self-built SMTP relays in intranets).
- **Fix push credentials leaked via error message**: DingTalk’s `access_token`, Enterprise WeChat’s `key`, and Telegram’s bot token are all in the URL. When delivery fails, the complete URL will flow into `last_error`, delivery history, server logs, and front-end prompts. Now unified desensitization is performed, only `scheme://host` and the underlying cause are retained.
- **Fix the silent loss caused by the entire batch of tags being delivered after the summary message is truncated**: The truncated vulnerability is neither in the message nor in the failure list, but the delivery history shows success. Now it is changed to package by **whole message**, and only the ones loaded into this message are marked, and the rest are returned to the queue to wait for the next message to be continued without consuming the number of retries. The message header also indicates how many messages will be continued in the next message.
- **Fix the typo in the lowest level threshold that will cause the filter to fail silently**: `min_severity` is written as `hgih`. When this type of typo is written, the unknown level number is 0, and the judgment degenerates into constant truth. Users think that only high-risk vulnerabilities are accepted, but in fact all vulnerabilities are poured into the group. Now verify the value of the write path and list the optional values.
- **Fixed `rate_per_min = 0` (unrestricted) unreachable**: The writing library layer quietly changed the explicit 0 to the default value. The operator thought the current limit was released, but in fact it was still stuck. The default value is changed to the interface layer and the field is filled in by default.
- **Fix aggregation channel completely bypassing token bucket**: `rate_per_min` had no effect on digest mode before. The number of items received is now subject to both the current round's quota and the upper bound of memory.
- **Repair failure handling is judged based on the maximum number of attempts in the entire batch, and old deliveries are allowed to be placed in new deliveries**: An old delivery that has been retried twice will drag the new delivery in the same batch into failed, and the new vulnerability will be permanently lost if it is not used after one retry. The decision will now be made item by item.
- **Fixed the issue of unresolved snapshot deliveries in rollup batches being silently marked as successful**: such entries will be skipped by the rendering phase, but will be counted as successful along with the entire batch. Now explicitly fail and give the reason.
- **Fixed the issue where the number of items delivered in each round of a single channel may exceed the lease duration**: Under multi-instance deployment, rows with expired leases will be picked up again, sent repeatedly, and the number of attempts will be doubled. Now press "Lease/Single Timeout" to push back the upper limit of each round, and there are assertions to nail the relationship between these constants.
- **Fix Telegram truncation that may cut off HTML entities**: the truncation only avoids half tags, but does not avoid entity fragments such as `&amp`, and the parser may therefore reject the **entire** message. Both are now avoided.
- **Fix the mail channel to treat temporary SMTP failures as permanent failures**: Greylisting `450` This type of 4xx is a temporary rejection that should be retried later. Before that, it will be deemed dead. Servers with greylisting enabled will cause every push to fail after the first attempt. Now distinguished by the first digit of the response code, 4xx can be retried, and 5xx can permanently fail.
- **Fix that when submitting a nested structure, the mask literal will actually be written into the library**: Object fields like `webhook.headers` can only be masked or submitted as a whole. If the mask sentinel is inserted into the object, it will be saved as a real value, causing silent authentication failure. This commit is now explicitly rejected.

#### Design instructions

- **The transaction that writes the vulnerability only performs one blind INSERT**: `notification_events` and the vulnerability are written in the same transaction, and submission ensures that the two are atomically consistent. This INSERT deliberately does not read the channel table or run the user's filtering rules, and is wrapped by `SAVEPOINT` - otherwise a mismatched filter condition can abort the transaction and prevent high-risk vulnerabilities from being stored in the library.
- **Delivery uses lease acquisition instead of long transactions**: After `FOR UPDATE SKIP LOCKED` is acquired, the row is set to `sending` and `next_attempt_at` is pushed to the future as a lease. The database lock is not held during delivery; the row left by the process crash will be reacquired after the lease expires, and will be self-healing and will not be retried infinitely.
- **Current limit does not consume the retry budget**: First calculate the current round quota according to the token bucket, and then claim it according to this amount. In reverse order, the delivery blocked by the current limit will count one attempt in vain, and the three budgets will be exhausted after pure waiting and then fail.

### Test infrastructure

#### Fixed issues

- **Fix the permanent persistence of assets caused by the cleanup order of the company ICP attribution use case**: `defer d.Close()` is executed first when the function returns, followed by `t.Cleanup`, so the cleanup statements all fall on closed connections, and errors are discarded. The test assets and the company remain permanently in the library, and other use cases asserting by asset count fail inexplicably. Now instead of closing the connection, go to `t.Cleanup` and register it first, and at the same time make the cleanup failure visible.

### Traffic

#### New features

- **The traffic list supports content retrieval, path/status code/length filtering and column sorting**: filtering rows support filtering by **response content** (full text index), **path**, **status code** (exact value or bucketing such as `2xx`), **response length range**, the header can be sorted by time, status code, and response length, and the sorting preference is recorded locally. Two new indexes have been added, which will automatically take effect after the existing instance is upgraded; the query contract of the Agent tool has not been changed.
- **Add "Clear All" to the traffic list**: delete all traffic records at once (ignoring the current filtering), and clean up the historical host directories that are no longer recorded in the index. After clearing, do a full compaction and prompt how much space is actually released. Traffic evidence bound to the vulnerability exists in an independent evidence library and is not affected.

#### Fixed issues

- **Fixed the disk space not being released after deleting traffic**: `auto_vacuum` was not enabled when the index database was created, and the file never shrunk; the full-text index was `contentless_delete`, and `DELETE` only wrote tombstones without recycling the original postings - deleting traffic made the index larger (actually captured 6MB text → index 16MB, still 16MB after deletion). Now enable `auto_vacuum=incremental` in the new index library. After each deletion, full-text index merging and incremental recycling are performed in the background in blocks, gradually returning the space to the system (reduced to 104KB in the same scenario); recycling releases write locks between blocks without blocking traffic recording.

> Upgrade instructions: `auto_vacuum` can only be set when building the database, so **index libraries with existing instances are still in the old mode**, and incremental recycling is a no-op on it (a line of prompts will be printed when starting). After upgrading this kind of library, the growth of tombstone has stopped, and the occupied volume can be recycled once by using "Clear All" - that step will convert the library into incremental recycling mode, and daily deletion will take effect automatically thereafter.

### LLM

#### Fixed issues

- **Fixed the problem that the custom session header does not take effect on the "one-time LLM call" path**: target disassembly (round 0) and cold node compression are both one-time calls without the transcript store. There is no session id on the context, so the gateway side cannot read the header. For endpoints such as opencode zen that are missing headers and directly receive 400, the performance is "the 0th round fails, but subsequent planner rounds are completely normal." Now these two paths are explicitly linked to the session id that is stable by exploration, and by the way, the token usage can be correctly attributed to the corresponding exploration (which could not be remembered at all before).

### Tools

#### Fixed issues

- **Fixed the problem that the output truncation of MCP and custom tools does not take effect, and the entire large result is filled with context**: The return of MCP tools was not truncated at all before, and the HTTP custom tools always used the hard-coded 6000 characters instead of the upper limit of the session configuration due to the empty tool context being passed in. Now the two paths follow `actool.Capture`: truncated according to session `MaxOutputChars` (default 30000). When `ToolOutputDir` is configured, the full output is overflowed to the disk and only the beginning fragment and file pointer are left in the message.
- **Upgrade norma to v0.4.3**: The harness layer uniformly executes `CaptureOnce`, and any tool (including new ones added in the future) will no longer overflow the context due to missed truncation.

### Deployment

#### Fixed issues

- **Fixed the problem that activities cannot be streamed under reverse proxy deployment**: The SSE address was previously spelled as `${hostname}:8787` unconditionally. In the deployment reversed to 443, the page was loaded from `https://domain name/`, but SSE was pointed to port 8787, which is not open to the public network. This showed that the activity stream was repeatedly reconnected. Now distinguished by `NODE_ENV`: the default same origin for production, only `next dev` retains `:8787` to bypass Next.js' buffering of SSE; `NEXT_PUBLIC_SSE_BASE` overlay port is retained. README supplemented with reverse proxy deployment instructions.

### Discover

#### Fixed issues

- **Fixed the problem of no scroll bar after the asset list in the "By Asset" view overflows**: The outer card only gives `max-height` without determining the height. The percentage height of the scroll viewport cannot be parsed, so when there are many assets, the list either breaks the card, or is truncated and cannot be scrolled. Now the height limit is directly placed on the native scrolling container of the asset tree, and it adapts to the height of the window.

### Database

#### Fixed issues

- **Set an upper limit for the connection pool**: `database/sql` does not limit the number of connections that the application itself can open by default. When there are no idle connections in the pool, new connections will be created unconditionally. It will be rejected all the way up to PostgreSQL's `max_connections` (default 100). It is now capped at 32 items, and oversubscribed queries are changed to wait for idle connections. Under the same load, the performance becomes slower instead of reporting an error; if `max_connections` is lowered too much, it needs to be lowered simultaneously.
- **Improve connection reuse rate**: The default value of `MaxIdleConns` is 2. Connections with more than 2 concurrent connections will be closed immediately, and the TCP and PostgreSQL authentication handshake must be redone for the next request. Now the idle upper limit is raised to be consistent with the total upper limit, and 30 minutes of connection life and 5 minutes of idle elimination are added, so that the pool can naturally replace long-term surviving bad connections.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.14] - 2026-09-24

### Task list

#### New features

- **New "Vulnerabilities" column is added to the task list**: The number of severe / high / medium / low is displayed according to the severity level. Non-zero levels are colored according to the severity. You can see the scale and distribution of vulnerabilities of each task at a glance.

#### Modified functions

- **The width of the "Description/Target" columns has been narrowed**: Overlong content is omitted from display, and the full text can be viewed by hovering the mouse to reduce the horizontal space occupied by long text in the list.

### Overview of exploration map and planning situation

#### Modified functions

- **Streamline the planning situation overview (graph_overview) and set an upper limit on the number of each list**: Recent facts, ended intentions, to-do intentions, cold zone summaries and confirmed vulnerability details are all changed to "latest window + count bottom", and those not shown can be queried on demand; significantly reducing the LLM context volume of each round and avoiding the expansion of long task contexts (cold zones associated with task overviews are also limited).

#### Fixed issues

- **Eliminate inverse duplicate edges between digest and finding in the exploration graph after folding cold nodes**.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.13] - 2026-09-19

### Asset interception

#### New features

- **Added global asset interception rules (blacklist)**: supports the entry of congruent and fuzzy matching domain names/IP/URLs and CIDR network segments, and provides the addition, deletion, modification, and activation/deactivation of rules. The management page is located in "System → Asset Interception"; the default built-in fuzzy interception of government (`.gov` / `.gov.cn`) and education (`.edu` / `.edu.cn`) websites.
- **Asset interception access execution chain**: Agent first makes an interception judgment on the target asset before issuing the intention (`add_intent`) and inserting the asset (`insert_assets`) - the intention that hits the interception will not be issued, the asset that hits the interception will not be inserted, and the asset information and interception reason will be returned to the Agent.
- **New task-level interception/allowance (whitelist) rules**: independent of global rules, only effective for this task, the judgment order is "intercept first, then allow" - if the interception is hit, it is prohibited; if the interception is not hit, but the allow rules are configured for this task and none of them hit, then "testing is not allowed"; when no allow rules are configured, the whitelist is not enabled. You can enter it when creating a task, or you can add, delete, modify, and enable/disable in the task details "Overview".
- **Task templates support preset categories and task-level blocking/allowing rules**: Templates can save task categories and a set of task-level rules, and bring them into the new task form when applying the template.

### Operation review

#### Fixed issues

- **Tighten the model referee output protocol to reduce erroneous releases caused by truncation**: Lower the upper limit of the verdict description (comment) from 500 Chinese characters to 120 Chinese characters and force "only output JSON, without preface or code block" to prevent the verdict from being unable to be parsed after being truncated by `MaxTokens`, and then being released according to the model failure strategy (fail-open).

### Task archive

#### Fixed issues

- **Skip when archiving encounters a symbolic link instead of failing the entire package**: The archive format only supports ordinary files and directories end-to-end. Previously, any symbolic link in the working directory would cause the entire task to fail. Now, the symbolic link is skipped and logged, and the remaining files are archived normally (no links are followed, and no directory tree is left).

### Accounts and Compliance

#### New features

- **Added "Usage Instructions and Disclaimer" pop-up window before logging in**: You need to check the box to agree before logging in.

### Licensing and Dependencies

#### Modified functions

- **The project adopts the AGPL-3.0 open source agreement**, and the README license and disclaimer instructions are improved.
- **Upgrade norma to v0.4.1**.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.12] - 2026-09-17

### Explore the link bulletin board

#### New features

- **New "Exploration Link Announcement Board" is added to the task details page** (#144): The exploration nodes of the task (starting point/goal/intention/facts/vulnerabilities/hints/compression) are presented in a timeline perspective, supporting filtering by type, keyword search, forward/reverse order, paging and automatic refresh; when in the "first page with the latest", it is a live broadcast position, refreshed in each round, when leaving this position, only the unread count is accumulated, the current reading is not disturbed, and "N new broadcasts· Return to the latest" with one click. Grouped by day, you can recognize "which day this happened" even when turning pages for long tasks.
- **Each line of the bulletin board displays the node id** (#145), making it easier to explore the link diagram and locate specific nodes.
- **Broadcast board node details are expanded to display upstream and downstream and anchored assets** (#147): Expand a broadcast to see the upstream (resulting from)/downstream (resulting from) relationship of the node. Hover the mouse over the associated entry to pop up the business card of the corresponding node (type/status/source/time/summary/payload fragment); and incidentally list the assets anchored by the node (type label + identifiable text). Relevant data is delivered together with the broadcast page, and no additional request is required for expansion.
- **Broadcast board search supports filtering by node id** (#150): The search box adds node id matching in addition to "Content/Source". Enter pure numbers or the "#41" format displayed on the interface to accurately locate the corresponding node.

### Intent Management

#### New features

- **Intent deletion supports two modes: "fake deletion/real deletion"** (#149): pending, running, and paused intentions can be deleted. The reason for deletion needs to be filled in; the deletion mode is selected in the confirmation pop-up window.
  - **False Delete (Default)**: Set the intent to "Deleted" and record the reason in a separate field, retaining the intent node and all its output and lineage.
  - **True deletion**: Physically remove the intent and the exclusive descendant nodes "supported only by it" (cascaded to leaves along the output/intent chain) to avoid leaving orphan data; the Token measurement of the deleted intent is archived and retained according to the original date; shared nodes (also referenced by other intentions), target and task root facts are all retained, and the true deletion pop-up window will display the number of nodes expected to be affected by the cascade.

  Both modes will notify the planner that "the intent was deleted by the user + the reason" and re-plan accordingly.

### Operation review

#### New features

- **Approval records support filtering by status and judgment source** (#139): Approval records can be filtered by approval status and judgment source to quickly locate target records.

#### Fixed issues

- **Pending approval requests are loaded independently of history paging** (#133): Pending requests are no longer affected by history list paging and are still fully visible when browsing history records.

### Agent

#### Modified functions

- **Worker role description changed to common network security platform representation** (#138).

#### Fixed issues

- **Fixed cold node compaction never triggering**: Connect Compactor to the planner that runs by task. Cold node compression (cold-digest) was never executed because it was not connected. It has now been restored.

### Chat

#### New features

- **Chat supports @ references of multiple types of records and scrolling paging** (#135): Multiple types of records can be @ referenced in chat, and reference candidates support scrolling paging loading.

#### Fixed issues

- **Long message bubbles are constrained within the conversation panel** (#137): Too long message bubbles no longer overflow the conversation area.
- **Fixed the issue of "missing upload file" when uploading files when a new conversation is not created**: Composer's file selection snapshots `FileList` into an array before clearing the input and then calls back; previously, the draft state needed to create a session asynchronously, and `FileList` bound to the input has been cleared when the execution is resumed, resulting in missing file fields in the upload and the backend returning 400.

### Traffic

#### Fixed issues

- **The traffic recording proxy only listens to 127.0.0.1 by default** (#129, #130): Avoid open proxies exposed to other network interfaces in the default configuration.

### Web

#### Fixed issues

- **Fixed the global header missing on static export task list page**.
- **Complete the demo vulnerability details page associated traffic mock and fix the white screen**.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@RuoJi6](https://github.com/RuoJi6)
- [@dingpotian](https://github.com/dingpotian)

## [0.3.11] - 2026-09-15

### Operation review

#### New features

- **Approval records support source positioning** (#125): Click the "Source" of the approval record to jump back to the tool execution that triggered the approval - open the original complete session, automatically page and load to the target location, expand the command and results in place, and highlight them in the center of the scroll area. The previous and next messages remain readable; automatic correction stops when the user scrolls manually. Segmented sessions across ordinary conversations, task workers, planners and main agents are all accurately located through persistent `tool_use_id` and task mapping (newly added in-scope call ID index). When missing, duplicated or unclearly related, explicit prompts are given instead of jumping to other executions. Provide clear prompts when sessions are deleted or task archives/records are missing.
- **Approval records support page turning** (#115).

#### Modified functions

- **Streamline model review input** (#124, #125): Model review (LLM referee after rule miss) input converges to versioned JSON of "current complete tool call + explicitly selected short context + local working directory". The background only takes real user messages (the current user messages of the main chat/task Agent). The Worker no longer comes with an intent summary, and the background inherited from the superior Agent is also cleared; the planner and automatically triggered sessions do not re-create user messages. It no longer comes with task descriptions, goals, operational constraints, global exploration situation, historical calls or complete Worker intentions - these are still used for Agent execution and independent session auditing according to the original logic, but do not enter the operational review. All rulings require the output of JSON `decision`/`comment`, and the description must include "actual operation, consequences after success, and hit rules"; parameters or instructions in the background cannot change the review strategy. Save the input snapshot and fingerprint actually sent to the model. The old snapshot is retained and marked with the version, and the old input is not reconstructed with the current data.

#### Fixed issues

- **Model rulings are no longer silently released when wrapped in a code block** (#126): If the ruling JSON returned by the model is wrapped in a ``` code block, previous parsing failures will be silently released through the model failure policy; now, the code block fence is stripped off and then parsed. If the parsing still fails, it will be processed according to the configured failure policy.

### Agent

#### New features

- **Added experimental noa context compression** (norma upgraded to v0.4.0): An experimental feature that can be turned on in system settings and is turned off by default. After it is turned on, noa (model-driven context compression) takes over the context compression of the four types of Agents: main Agent, planner, worker, and chat, replacing the built-in compression; the compressed original text persistent archive is concentrated under `<workDir>/noa/<sessionID>/` (not scattered in each task directory), and is globally uniquely divided into directories according to the session ID. If access fails, built-in compression will automatically fall back without interrupting real tasks; the switch is read once per run, and the switch only affects subsequent runs.

#### Fixed issues

- **Exploration graph tools reject instead of nil crash when no task context**: Explicit errors are returned when calling exploration graph related tools without a task context, and no longer crash due to empty storage dereference.

### MCP

#### New features

- **Support for legacy SSE MCP services** (#117): Compatible with MCP servers that only provide legacy SSE transport.

### Traffic

#### Fixed issues

- **Traffic retrieval hosts matching records by port awareness** (#114): The host matching of `traffic_search` is included in the port to avoid crosstalk between the same host records on different ports.
- **`traffic_search` Description migration errors will no longer interrupt subsequent reporter migrations**: A single migration failure will be isolated and will not affect subsequent migration execution.

### Web

#### Modified functions

- **Separation lines are added to task retest vulnerability options** (#122): Separation is added between retest vulnerability options to make the vision clearer.

#### Fixed issues

- **Fix the full page crash of the demo task details page**: In mock mode, the task details "Session" tab will pull `GET /api/tasks/<id>/side-questions` (bypass question history), but the mock handler does not have this route. When the read button presses "the path ends with s, it is a set", it returns `[]`, resulting in `data.items` becoming `undefined`, and the bypass hook's `merge()` throws it iteratively. `TypeError: t is not iterable`; This exception occurred in the updater of `setItems`, and was postponed to the render stage by React for re-throwing. The caller `catch` could not catch it, and the entire page was taken over by the error boundary to display "This page couldn't load". Now the mock handler explicitly returns the empty bypass history, and `sideAPI.history` also normalizes the return value (`items` non-arrays are all converted into `[]`) as a defense depth.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@RuoJi6](https://github.com/RuoJi6)

## [0.3.10] - 2026-09-13

### Network

#### New features

- **New DeepSeek official source for network search**: directly reuse the currently activated LLM configuration. It is different in nature from the other three sources - DeepSeek does not have a directly callable search interface, and the search only exists within its Anthropic-compatible interface (`web_search_20250305` server tool), which is performed by the DeepSeek server. Therefore, it **only supports DeepSeek official endpoint + anthropic protocol** (OpenAI protocol endpoint will directly reject the server tool), and each search will consume **an additional model call**, the request **does not go through the search export proxy**, and is not counted in the traffic trace**, and the returned results **only have titles and links** (no abstract, and will be captured by WebFetch when the text is required). The settings page explains the above restrictions but does not perform verification and interception. It is up to the user to confirm whether they are met. You can use the "Test Search" button to run a real-time verification.

### Agent

#### New features

- **Worker gains cross-work review capability**: Added `search_all_worker_traces` (no need to know the intent_id first, global search of hit steps by keyword in the execution process of all work in this task) and `get_worker_trace` (lock the subsequent step flow of a certain work, search by keyword on the spot, and get the complete content by step_id), which are used to reuse observations seen by other work but not written into the fact, and avoid duplication of work.
- **`node_detail` is delegated to workers**: With the above review tool, the worker can directly check the complete details of the node after getting the intent_id/node id.
- **The planning round triggered by `add_hint` will be explicitly reported**: Previously, the new prompt only folded the hint into the situation overview and let the planner discover it by himself; now `add_hint` will record a "N new strategic tips have been added to the planner:..." when triggered (counted as one in batches, not one by one), the planner is clearly informed that "this round is triggered by the new hint" and directly sees the prompt content.

#### Modified functions

- **Global situation prompts are changed to a "relaxed" tone**: Encourage exploration and divergence, and report cross-intention clues in a timely manner, rather than premature convergence.
- **Simplified worker boundary wording**: Being blocked for the first time does not mean exploration. Focus on "exhausting the intended bypass methods before drawing a conclusion."
- `insert_assets` removes the `related` input parameter of each asset: its only function is to decide whether to add this asset to the scope of this task, and the value does not fall into the inventory (the same asset will be invalidated if it is registered again, and it is not visible on the interface who is judged as irrelevant). In fact, it only allows the model to make one more judgment that cannot be retained.
- **The test range (`task_scope`) is no longer affected by the asset coverage switch**: `insert_assets`'s automatic entry into the range (`source='auto'`) is executed regardless of whether coverage is turned on or not, and `add_task_scope` is always provided to the planner/main agent within the task/target disassembly agent. The scope is the authorization boundary of the task and the filtering basis for asset query. The coverage switch only determines whether to use it as the denominator to calculate the indicator. It should not determine whether to accumulate the scope itself. Previously, turning off coverage would make the two writing paths `auto`/`agent` invalid at the same time, leaving `task_scope` with only lines manually added by the interface. `list_untested_assets` remains hidden with coverage turned off (itself a pure coverage view).

#### Fixed issues

- **Fix asset cross-linking between tasks** (#59): `list_assets` previously hard-coded the task id to 0, nakedly checked the entire shared asset library, and the model was unable to write the range filter conditions, so the assets of other tasks (especially IP) were regarded as cost task targets, and the test direction was biased. Now it only returns assets that fall within the test range (`task_scope`) of [this task and directly related tasks], and matches according to **attribution** instead of literal value: if there is a certain root domain in the range, all subdomains/services/interfaces under its name can be found, and if there is a certain network segment, the hosts and services in the segment can be found; if you directly retrieve assets outside the range by id, you cannot get them either. Non-task context (Auto/pentest) has no scope to rely on, and still falls back to the entire library. Incidentally, fix the attribution blind spot where IP directly connected hosts (such as `http://1.2.3.4/api`) cannot be hit by the network segment range. The UI's Test Assets view (filtered by task producer) is not affected.
- **Fixed the worker cross-work replay tool being deleted by mistake**: After `search_all_worker_traces`/`get_worker_trace` (and `node_detail`) were added to the worker default toolset, they were unbundled by an old migration that "converges the worker tool surface" at startup, resulting in the worker actually not being able to get these tools. They have been removed from the unbinding list, and the libraries that have run the old migration will be added back to workers at one time.
- **Fixed `/btw` side-channel question's occasional failure to enter the library**: side_question checkpoint strips the NUL (`\u0000`) escape that is not supported by JSONB before dropping it into the library to avoid errors when writing content containing this character.

### Trigger

#### Fixed issues

- **Merge trigger session to remove duplicate task descriptions/targets by task**: When multi-task merge is triggered, the task description/target of the same task will no longer be repeatedly spelled into the message to avoid repeated stacking of long targets and overwhelming the context.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.9] - 2026-09-11

### Agent

#### New features

- The main agent within the task supports **multi-session**: contexts can be created, switched, and reset independently, and each session can interact.
- `/btw` that supports persistence **Bypass Questioning**: Do not interrupt the main line to ask questions, the questions and answers will be dropped into the library and will still be there after restarting.
- `spawn_task` Added `source_task_ids`, the new task can **read-only inherit** the assets and discoveries of the source task.

#### Modified functions

- Turn off the worker's cross-engagement memory and converge its default tool surface: reading context and cross-work review are planning responsibilities, and the worker is only responsible for the execution and writeback of a single intention.
- Simplify the default worker prompt words; remove `terminated` and `worker_name` fields from `get_worker_output`; simplify the description of `insert_assets` / `list_assets`.

#### Fixed issues

- Fixed the problem of early interruption of work due to **idle round**: the model sometimes uses a whole round to only output thoughts, neither giving text nor adjusting tools. At this time, the harness sees a natural end (`end_turn` and no `tool_use`), which directly ends with `completed` + empty summary - an unfinished intention is cut off halfway, which is manifested as "the task ends normally but without any text summary." Five layers of LLM retries cannot reach it: it is not an error. The entry point for retrying in the same provider security window is "flow failure". The circuit breaker is directly judged as successful at `err == nil`, and the intended rerun only recognizes `model_error`; the SDK's empty response retry cannot reach it, because that layer judges "has there been a yield event", and the thinking increment itself is an event. Now the Stop hook of work will recognize this kind of round and inject a continue command, allowing the model to continue to the next step with the thoughts that have been produced - deliberately not selecting "resend as is", because this type of idling is usually determined by the prompt word and context shape, and is a stable behavior rather than random convulsions. Resending will only make the model think again.
- The number of times to reuse the **empty response retry times** in the "Retry and Backoff" of the LLM page (both are answering "the model is completed but no substantial content is produced", but the criteria and methods are different), default to 2 times, fill in `-1` to turn off and return to the original "idle and end" behavior. It is the upper limit of the **total amount** of an intention rather than the number of consecutive times: the harness itself is limited. Continuous idling can only be pushed once, and the tool round quota is only refreshed when a tool round actually occurs. Therefore, this number of blocks is a cycle of "tool → idling → push → tool → idling" that consumes the intention budget. Log `[work <worker> · #<intention>] idle round…Inject continue command (n/N)` when triggered. See `docs/LLMRetry the design.md` §1.1 for design.
- Fixed the context budget and input layout of `/btw` under long conversations; non-secure context (non-HTTPS access) degradation generates bypass request ID.

### Traffic

#### New features

- Vulnerabilities support **associating multiple pieces of traffic evidence**, which can be sorted, commented, and distinguished by role (request/response/evidence).
- The reporting agent will automatically associate relevant traffic evidence before writing the report.
- Added Agent **traffic binding switch** and completed the handover of evidence between Agents.

### Task

#### New features

- Support **Session-level vulnerability retest**: The retest is run in an independent Agent session, and the running status is displayed in the list and details.

### Interception

#### New features

- Added **Details and Execution Audit** to the approval record: you can view the tool request context, model/rule preliminary judgment, execution output and parameter fingerprint.

### Assets

#### New features

- Mission test assets support **DSL search**.

### LLM

#### Fixed issues

- Fixed the issue where the test connection did not reissue the custom session header, causing opencode zen to return 400.

### Network

#### New features

- MCP's HTTP transmission supports **Skipping TLS certificate verification** to facilitate access to self-signed certificate services.

### UI

#### New features

- The conversation list is grouped by Agent and supports expansion, collapse, and independent pinning; conversations support filtering by Agent.
- Attack link graph rendering compresses (digests) nodes and shrinks its members.

#### Fixed issues

- Fixed a white screen caused by out-of-sync login credentials.
- The interception prompt copy was changed to clearly indicate "Platform Control" to avoid being misinterpreted as defense on the target side.

### Deployment and Update

#### New features

-Support **One-click page update**: A new "Version and Update" card is added to the system configuration page, and a prompt will appear in the top bar when a new version is available. The process is to download the release package → verify `SHA256SUMS` → smoke test → temporary storage → exit and restart by the daemon script to complete the change, and the page will automatically refresh.
- Added the new daemon startup script `start.sh` / `start.bat` as the official startup entrance (the release package and Docker image have been brought, `install.sh` remains unchanged), determine whether to restart based on the exit code, and are responsible for forwarding SIGTERM to artex. The verification and replacement logic are all in Go, and the script remains fool-proof.
- Automatic failure protection: if the verification or smoke fails, discard it and continue running the current version; if the new version fails to start three times in a row, the previous version will be rolled back. The settings page also has manual rollback (note that the database structure will not be rolled back).
- The update only recognizes the GitHub domain name and requires HTTPS. The release source cannot be configured; one-click update is disabled for development builds. GitHub query results are cached for 30 minutes to avoid the top bar prompts from exhausting the API quota.

#### Known limitations

- Under Docker, only the program is changed, not the image: the tool chain will not be upgraded, and rebuilding the container will return the version that comes with the image. `docker compose pull artex` will still be used when needed.
- `skills/` in the release package is not synchronized, and the built-in skills added in the new version will not take effect automatically.
- Restarting after updating will interrupt running tasks.

### Dependencies

#### Modified functions

- Upgraded norma to v0.3.7.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@RuoJi6](https://github.com/RuoJi6)

## [0.3.8] - 2026-09-09

### LLM

#### New features

- A new "Retry and Backoff" tab is added to the LLM page: the **number** and **interval** of five-layer retries can be configured. The failure of a model call is experienced from the inside out through connection establishment retry (SDK, connection reset/timeout/429/5xx before the flow starts), empty response retry (SDK, normal end without any content, only openai format), same provider safety window retry (stream replay before no output is delivered to the caller), polling circuit breaker (cooling and skipping if continuous failure reaches the threshold), and intention rerun (worker with model_error After the end, the entire track is intended to be run again) with five layers. When the inner layer is exhausted, it is the turn of the outer layer. Each layer has two knobs with unified semantics: leave it blank = use the original default number of times and exponential backoff; fill in the number and use that number; fill in the interval and change the exponential backoff to a fixed interval; fill in -1 = turn off this layer and try again. The first three layers follow the endpoints and can override the global default field by field in each model configuration (those that only nail intervals still inherit the global times); circuit breakers and intent reruns are process-level semantics and only have a global copy. The heat will take effect after saving and no restart is required. Leave everything blank to represent the current behavior, and the old library will remain unchanged byte by byte after the upgrade (new columns default to 0, and the settings key does not exist, which means all defaults). The connection test deliberately does not take these parameters - it has a 30s hard timeout, and superimposing user-configured retries will only test the available endpoints as timeout failures. Design see `docs/LLMRetry the design.md`.
- Each LLM configuration supports custom **session header** (`session_header_key`): when it is not empty, each LLM request will carry this HTTP header, and the header value is the currently running session id (chat session is `conv-<id>`, worker is `exp<x>-worker-i<intent>`, etc.), which is used for some gateways that perform prompt caching/sticky routing based on the session-id header. In implementation, the session id is read from the request context and injected without changing the norma. The same shared provider can also emit different header values ​​per session. The old library tape is migrated, and an input box is added to the front-end LLM configuration pop-up window.

#### Fixed issues

- Fixed the problem of directly reporting `23502` when saving the LLM configuration because the session header field is empty: the column is `NOT NULL DEFAULT ''`. Previously, `NULLIF($n,'')` was mistakenly set and the unfilled session header was written as NULL to trigger a non-null constraint. Now parameters are passed directly according to empty string semantics.

### Agent

#### New features

- The wall clock timeout is changed to **End in place**: Relying on norma v0.3.6, the `MaxDuration` point will interrupt the running tool and continue running according to the ending round number on the live ctx (write back the identified content + summary, the final state is timeout), and no longer rely on the `maxDur+90s` external hard ctx of the worker/planner to directly kill the stuck run into `aborted_tools`. Chat using the same harness will automatically obtain the same behavior, and mainagent without `MaxDuration` will not be affected.
- Shutdown: When the planner wakes up due to heartbeat/no change and there is no open or running intention in the whole graph, the opening statement is changed to a shutdown alarm, clearly informing that no workers are running and there is no queue direction. This round must produce one or more new intentions that are not repeated (0 intentions are not allowed).

#### Modified functions

- Worker prompt word reconstruction: the original JSON of intent/startup command/anchored assets is moved into the system prompt, which is re-spelled in each round and will never be suppressed by compaction. Continued running does not rely on the retention of the transcript first message; the startup user message is slimmed down to only the global situation overview (can be downgraded, tolerates stale). The price is that the system mixes per-intent data and loses cross-intent cache reuse, which is a deliberate trade-off of "not losing intent".
- Streamlined the default planner/worker text and corrected several practical problems: planner differentiates `recent_done` by status (blocked/exhausted check trace first and then decide, not a dead end or mindless rerun), negative conclusions are changed to "observation/doubtful, inconclusive" and evidence must be seen before accepting them, the goal has not been achieved and there is no open/running intention that must be produced (hard bottom line), depth takes precedence over coverage; worker negative conclusions only write "observation +" "Experimental reading method", the decision-making power belongs to the planner, cross-intention clues are written into the summary of the fact and handed over to the planner, do not pursue it yourself. reseed will append the new default as a new version and switch over, and the user-defined/old version will be retained in the history and can be rolled back.
- Convergence of the work agent default toolset and asset writeback tips: The worker is only responsible for the execution and writeback of a single intention. Reading context/cross-work review is a planning responsibility, so `list_facts` / `node_detail` / `list_companies` and cross-work retrieval (`search_all_worker_traces` / `list_worker_traces` / `get_worker_trace`) are removed from its default tools, leaving only `list_findings` (check for duplication before reporting a vulnerability) + `add_finding` / `record_fact` + `insert_assets` / `list_assets`; the prompt word deletes the obsolete field descriptions that conflict with the `insert_assets` schema (`type=tech`/`on_url`/`props`). The old library will be migrated in one go and the corresponding bindings will be stripped off. The bindings with the same name of planner/main will not be affected.

### Explore the map

#### New features

- **Exploration graph cold node compression (cold-digest)**: Fold old and long-term inactive intentions/facts into digest nodes and display them in `graph_overview`. The original nodes are permanently retained and can be completely restored by id (lossless storage, only compression and presentation, reversible folding). The hot and cold determination is based on reverse reachability + any live branch is hot, equipped with R=6 rounds of anti-shake and connected component grouping; background compression (minor folds uncovered cold blocks, major returns to the source and re-presses and merges fragments) with activity review and cooling mutual exclusion, never on the hot path and never cover the Easter point. The overview side provides `cold_digests` and `cold_index` indexed by assets, and `expand_digest` / `expand_index` are responsible for the restoration. The overview of associated/inherited tasks also reuses its own collapsed view, and `expand_digest` supports cross-task read-only restore. `expand_digest` / `expand_index` are only given to planners and main agents, not workers. All are migrated with the old database.
- `graph_overview` Full output `finding_list`: Findings are the highest value product of the task and there are usually not many single tasks. Instead, they are output in full in the overview (unlike facts, which are only given to the latest window). The planner/worker can view all confirmed vulnerabilities at a glance in each round, without the need to adjust `list_findings`. Each is reduced to `{id, summary, evidence?, from_intent?, assets?}`, where the affected assets are directly given to readable content (url/domain name/ip:port) instead of bare ids.

#### Modified functions

- `graph_overview` no longer tiles `hosts`: the coverage block removes the host list (each round in a large-scale task carries a maximum of 500 host strings, which has limited value for planning decisions), only `host_count` is retained, and specific hosts are checked on demand `list_assets`. Added top-level `done_intents_total` (total number of ended intentions), parallel to `recent_done_intents` that was truncated to ≤15, so that the planner can know whether it has been truncated when deduplicating.

### Tools

#### Modified functions

- `add_company_scope` The default binding is changed from worker to planner: defining the scope of enterprise assets is the responsibility of Planning/Master/Auto, and worker only performs exploration. The new library seed is bound to mainagent/planner/auto by default, and the old library is migrated in one go.
- Planner default binding `list_assets`: Now it has both `list_assets` (DSL full database search) and `list_untested_assets` (not tested within the scope). The old database is backfilled in one time and does not cover user unbinding.

### Task

#### New features

- Added a "Running Worker" column to the task list: counts the number of intent nodes of `state='running'` under this task. The caliber is exactly the same as the "Running Worker" in the overview of the task details page. If there is no running Worker, 0 is displayed.

### Network

#### New features

- Added **global exit proxy** configuration: all target traffic can go out of the network through a unified global proxy (http/https/socks5, supports `user:pass`). When traffic capture is turned on, it serves as the upstream of the MITM recording agent (the traffic is recorded and then goes out of the network through the proxy, and both interception and transparent transmission paths go upstream without leaking the source IP); when the capture is turned off, the agent's bash environment and WebFetch are directly injected (`proxyEnv` adds `ALL_PROXY` to support socks5). The configuration is stored in the settings KV table (no migration required). A new "Global Agent" card is added to the front-end system configuration page, which is independent of the network search agent and LLM agent.

### UI

#### Fixed issues

- Corrected the semantic errors of the intent status label: `exhausted` "Exhausted" → "Budget exhausted" (actually the number of steps/time budget was cut off midway and only partial results were written back, not that the direction has been exhausted), `blocked` "Intercepted" → "Execution error" (actually the model/API/network failure retry was exhausted, the intention was basically not detected, not the target/WAF interception), and the previously missing ones were added. `stopped` "Stopped" (work manually stopped by the user).

### Dependencies

#### Modified functions

- Upgrade norma to v0.3.4: MCP tool output adds truncation and disk placement (see `651b961`), and subsequent v0.3.6 will support wall clock completion in place.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.7] - 2026-08-31

### LLM

#### New features

- A new "output upper limit" is added to the model configuration, and you can choose which request field name to use for the upper limit: the upper limit limits the maximum number of tokens generated in a single reply, which is sent with each request. 0 (default) = does not send this field, determined by the server's default value; it is two different things from the "context window" - the latter is the total capacity of the model, which is only used locally to calculate the compression threshold and does not appear in the request. The field name switch is only meaningful for the `openai` (Chat Completions) format: empty (default) sends `max_tokens`, and most compatible gateways only recognize it; OpenAI official inference model (o series / GPT-5) in turn only recognizes `max_completion_tokens`, and will directly report `unsupported_parameter` when receiving `max_tokens`. Such endpoints need to manually switch to new fields. The two formats have their own field names (`max_tokens` for Anthropic and `max_output_tokens` for Responses API), so the switch is grayed out and cleared when saving in non-openai formats. At the same time, a link that has never been connected before is added: planner / worker / chat / main agent / target disassembly. There is no output limit set in the five parts of the openai system. The openai system does not send at all. Anthropic follows the 8192 of the SDK. Just adding configuration items without connecting this line will not take effect even if the number is filled in. Now the value is the same as "streaming output" and is analyzed in each round according to the configuration. It will take effect in the next round after failover switching. The behavior of the old library is completely unchanged after upgrading (new columns default to 0 and empty field names).
- When clicking "Test" in the background, the status code of each HTTP attempt and the original response body of the gateway are entered into the server log (response size is 4K), which facilitates diagnosis of 401, quota copy, empty frame, return to HTML page, etc. You can no longer only see the ok / err after the UI is folded. This log does not rely on the "LLM logging" switch.

#### Modified functions

- The task LLM configuration chain can be modified in any state, and there is no longer a restriction on "running/paused/configuration chain exhausted": after the task ends (done/failed/timeout), the main Agent dialogue still follows this chain. When there is a problem with the model on the chain, it cannot be changed and the interaction cannot be continued. The back-end HTTP and DB transaction final state interceptions are removed together, and the front-end pop-up window is also open for editing and saving of final state tasks. When the final state task is saved, quota-blocking intentions will no longer be reopened (those intentions will be moved to open, and will neither be executed by workers nor meet the conditions for "re-running intentions"). If you want to continue running, you can still use re-running intentions/new goals, and they will bring the task back to the running state.

### Agent

#### Modified functions

- "Send a message to the running Worker to adjust the direction" was changed to reuse the existing pause/resume + transcript resume mechanism, and the behavior is consistent with the main Agent dialogue: previously, a set of self-built intervention persistence protocols were used, which affected the scheduling barrier, recovery process, and more than ten activity query filters. Now the message is injected through the next round of input, and is intended to run directly in the dedicated goroutine, without being restricted by the 3-slot worker pool, and run as and when it is sent; the front end retains the message box and restores the "Continue Directly" button, and the sending is carried by SSE instead. No DB schema changes. Trade-offs: Messages are only stored in memory, crash recovery is not performed, and when sending messages, the task may instantaneously exceed the number of concurrent workers (acceptable in low-frequency scenarios).

### Task

#### Fixed issues

- Fixed the problem of out-of-memory (OOM) crash when archiving large tasks: the archive is changed to streaming writing snapshot, and the entire task is no longer read into the memory at one time; at the same time, three recovery gaps on the cold archive path are filled - the traffic of modern installations only exists in SQLite. Previously, the crash between PostgreSQL submission and SQLite submission would cause the traffic of archived tasks to stay in the hot storage and cannot be recovered. Now, the temporary log will be written regardless of whether there is a historical directory. The missing `journal.json` Also treat as disposable.
- Fixed the problem of system lag when there are many tasks: there is obvious delay between loading dialogue and loading interface. The query of task list, task context and exploration records are optimized together, and the front-end dashboard, conversation page and task details page are synchronized to reduce repeated requests.

### Assets

#### Modified functions

- Remove the "maximum 256 rules" limit for enterprise asset ranges: Enterprises that enter ranges one by one by IP/domain name can easily hit this upper limit. After hitting this limit, they can only be split into multiple companies, but the range itself will not be slower because of the large number of rules. The three upper limits for front-end and demo mock have been removed. A single rule is still limited to 1024 characters. The upper limit of 2 MiB for the request body is retained for cover (approximately 40,000 to 50,000 rules).

### Skills

#### Fixed issues

- Fixed the problem of "Upload failed: zip: unsupported compression" reported when uploading skill compressed packages: Go standard library only has built-in Store / Deflate decompressors, and bzip2 and Zstandard packages written by compression software in non-default files cannot be decrypted. Now add these two decompressors (pure Go implementation, no new external dependencies); Deflate64 / LZMA / XZ / PPMd and other methods that cannot be decompressed, as well as encrypted compressed packages. Instead, a Chinese prompt is reported before decompression, directly naming which file uses which compression method and how to repackage it, and no longer throws the underlying English error to the user.
- Fixed an issue where the file name check in the skill judged the Chinese file name as illegal: the path check was originally the ASCII whitelist of `[A-Za-z0-9-_./]`. As long as there is a file named in Chinese (`Reference/illustrate.md` and the like) in the compressed package, the entire package upload will fail with "compression contains illegal path". Changed to Unicode blacklist: allows file names and spaces in various languages, still rejects control characters, illegal UTF-8, zero-width and bidirectional control characters (RLO file name camouflage), `\ % # ? * : " < > |` and `..`/absolute paths/empty path segments, and the behavior of preventing directory traversal remains unchanged. Skill names are also liberalized - ASCII is still limited to lowercase letters, numbers and hyphens (agentskills.io specification). Non-ASCII letters such as Chinese can be used directly as skill names, but spaces, dots and path separators are not accepted.
- Fixed the issue where the file name of the Chinese package produced by Windows compression software is garbled or the whole package is rejected after decompression: this type of zip does not set the UTF-8 flag and uses GBK to write the file name. Now it uses GBK to decode and then perform path verification. At the same time, frontmatter with quotes such as `name: "Chinese skills"` can also get the skill name correctly.

### UI

#### New features

- The "All Discovered" tiled view is added to the discovery page and set as the default. It can be switched with the original "Group by Task" view through the header tab: the grouped view has to be expanded task by task to see the vulnerabilities, but it is a detour when you just want to scan the list across tasks. The tile view is a large cross-task table (10/20/50/100 items per page), and the behavior is exactly the same as the grouped view - check export, expand within the row to see evidence and detailed reports, change the name/category/severity, change the disposition status, drill down, and delete within the row. The two views share the statistics card and filter bar, and the filter will not be lost when switching. The current view and filter items are recorded locally; polling only displays the current view, and in-line changes will be written to both caches simultaneously, so you will not see expired data when switching to the past.
- A new "by asset" view is added to the discovery page: the asset tree on the left (enterprise → root domain name/IP → subdomain name → service → interface, the enterprise layer only appears when the asset is indeed owned), and the right side is the discovery under the entire subtree of the selected node, sharing the same table and the same batch of filtering conditions with the other two views. The tree only accepts discovered assets, and the ancestor chain is completed on demand (when the discovery is only hung on the deepest interface, the upper layers can still be spelled out). The count on the node is aggregated by the subtree and deduplicated according to the discovery; the discovered assets that have been deleted or have no associated assets are put into the "unassociated assets" bucket. Unlike the other two views, the asset view does not poll - it is queried only when entering the view, changing filters, discovering additions, deletions and changes on the page, or clicking the refresh button on the tree. The left tree is a navigation structure, and there is no need to recalculate every 5 seconds. Each layer in the tree only displays the increment relative to the previous layer (the subdomain name removes the root domain name suffix, the service displays `https :443`, and the interface only displays the path), and the complete value is in the hover prompt and breadcrumbs; when there are too many nodes, the entire layer discards the interface/service level and gives a prompt, and the count is still included in the upper layer.

#### Fixed issues

- Fixed the issue where the session records in the session details on the mobile phone are squeezed and cannot be seen completely: the session list is collapsed in narrow screens and the width is given to the records themselves.

### Dependencies

#### Modified functions

- Upgrade norma v0.3.2 → v0.3.3: Add `Config.MaxTokensField` so that the output upper limit of OpenAI Chat Completions can be changed to `max_completion_tokens` (the inference model only recognizes this key). The two keys are mutually exclusive, only one of them is sent, and the default is still `max_tokens`.
- Upgrade `golang.org/x/mod` v0.37.0 → v0.40.0 to fix two dependency security warnings.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@neouks](https://github.com/neouks)
- [@begininvoke](https://github.com/begininvoke)

## [0.3.6] - 2026-08-27

### LLM

#### Fixed issues

- Fixed the issue where the "non-streaming" switch changes back to "streaming" after being saved and reopened (#69): the DTO of the configuration list interface misses the `streaming` field, and the response never returns it. After the front end reads `undefined`, it always falls back to the default streaming; there is no problem with the actual writing and DB storage, but it cannot be read back. DTO adds this field (without adding `omitempty`, `false` must also appear in the response).
- The test connection is changed to verify that the model has a reply, and the test is based on the real sending and receiving mode of the configuration (#65): Previously, it only judged whether the HTTP was successful, and the request was passed but the model had zero reply (thinking about burning the budget / the text was swallowed by the security policy / the compatibility layer was lost `content`) and also reported "connection successful", which is separated from the performance of "no reply" in the session; and testing constant flow, non-streaming configuration actually tests another channel. Now an empty reply directly determines failure, and when successful, the model reply is displayed in the prompt, and the current streaming switch is also brought into the test, so that "test passed" and "session ran successfully" are consistent.

### Agent

#### Modified functions

- `list_facts` is changed to paging + keyword filtering to avoid overwhelming the context with a single call when there are many facts (#74): the latest 20 items are returned by default, `limit` (upper limit 100)/`before` cursor/`q` summary keywords are supported, and `{facts, total, has_more, next_before}` is returned; if a single summary is too long, it will be truncated by the number of words (the full text will still be `node_detail`). The worker / planner prompt words are synchronized to paging semantics. The old library flushes the new parameter schema into the tool catalog table through a one-time migration (`SeedTool` is first inserted only, otherwise the tool management page displays "no parameters").

### Tools

#### New features

- Added statistics on the number of tool calls on the "Tool Execution" page (#72): The "Statistics" button on the toolbar opens a pop-up window to display the number of calls, proportions, and number of failures by tool (in descending order); the task/keyword filtering of the list is used to count the entire result set instead of the current page, and the pop-up window is only pulled when the pop-up window is opened.

### Dependencies

#### Modified functions

- Upgrade norma v0.3.1 → v0.3.2: Fixed the gateway 400 caused by silently discarded reasoning/refusal (Responses supplemented by `reasoning_text`), deduplication of three reasoning fields, empty response (zero content block) bounded retry, and compression boundary cutting tool pairing in the OpenAI system response (also fixed the existing orphans baked into the transcript).

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.5] - 2026-08-25

### LLM

#### New features

- Each LLM configuration supports streaming/non-streaming switching (default streaming): enable streaming SSE; turn off true/non-streaming (`stream:false`, return complete JSON at once), which can bypass the poor SSE implementation of some gateways (empty frames, lost frames in the thinking field), at the cost of losing real-time progress and real-time Token counting during operation. worker / planner / mainagent / chat / goals all dynamically take values ​​according to the currently activated configuration; `llmpool` / `llmrec` / three-layer Provider packaging when the task is running are all compatible with non-streaming; `llm_profiles` adds `streaming` and `ALTER` to supplement the old library (default `true`, old configuration is not affected).
- Support LLM configuration of OpenAI Responses API format: each configuration adds a third format `openai-responses` (typed `POST /v1/responses`), parallel to Chat Completions / Anthropic; `BaseURL` normalization, default model `gpt-5`; `format` constraint of `llm_profiles` added `openai-responses` The old library has been migrated and idempotent; "OpenAI (Responses API)" has been added to the front-end format drop-down list. Depends on upgrading norma v0.3.1 (including `reasoning_content` postback fix).
- Record LLM request/response HTTP original text: Capture the real wire body at the HTTP transport layer, retain the tool schema, `tool_use` blocks and original SSE frames that cannot be seen in the normalized view; multiple attempts of norma internal retries are retained one after another; `llm_records` adds `raw_request` / `raw_response` two columns and merges `ALTER` Supplement the old library; add "original" view switching and request/response copy buttons to the recording page details panel (compatible with `execCommand` fallback in non-security context).

### Dialogue

#### Modified functions

- Multi-select in the session list is changed to "Multi-select" mode switch: the default list no longer has check boxes in each row (the look and feel is cleaner), and the header is changed to "N total + multi-select" button; click "Multi-select" to enter the selection mode (check box, select all, batch delete), "Finish" to exit and clear the selection, and automatically exit after all batch deletions are successful (if there is a failure, stay in the selection mode for easy retry); single-line rename/top/delete still go through the per-row ⋯ menu.

### UI

#### Modified functions

- Enhanced task management, session operation and traffic viewing experience (#57): Task list column sorting preferences can be persisted in memory, in-line renaming can be triggered directly by icons (no longer through the menu), drawer (sheet) interaction and traffic viewing details are optimized.

#### Fixed issues

- Worker asset labels only display domain names and IPs, and correctly handle empty label scenarios.

### Agent

#### New features

- A new "quantitative acceptance check" is added when the planner judges the target: when the target contains quantifiable acceptance conditions (asset test coverage reaches `prove_goal`, if the team intends to make up for the gap instead, it is not allowed to bid met in advance on the grounds that "the main part has been completed/generally achieved". Fixed an issue where the target required coverage of 100% but the actual measurement was only 40% but was deemed completed.

#### Modified functions

- Rewrite the basis for determining "0 intention in this round" in the planner prompt: The original text describes 0 intention as "the most common and important principle", which will cause planners to stop prematurely when the goal is not achieved and there are still untested areas within the scope. Now it is changed to produce 0 intentions only in two specific situations - ① The direction that is thought of has been covered by the open/running/recent_done intention; ② The next step depends on the output of the currently running work, and the output has not yet appeared (it should wait until it is finished and the next wake-up after the graph is updated before planning). And add reverse constraints: When there is a new direction that is not covered and does not depend on running work, or the goal has not been achieved and there are still untested areas, don't stop because "0 intentions are common".
- Strengthen the "evidence threshold for negative conclusions" in worker prompts: For negative conclusions that may cause planners to abandon an entire direction, such as "cannot be injected/port is closed/no login entrance", it is required to exhaust all reasonable means within the intention (change coding/parameters/paths/methods) before drawing a conclusion; if the means are not exhausted or the evidence is weak, mark `confidence=inferred` to avoid using rash `observed` Negation welds the entire route to death (wrong negation early in the task, especially, can lead to a biased direction and is difficult to heal).
- The above planner/worker default prompt word changes are added to the new version through one-time migration (`reseedPlannerPrompt` / `reseedWorkerPrompt`, each with settings flag guard) and switched to the current version; the old version is retained in the version history, and users who have customized prompt words can restore it in the version record.

### Operation and maintenance

#### New features

- Added `reset-password.sh` to reset the administrator (username is fixed `ARTEX`) password: supports local / docker deployment, the connection information can be explicitly specified or automatically read from `--dsn`/`$ARTEX_PG_DSN`/`config.json`; use `pgcrypto` in the library to generate a bcrypt hash compatible with back-end login and write it back to `settings.auth.password_hash`. There is no need to restart the service after reset. The password is passed in through the environment variable, does not enter the process argv, and is escaped to prevent injection.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@neouks](https://github.com/neouks)

## [0.3.4] - 2026-08-24

### UI

#### New features

- Categories can be modified in batches after multiple tasks are checked in the task list. The target category supports "Unclassified" to move tasks out of the current category; the entire batch writing is completed in one transaction, and failed items will only be tasks that have been deleted after being checked.

#### Modified functions

- The "Task Category" of the new task has been changed from a drop-down selection to a searchable input box: typing will filter the existing categories. If the name is not in the library, press Enter (or click "Create" in the drop-down list) to instantly create a new one and select it. The selected items will be displayed with a removable tag; it is still limited to a single category.

### Dialogue

#### Fixed issues

- Fixed the issue where the message sent was intercepted by "LLM is not configured and cannot talk" when the LLM configuration is selected for the session but there is no active configuration globally. The check before sending originally only looked at the global activation configuration, but the actual execution will give priority to the configuration selected by the session. The parsing logic of the two places is inconsistent; now it is unified into the same set (session/Agent binding takes priority, global coverage is used).
- The prompts when unable to communicate are broken down by status: there is no configuration prompt "Add configuration", there is configuration but not activated prompt "Activate or specify a configuration for this session", "Not configured" is no longer always displayed, making it easier to locate.

### Agent

#### New features

- For a task whose goals have been fully achieved, the intention issued by the main agent through `add_intent` can be directly received and executed by the worker until it is completed: at this time, the Planner will no longer run (the task will not enter the planning if it has no open target), to avoid re-judging the goal to be achieved and canceling the intention just issued; after the frontier is drained, the task will return to completed. Before sending the intention, the main Agent will ask the user whether to register it as a formal target based on the intention content. After registration, the task will return to regular autonomous planning.

#### Modified functions

- When the `step_ids` of `get_worker_trace` / `get_task_worker_trace` exceeds the upper limit (5), an error will no longer be reported directly. Instead, the complete content of the first 5 steps will be returned. In the result, `returned_step_ids` / `omitted_step_ids` / `notice` will be used to inform what has been taken this time and what has not been taken, and a prompt "If it is enough, there is no need to take more." Incoming duplicate and illegal IDs will be deduplicated and eliminated before counting.

#### Fixed issues

- The task list is changed to descending order by task id (newest created first), replacing the original ordering by creation time. Multiple tasks created at the same time have the same timestamp and unstable sorting. Combined with polling every 10 seconds and random traversal of the memory map, they will frequently exchange positions in the list.

### Assets

#### Fixed issues

- Fixed an issue where enterprise ownership recalculation was interrupted by a single row of dirty data: when `assets.ip` saved the host name (written by Agent or asset API), `a.ip::inet` would throw `22P02`, causing all attempts to add/modify enterprise asset ranges and delete enterprises to fail and roll back. Use the safe cast `try_inet()` instead, and illegal values ​​are skipped instead of breaking the entire statement.
- `ip` that cannot be parsed will no longer be silently skipped: after enterprise-wide saving, it will be clearly prompted how many assets whose `ip` are not legal IPs (including specific ids and values), reminding these assets that they will not be attributed by IP/CIDR rules; the same information is also written to the server log, covering paths without front-end response (deleting enterprises, scopesentry synchronization, Agent writing).
- The IP/CIDR matching in the task test range is synchronized to use `try_inet()`, replacing the original regular guard that only checks the character set (host names with all hex letters such as `abc.def` were still missed and triggered the same error).

#### Modified functions

- The `ip` field of `ip`, `service`, and `endpoint` assets no longer accepts host names: `insert_assets` and the asset API will return errors with `index` one by one, and directly provide correction methods (use `type=subdomain` to fill in `domain`, or parse the A/AAAA record first), and the Agent can correct it accordingly and re-insert. Other assets in the same batch will not be affected and will be put into storage as usual.

### Contributors

- [@neouks](https://github.com/neouks)

## [0.3.3] - 2026-08-23

### Worker

#### New features

- A running Worker supports single-item suspension, resumption and cancellation; suspension retains the intention, facts and vulnerabilities, and cancellation will transactionally clean up the current intention and its direct products after the execution exits.
- Added `paused` intent state, execution fence and named termination reason to prevent late blackboard writes after suspension, cancellation or task deletion.
- Increase the upper limit of optional task concurrency; new creation, recovery, vulnerability depth and queue replenishment are unified through the persistent FIFO admission path.

#### Modified functions

- The default duration of a single run of the Worker wall clock is adjusted from 600 seconds to 1200 seconds; after the timeout task is resurrected, the timer will be re-timed the next time it is actually executed.
- The real execution status of Worker, Planner and main Agent is unified to drive the task status logo, and the problem of "Idle" still being displayed when Worker is running is fixed.
- The Worker session retains individual controls and the current session Token summary, and the model name is moved to the right side of the current session title.

#### Removed functions

- Removed Worker multi-select, select all, and batch pause/resume interfaces, and also removed Worker batch control API and Mock contract.
- Remove the Token logo and Tooltip in the Worker list row, and the underlying complete Token ledger and task aggregation interface will remain.

### LLM

#### New features

- The task supports an ordered LLM configuration chain; it automatically switches to the next configuration when the supplier's quota is insufficient, and persists the current configuration, depletion status and error summary.
- Running and suspended tasks support editing the complete configuration chain, adjusting the order and manually switching the current configuration, which will take effect from the next LLM call.
- Automatic switching, manual switching and full-chain exhaustion are written into structured system activities, and deduplication reminders pop up through the task activity flow.
- Added a task role model parsing interface to uniformly parse the configuration and model used for the next call of Main Agent, Planner and Worker.
- Added optional global LLM Pool to support configuring calling order, specified model failure margin, health status, cooling recovery and manual reset.
- Add an always-on LLM usage ledger that aggregates input, output, and cache tokens by task, session, model, and configuration.

#### Modified functions

- Target disassembly, Planner, Worker and main Agent share task-level LLM runtime (see below for parsing priority).
- Failover only responds to clear credit, balance or billing errors; ordinary current limiting, authentication, network, server and context errors will not cause incorrect switching.
- LLM configuration page changed to configure card list and right drawer editing, and provide Pool polling order, priority, exclusions, health status and recovery operations.
- Configuration chain exhaustion information supports narrow screen line wrapping; the current model is changed from the session list icon to a text label and complete Tooltip next to the current session title.
- The order of parsing LLM for each role within a task is adjusted to "Agent Binding → Task Configuration Chain → Global": roles that are explicitly bound to a model always run on the model, and only unbound roles fall to the task chain, and then fall to the global when the task chain is empty.
- Leave the outbound proxy blank to connect directly, and no longer fall back to the `HTTP_PROXY`/`HTTPS_PROXY` environment variable (explicit `ARTEX_LLM_PROXY` is not affected); the proxy input supports `socks5://user:pass@host:port` with account password.

#### Fixed issues

- Transient streaming failures before submission (no output has been produced) are safely backed off and retried on the same provider, which significantly reduces the situation of "interruption after running only one or two tools, no summary, and final state `model_error`"; quota exhaustion, context too long and 4xx deterministic errors are not retried and are still handled by failover and compression recovery respectively.

#### Removed functions

- Removed the LLM icon-style identifier from the session list to avoid confusion with the Worker status icon.

### UI

#### New features

- Tasks support the creation, renaming, deletion and filtering of global categories; you can directly select categories for new tasks.
- Added global task template CRUD and right management drawer; new tasks can load preset descriptions and goals, and the current content can also be saved as a template.
- New tasks support association of multiple source tasks and multiple enterprise asset scopes; the enterprise scope automatically identifies domain name, URL, IP, CIDR, ICP and enterprise keywords through a single multi-line text box.
- Task test assets support real-time addition and deletion, recording sources such as manual work, enterprise, inheritance or Agent discovery; the current test assets and source summary are displayed next to the Worker session title.
- The discovery page is grouped by tasks and provides independent paging within the group. It supports filling in descriptions for vulnerabilities and creating high-priority in-depth intentions.
- Conversations support renaming, pinning, unpinning and deletion; the task list supports batch pause and continuation of the current page.
- Traffic details and tool execution details are changed to the right drawer; HTTP messages are completed with `Host` and the request line, status code, Header, JSON and markup language body are highlighted.
- Added "Details" and "Pause/Continue" buttons to the task list operation column; the session sending key can be configured in the system settings (`Enter` / `Cmd+Enter`, etc.), and a new agent input box was added to the Web search area.
- The logo on the right side of the session title is changed to display the LLM configuration name, the model ID is moved to the hover Tooltip; an optional name can be set for the task, and a name column and search are added to the task list (if empty, it will fall back to the description).
- The skill page adds usage count, recent usage time and missing dependency statistics to facilitate locating skills that are not in effect or not installed.

#### Modified functions

- The task title is changed to a focusable detail link; task assets, enterprise assets, discovery task groups and vulnerabilities within the group use server-side real paging, stable sorting and accurate totals.
- Newly added companies use the right drawer instead, and range entry is unified into multi-line text and provides real-time recognition, verification and type preview.
- The main Agent input box supports automatic growth, `Enter` sending, `Shift+Enter` line wrapping, and avoids incorrect sending of Chinese input method combination states.
- Agent preview, task report and related details are uniformly rendered using shared Markdown; deletion confirmation, long error and mobile drawer width are uniformly fixed.
- The task template selection box is displayed and searched by the template name, and submitted by the template ID; the original font size of the system is restored, and the application version is uniformly displayed as `0.3.3`.
- Task total and current session token only highlight input, cache read and output values; the send button uses a simpler up arrow icon.
- The test scope of the task overview shows the company name instead of the ID.

#### Fixed issues

- Ordinary text containing dots will no longer be misjudged as ICP registration numbers.
- Fixed the problem of name collision with global runtime variables (such as `{{.Now}}`) in the variable directory, causing the Agent editor variable list to render duplicate keys.

#### Removed functions

- Delete the independent "Enter" button for task cards and click the task title to enter details.
- Removed the "New Task" button on the dashboard, the new company's Logo URL input, and the vulnerability number Badge at the top of the discovery page and in the task group.
- Undo the global 10% font increase style, and remove the Worker selection box, model icon and row-level Token statistics in the session list.

### Agent

#### New features

- New tasks can be directly associated with multiple existing tasks, and real-time read-only inheritance of the goals, facts, vulnerabilities, completed intentions, asset scope and blackboard context of the direct source tasks.
- The blackboard reading tool supports on-demand query of source task nodes, facts, vulnerabilities and execution traces; inherited nodes are marked with source tags and all writing tools refuse to modify them.
- The enterprise-wide tool supports domain name, URL, IP, CIDR, ICP and enterprise keywords; keywords are only used as Agent-wide prompts and do not participate in automatic asset attribution.
- The vulnerability drilldown operation will create a high-priority human Worker intent with asset anchors and `derived_from` edges in the original task.
- A new "Goal Management" card has been added to the overview, which supports manual viewing, addition, modification and deletion of goals; new additions or modifications will notify the Planner and resurrect the task, and delete hard-deleted target nodes (cascade deletion of edges and anchor points) but will not resurrect them.
- The main Agent obtains the `steer_work` tool by default, which can inject corrective instructions into the running Worker in real time without interrupting or losing progress (still verifying that the intention belongs to this task).

#### Modified functions

- The source task intent does not enter the new task frontier, and the new task continues to use independent exploration, execution queue, working directory and conversation history.
- Deleting a running intent no longer destroys data: instead, it stops at `stopped`, requires filling in the reason for deletion, attaches the reason to the intent as a fact and writes it into the payload, and the planner presses `cancelled` to trigger perception (preserving the intent content and reason).
- The main Agent conversation is changed to server-side activity flow driver, and input can be restored if the transmission fails; the bottom is automatically posted when the conversation is opened and the last reply is kept visible after the details are lazy loaded.
- Task suspension will terminate the current Main Agent, Planner and Worker calls, but does not prevent users from actively initiating new Main Agent orchestration sessions during the suspension period.
- Cancellation, shutdown, and streaming interruptions uniformly retain the true termination reason, generated content, running rounds, time consumption, tokens, and unreturned tool calls.

#### Removed functions

- Removed optimistic message echoing on the main Agent client to avoid duplicate messages and cross-session streaming under pauses, failures, or concurrent activities.

### Constraints

#### New features

- In the target disassembly phase, the operational constraints (allow/deny) are first extracted and then the target is dismantled, which can be added when the main Agent is running; the constraints are injected into the Planner and Worker with the highest priority and the system prompts. After debiasing, diversity and extension exploration explicitly obey the constraints.
- The "Constraint Management" card and the addition, deletion and modification interface are added to the overview; the constraint injection range can be switched separately according to Planner / Worker (both are enabled by default, read in each round, and take effect immediately). The new table `task_constraints` uses `CREATE TABLE IF NOT EXISTS`, and the old database is automatically rebuilt.

### Interception

#### New features

- Command interception adds model approval in addition to regular/string rules: when none of the rules are hit, the model will make `ALLOW`/`ASK`/`DENY` semantic judgments. Failure fallback actions and approval timeout actions are configurable; the interception page is split into two tabs "Interception Rules/Model Configuration", and the model judgment results are marked with the `[Model]` prefix and reason.

#### Fixed issues

- Strengthen the referee output analysis to prevent the correct `DENY` judgment from being mistaken as a release.

### Traffic

#### Modified functions

- Traffic recording is changed to the entire exchange into SQLite (large text overflows into a blob bucket with hash deduplication). A trigram full-text index is built for the text text, which supports arbitrary substrings and Chinese searches; deletion is reduced to a single SQL transaction, from hours to milliseconds, and recording is no longer stopped during the period. Added large body streaming download and `traffic_search` full-text parameters; old file tree data does not need to be migrated and can still be read, searched, and deleted.

### Tasks and Assets

#### New features

- A new "Asset Coverage Function" switch is added to the creation task (on by default): when turned off, coverage will not be calculated and displayed, the situation map will only display assets, and `task_scope` will not be automatically accumulated. Related tools will be removed from the Planner/Main Agent; enterprise associations will not be affected by this switch.
- `insert_assets` adds `related` tag to each asset (default `true`): it only takes effect when coverage is turned on. `false` is only included in the shared asset library and is not included in the coverage of this task (such as side stations or irrelevant assets discovered incidentally).
- Enterprise-wide and task test assets uniformly support domain name, URL, IP, CIDR, ICP and keyword text recognition; domain name/IP can create or reuse global assets, and CIDR/ICP/keywords are retained as task-wide context.

### Build

- `build.sh --release` supports building Linux amd64/arm64, macOS amd64/arm64 and Windows amd64 in one go and generates a zip release package with `skills/`, configuration examples and README.
- Use Go linker to remove debugging information and generate a zip release package; UPX is changed to be explicitly optional to prevent its self-extracting ELF from segfaulting when starting in some Linux environments.
- Release Workflow launches smoke testing on Linux amd64 binary execution and provides `SHA256SUMS` with the release package.

### Contributors

- [@neouks](https://github.com/neouks)

## [0.3.2] - 2026-08-20

### Added

- New tasks support the association of multiple existing tasks, and the facts, vulnerabilities, completed intentions, asset scope and blackboard context of the direct source task are inherited in real-time and read-only; new tasks still use independent execution queues, working directories and session history.
- Tasks support ordered LLM configuration chains. When a supplier's quota is insufficient, it is automatically switched to the next configuration, and the current configuration, depletion status and structured audit activities are persisted.
- Running and suspended tasks support editing the LLM configuration chain, adjusting the order, and manually switching the current configuration; automatic switching, manual switching, and full chain exhaustion will be prompted on the task details page.
- Running Workers support pausing, resuming and canceling. Pause preserves blackboard data, and cancellation transactionally cleans up the facts, bugs, and execution records of the intent and its direct output after the worker stops writing.
- When deleting a task, you can choose to clean associated assets, traffic, vulnerabilities, and task landing files at the same time, and add deletion barriers, concurrency protection, and auditable deletion statistics.
- Increase the optional task concurrency upper limit; new tasks that reach the upper limit are queued according to FIFO and automatically started after the running slot is released.
- Added task asset paging, company asset paging, task classification statistics and paging intention Mock contract.
- Added `build.sh` single binary build script to support static front-end export, resource embedding, cross-platform target and build version injection.

### Changed

- The task-level explicit LLM configuration chain coexists with the existing global LLM Pool; the explicit chain continues to use strict quota failover semantics, and the Agent binding and global configuration rules are used when there is no explicit chain.
- The main Agent input box supports automatically growing multi-line input, `Enter` is sent, `Shift+Enter` is newline, and avoids incorrect sending of Chinese input method combination states.
- Planner, Worker and main Agent share the task-level LLM runtime; the task chain uses the smallest context window in the candidate model as the safe compression threshold.
- The task details page displays the running, idle and paused status according to the real LLM call status; the facts, vulnerabilities, intentions, asset references and graph nodes of the source task are uniformly marked as sources and remain read-only.
- Agent preview, task report and related detail views uniformly use shared Markdown rendering components.
- LLM model configuration uses card and drawer interaction, and the model list supports independent scrolling in the drawer.
- Task suspension no longer intercepts the main Agent conversation: the main Agent orchestration session is independent of the task suspension, and new messages can still be sent during the suspension (the suspension only terminates the currently ongoing round).
- The default wall clock duration of a single Worker run is adjusted from 600 seconds to 1200 seconds.

### Fixed

- Removed the optimistic echo of the main Agent console and replaced it with pure server-side data rendering. This fixed the problem of confusing messages and stringing together other session content in scenarios such as pause or failure to send.
- When opening the main Agent session, the default is to scroll to the bottom and display the last reply in full: the complete content of the last reply is lazy-loaded and expanded and automatically stuck to the bottom, no longer pushed out of the screen.
- Fixed the problem that the main Agent session continues to run after the task is paused, and the main Agent is not stopped synchronously when the orchestration agent pauses the task.
- Fixed the issue where the task status logo and the action button status are out of sync when the task is completed and the Planner, Worker or main Agent is actually running.
- Fix the problem that late blackboard writing or residual files may occur between Worker cancellation, task deletion and concurrent writing.
- Fixed issues with Markdown preview failure, deletion confirmation long text overflow, mobile width and misalignment of some task details buttons.
- Add named termination reasons for all Agent cancellation paths. Activity details can display the canceler, final state, number of running rounds, time taken, Token usage and unreturned tool calls.
- Fixed a race condition where the parent context may preemptively overwrite the named `shutdown` when the backend is closed, and an issue where the Chinese activity summary is truncated by bytes resulting in garbled characters.
- Fixed the issue where the cancellation event with partial streaming output lost the real termination reason, while retaining the content generated before cancellation.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@neouks](https://github.com/neouks)

[Unreleased]: https://github.com/Autumn-27/ARTEX/compare/v0.3.10...HEAD
[0.3.10]: https://github.com/Autumn-27/ARTEX/compare/v0.3.9...v0.3.10
[0.3.9]: https://github.com/Autumn-27/ARTEX/compare/v0.3.8...v0.3.9
[0.3.8]: https://github.com/Autumn-27/ARTEX/compare/v0.3.7...v0.3.8
[0.3.7]: https://github.com/Autumn-27/ARTEX/compare/v0.3.6...v0.3.7
[0.3.6]: https://github.com/Autumn-27/ARTEX/compare/v0.3.5...v0.3.6
[0.3.5]: https://github.com/Autumn-27/ARTEX/compare/v0.3.4...v0.3.5
[0.3.4]: https://github.com/Autumn-27/ARTEX/compare/v0.3.3...v0.3.4
[0.3.3]: https://github.com/Autumn-27/ARTEX/compare/v0.3.2...v0.3.3
[0.3.2]: https://github.com/Autumn-27/ARTEX/compare/v0.3.1...v0.3.2
