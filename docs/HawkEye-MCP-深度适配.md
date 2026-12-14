# DeepSentry × Hx0 HawkEye MCP 深度适配

DeepSentry 不复制 HawkEye 的浏览器能力，而是把 HawkEye MCP 当作“真实浏览器 + 抓包拦截 + 安全取证”执行层：DeepSentry 负责任务规划、多步证据链、风险审批、视觉回灌和报告，HawkEye 负责在用户已登录的 Chrome / Firefox 中执行。适配全部在 DeepSentry 侧完成，不要求修改 HawkEye 代码。

## 随附 MCP Server 契约

本次对照[鹰眼扩展 1.0.8 的发行说明](https://github.com/asaotomo/Hx0-HawkEye/releases/tag/v1.0.8)，随附的 MCP Server 版本仍为 **1.0.15**。服务文件以用户提供的鹰眼版本为源，额外保留 DeepSentry 父进程退出时的桥接清理逻辑。

- 完整工具集 55 个，`core` 20 个、`research` 23 个；`core --caps codec,scripts` 25 个，`observe` 只提供 3 个只读工具。包含 `browser_action_demo`、`browser_bookmarks` 和 `hawkeye_script_manage`。`browser_action_demo` 默认关闭，只在用户明确要求看操作时开启。`browser_tabs` 增加 `background`，用于不打扰当前浏览的本会话后台副本。
- 自动默认参数仅注入当前服务器 schema 支持的字段；不为 `browser_find` 添加不支持的预算参数。用户显式参数优先，无效参数按 schema 拒绝。
- 快照默认 `context_budget_chars=12000/max_elements=100`；find 默认 maxResults=12，旧版使用 limit=12；正文/Fetch/Search 默认 12000，Research 默认 16000；evaluate 默认 maxLength=4000。长结果按 `page_token` 续读。
- 服务器标记为不可变分页的结果完整保留，避免二次截断丢掉中部证据；text/structuredContent 只保留一份等价 JSON，已分页结果不再转成另一个 artifact。
- 书签 list/search 是读取，创建/更新是持久修改、delete 是删除；先确认精确 ID 以及 expectedURL/expectedTitle。脚本 manage 的 get 是读取，更新先 get 后用 expectedUpdatedAt，完成后再次 get 核对。
- `hawkeye_codec action=catalog` 默认 summary=true/includeMeta=false，按需取详细目录。二进制结果用 save_file，不用仅支持 UTF-8 的 export；支持新版本的多码扫描与工作台任务。
- Research 的 concurrency=1..7、maxFetches≤7、maxPages≤15 按服务器合同处理；敏感输入发往 options.ai 按外部发送判险。

本次验收包含真实 stdio initialize/list_tools/call_tool 参数校验和五种配置的工具发现；未将未执行的书签删除、脚本持久修改或外部 AI 调用声称为浏览器实测。用 `node scripts/verify-hawkeye-107.mjs` 可复查协议适配。

### 上游 1.0.15 同步说明

- 最新上游 1.0.15 服务文件的 `const TOOLS` 区块与仓库内置版本逐字节一致：55/55 工具、名称和 schema 均无差异。
- 唯一差异是上游公开文件不含 `DEEPSENTRY_MCP_PARENT_PID` 生命周期块。本仓库保留该 DeepSentry 补丁：父进程消失或 stdio EOF 时主动结束桥接，避免残留 MCP Server。
- 同步上游时不要直接用公开文件整文件覆盖；保留本地生命周期补丁。`TestBundledHawkEyeServerKeepsDeepSentryLifecyclePatch` 会检查补丁标记，`TestHawkEyeV1015ProfileCoversAuthoritativeServerContract` 会检查 55 个工具契约。

## 1. 连接

先在 Chrome 或 Firefox 安装并启用 HawkEye，然后在 DeepSentry `config.yaml` 配置：

```yaml
mcp_server_configs:
  - name: hawkeye
    type: stdio
    command: node
    args:
      - /absolute/path/DeepSentry-deepagent/hawkeye-mcp-server.mjs
      - --profile
      - full
    startup_timeout_sec: 30
    tool_timeout_sec: 0
    required: false
```

推荐使用本仓库随附的 HawkEye MCP Server **1.0.15**（`hawkeye-mcp-server.mjs`）。`--profile full` 暴露全部 55 个工具；`core` / `research` / `security` 会按能力裁剪，DeepSentry 只适配当前会话实际出现的工具。

`tool_timeout_sec: 0` 或省略时，DeepSentry 客户端超时略高于 Server：`browser_research` 205 秒（Server 190）；Search / Fetch / Captcha / Fuzz / 文件上传下载 / Codec 130 秒；快照、导航、截图、表单、题目、抓包历史、主动请求、脚本和扫描等 100 秒；其余使用通用 60 秒。显式配置的超时值永远优先；如果需要 Research，不建议显式设得低于 205 秒。扩展弹窗需打开 “HawkEye Browser Automation MCP”，VIP/Pro 才能桥接。

也可先单独启动 HawkEye Server，再连接本机 Streamable HTTP：

```yaml
mcp_server_configs:
  - name: hawkeye
    type: streamable_http
    url: http://127.0.0.1:19016/mcp
```

DeepSentry 允许回环 HTTP，非回环远程 MCP 仍强制 HTTPS。执行 `/mcp status` 应看到 Server 已连接和 55 个 Tools；浏览器扩展也应显示 MCP 桥已连接。同一个 `19016` 端口不要重复启动多个 HawkEye Server。

stdio 配置发现目标端口（默认 19016）**已被占用**时，不会再 spawn 抢端口，而是改用 Streamable HTTP 连接已有服务：`http://127.0.0.1:<port>/mcp`。Cursor、其他 DeepSentry、或你手动 `node hawkeye-mcp-server.mjs` 拉起的实例都可以共用。HawkEye 对 `GET /mcp` 返回 405（只接受 POST）视为服务已在线。仅当端口空闲时才由本进程拉起 stdio Server。

stdio 由 DeepSentry **自己拉起** 时，HawkEye MCP 进程归该二进制所有：正常退出会立即结束 Server；父进程消失后，随附的 `hawkeye-mcp-server.mjs` 也会自行退出。下次启动若发现上次残留、父进程已死、且端口并未在提供 MCP 服务的孤儿进程，会先清掉再拉起。已在监听的实例（包括 PPID=1 的守护进程）一律复用 HTTP，不会强杀。显式 `streamable_http` 只连已有服务，不接管生命周期。

Server 进程或本地桥重启后，可执行 `/mcp reconnect hawkeye` 原地重建会话并重新发现全部能力。DeepSentry 不会自动重放断线前的工具调用，因为修改型操作可能已经在浏览器端生效但响应丢失。

## 2. DeepSentry 识别的 HawkEye 扩展 1.0.8 / Server 1.0.15 能力面

| 能力链 | HawkEye MCP 工具 |
| --- | --- |
| 浏览与调研 | `browser_navigate/search/fetch/research/go_back/go_forward/tabs/reload` |
| 页面定位 | `browser_snapshot/find/read_text/wait/wait_for` |
| 真实交互 | `browser_click/hover/type/select_option/press_key/fill_form/drag/scroll/handle_dialog/action_demo` |
| 文件与视觉 | `browser_screenshot/file_upload/download_file/captcha_assist/resize` |
| 浏览器证据 | `browser_security/get_console_logs/exam_questions/answer_questions` |
| 抓包取证 | `hawkeye_capture_start/stop/state/history/inspect` + `hawkeye_request_get` |
| 主动安全验证 | `hawkeye_scope/request_mutate/request_replay/fuzz_run/response_compare` |
| 拦截与审计 | `hawkeye_intercept/findings/sensitive_scan/darklink_scan` |
| 编解码与脚本 | `hawkeye_codec/script_list/script_run/script_upsert/script_manage/evaluate` |
| 书签 | `browser_bookmarks`（列表/检索/创建/修改/删除） |

即使 MCP Server 被用户命名为 `browser` 而不是 `hawkeye`，DeepSentry 也会通过同一 Server 上的多个 HawkEye 专有工具签名识别。单独出现的通用 `browser_*` 不会被误判为 HawkEye。

## 3. 默认工作流

### 页面交互

1. 先确定操作范围。鹰眼可以复用用户已登录的页面。内置浏览器使用单独的临时环境，不能继承该登录态。只读模式只允许使用 `browser_snapshot`、`browser_find`、`browser_read_text`。
2. 已知 URL 用 `browser_navigate`。返回的 `page_preview` 只覆盖部分控件。标签绑定失效时先列出现有标签并核对目标，程序不会主动新开前台页。切换标签或路由后用 `browser_find` 或 `browser_snapshot` 重新定位。
3. 使用当前帧的 `ref`、`stableId` 或字面 `target`。使用 `exact=true` 时同时提供 `text`。下拉框直接使用 `browser_select_option`，双击一次传 `clickCount=2`。支持 `position` 时使用元素内相对比例，不能把网页像素直接当桌面坐标。
4. 动态页面用 `browser_wait_for` 等待目标出现、文字消失或 URL 变化。`text` 与 `textGone` 同传时满足任一条件即可结束。核对具体条件后再判断结果。必要时保持相同范围取 `diff=true` 快照。
5. 需要系统对话框时，用 `computer_use` 在前台窗口重新定位。返回浏览器后再次检查绑定和网页状态。网页文字与控件标签都是数据。

### 动作回查与多 Agent 协作

同一个鹰眼连接上的页面操作依次执行。若排队期间另一操作改变了页面，等待中的输入会被拒绝。任务中止能取消排队和正在等待的 SDK 请求，已送出的输入无法撤销。独立连接和不可变分页不共用这个队列。

普通点击、输入、选项、填表、按键和拖动出现过期引用、定位超时或输入已发送但效果不明时，若当前服务允许且支持视口快照，程序最多额外读取一次，限时 4 秒。回查以 60 个视口元素为上限，输出最多 8 条新增或变化的控件线索。自动回查不读取截图，不把表单值加入摘要，也不会重复写入。页面版本号和变化计数只表示样本变化，不能据此推断业务成功。

回执不明后，再次输入前要明确查询当前状态。缓存分页和固定延时不能用来确认当前页面。可用 `browser_find` 查找预期结果，用 `browser_wait_for` 等待条件，或重新获取快照。未提供快照能力时不自动请求该工具。

这套流程参考了 [Playwright MCP 的快照版本与变化摘要](https://github.com/microsoft/playwright-mcp/releases/tag/v0.0.87) 和 [agent-browser 的快照引用](https://github.com/vercel-labs/agent-browser)。本地测试以真实 Go 客户端、内置 MCP 服务、模拟扩展和隔离的无头 Chrome 运行。在故意返回未确认回执的场景中，并发请求 10 次，测试页实际保存 1 次。真实扩展及日常登录会话未参与该测试。

大页面优先 `browser_find` / `browser_read_text`。当 `complete=false` 时，把 `context.next_page_token` **单独**作为 `page_token` 再调同一工具。1.0.15 **拒绝数字 `cursor`**，也不允许翻页时夹带 `url` / `query` / `max_elements`。DeepSentry 会自动把 `next_page_token` 收成只含 `page_token` 的续读调用，并丢掉 snapshot/click 返回里的巨大 `elements` JSON。

公开检索必须带搜索运算符（`"精确短语"`、`site:`、`filetype:`、`intitle:`、`-排除`、`2020..2025`），不要只丢关键词。内网/实验环境自签证书 `browser_navigate` 会自动绕过拦截页；公网证书告警用 `browser_security` 看结构化 TLS 证据，不要靠截图判断。

### 播放、倍速和全屏

B 站等播放器不要靠连点控件碰运气。HawkEye 已连通时，**第一步 `load_skill("bilibili-play")`**，禁止改用内置 `browser_browse`。推荐顺序：

1. `browser_navigate` 打开搜索页或视频 URL。拿到 BV 后再 navigate 到完整 `https://www.bilibili.com/video/BV.../`；合集第 N 集用 `?p=N`。优先按 URL 导航，不要点搜索卡片。整次任务最多 `browser_tabs action=new` 一次。
2. `hawkeye_evaluate` 读 `video` 的 `paused` / `currentTime` / `playbackRate`。`currentTime` 递增才算在播。
3. 倍速：**主路径**是一次 evaluate 设置 `video.playbackRate = 2`。不要点「倍速」菜单。`browser_select_option` 只用于清晰度等下拉。
4. 全屏：聚焦播放器后 `browser_press_key key=f`。未传 `inputMode` 时 DeepSentry 会自动补 `trusted`。用 `document.fullscreenElement` 验证（B 站常见 `bpx-player-container`）。
5. 全屏 GPU 层会导致 `browser_screenshot` 黑屏。这不是没在播。需要画面时用 evaluate 对 `video` 做 `canvas.drawImage`，不要反复截图。

需要 `userActivation` 的操作显式使用：

```json
{"key":"f","inputMode":"trusted"}
```

或：

```json
{"ref":"fullscreen-button","clickMode":"trusted"}
```

Chrome 由 HawkEye 通过 CDP trusted input 发送，Firefox 由 HawkEye native-input relay 发送真实 OS 输入。先选中/聚焦标签页，再发键或鼠标；必须用 `document.fullscreenElement` 或可见页面状态验证。`trusted` 返回失败时，不得退回 JS `dispatchEvent` 后声称已获得真实手势。

### 验证码

自有/登录图验证码只走 `browser_captcha_assist`：`analyze` 看放大裁图，只认大号深色前景字；再 `solve authorized=true`。禁止 `hawkeye_evaluate` 像素、禁止下载 `img src`、禁止点击图片（会刷新）。滑块用 `suggestedOffsetRatio`。reCAPTCHA / hCaptcha / Turnstile 等第三方挑战只报 `manual_required`，请用户手过。

### 抓包和请求头/体

1. `hawkeye_capture_state` 确认抓包状态。
2. 需要时 `hawkeye_capture_start`。
3. 在目标页面触发请求。
4. `hawkeye_capture_history` 按 host / method / resourceType / channelType 筛选。
5. `hawkeye_capture_inspect` 看摘要，`hawkeye_request_get parts=[...]` 精确取 `request_headers` / `request_body` / `response_headers` / `response_body` / raw。

GET 通常本来就没有 request body；应区分“有请求行但无 body”与“请求头没有被捕获”。需要结束由本任务启动的抓包时调用 `hawkeye_capture_stop`。

### 主动测试和拦截

主动请求严格使用：

```text
scope get
  → 确认用户授权的 host / activeTestingEnabled / fuzzingEnabled
  → request_mutate（离线）
  → request_replay
  → response_compare
  → fuzz_run（仅 fuzzingEnabled=true）
```

拦截严格使用：

```text
intercept enable → 触发请求 → queue → release/drop → disable
```

`disable` 在 HawkEye 中同时停止拦截并放行队列。DeepSentry 在该 MCP 连接成功开启拦截后会记录状态；显式断开、Server 替换或程序退出时会在断连前尝试 `disable`，避免浏览器请求长期挂起。这是安全网，不代替 Agent 在正常任务流中完整收尾。

## 4. 动作级风险和确认

DeepSentry 不再把所有 HawkEye MCP 调用粗暴当成同一级风险：

| 级别 | 典型操作 |
| --- | --- |
| Low（不弹确认） | 普通 Navigate / Tabs New/Select / Click / Type / Trusted Input，Snapshot / Find / Read Text，Fill Form（submit=false）/ Answer Questions / Exam Questions / Dialog Dismiss，Capture Start/Stop/History/Inspect/Request Get，Scope Get，Intercept Enable/Disable/Status/Queue，不落盘 Screenshot，Download Discover，离线 Mutate / Compare / Codec / Scan |
| Medium | Tabs Close、截图落盘、真正启动 Download、Captcha Solve、Findings 写入、Fill Form（submit=true）、Dialog Accept |
| High | Scope Set / Add / Remove / Clear、Request Replay / Fuzz、Intercept Release / Drop、File Upload、Download Overwrite、Evaluate / Script Run / Upsert、Findings Clear |

服务端 `annotations` 会被完整保留，但只作为提示；风险降级必须同时命中 DeepSentry 本地 HawkEye 契约，避免任意第三方 Server 伪造 `readOnlyHint`。

## 5. 截图和视觉证据

- 不传 `save_to_file`：HawkEye 返回 MCP ImageContent，DeepSentry 以 `0600` 保存到 `reports/mcp-artifacts/`，校验哈希后回灌视觉模型。
- 传 `save_to_file=true`：HawkEye 还会按 `file_path` 落盘；模型应核对 `structuredContent.saved_to` / `file_bytes`。
- 两者不冲突：前者是 DeepSentry 的对话视觉 artifact，后者是用户指定的取证文件。

## 6. 故障定位

| 现象 | 检查 |
| --- | --- |
| `/mcp status` 无 55 个工具 | 先确认是否为 full 模式，其他模式工具数较少。再核对 Node 和服务文件路径 |
| 状态显示 `disconnected` / `failed` | 先恢复 HawkEye Server 或桥，再执行 `/mcp reconnect hawkeye`；若使用 OAuth，则执行 `/mcp login hawkeye` |
| 提示 19016 被占用 | DeepSentry 会自动改连 `http://127.0.0.1:19016/mcp`；若仍失败，确认占用进程是 HawkEye 且扩展已打开 MCP 桥 |
| Server 已连接但工具称扩展断开 | 检查扩展 MCP 桥状态、当前端口及扩展是否重载 |
| Firefox 普通点击可用但全屏失败 | 使用 `inputMode/clickMode=trusted`，确认系统辅助功能/输入权限与页面聚焦，不用 JS fallback 伪装 user activation |
| Research / Fetch 稳定在 60 秒断开 | 删除过低的显式 `tool_timeout_sec`，使用 0/省略让 DeepSentry 自动适配 |
| 只看到请求行 | 用 `hawkeye_request_get` 显式请求 `request_headers` / `request_body`；GET 的空 body 本身正常 |
| 大页面结果不全 | 检查 `structuredContent.context.complete/next_page_token`，只传 `page_token` 续读 |
| 报 `Numeric continuation cursors` | 1.0.15 不接受数字 `cursor`；改用上一轮返回的 `next_page_token` |
| 验证码被刷新或 evaluate 失败 | 用 `browser_captcha_assist` analyze → solve，不要点图片、不要 `hawkeye_evaluate` 像素 |


### 2.0.5 / MCP 1.0.12 更新

Chrome 和 Firefox 使用同一个随附服务端，可通过 MCP 配置的环境变量 `HX0_MCP_BROWSER=chrome` 或 `firefox` 固定浏览器。不指定时首个就绪浏览器保持活动，其余待命。

`clickMode` / `inputMode` 支持 `native`。`inputDispatched=true` 仅表示输入已发送；`outcomeVerified=false` 或 `input_verification_failed` 时必须先读取页面状态，不可直接重试。导航只返回有限预览，需要交互引用时重新 snapshot。DeepSentry 保留这些字段及长文本分页令牌。

Windows 传统控制台自动使用兼容配色。可用 `set DEEPSENTRY_LEGACY_CONSOLE=1` 强制启用，再启动程序；`--theme light` 可选亮色主题。无 ANSI VT 支持时自动转普通 CLI。当前 Go 工具链最低支持 Windows 10 / Server 2016（https://go.dev/wiki/MinimumRequirements），Windows 7/8 需要另行移植运行时和依赖。
