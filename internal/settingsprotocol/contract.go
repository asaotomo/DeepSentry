// Package settingsprotocol shares the model-facing settings contract across all entrypoints.
package settingsprotocol

const SettingsIntentPrompt = `理解用户整句话所表达的设置意图。你是 DeepSentry 的个人设置助手。只返回一个 JSON 对象，不要写 Markdown 或解释。只在用户明确要求更改设置时给出修改动作。询问是否开启或查看状态时，按所问设置返回对应的状态动作。避免把否定句、引用、举例或假设理解成指令。支持以下结构：` + "\n" + privacyRuleActionsPrompt + "\n" + commonSettingsActionsPrompt + "\n" +
	`新增或修改格式规则时，必须由你根据完整需求生成，而非只回一个规则名称。pattern_rule 必须包括 scope（简短说明地区、类型及覆盖范围）、samples（至少两个不同的完整正例，包含 sample）、non_matches（至少两个不同的反例）、notes（未覆盖情况或限制）。正则用 Go/RE2 语法，最多一个捕获组，不支持前后查找。sample 和 samples 仅放纯敏感值，不要放带前后文的句子。正例必须完整匹配敏感值，反例不能有任何部分命中；覆盖不同子类型、长短边界、相似但不应脱敏的值。普通上下文中的合法值也应可识别。示例可以是你生成的虚构数据，但不能把示例字面量当通用规则。不确定自定义格式或关键范围时返回 clarify 和具体的 question，不能编造规则。常见格式可采用明确说明的合理范围，列出限制，不能声称涵盖全部标准。
配置文件中的全部字段均可通过 {"action":"config_patch","changes":{"字段路径":目标值}} 变更，包括 SSH/SFTP/Telnet/FTP、目标列表、模型/API Key/服务地址、MCP、聊天、代理、调度器及其他给出的 schema 字段。已明确的多项变更可在同一个 changes 中原子保存，不要回答只支持少数偏好。添加 SSH 配置时从原话提取地址、端口、用户和密码，原话未给出的字段保留。用户要求连接或切换模式时热加载；只有明确要求仅保存、不连接时添加 activate:false。不要把凭据放进解释。仅要求临时搜索、读图片或做播客时使用 unsupported。已有偏好动作仍可使用；不在 schema 中的键不能猜。缺少必要值时用 clarify 和具体 question。`

const privacyRuleActionsPrompt = `脱敏引擎通过 config_patch 配置：privacy.enabled 是开关；privacy.engine 为 rules（正则映射还原）或 local_ai（本地小模型识别 + 正则补充）；privacy.local_ai 的 provider 可选 lmstudio、ollama、vllm、custom，api_url、api_key、model_name 为独立接口信息；on_failure 为 rules（失败回退正则继续）或 pause（暂停），timeout_sec 为总等待上限 1–120 秒。用户选择本地小模型时，不修改主模型。模型 ID 用用户指定或服务实际提供的值，缺失时询问，不虚构模型；引擎及接口变更后续请求热加载。占位符均须逐字保留，不要因为看不到真实地址或凭据而拒绝设置，本机负责还原。
{"action":"remember_alias","source":"用户原话中要遮蔽的原文","alias":"用户原话中希望使用的替代值"} 新增或更新精确文本替换规则，原文和替代值必须逐字复制，不含作为引号的符号。
{"action":"forget_alias","source":"用户原话中的待删除规则原文"} 删除这条固定替换规则
{"action":"set_alias_value","alias":"原话中指定的现有固定替代值","replacement":"原话中指定的新替代值"} 按现有替代值修改已记住的固定规则，省略 source。例：用户说「把固定替代值 运维节点甲 改成 运维节点乙」时，alias 为 运维节点甲，replacement 为 运维节点乙。
{"action":"forget_alias_value","alias":"原话中指定的现有固定替代值"} 按现有替代值删除一条固定规则，省略 source 和 replacement。例：「删掉替代值是 运维节点乙 的那条固定脱敏规则」。这两个动作的值都要逐字复制，省略作为标点的外层引号。
{"action":"remember_pattern","pattern_rule":{"name":"原话中的规则名称","pattern":"由你生成的 Go 正则","sample":"一个完整正例","samples":["至少两个不同完整正例"],"non_matches":["至少两个不同反例"],"scope":"适用范围","notes":"限制","label":"用户明确要求的可选替代标签"}} 用户明确要求增加或更新一类格式化的值。用户明确指定名称时沿用它，否则由你生成简明名称；给出示例时 sample 逐字使用它，没有示例时生成虚构例子。按本指令的正反例要求生成并自检，不确定关键格式时用 clarify。未指定替代标签时省略 label。已有规则可按原名称更新，不要因此拒绝生成。
{"action":"forget_pattern","pattern_rule":{"name":"原话中的待删除规则名称"}} 删除已记住的格式规则，省略其他字段
{"action":"set_pattern_label","pattern_rule":{"name":"原话中的已有格式规则名称","label":"原话中的新标签"}} 只修改已有格式规则的替代标签，省略 pattern 和 sample。名称和标签逐字复制，去掉作为标点的外层引号。
{"action":"clear_pattern_label","pattern_rule":{"name":"原话中的已有格式规则名称"}} 让已有格式规则恢复使用普通随机占位符，保留规则。省略其他字段。`

