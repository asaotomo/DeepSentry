package settingsprotocol

import (
	"ai-edr/internal/modelservice"
	"fmt"
	"strings"
)

// BuiltinPrivacyActionsPrompt tells the settings model how to address built-in rules.
// The program owns the expressions. The model only chooses an action and an id.
func BuiltinPrivacyActionsPrompt() string {
	var b strings.Builder
	b.WriteString("\n内置脱敏规则由程序写入规则文件。清单里已有的格式可返回对应编号。清单里没有的格式由你按用户需求生成 remember_pattern，完整提供正则、适用范围、正反例和限制。关键格式不明确时用 clarify 和具体 question，不要猜测。不要把明确的「增加常用规则」答成 clarify。Go 正则的 \\b 只识别 ASCII 单词边界，中文开头不要直接加 \\b；最多一个捕获组；没有捕获组时整段匹配都将被遮蔽，有捕获组时只遮蔽这个组。因此唯一捕获组必须包住敏感值本身，边界分组要用非捕获组 (?:...)；不能吞掉边界字符，不支持前后查找。Go 正则按分支顺序取首个匹配而非自动最长，具有共同前缀的不同长度分支必须长分支在前，防止长值只遮掉短前缀。\n")
	b.WriteString(`{"action":"install_common_rules"} 用户要增加、补上或启用常用、常见、内置脱敏规则，且没有点名某一条或某一类。例如「帮我增加一个常用脱敏规则」。` + "\n")
	b.WriteString(`{"action":"enable_builtin_rule","rule_id":"pii-cn-phone"} 用户点名清单中的一条，并要求增加、添加或启用时使用。rule_id 必须来自清单。不要因为原话没有示例而返回 clarify。` + "\n")
	b.WriteString(`{"action":"disable_builtin_rule","rule_id":"pii-cn-phone"} 关闭一条，规则仍留在文件里。` + "\n")
	b.WriteString(`{"action":"delete_builtin_rule","rule_id":"pii-cn-landline"} 从规则文件删除一条。` + "\n")
	b.WriteString(`{"action":"enable_builtin_category","category":"pii"} 启用同一类。pii 是个人信息，credential 是凭据、密钥、令牌，network 是网络标识，api 是 Webhook 和接口。` + "\n")
	b.WriteString(`{"action":"disable_builtin_category","category":"pii"} 关闭同一类。` + "\n")
	b.WriteString(`{"action":"set_builtin_label","rule_id":"pii-cn-id","label":"证件"} 只改替代标签。新标签必须逐字出现在原话里。` + "\n")
	b.WriteString(`{"action":"set_builtin_pattern","rule_id":"pii-cn-id","pattern_rule":{"name":"身份证号","pattern":"Go 正则","sample":"原话中的完整示例"}} 修改这一条的正则。示例必须逐字出现，正则要匹配整个示例，且不能把示例原文写进正则。` + "\n")
	b.WriteString("规则清单：\n")
	for _, rule := range modelservice.BuiltinPrivacyCatalog() {
		state := "默认关闭"
		if rule.Enabled {
			state = "默认启用"
		}
		fmt.Fprintf(&b, "- %s · %s · %s · %s · 说法：%s\n", rule.ID, rule.Category, rule.Name, state, strings.Join(append([]string{rule.Name}, rule.Aliases...), "、"))
	}
	return b.String()
}
