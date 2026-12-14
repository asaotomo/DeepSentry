# DeepSentry 2.0.7 使用说明

在原有的 `deepsentry` 主程序中使用设备管理、模型服务和文本脱敏。

初始化时无需填写主 Agent 和子 Agent 的步数。默认开启自适应预算，Agent 可在任务结束时提前收尾。执行期间持续取得新结果时，运行时可在共享预算内续步。全屏启动面板与 `/config` 显示当前使用自适应还是固定步数。两种显示均已在 Mac 实际运行核对。

## 初始化顺序与选项说明

`deepsentry --init` 按五个阶段显示进度：

| 顺序 | 内容 |
|---|---|
| 1. 连接目标 | 先选本地、单台或多台管理，再填写相应连接信息；单台协议优先排列 SSH、SFTP、Console，然后是 Telnet、FTP |
| 2. 主模型 | 选择服务商，填写地址和密钥，再选 API 协议、模型与上下文；本地模型还可设置图片理解和原生工具调用 |
| 3. 常用设置 | 终端主题、智能脱敏（推荐关闭，并说明开启/关闭的影响） |
| 4. 可选扩展 | 联网搜索、DeepSeek 媒体扩展 |
| 5. 保存配置 | 展示管理方式、模型和功能开关摘要；可保存启动、返回修改或退出不保存，不展示密钥 |

菜单选项和功能问题后附简短括号说明，例如「SSH（加密远程终端，推荐）」「智能脱敏（推荐关闭，自行选择）」。重新配置会沿用已有选择；新配置的脱敏默认关闭。新配置的媒体扩展默认关闭；DeepSeek 主模型的新配置默认开启联网搜索，已有的搜索开关继续沿用。

重新运行向导时优先选中已有管理模式、服务商和主题。说明文字仅用于显示，保存的协议和开关仍使用稳定的配置值。Console 完整经过模型、常用设置和扩展开关步骤；与 SSH 一样由 Agent 执行设备排查，扩展功能仍可按需要开启或关闭。

选择列表提供「返回上一级」，普通输入和密钥输入可按 `Ctrl+B` 返回；`Ctrl+C` 退出设置。第一项的返回会退出初始化，最后的保存页也可以退回修改。已提交的输入在本次向导中暂存，密钥始终隐藏；改变服务商、地址等前置选择后会清除依赖它们的后续草稿，避免把密钥带到其他服务。退出不保存时保留原配置和脱敏设置。

智能脱敏默认推荐关闭，但用户可明确选择开启。关闭时保留完整任务信息，设备定位和工具执行更直接；任务文本中的真实地址、账号或凭据可能发送给所选模型。开启会先在本机替换敏感值，减少外发信息；已知替换值会在本机还原后按原有权限执行；地址段推理、图片、音频及其他附件处理仍可能受限。向导直接展示两种选择的影响。推荐值不会自动改动运行中的设置；只有最终保存才应用本次选择。

## 文件工作台与聊天连接页面

文件台与聊天机器人连接中心使用 DeepSentry 当前的深浅配色。右上角可切换网页主题，选择会保存在当前浏览器。页面内置样式、脚本和图标，无需加载外部字体或 CDN。

文件台将目录、权限与有效时间集中展示，支持目录内搜索、返回上级目录和刷新。文件操作收在下载入口与更多菜单中，新建、重命名、移动、删除和更改口令使用统一弹窗。只读共享隐藏写入入口；上传有进度与取消按钮，切换目录不会改变本批上传的目标目录。

聊天连接中心按飞书、QQ、微信、企业微信和钉钉分组，显示各自的连接状态；授权窗口区分扫码、配对、连接成功与异常。任务执行权限仍需用户主动勾选，打开其他平台时不会沿用上一平台的勾选。平台自身的扫码、授权和凭据要求保持原有流程。

初始化中的「返回上一级」采用暖黄色区分，关闭颜色时继续显示文字与快捷键。

## 串口 Console

运行 `deepsentry --init`，选择「管理 1 台设备 → Console」，设置端口、波特率、设备类型和可选提示符，然后完成主模型及扩展开关设置。启动后进入 Agent 会话，用户只需描述「检查交换机接口为什么不通」等任务，Agent 通过串口执行厂商命令、读取返回结果，再继续分析和排查。

设备出现登录账号或密码提示时，程序暂停执行，请用户在本机输入。TUI 使用独立的私有输入框，密码以星号显示，Enter 提交、Esc 取消；CLI 使用隐藏密码提示。输入只发送给串口设备，不交给模型、不写入配置、任务对话或审计日志。已登录且未要求认证的设备不会被无故询问账号。等待用户输入的时间不计入设备登录超时。

会话中设备登录失效时，按实际提示再次请求用户输入；完成认证后明确报告上一条命令尚未确认完成，不自动重发。串口命令串行执行，保留设备视图及提示符；支持分页输出与用户中止。命令超时或连接中断后不会把晚到输出当作下一条命令的成功证据。网络设备用 `display/show` 或 `network_device_diagnose` 采集信息；仅 Linux 串口 Shell 提供通用文件读取，串口不提供 SFTP/FTP 文件传输。

用 `/console` 或直接说「重新连接已保存的 Console 串口」可重连当前 Agent 管理的串口。以后用 `deepsentry -c <配置文件>` 启动，`--no-tui` 切换为 CLI Agent 会话。连接失败可重试、修正配置、选择「以本机模式继续使用」或退出。转本机必须由用户主动选择，仅影响本次会话，保留模型与扩展设置及磁盘上的串口配置；Agent 此时操作当前电脑，下次启动仍按已保存的串口连接。无人交互的任务在连接失败时返回错误，不自动转本机。

可以直接说「已保存的 Console 当前用什么波特率」「以后这个 Console 按 57600 连接」或「让这个 Console 恢复自动匹配波特率」。主模型理解并保存设置，下次连接时应用。也可以在 `/settings` 后输入同样的话。

Mac 使用模拟串口实测。从 115200 保存为 57600 后，同一终端重连并用新波特率收发数据。恢复自动并重启后，程序在 38400 被动匹配同一模拟设备。

全屏终端空闲时，可以直接问「本机有哪些可用的 Console 串口？」或用 `/console --list` 查看同一份本机清单。Console 管理模式下 `/console` 重连当前设备；端口选择在初始化里修改。

熟悉设备命令的操作者仍可独立打开手动维护终端；它不代替上述 Agent 管理模式，按 `Ctrl+]` 退出。

```bash
deepsentry console --list
deepsentry console --port /dev/cu.usbserial-1410
deepsentry console --port /dev/ttyUSB0 --baud 115200
deepsentry console --port COM3 --baud 9600
```