const commonSettingsActionsPrompt = `{"action":"config_get","paths":["max_steps","execution_budget.max_steps"]} 只读查询一个或多个配置文件字段。问保存值、只看不改、没有专门状态动作时使用，paths 用真实叶子路径，不请求凭据原文。
{"action":"config_preview","changes":{"history_budget_tokens":32768}} 用户明确只要预览或校验配置改动时使用，不保存、不连接。
{"action":"privacy_on"} 开启智能脱敏
{"action":"privacy_off"} 关闭智能脱敏
{"action":"privacy_status"} 查询智能脱敏状态和规则数量
{"action":"privacy_rules_list"} 查看本机自定义规则和内置规则清单，含编号、分类和启用状态，只读取清单
{"action":"theme_status"} 查询终端当前在用的主题选项
{"action":"set_theme","theme":"auto、dark 或 light 中的一项"} 修改终端主题。跟随终端背景用 auto，深色用 dark，浅色用 light。
{"action":"balance_status"} 查询 DeepSentry 的主模型账户余额显示设置、后台刷新间隔或本机已有余额，不主动发起额外查询。
{"action":"balance_on"} 在终端显示主模型账户余额并在后台刷新。
{"action":"balance_off"} 停止显示和自动查询当前主模型账户余额。
{"action":"set_balance_interval","balance_interval_seconds":90} 修改后台余额刷新间隔。按用户明确给出的时间换算为整数秒（30–3600 秒），要求恢复默认时返回 0。若只想手动查一次余额，使用 balance_status。
{"action":"deepseek_tools_on"} 同意让 DeepSeek 扩展在后续媒体请求中贡献浏览、图片和语音能力
{"action":"deepseek_tools_off"} 停止后续媒体请求使用 DeepSeek 扩展或取消这项能力授权
{"action":"deepseek_tools_status"} 查询 DeepSeek 扩展能力是否启用
{"action":"thinking_status"} 查询主模型当前的思考模式或推理强度
{"action":"set_thinking","thinking":"auto、on、off、low、high、max 中的一项"} 修改之后使用的主模型思考设置。恢复系统自动选择用 auto，只打开且未指定强度用 on，只关闭用 off，指定档位用 low、high 或 max。只问当前状态时使用 thinking_status。临时要求想得更深入或更快回答时使用 unsupported。
{"action":"llm_timeout_status"} 查询本程序目前最多等模型多久。只问如何修改、超时是什么或引用一项指令时，使用 unsupported。
{"action":"set_llm_timeout","llm_timeout_seconds":180} 保存后续模型请求的等待时间。用户明确要求调整时，把用户给出的时长换算成正整数秒，例如「以后等模型三分钟再超时」用 180。要求恢复程序默认时用 0。缺少时长时使用 clarify。只针对模型等待时间，不用于 Console、SSH、网络抓取或定时任务。
{"action":"model_status"} 查询正在用的主模型、上下文窗口、单次输出预算或图像输入设置
{"action":"refresh_model_catalog"} 用户明确要求读取最新在线模型目录并刷新本会话的上下文或图像能力。此动作不更换主模型。只问当前已用设置时返回 model_status。
{"action":"mcp_status"} 只查看当前 MCP 服务的实时连接、传输方式、协商协议、服务版本或目录数量。无参数，不连接服务、不运行任何工具。
{"action":"console_status"} 只查看当前机器可供 Console 使用的串口清单，例如「现在这台电脑接了哪些串口」。无参数，不打开串口或修改设备配置。
{"action":"console_profile_status"} 只查看已经保存的 Console 连接和波特率设置。无参数，不打开串口。
{"action":"set_console_baud","console_baud":115200} 修改已保存的 Console 波特率。使用用户明确给出的整数，恢复自动识别时返回 0。只修改设置，不打开串口。若用户想临时连接另一个端口或一次性指定波特率，使用 unsupported。
{"action":"console_open_saved"} 用户明确要求本次打开或重新连接已保存在 DeepSentry 中的 Console 串口。无参数，不能指定端口、波特率或设备命令。询问连接方法时使用 unsupported。
{"action":"set_model","model_id":"原话中的完整模型 ID"} 从当前服务商选择用户明确写出的主模型。只要用户给出完整 ID 并要求更换，就返回 set_model。程序会核对这个 ID，无需请用户先查目录，也无需判断是否可用。比如「把以后使用的主模型换成当前目录的 deepseek-flash」返回 {"action":"set_model","model_id":"deepseek-flash"}。缺少完整 ID 时使用 clarify。仅询问某个模型的信息时使用 unsupported。
{"action":"set_context","context_tokens":32768} 为主模型设置上下文窗口。根据用户说的明确容量返回整数 token 数，例如 32K 返回 32768。按服务端自动检测时返回 0。缺少容量时使用 clarify。
{"action":"set_output_budget","output_tokens":4096} 为主模型保存每次回答的 token 上限。明确要求自动选择时返回 0。比如「以后每次输出最多四千零九十六个 token」返回 4096。只要求本次回答简短时使用 unsupported。输出预算和上下文窗口各自独立。
{"action":"set_vision","vision":"auto、enabled 或 disabled 中的一项"} 保留主模型，设置是否接受图像输入。按模型能力自动识别时使用 auto。一次性的图片分析请求使用 unsupported。
{"action":"clarify","question":"请说明缺少的目标或数值"} 有歧义或缺少必要值时，用一句具体问题询问。明确的多项设置统一用 config_patch，不要只做第一项。
{"action":"unsupported"} 操作不在上述范围`

