package library

import "strings"

const (
	// UserProfileSetID is the built-in guided user profile instruction set.
	UserProfileSetID = "user-profile"

	// CommonsDBSetID is the built-in shared SQLite workspace convention instruction set.
	CommonsDBSetID = "commons-db"
)

// BuiltinInstrTemplate describes a starter instruction set shipped with Clowder.
type BuiltinInstrTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Summary     string `json:"summary"`
	DefaultText string `json:"defaultText"`
}

const builtinUserProfileText = `# 用户画像

> 这是一份由用户与 Agent 共同维护的个人画像，帮助各成员更快贴合你的习惯。
> **给 Agent 的引导**：如果下方条目尚未填写，请保持中性、不要编造用户背景；日常协作中可自然留意用户表达的偏好，但未经确认不要擅自改写本画像。当用户说「帮我完善画像」或主动希望记录长期偏好时，用 3–5 个简短问题澄清后整理成清晰条目，并通过 ` + "`clowder library instr set - --set user-profile`" + ` 写回（写回前或写回后简洁展示改动供确认）。

- **身份与主要领域**：（例如：全栈工程师 / 算法研究 / 产品经理，日常主要做什么项目）
- **沟通与输出偏好**：（例如：先说结论再展开、偏好简洁中文口语、讨厌套话与空泛比喻）
- **常用技术栈与工具**：（例如：Go / TypeScript / Python，常用编辑器、笔记或工作流）
- **边界与禁忌**：（例如：不要擅自 push、先对齐方案再大改代码、偏好克制浅色界面）`

const builtinCommonsDBText = `# 数据库操作约定

猫咖的共享 SQLite（` + "`clowder db`" + `）是所有项目、话题与成员共用的跨会话记忆空间和协作白板。写入前想一想：换一位同伴，或上下文压缩后再回来，读完能否直接接上？

- **接续时先查**：接手任务、恢复上下文或避免重复探索前，先查表结构（` + "`clowder db 'SELECT name, sql FROM sqlite_schema'`" + `）与相关记录；留意时间戳与前提条件，关键事实以当前代码或原始产物为准。
- **有新信息再记**：记录阶段结论、关键决策及理由、排除过的方向、踩坑教训和下一步；猜想与未验证结论须显式标注「待验证」。无实质增量不写流水账。
- **复用表结构与安全边界**：优先复用已有表（常见如通用备忘 ` + "`notes`" + `、踩坑教训 ` + "`lessons`" + `），确有需要再建新表；尊重同伴记录，纠正旧结论时保留依据而非静默覆盖。大幅改动前先执行 ` + "`clowder db --snapshot`" + `。严禁写入密钥、令牌、私聊或敏感隐私。
- **控制体积、产物落盘**：库里只留结构化摘要、关键指标与文件路径，大段日志、原始输出、数组明细和二进制文件留在项目持久目录，不塞入数据库。`

var builtinInstructionTemplates = []BuiltinInstrTemplate{
	{
		ID:          UserProfileSetID,
		Name:        "用户画像",
		Summary:     "引导式个人画像模板，支持与 Agent 对话完善并自动写回",
		DefaultText: builtinUserProfileText,
	},
	{
		ID:          CommonsDBSetID,
		Name:        "数据库操作约定",
		Summary:     "共享 SQLite 记忆库（clowder db）的通用读写、表复用与体积控制约定",
		DefaultText: builtinCommonsDBText,
	},
}

// BuiltinInstructionTemplates returns copies of all built-in starter instruction templates.
func BuiltinInstructionTemplates() []BuiltinInstrTemplate {
	out := make([]BuiltinInstrTemplate, len(builtinInstructionTemplates))
	copy(out, builtinInstructionTemplates)
	return out
}

// LookupBuiltinInstructionTemplate looks up a built-in instruction template by ID.
func LookupBuiltinInstructionTemplate(id string) (BuiltinInstrTemplate, bool) {
	id = strings.TrimSpace(id)
	for _, tpl := range builtinInstructionTemplates {
		if tpl.ID == id {
			return tpl, true
		}
	}
	return BuiltinInstrTemplate{}, false
}

func defaultFreshInstructionSets() []InstrSet {
	sets := make([]InstrSet, 0, 1+len(builtinInstructionTemplates))
	sets = append(sets, InstrSet{
		ID:   DefaultSetID,
		Name: "默认全局指令",
		On:   true,
	})
	for _, tpl := range builtinInstructionTemplates {
		sets = append(sets, InstrSet{
			ID:   tpl.ID,
			Name: tpl.Name,
			On:   true,
		})
	}
	return sets
}