候选端口来自操作系统。macOS、Linux 和 Windows 都优先使用系统设备信息识别 USB 串口。自动识别无法确认唯一端口时，原终端允许从清单选择或手动填写设备路径，默认选中「取消连接」。Linux 优先显示可用的 `/dev/serial/by-id/` 稳定设备名，其次显示对应物理接口的 `/dev/serial/by-path/`。已识别的蓝牙串口需手动选择。

转接器重插后，已保存的端口路径如果消失，启动原配置即可重选，补选端口仅用于本次连接并沿用已保存的波特率。用 `console --port` 明确指定路径时，打开失败会报告该端口的错误。全屏终端中的串口若断开，会返回原会话并显示重连提示。

会话使用 8N1 和无硬件流控。省略 `--baud` 后，程序依次监听常见速率，根据可读文本判断匹配。样本含乱码或末尾字符不完整时，程序仍可根据收到的干净行判断。成功连接会显示可用的探测样本。设备静默或多个速率均可读时，可以按设备手册手动填写。`--probe-time 2s` 可延长每个速率的监听时间。探测时按 `Ctrl+]` 或 `Ctrl+C` 可取消，程序只接收串口字节。某些转接器在打开端口时仍可能由驱动改变控制线电平，生产设备上应先核对说明书。

Mac 模拟串口实测，混有乱码和残缺 UTF-8 字符的输出仍能匹配 38400 波特。两种取消键均在约 0.1 秒内返回原终端，探测期间的按键未传给模拟设备。取消后以固定波特率重开并成功往返字节。模拟断线后，原终端仍能用 `deepseek-v4-flash` 完成问答。

会话连接后，键盘输入直接发给设备，屏幕显示过滤控制序列后的串口输出。按 `Ctrl+]` 返回本地终端，设备的 ANSI 菜单和全屏界面会降级为文本。

等终端显示「已连接」后再输入设备命令。探测期间提前输入的内容会被丢弃，手动输入波特率也只接受提示出现后的键盘输入。

## MCP 连接状态

在原版全屏终端输入 `/mcp status`，可查看当前连接的传输方式、协商协议以及服务端在握手中报告的名称和版本。`tools` 是本地配置允许使用的工具数。启用数少于服务端公开数时，同时显示 `advertised_tools`。

也可以直接问「现在接入的 MCP 服务都在线吗？协商的是哪个协议版本？」主模型理解查询后，由本机终端显示实时连接状态。

在 Mac 上使用原版全屏终端，通过 stdio 和本机 Streamable HTTP 分别验证以下服务的握手及目录读取。六组连接均协商为 `2025-11-25`，测试只读取目录。

