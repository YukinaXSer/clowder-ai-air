package engine

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

const (
	maxHistoryChars = 6000
	maxPerMsgChars  = 1600
)

// BuildSystemPrompt composes the agent's L0 identity, attached projects, teammate roster,
// explicit Layer 1 action contract (ADR 003), and persistent memories.
func BuildSystemPrompt(self store.Agent, topic store.Topic, allAgents []store.Agent, memories []store.Memory) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# 你的身份\n")
	fmt.Fprintf(&b, "- 名称：%s（@%s）\n", self.DisplayName, self.Name)
	if self.Role != "" {
		fmt.Fprintf(&b, "- 职责：%s\n", self.Role)
	}
	if self.Persona != "" {
		fmt.Fprintf(&b, "- 风格：%s\n", self.Persona)
	}
	if len(self.Restrictions) > 0 {
		fmt.Fprintf(&b, "- 硬约束：\n")
		for _, r := range self.Restrictions {
			fmt.Fprintf(&b, "  - %s\n", r)
		}
	}

	if len(topic.Projects) > 0 {
		fmt.Fprintf(&b, "\n# 本话题关联项目目录\n")
		for _, p := range topic.Projects {
			fmt.Fprintf(&b, "- %s：`%s`\n", p.Name, p.Path)
		}
	}

	var teammates []store.Agent
	for _, a := range allAgents {
		if a.ID != self.ID && a.Available {
			teammates = append(teammates, a)
		}
	}
	if len(teammates) > 0 {
		fmt.Fprintf(&b, "\n# 同伴成员\n")
		fmt.Fprintf(&b, "| ID | 名称 | 职责 |\n|---|---|---|\n")
		for _, t := range teammates {
			fmt.Fprintf(&b, "| `%s` | %s | %s |\n", t.ID, t.DisplayName, t.Role)
		}
	}

	fmt.Fprintf(&b, "\n# 显式协作动作协议（Layer 1）\n")
	fmt.Fprintf(&b, "- 正常用人话汇报结论；普通正文里的 `@某人` 不会自动触发其他成员。\n")
	fmt.Fprintf(&b, "- 若本轮结束需要触发下一步，请在回复**最末尾**附单个 ```clowder-action JSON 块：\n")
	fmt.Fprintf(&b, "  - 交接给同伴：`{\"action\":\"handoff\",\"targets\":[\"codex\"],\"goal\":\"审校改动并补测试\"}`\n")
	fmt.Fprintf(&b, "  - 并行派发并汇合：`{\"action\":\"parallel\",\"targets\":[\"codex\",\"gemini\"],\"goal\":\"分别检查后端与前端\",\"thenNotify\":\"human\"}`\n")
	fmt.Fprintf(&b, "  - 请人类拍板：`{\"action\":\"ask_human\",\"question\":\"刷新窗口设几天？\",\"options\":[\"7 天 + 自动续签\",\"30 天免打扰\"]}`\n")
	fmt.Fprintf(&b, "  - 直接收口（默认，可不写块）：`{\"action\":\"done\"}`\n")

	var l0Mems []store.Memory
	agentScope := "agent:" + self.ID
	for _, m := range memories {
		if m.Scope == "global" || m.Scope == agentScope {
			l0Mems = append(l0Mems, m)
		}
	}
	if len(l0Mems) > 0 {
		fmt.Fprintf(&b, "\n# 长期记忆\n")
		for _, m := range l0Mems {
			fmt.Fprintf(&b, "- [%s/%s] %s\n", m.Scope, m.Key, m.Content)
		}
	}

	return strings.TrimSpace(b.String())
}

// BuildTurnPrompt formats topic memories, incremental cross-agent history since lastSeenSeq,
// optional critique tag, explicit handoff goal, and trigger content.
func BuildTurnPrompt(
	self store.Agent,
	agentNames map[string]string,
	unseenHistory []store.Message,
	trigger store.Message,
	topicMemories []store.Memory,
	critique bool,
	handoffGoal string,
) string {
	var b strings.Builder

	if len(topicMemories) > 0 {
		fmt.Fprintf(&b, "[本话题记忆]\n")
		for _, m := range topicMemories {
			fmt.Fprintf(&b, "- %s: %s\n", m.Key, m.Content)
		}
		fmt.Fprintf(&b, "[/本话题记忆]\n\n")
	}

	var filtered []store.Message
	for _, m := range unseenHistory {
		if m.ID == trigger.ID {
			continue
		}
		if m.SenderType == store.SenderAgent && m.AgentID == self.ID {
			continue
		}
		if strings.TrimSpace(m.Content) == "" {
			continue
		}
		filtered = append(filtered, m)
	}

	if len(filtered) > 0 {
		var lines []string
		total := 0
		for i := len(filtered) - 1; i >= 0; i-- {
			m := filtered[i]
			who := "用户"
			if m.SenderName != "" && m.SenderType == store.SenderUser {
				who = m.SenderName
			} else if m.SenderType == store.SenderAgent {
				if n, ok := agentNames[m.AgentID]; ok {
					who = n
				} else {
					who = m.AgentID
				}
			} else if m.SenderType == store.SenderSystem {
				who = "系统"
			}
			line := fmt.Sprintf("[%s] %s", who, truncateHeadTail(m.Content, maxPerMsgChars))
			if total+len(line) > maxHistoryChars && len(lines) > 0 {
				break
			}
			lines = append(lines, line)
			total += len(line)
		}
		for l, r := 0, len(lines)-1; l < r; l, r = l+1, r-1 {
			lines[l], lines[r] = lines[r], lines[l]
		}
		fmt.Fprintf(&b, "[对话历史 - 你缺席期间的 %d 条消息]\n%s\n[/对话历史]\n\n", len(lines), strings.Join(lines, "\n"))
	}

	if critique {
		fmt.Fprintf(&b, "[模式提示] 用户开启了 #critique：请直指问题、隐患与反例，不要客套。\n\n")
	}
	if strings.TrimSpace(handoffGoal) != "" {
		fmt.Fprintf(&b, "[明确交接目标] %s\n\n", strings.TrimSpace(handoffGoal))
	}

	sender := "用户"
	if trigger.SenderName != "" && trigger.SenderType == store.SenderUser {
		sender = trigger.SenderName
	} else if trigger.SenderType == store.SenderAgent {
		if n, ok := agentNames[trigger.AgentID]; ok {
			sender = n + "（交接）"
		} else {
			sender = trigger.AgentID + "（交接）"
		}
	}
	fmt.Fprintf(&b, "[%s]\n%s", sender, trigger.Content)
	return b.String()
}

func truncateHeadTail(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	headLen := maxRunes * 40 / 100
	tailLen := maxRunes - headLen
	return string(runes[:headLen]) + "\n...(省略)...\n" + string(runes[len(runes)-tailLen:])
}