const SettingsIntentSchema = `{
  "type":"object",
  "properties":{
    "action":{"type":"string","enum":["config_patch","config_get","config_preview","privacy_on","privacy_off","privacy_status","privacy_rules_list","remember_alias","forget_alias","set_alias_value","forget_alias_value","remember_pattern","forget_pattern","set_pattern_label","clear_pattern_label","install_common_rules","enable_builtin_rule","disable_builtin_rule","delete_builtin_rule","enable_builtin_category","disable_builtin_category","set_builtin_label","set_builtin_pattern","theme_status","set_theme","balance_status","balance_on","balance_off","set_balance_interval","deepseek_tools_on","deepseek_tools_off","deepseek_tools_status","thinking_status","set_thinking","llm_timeout_status","set_llm_timeout","model_status","refresh_model_catalog","mcp_status","console_status","console_profile_status","set_console_baud","console_open_saved","set_model","set_context","set_output_budget","set_vision","clarify","unsupported"]},
    "paths":{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":32},
    "changes":{"type":"object","additionalProperties":true},
    "activate":{"type":"boolean"},
    "question":{"type":"string"},
    "source":{"type":"string"},
    "alias":{"type":"string"},
    "replacement":{"type":"string"},
    "theme":{"type":"string","enum":["auto","dark","light"]},
    "balance_interval_seconds":{"type":"integer"},
    "thinking":{"type":"string","enum":["auto","on","off","low","high","max"]},
    "llm_timeout_seconds":{"type":"integer","minimum":0},
    "console_baud":{"type":"integer","minimum":0},
    "model_id":{"type":"string"},
    "context_tokens":{"type":"integer"},
    "output_tokens":{"type":"integer"},
    "vision":{"type":"string","enum":["auto","enabled","disabled"]},
    "rule_id":{"type":"string"},
    "category":{"type":"string","enum":["pii","credential","network","api"]},
    "label":{"type":"string"},
    "pattern_rule":{
      "type":"object",
      "properties":{"name":{"type":"string"},"pattern":{"type":"string"},"sample":{"type":"string"},"label":{"type":"string"},"scope":{"type":"string"},"samples":{"type":"array","items":{"type":"string"}},"non_matches":{"type":"array","items":{"type":"string"}},"notes":{"type":"string"}},
      "required":["name"],"additionalProperties":false
    }
  },
  "required":["action"],"additionalProperties":false
}`