| 服务 | 服务端公布的工具数 | 实测源码 |
| --- | ---: | --- |
| FofaMap MCP 2.0.2 | 31 | 本机服务文件与 GitHub `v2.0.2` 及默认分支 `e1486e4` 的文件逐字节一致。 [GitHub 发布](https://github.com/asaotomo/FofaMap/releases/tag/v2.0.2) |
| 鹰眼 MCP 1.0.15 | 54 | 已核对 SHA-256 的 GitHub Chrome 扩展 `v1.0.7` 压缩包内服务文件。 [GitHub 发布](https://github.com/asaotomo/Hx0-HawkEye/releases/tag/v1.0.7) |
| 鹰眼 MCP 1.0.18 | 52 | 本机 `MCP-1.0.18-双浏览器通用` 服务文件。 |

上表保留候选版的历史记录。2026-12-14 修订版对照[鹰眼扩展 1.0.8](https://github.com/asaotomo/Hx0-HawkEye/releases/tag/v1.0.8)，MCP 服务仍为 1.0.15，full 模式实测有 55 个工具。工具数量随构建和启用配置变化，以 `/mcp status` 的结果为准。

候选版复核时，两个 GitHub 仓库标记的最新公开版本仍分别是 FofaMap 2.0.2 和鹰眼扩展 1.0.7。 [FofaMap 发布](https://github.com/asaotomo/FofaMap/releases/tag/v2.0.2) · [鹰眼发布](https://github.com/asaotomo/Hx0-HawkEye/releases/tag/v1.0.7)

## 余额与终端外观

在全屏终端可直接说「以后隐藏账户余额，也停止后台刷新」或「把余额显示回来」，也可以说「每一分半刷新一次余额」。主模型理解设置意图后，终端保存到当前配置并即刻应用。支持 30–3600 秒的刷新间隔，默认 60 秒。本机模型跳过云端余额查询。

直接问「当前余额显示是什么设置？」可以查看已保存的状态及本机已有的余额结果。手动刷新可用 `/balance refresh`。

可以直接说「换成浅色主题」或「主题跟随终端背景」，也可以问「现在用的是什么主题？」。主题切换立即生效，并保存在当前配置文件。

## DeepSeek 应用 API

初始化向导会询问是否启用 DeepSeek 扩展能力，默认关闭。选择启用后须填个人 DeepSeek API Key，保存在 `deepseek_tools.api_key`。原来的主模型继续理解请求和起草内容，扩展 Key 只由 DeepSeek 应用 API 使用。

前期手动串口终端的 Mac 首次安装实测从「管理 1 台设备」选择 Console，模拟交换机与终端在 115200 波特往返传输。首次脱敏提示直接回车保存为关闭，扩展密钥留空时向导要求重新填写。退出串口后进入原版全屏终端，可直接用自然语言抓取网页或开启智能脱敏。另一次初始化选择 LM Studio 的 Qwen3-VL，图片由 Qwen3-VL 分析，网页由 DeepSeek 扩展抓取并交回 Qwen3-VL 整理。主模型与扩展密钥分别保存，Mac 配置文件权限为 `0600`。

在全屏终端可说 `/settings 以后查网页和做播客时可以使用 DeepSeek 扩展`，或询问 `/settings 看看 DeepSeek 扩展当前有没有授权`。关闭时可说 `/settings 之后的媒体任务别再用 DeepSeek 扩展`。变更保存在当前配置，供后续 `/media` 请求使用。开启需要已录入扩展 Key，关闭后保留 Key 供以后重新启用。

在原版全屏终端可以直接描述需求，例如「把今天的排查记录整理成播客」或「读取 https://example.com/ 并解释用途」。主模型先理解意图，再调用对应能力。也可用 `/media` 直接进入媒体处理：

- `/media 把今天的排查记录生成一个播客`
- `/media 请把这句话读出来：巡检已经完成。`
- `/media 识别 ./scan.pdf 里面的文字`
- `读取 ./scan.pdf 的文字并整理巡检结论和待办，注明页码`
- `/media 转录 ./meeting.wav`
- `/media 根据 ./meeting.wav 整理会议纪要和待办事项`
- `/media 描述 ./console.png 中能看到的内容`
- `/media 查一下 IETF RFC 9293`
- `/media 读取 https://example.com/`
- `/media 搜索 IETF RFC 9293，并概括这个标准的主题`
- `/media 阅读 https://example.com/ 并用一句话说明这个网页的用途`
- `/media 当前主模型能看图片吗，上下文是多少？`
- `/media 列一下主模型服务商当前提供的型号`
- `/media 查一下 deepseek-v4-pro 的上下文和思考档位`
- `/media 查看可用的 DeepSeek 扩展模型和能力`

普通输入的媒体意图和参数由主模型一次返回。DeepSentry 会校验动作及原话中的链接、文件或文字，再按需抓取、分析或合成。只返回媒体类别的模型会继续使用原有的媒体意图请求。

主模型目录查询用当前主模型的服务地址和凭据。终端显示服务商实际返回的上下文、输入输出类型和思考档位。查询可用型号也可以直接输入 `/model list`。

要求整理时，DeepSeek 扩展搜索或抓取公开资料，当前主模型按摘要或正文回答。终端附上实际读取的来源链接。只要求搜索或抓取时仍显示原始结果。开启脱敏时，用户请求和网页材料会在发送给主模型前分开遮蔽，网页中的普通文字保留原意。 [DeepSeek 网页搜索与抓取](https://api-docs.deepseek.com/zh-cn/guides/search/)

录音纪要由 DeepSeek 扩展转录，当前主模型根据转写整理结论、待办和负责人。仅请求转录时会显示识别结果。支持 16 位 PCM WAV 和 Ogg Opus，单段最多 120 秒、8 MiB。开启文本脱敏时停止上传音频。 [DeepSeek 语音识别](https://api-docs.deepseek.com/zh-cn/guides/asr/)

已在 Mac 上用合成录音和 DeepSeek 语音识别实测。分别以 `deepseek-v4-flash` 和本机 LM Studio 为主模型完成纪要。LM Studio 收到的是转写文本，扩展 Key 和音频仍由 DeepSeek 扩展使用。

可用 `/image <路径>` 先附加一张图片，也可粘贴剪贴板图片。再输入 `/media 描述这张图` 或 `/media 提取截图中的文字`。只输入 `/media` 时会描述附件。附加图片的描述和文字识别优先使用支持图像的主模型。主模型明确仅处理文本时，可使用已授权的 DeepSeek 扩展。开启文本脱敏后，Mac 上可以从图片本机提取文字。 [DeepSeek 图像理解](https://api-docs.deepseek.com/zh-cn/guides/vision/) · [DeepSeek OCR](https://api-docs.deepseek.com/zh-cn/guides/ocr/)

模型目录缺少图像能力信息时，DeepSentry 会先用所选图片向当前主模型试一次。如果模型接口明确拒绝图像输入，已授权的 DeepSeek 扩展可接手。限流、网络错误和图片格式错误会结束本次请求。已附图时直接输入 `/media` 会描述附图，省去一次意图识别请求。

Mac 实测 `deepseek-v4-flash` 直接识别合成色卡。模拟目录缺失或报告过期时，LM Studio 的纯文本模型返回实际的图像能力错误，授权的 DeepSeek 扩展接手并完成图片理解和 OCR。关闭授权，或在主模型拒绝后开启脱敏，都会停止图片回退。限流和格式错误通过本机注入故障验证。

附图请求的意图结构仅包含处理动作和可选思考档位，文件由终端提供。Mac 上用 `deepseek-v4-flash` 直接输入自然语言完成了附图分析。LM Studio 的 `qwen3-0.6b` 也通过 `/media` 上的自然语言选择图片描述，随后按实际能力将附图交给已授权的扩展。

要求整理扫描件时，DeepSeek 扩展提取文档文字，当前主模型根据已识别页面整理结论、待办和出处。只要求提取时会逐页显示 OCR 结果。整理最多使用 24 KiB 识别文字，遇到缺页或不完整的识别结果会提示。图片整理可优先使用主模型的图像能力。

可以用一句话完成识别、整理和合成，例如「读 `./inspection.pdf`，把待办整理成暗潮男声 WAV」或「根据 `./meeting.wav` 整理纪要，再生成海星女声 PCM」。终端保留文字纪要，按要求另存音频。扫描件和录音沿用附件脱敏设置。语音合成前若开启脱敏，已生成的文字可以查看，程序会停止合成。

Mac 使用 `deepseek-v4-flash` 和实际 DeepSeek 接口验收。两页扫描 PDF 生成约 44 秒的 WAV，合成录音转写后生成约 19 秒的 PCM。两份音频均通过转写回验，包含原材料中的负责人和期限。附图识别使用当前主模型，关闭扩展授权后仍可查看文字纪要。以 LM Studio 的 `qwen3-vl-4b` 为主模型时，也完成了扩展转写、本地模型整理和约 13 秒的 WAV 合成。

播客根据当天 `reports/` 目录里已有最终结论的报告生成，音频默认保存为 `reports/podcast_*.wav`。可以说「把今天的排查记录做成英文播客，用暗潮男声」，或「用海星女声朗读 ./handover.md，输出 WAV」。朗读可读取用户明确指定的 UTF-8 `.txt`、`.md` 或 `.markdown` 文件。单次合成最多 10,000 个计费字符，汉字计为两个。默认使用海星女声和 WAV。要求原始 PCM 时，生成的 `.pcm` 是 24 kHz、16 位单声道音频。开启文本脱敏后，朗读文件内容会在发给语音服务前替换敏感值。 [DeepSeek 语音合成](https://api-docs.deepseek.com/zh-cn/guides/tts/)

Mac 使用 `deepseek-v4-flash` 和实际 DeepSeek 语音服务验收。约 10 KiB 的巡检报告生成了约 59 秒的可播放英文 WAV。开启脱敏后朗读指定文件生成 PCM，语音识别回读确认音频包含本机配置的替代值。合成连接建立后按 `Esc` 取消，输出目录中没有新增音频或临时音频文件。

可直接说「读 https://example.com/，概括用途并用暗潮男声生成一段 WAV 语音」。同一条请求会抓取或搜索公开资料，由当前主模型整理摘要，再按要求生成音频。终端显示文字摘要和实际来源链接，音频只朗读摘要。语音合成失败时，已完成的文字摘要仍会显示。 [DeepSeek 网页搜索与抓取](https://api-docs.deepseek.com/zh-cn/guides/search/) · [DeepSeek 语音合成](https://api-docs.deepseek.com/zh-cn/guides/tts/)

Mac 实测使用 `deepseek-v4-flash` 抓取 `example.com` 并生成约 22 秒的 WAV，搜索 RFC 2606 后生成约 28 秒的 PCM。语音识别回读确认 WAV 朗读了替代值。摘要完成后若开启脱敏，音频阶段会停止并提示重新提交。使用 LM Studio 的 `qwen3-vl-4b` 作主模型时，原主模型完成摘要，已授权的 DeepSeek 扩展完成抓取和合成。关闭授权后，终端会提示启用扩展。

图片分析优先使用支持图像的主模型。自动模式下，服务商目录报告的图片能力优先于模型别名里的提示。主模型明确不支持图像时，可以使用已授权的 DeepSeek 扩展。DeepSeek 主模型开启思考且档位自动时，Agent 根据任务为播客、图片分析、OCR 整理、录音纪要及网页总结选择 `low` 或 `high`，也理解「用最高思考强度」这类 `max` 请求。保存的固定档位或关闭思考设置优先。文本处理沿用人工问答的脱敏设置。

在 Mac 开启智能脱敏后，附上截图并直接说「提取图里的文字」即可在本机识别并显示原文。说「根据截图里的文字整理巡检待办」时，主模型只收到经过脱敏的识别文字，回显的替代值在本机恢复。也可在命令行运行 `deepsentry model ocr --redact --file screenshot.png`，图片 OCR 由 macOS Vision 在本机执行。需要分析画面或处理录音时，可提供相应的文本。 [Apple Vision 本机文字识别](https://developer.apple.com/documentation/vision/recognizing-text-in-images)

Mac 实测识别了带中英文、IP 和口令的合成截图。终端收到自然语言整理请求后，在本机读取中文引号里的图片路径。检查实际发送给 `deepseek-v4-flash` 的请求，图片字节和原始 IP、口令均留在本机。主模型回显地址替代值后，终端恢复了原值。

Mac 上也可以说「读取 `./巡检记录.pdf` 并按页整理待办」。PDFKit 会逐页读取可选文字，缺少文字层时用 Vision 识别整页。结果保留原页码，空白页显示「本页未识别到文字」。纯文字提取可运行 `deepsentry model ocr --redact --file ./巡检记录.pdf`。 [Apple PDFKit 页面文字](https://developer.apple.com/documentation/pdfkit/pdfpage/string) · [扫描页渲染](https://developer.apple.com/documentation/pdfkit/pdfpage/thumbnail(of:for:))

Mac 实测使用一份含文字页、扫描页和空白页的三页 PDF。真实 `deepseek-v4-flash` 收到的是已脱敏的分页文字，返回的整理结果保留了三个页码。终端恢复了模型回显的地址。原始 PDF、IP 和口令均留在本机。

DOCX 和 PPTX 可直接说「读取 `./巡检记录.docx` 的正文并整理待办」或「按幻灯片顺序总结 `./巡检汇报.pptx`」。程序只读取 Word 正文或 PPT 幻灯片的文字，保留 PPT 原顺序和编号。原文提取也可用 `deepsentry model ocr --redact --file ./巡检记录.docx`。Office 图片里的字可另存图片，然后在 Mac 用本机 OCR 提取。 [Microsoft Open XML 文本读取](https://learn.microsoft.com/zh-cn/office/open-xml/presentation/how-to-get-all-the-text-in-all-slides-in-a-presentation)

Mac 实测使用合成 DOCX 和重新排列过的 PPTX。主模型 `deepseek-v4-flash` 收到的是已经脱敏的正文，实际答复中的地址由终端还原。原始文件、演讲备注和隐藏幻灯片正文留在本机。

媒体请求先交由主模型判断用途。DeepSeek Chat Completions 使用 JSON 模式，LM Studio 使用结构化输出。DeepSentry 在调用媒体能力前还会校验动作与用户提供的文件路径或参数。 [DeepSeek JSON 模式](https://api-docs.deepseek.com/guides/json_mode/) · [LM Studio 结构化输出](https://lmstudio.ai/docs/developer/openai-compat/structured-output)

判断媒体意图遵循当前配置的 `llm_timeout_sec`。主模型超时或未给出可执行的结果时，终端会显示原因并结束本次媒体请求。

在终端环境中设置 `DEEPSEEK_API_KEY`，然后按需运行命令。`--input -` 表示从标准输入读取 UTF-8 文本。搜索、抓取、OCR、语音识别输出 JSON，语音合成写入新文件。具体能力、格式和计费见 [DeepSeek 应用 API](https://api-docs.deepseek.com/news/news261113/)。

```bash
deepsentry model ask --input question.txt --thinking high
deepsentry model ask --input question.txt --image display.png
deepsentry model search --input keywords.txt --count 5
deepsentry model fetch --url https://example.com/article
deepsentry model ocr --file document.pdf --purpose rich_layout_recognition
deepsentry model asr --file recording.wav
deepsentry model tts --input text.txt --out speech.wav
```

`ask` 默认使用 `deepseek-flash`，`--model deepseek-v4-pro` 可选用文本模型。`--thinking auto` 使用服务端默认设置，还可选择 `off`、`on`、`low`、`high`、`max`。 [DeepSeek 模型](https://api-docs.deepseek.com/quick_start/pricing/)

`model search`、`model fetch`、`model tts`、`model ocr` 和 `model asr` 沿用已保存的脱敏开关。开启时，搜索词和语音文稿先脱敏，搜索结果中的当次随机占位符在本机还原。生成的音频会读出脱敏后的文字。链接含敏感值时，程序会在发送前终止抓取。图像、文档和语音上传需要用 `--redact=false` 明确允许本次原样发送，该选项只影响本次命令。 [DeepSeek 搜索与抓取](https://api-docs.deepseek.com/guides/search/) · [文件与语音 API](https://api-docs.deepseek.com/news/news261113/)

## 模型选择与实时目录

离线查看内置候选可运行 `deepsentry model presets` 或在终端输入 `/model presets anthropic`。未列出已保存型号时，配置向导会保留同一连接下的选择。模型切换可输入 `/model use <ID>`，仅向当前账号查询目录，不需要原模型回答。无法核实或有多个匹配时不会保存。保存后退出程序再启动即可应用。

自然语言示例为 `/setting 把主模型改成 Claude Sonnet 5.5`。加上 `--preview` 可先查看选择，例如 `/setting --preview 把主模型改成 Claude Sonnet 5.5`。预览仍由当前模型理解请求，跳过目录核验和配置写入。

主程序初始化时，在填写 API 地址和密钥后会先读取模型目录。按 Tab 查看该账号返回的型号，也可手动输入 Model ID。选中型号后，向导显示服务商报告的上下文、输入输出类型和图像能力。云端模型的自动上下文保留为 `context_window_tokens: 0`。之后每次启动都会在同一服务地址读取所选主模型的上下文及自动图像能力，读取结果仅在本次进程内使用。手动指定的上下文及图像设置优先。目录连接失败或服务商未报告相应字段时，仍可用已有的预设与回退规则启动。 [DeepSeek 模型列表](https://api-docs.deepseek.com/zh-cn/api/list-models/)

使用期间可在全屏终端输入 `/model list` 查询主模型账号的目录。DeepSeek 仍接受旧兼容 ID `deepseek-v4-flash`，向导会保留显式配置的别名，目录显示服务商当前列出的 `deepseek-flash`。 [DeepSeek 模型及兼容别名](https://api-docs.deepseek.com/quick_start/pricing/)

初始化可直接选择 OpenRouter。配置密钥时，官方地址使用同一个区域的账号目录，型号受该账号的提供商偏好、隐私设置和 Guardrails 约束。未填写密钥时可查看公开目录。长目录默认显示型号总数和当前模型的能力，按 `Esc` 退出输入后按 `e` 可展开完整列表。Mac 实测从官方公开目录读取 476 个型号，选中模型的 131,072 token 上下文和图像输入能力显示在向导中，上下文随即应用到全屏终端。 [OpenRouter 账号目录](https://github.com/OpenRouterTeam/go-sdk/blob/main/models.go) · [区域地址](https://openrouter.ai/blog/announcements/us-in-region-routing/)

使用 xAI 官方地址时，`xai` 和原有的 `grok` 配置都从同一个区域并行读取对话模型的图像能力和上下文长度。按型号或明确的别名匹配后，`/model list` 显示合并结果。通用目录临时不可用时，已收到的图像能力仍可显示，上下文可使用手动配置或已有预设。 [xAI 目录接口](https://docs.x.ai/developers/rest-api-reference/inference/models) · [xAI 区域端点](https://docs.x.ai/developers/advanced-api-usage/regions)

新建 OpenAI 配置默认选择 `gpt-6.3-astra`，可从账号目录选择 `gpt-6.2-sol`、`gpt-6.1-terra`、`gpt-6-luna` 等可用型号。已有配置沿用显式填写的型号，默认协议为 Responses。GPT‑6.3 Astra 和 GPT‑6.2 Sol 支持图像输入，预算采用官方 1,050,000 token 窗口、922,000 token 输入和 128,000 token 输出上限。 [OpenAI 模型目录](https://developers.openai.com/api/docs/models) · [GPT‑6.3 请求参数](https://developers.openai.com/api/docs/guides/latest-model)

也可以直接说「重新读取当前服务商的模型目录，并刷新本会话的上下文和图片能力」。`/model list` 和这类自然语言请求会把最新观测用于当前终端的人工问答和媒体处理。手动配置优先。LM Studio 和 llama.cpp 使用已加载实例的窗口大小，Ollama 使用运行实例报告的窗口。 [LM Studio 模型列表](https://lmstudio.ai/docs/developer/rest/list)

服务端报告的最大输入 token 数用于计算历史预算，最大输出 token 数用于限制实际发出的请求。手动设置更低的输出预算可以继续使用。目录刷新只更新当前会话的观测，查询失败时沿用上一次成功取得的能力。 [DeepSeek 模型目录的输出上限](https://api-docs.deepseek.com/zh-cn/api/list-models/)

Mac 实测使用本机测试网关把目录输出上限从 4096 改为 1536。Chat Completions、Responses 和 Messages 三种协议发给真实 `deepseek-v4-flash` 的请求均采用了新上限。模拟目录返回 HTTP 503 后，后续问答继续使用 1536，并收到实际模型的答复。

Mac 上在同一终端重载同名 LM Studio 实例，实际窗口由 8,192 变为 12,288，再变为 16,384，刷新后工作区随之更新。纯文本实例时图片直接走已授权的扩展，换回视觉实例后图片交给主模型。目录暂不可用时沿用上次结果，手动设置的 32,768 token 窗口和图像关闭选项保持优先。`deepseek-v4-flash` 实测能理解自然语言刷新请求并发起一次正式目录查询，引用同一句话时作为普通问答处理。 [DeepSeek 模型列表](https://api-docs.deepseek.com/zh-cn/api/list-models/)

```bash
deepsentry model list
deepsentry model list --provider gemini
deepsentry model list --provider anthropic
deepsentry model list --provider openai
deepsentry model list --provider openrouter
deepsentry model list --provider xai
deepsentry model list --provider ollama
deepsentry model list --provider lmstudio
deepsentry model list --provider llamacpp
deepsentry model list --provider compatible --base-url http://127.0.0.1:1234/v1
```

每次运行都查询相应服务商的模型目录。凭据从 `DEEPSEEK_API_KEY`、`GEMINI_API_KEY`、`ANTHROPIC_API_KEY`、`OPENAI_API_KEY`、`OPENROUTER_API_KEY` 或 `XAI_API_KEY` 读取。兼容接口和 Ollama 可用 `--key-env` 指定凭据的环境变量名。结果包含服务商返回的模型 ID、token 上限、输入输出类型等。缺失字段表示服务商未报告该项。xAI 通过 `/v1/language-models` 返回 Grok 模型、别名和多模态能力。 [xAI 模型目录](https://docs.x.ai/developers/rest-api-reference/inference/models)

Ollama 默认连接 `http://127.0.0.1:11434`。目录用 `/api/tags` 列举模型。启动时从 `/api/ps` 读取所选模型已分配的上下文，从 `/api/show` 获取图像能力。配置省略 `:latest` 时也能识别该实例。 [Ollama 运行模型](https://docs.ollama.com/api/ps) · [Ollama 模型元数据](https://github.com/ollama/ollama/blob/main/docs/api.md#show-model-information)

LM Studio 默认连接 `http://127.0.0.1:1234`，优先读取原生目录。目录包含模型 ID、自定义实例 ID、模型上下文上限、实例实际分配的上下文和图片能力。模型链中的主模型也可按实例 ID 读取。旧服务未提供原生目录时使用同一地址的兼容目录。 [LM Studio 原生目录](https://lmstudio.ai/docs/developer/rest/list)

llama.cpp 默认连接 `http://127.0.0.1:8080/v1`。模型列表报告 ID、训练上下文和输入输出类型。配置为主模型后，DeepSentry 从同一服务的 `/props` 读取当前推理槽位的上下文及图片能力。仅查看目录时，查询运行时详情不会要求路由服务加载未运行的模型。 [llama.cpp 服务端 API](https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md)

这些本地服务的上下文和图像设置可在向导中保留为自动。读取结果只在本次进程中使用，同一主模型的无关设置保存后仍可使用。下次启动会重新读取实际配置。手动指定的上下文和图像设置优先。

## 多服务商问答

运行 `model list --provider <服务商>` 后，把服务商返回的 `id` 传给 `model ask --provider <服务商> --model <id>`。`ask` 支持 Gemini、Claude、OpenRouter、xAI、Ollama 和兼容 Chat Completions 的端点，也保留 DeepSeek 为默认服务商。`--image` 需要选择支持图像输入的模型，其他服务商使用各自的默认思考设置。Claude 单次问答的输出上限为 4096 tokens。命名服务商的 `ask` 可省略 `--model` 使用内置默认值，OpenAI 单轮问答走 Chat Completions。Ollama、LM Studio、llama.cpp、vLLM、SGLang、LocalAI、OpenRouter 和自定义网关请显式指定 ID。独立命令使用环境变量，Google 使用 `GEMINI_API_KEY`，千问使用 `DASHSCOPE_API_KEY`，其他内置云服务使用大写主服务商名加 `_API_KEY`，例如 `OPENAI_API_KEY` 和 `MINIMAX_API_KEY`。

```bash
deepsentry model ask --provider gemini --model "$GEMINI_MODEL" --image display.png --input question.txt
deepsentry model ask --provider anthropic --model "$CLAUDE_MODEL" --input question.txt --redact
deepsentry model ask --provider xai --model "$GROK_MODEL" --image display.png --input question.txt
deepsentry model ask --provider ollama --model "$OLLAMA_MODEL" --input question.txt --redact
deepsentry model ask --provider compatible --base-url http://127.0.0.1:1234/v1 --model "$LOCAL_MODEL" --input question.txt
```

xAI 图像问答接受最大 20 MiB 的 PNG 或 JPEG。 [xAI 图像输入](https://docs.x.ai/developers/model-capabilities/legacy/chat-completions#image-understanding)

## 文本脱敏与还原

运行 DeepSentry 初始化向导时，会说明智能脱敏的作用及限制，默认推荐「关闭」，用户可自行开启。也可运行 `deepsentry model setup`。首次交互式运行 `model ask` 时也会在读取提示词前询问。非交互运行沿用已保存的设置，尚未设置时默认关闭。

脱敏开关优先读取配置文件 `privacy.enabled`；缺少此项时兼容 `~/.deepsentry/operator-privacy.json`。随时运行 `deepsentry model setup` 修改。`model ask --redact` 或 `model ask --redact=false` 可覆盖本次问答，保存的默认值仍保留。

### 用自然语言调整设置

DeepSentry 全屏终端右上角显示智能脱敏状态，启动信息区也显示当前规则数。可以直接描述想改的配置，或使用 `/settings` 加自然语言。当前主模型读取真实配置结构和保存值，理解整句话并生成变更；支持配置文件全部字段，包括 SSH/SFTP/Telnet/FTP、目标列表、模型、API Key、服务地址、MCP、代理、聊天、调度与偏好，不需要用户记字段名。

普通输入由主 Agent 调用同一设置接口。程序不通过本地关键词决定设置意图；对模型提出的变更检查真实字段、数据类型与整体配置，备份后原子保存并回读。嵌套字段和列表可局部修改，未指定的凭据和配置继续保留，密码和密钥不在摘要回显。连接配置在 TUI 中热加载，成功登录后切换，失败保留原目标；明确只保存时不连接。主模型等需初始化的变更仍会明确提示重启。结果会说明已保存、生效时机及环境变量覆盖。

新增或更新格式脱敏规则时，主模型沿用已选择的思考模式，生成正则、名称、范围、正反例和限制。程序实际运行正反例及前后文保留检查，失败会将校验结果交回模型修正；仍无法通过则不保存，需要信息时展示模型的具体问题。页面默认显示保存结果、模型来源、范围和校验摘要；按 Tab 进入浏览，再按 `e` 展开完整正则、逐项样例和限制。程序不内置车牌等新格式的生成模板，样例通过也不代表覆盖所有实际格式。

主 Agent 的脱敏统计默认折叠原文。按 Tab 进入浏览后按 `e`，可查看该条模型请求的分类、原文、实际替换值与次数；窄屏逐项排列，宽屏显示表格。详情包含敏感原文，仅留在本机会话内存，不进入模型、JSON 事件、审计报告或 checkpoint；退出后不保留。

本地模型判断普通输入的意图时，沿用配置文件中的 `llm_timeout_sec`。等待期间可以按 `Esc` 取消并保留输入。

- `/settings 以后把敏感信息处理后再交给模型`
- `/settings 以后把 192.0.2.10 写成 198.51.100.10，帮我记住`
- `/settings 记住工单号的格式，OPS- 后跟四位数字，例如 OPS-3476。以后把这类编号脱敏`
- `/settings 把 OPS- 加四位数字的工单号标成「服务记录」，例如 OPS-3476，记住这条规则`
- `/settings 列出我记住的自定义脱敏规则`
- `/settings 把已有工单号规则的标签改成「匿名工单」`
- `/settings 保留工单号规则，恢复使用自动占位符`
- `/settings 晚上看太亮，终端用深色背景吧`
- `/settings 现在的推理强度是哪一档？`
- `/settings 后面的常规问答用低档思考`
- `/settings 把思考模式恢复成自动`

使用 DeepSeek 主模型时，可用自然语言查询、启停思考，或切换 `low`、`high`、`max`。后续请求沿用保存的选项。也可用 `/thinking status` 和 `/thinking low` 等终端命令。 [DeepSeek 思考模式](https://api-docs.deepseek.com/zh-cn/guides/thinking_mode/)

DeepSeek 的输出上限由思考过程和最终正文共用。媒体整理和人工问答会按思考档位追加默认预算，用户若自行设置了输出上限，则以该上限为准。 [DeepSeek Chat Completions API](https://api-docs.deepseek.com/zh-cn/api/create-chat-completion/)

Mac 实测使用 `deepseek-v4-flash`。简单网页摘要选择 `low`，详细证据评估选择 `high`，明确要求最高思考强度时，网页摘要和主模型图片分析使用 `max`。保存固定低档或关闭思考后，同样的最高档请求沿用设置。Responses 和 Anthropic 兼容接口也完成了网页整理，并遵守手动设置的 6,000 token 上限。

直接输入「现在最多等模型多久」「以后等主模型三分钟再超时」或「把模型等待时间恢复默认」即可管理 `llm_timeout_sec`。人工问答和媒体整理中的模型请求会立即使用新值。重启 DeepSentry 后，普通 Agent 任务也会读取保存值。如果超时设得太短，可用 `/settings 把模型等待时间恢复默认` 让模型理解并恢复 120 秒。

Mac 实测使用 `deepseek-v4-flash` 和本机延迟代理。超时为 2 秒时结束等待，改为 10 秒后收到同样延迟条件下的实际模型回答。重启后读取到 10 秒，恢复默认并再次重启后读取到 120 秒。

用 `/settings 当前主模型能看图片吗，上下文是多少？` 查看正在使用的配置。可以说 `/settings 把主模型的上下文限制在 32768 tokens` 或 `/settings 让图片输入按主模型能力自动判断`。直接输入「以后主模型每次回答最多输出 4096 个 token」可保存输出预算，也可说「把输出预算恢复自动」。更换主模型时，请写出 `/model list` 所列的完整型号，例如 `/settings 把主模型换成 deepseek-flash`。程序会查询当前服务商的目录核对型号。这些主模型设置会写入当前配置，重启后生效。

Mac 实测从 `deepseek-v4-flash` 切换到 `deepseek-flash` 并完成问答，再切回 `deepseek-v4-flash`。上下文和图像设置在重启时应用，也可恢复自动识别。目录未列出的型号不会写入配置。

设置语句会提交给模型，包括创建规则时明确给出的原文和替代值。规则保存到本机用户目录的 `~/.deepsentry/operator-privacy-rules.json`。开启智能脱敏后，命中会优先使用指定替代值。若替代值同时出现在原文，或可能和更长的值混淆，程序会使用当次随机占位符。

隐藏一类格式化值时，可以用自然语言提供规则名称、格式、示例及可选的替代标签。当前主模型生成正则，DeepSentry 确认它能完整遮蔽示例后，将名称、正则和标签保存到 `~/.deepsentry/operator-privacy-patterns.json`。示例值只用于校验。指定「服务记录」后，模型会收到类似 `[[DS_…_1:服务记录]]` 的占位符。值以相同写法重复出现时会沿用标记，其他值使用独立标记。原文中已有的普通文字「服务记录」保持原样。若标签包含当次识别出的敏感值，程序会省略标签。用 `/settings 删除工单号的格式脱敏规则` 可按名称删除。

规则清单从本机读取，显示固定替换的替代值、格式规则的名称及标签。替换源文本和正则表达式保留在本机规则文件中。更换或清除格式标签只需提供已保存的规则名称，旧格式继续生效。

可以直接说「把固定替代值 198.51.100.31 改成 198.51.100.39」或「删除替代值是 198.51.100.39 的那条固定规则」。模型判断这是更改还是删除，终端按现有替代值在本机查找规则。更新时保留原文，重启后继续使用新的替代值。删除固定规则后，内置规则仍可遮蔽能识别出的地址和凭据。

命令行的 `deepsentry model settings` 可以向模型提交同样的脱敏配置请求。它从标准输入或 `--input` 文件接受文本，服务商与 `model ask` 的参数一致。

日常提问直接在全屏终端输入框发送即可，主模型自行决定回答还是调用工具。`/ask <文本问题>` 是可选的单轮纯问答入口，不执行工具。所有已接受的斜杠命令均在屏幕日志保留输入；问答、设置结果和媒体结果分别显示标题，并渲染 Markdown 标题、重点、列表、代码和表格。它会沿用右上角显示的脱敏设置和已记住的替换规则。开启后，请求只向模型提交替代值，回显的替代值在本机还原。问答结果留在终端显示，可按 `Esc` 取消。

普通 Agent 的模型请求会脱敏文本上下文，包括用户输入、对话历史、工具结果和历史工具参数。模型逐字引用本轮替代值后，全屏终端可在最终结论中还原。归档的模型结论和对外回传继续使用替代值。工具参数在本机还原后经过正常校验与授权执行。原始图片保留在本机，继续使用可用文字或本机 OCR/元素工具。

主模型失败并切换到备用模型时，备用模型接收同一份脱敏历史。历史中含敏感值的工具调用标识会被替换，调用与结果继续配对。智能脱敏开启时，`/ask` 和设置请求也会省略配置中的模型用户标识。

在同一个运行中的会话里追问时，之前结论引用的工单号和地址会按本轮上下文重新脱敏。如果你这轮输入的真实地址恰好也是上一轮的替代值，程序会为两个地址分配不同的标记。对应关系留在内存中。重启后从 checkpoint 恢复时，仍可读取之前的脱敏结论。

长会话触发上下文压缩时，摘要请求和写入 checkpoint 的摘要继续使用替代值。当前会话可根据摘要继续追问，终端在模型逐字回显标记后恢复原值。摘要服务不可用时，本地保留的前情提要也会脱敏。

开启后，发送前将识别到的 IPv4/IPv6、邮件地址、常见密钥、凭据和密码替换成随机占位符。规则也识别 SNMP 团体字、带用户名密码的数据库连接串、常见 Webhook 密钥和签名链接。这一步和本地还原适用于所有问答服务商。一条请求内用相同写法重复出现的值共享标记。模型逐字引用标记时，CLI 会在本机输出中还原原值。映射只在内存中保留至本次命令结束。

粘贴 Console 配置时，规则也会遮蔽 Cisco IOS 的 `enable secret` 和用户口令、华为 VRP 的 `local-user password` 和 Console 认证口令，以及 Junos 的 `encrypted-password`。设备命令、加密类型和相邻配置保留给模型理解。原版终端也会识别粘贴文本里出现的已配置凭据，例如备用模型密钥、代理密码和通知凭据。 [Cisco IOS XE](https://www.cisco.com/c/en/us/td/docs/switches/lan/catalyst9300/software/release/26-x/configuration_guide/sec/b_26x_sec_9300_cg/controlling_switch_access_with_passwords_and_privilege_levels/g_how_to_configure_switch_access_passwd.html) · [华为 VRP](https://info.support.huawei.com/network/ptmngsys/Web/tsrev_s/en/content/s/09_edesk_Telnet_Login_Failure/edesk_Telnet_Login_Failure_edesk006.html) · [Junos](https://www.juniper.net/documentation/us/en/software/junos/cli-reference/topics/ref/statement/user-edit-system-login.html)

程序会结构化检查 JSON 文档、逐行 JSON 日志和 Markdown 的 `json` 代码块。默认规则能遮蔽嵌套凭据和已转义的值，同时保留字段上下文和原有排版。明确标注为 `json` 的代码块如果格式有误，程序会提示修正。问答还会遮蔽提示词里原样出现的当前 API Key，HTTP 请求头仍按服务商要求用于认证。

YAML 配置中已识别的敏感字段使用 `|` 或 `>` 多行值时，脱敏会替换值的各行内容，保留字段名、缩进和相邻字段。模型回显占位符时，DeepSentry 在本机恢复原值。

YAML 中单独声明的 `credentials` 等敏感字段，其嵌套映射或列表会替换为一个可还原的标记，保留父字段名和相邻配置。同一凭据在其他位置以解码后的文字或百分号编码再次出现时，也会遮蔽。带方括号的 IPv6 链接会保留端口和普通查询参数。凭据字段直接使用 YAML 别名，或凭据组依赖组外锚点时，请先展开该值。

Mac 实测用 `deepseek-v4-flash` 往返核对 YAML。送出的正文只含占位符及公开字段。CLI 逐字还原了合成配置的原始排版和转义，全屏终端也恢复了嵌套凭据和 IPv6 地址。后续构建对格式不完整的片段采用整段本机映射保护并继续处理；早期构建对损坏的凭据组和组外别名在发送前拦截，多行 JSON 脱敏同时通过复测。

```bash
deepsentry model redact --input question.txt
deepsentry model ask --input question.txt --redact
deepsentry model ask --input question.txt --redact --rules rules.json
```

规则文件采用 JSON 字符串数组。支持 Go 正则表达式。设置一个捕获组时，替换该组匹配的文字。没有捕获组时，替换整个匹配项。

```json
["设备编号=(OPS-[0-9]+)", "内部系统-[A-Z]{3}-[0-9]{4}"]
```

文本规则可能漏过未见过的格式，处理涉及隐私的内容前可先用 `model redact` 预览。终端还原后的结论可能重新包含敏感信息，应按原文密级保存。

## 2.0.7 功能验收范围

- 在 Apple Silicon Mac 本机构建并核对 `--version`。模拟串口重新通过被动匹配 38400 波特、命令往返和 `Ctrl+]` 退出。
- 串口、操作终端、文档、配置和模型相关包通过了 Intel Mac、Linux x64/ARM64/x86 与 Windows x64/x86 的交叉编译检查。Intel Mac 构建也在 Apple Silicon 的 Rosetta 环境实际核对了版本、模拟串口的 38400 波特匹配与收发，以及 PDF 文字页、扫描页和空白页的本机提取。
- Linux ARM64 通过本机 Docker 的 Ubuntu 容器运行检查。Linux 内核模拟串口被动匹配到 38400 波特并成功传递命令。串口稳定路径判断、Office 正文与幻灯片顺序、脱敏规则本机往返也通过了测试。
- Intel Mac、Linux、Windows 真机以及物理串口设备仍待验收。
- 使用实际 `deepseek-v4-flash` 验证模型目录、三种请求协议、自然语言设置与脱敏还原。DeepSeek 扩展的搜索、抓取、OCR、语音识别和合成也在 Mac 上实际调用。模型测试配置文件校验值前后一致。
- FofaMap 与鹰眼已验证的版本和传输方式见本页 MCP 连接状态。OpenAI 云端推理、xAI 账号目录成功查询和 OpenRouter 私有账号目录成功查询需对应的有效密钥继续验收。
- 正式发行包包含本页说明、七个平台主程序和 SHA-256 校验清单，构建与平台验证范围见 [2.0.7 验证说明](Verification-2.0.7.md)。

## 从源码构建

```bash
CGO_ENABLED=0 go build -trimpath -o build/deepsentry ./cmd
go test ./internal/modelservice ./internal/serialconsole ./internal/operatorcli
```


### 旧 Windows 控制台

支持 Windows 10 / Server 2016 及以上的 CMD、PowerShell 和 Windows Terminal。旧控制台会使用兼容图标、边框和适合其色彩能力的主题，小窗口减少回复缩进，保留中文换行和时间戳。拖动选择与滚轮仍可用，空闲移动鼠标不再触发刷新；旧控制台最多每秒刷新 30 帧。

检测到系统不能启用 VT 时，自动改用普通 CLI，并停止发送颜色、清屏和鼠标控制序列。若只是不支持 VT 输入，会使用兼容的键盘模式，同时关闭会使点击暂停输出的 QuickEdit。可用 `DEEPSENTRY_LEGACY_CONSOLE=1` 强制兼容渲染，用 `DEEPSENTRY_KEEP_CONSOLE_FONT=1` 保留控制台原字体。

已有自定义脱敏规则会作为数据提供给设置模型，因此新增规则后，可继续说“把设备标签的替代标签改成设备记录”。固定替换规则的原文不会放入这份状态；开启脱敏时，状态中的敏感值也会先被替换。

## 本地 AI 脱敏与热切换（11 月 29 日补充）

常用设置开启智能脱敏后，可选 `rules` 正则映射或 `local_ai` 本地小模型识别并由正则补充。服务独立于主模型，支持 LM Studio、原生 Ollama、vLLM 和自定义 Chat 兼容地址，模型 ID 来自服务目录或用户填写，不自动下载。自定义地址若位于远端，待识别文本会发送到该地址；本机模式应使用回环或可信私有地址。

```yaml
privacy:
  enabled: true
  engine: local_ai
  local_ai:
    provider: lmstudio
    api_url: http://127.0.0.1:1234/v1
    model_name: 你的实际模型ID
    api_key: ""
    timeout_sec: 20
    max_input_bytes: 65536
    on_failure: rules
```

本机先按规则保护已知凭据，再让所选小模型提取精确实体，只接受原文中存在的值。线上主模型收到替换值并规划操作，本机在字段校验、目标选择和风险判断前还原工具参数，设备结果再次脱敏，最终回复在本机还原。映射只存在于内存。小模型不改写全文，不生成命令，不取得工具权限。JSON 键和公开配置 schema 保持结构，用户实际保存值单独脱敏；历史片段缓存、小字段合批处理，优先处理最新资料。

`on_failure: rules` 会明确提示并按正则继续，语义识别范围可能减少；`pause` 则暂停本轮，不发送未完成处理的内容。小模型可能漏识别或误判，也会增加等待，不能保证任意模型或任意任务完全无损；默认仍推荐关闭，由用户了解效果后选择。日志中可查看识别耗时，按 Tab、`e` 展开实际映射。

自然语言示例：`/settings 开启本地小模型脱敏，使用 LM Studio，地址 http://127.0.0.1:1234/v1，模型填服务实际加载的ID，失败时回退正则继续`。引擎、接口和开关供后续请求读取，无需重启。服务离线时依所选失败策略处理；保存配置不等于模型已加载。

`/mode` 支持 local、ssh、sftp、telnet、ftp、fleet、console；附目标名使用保存的目标，缺少账号密码则私有交互输入。手动模式不覆盖启动默认；`/mode reload` 加载保存值。正在执行时先停止原任务，验证候选后切换目标及上下文。`/settings` 要求切换时同样热加载；明确只保存时使用 `activate:false`。执行/校验错误返回模型自动修正，最多三轮；结果区分文件保存、运行状态及需要重启的其他配置。`/restart` 只新建对话。

`/media` 后的自然语言直接进入主 Agent，由主模型决定读取资料、创作文本并调用媒体工具。原始附件仍走相应提取与授权流程。已移除专用跑分平台模块、命令、工具和配置；通用内部性能测试及 CTF/AWD 工具保留。

接口实现依据 [LM Studio Chat 文档](https://lmstudio.ai/docs/developer/openai-compat/chat-completions)、[Ollama Chat 文档](https://docs.ollama.com/api/chat) 和 [vLLM 兼容服务文档](https://docs.vllm.ai/en/stable/serving/openai_compatible_server/)。
