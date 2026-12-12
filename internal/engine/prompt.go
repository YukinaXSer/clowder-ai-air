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

// BuildSystemPrompt composes the agent's L0 identity, teammate roster, A2A rules, and persistent memories.
func BuildSystemPrompt(self store.Agent, allAgents []store.Agent, memories []store.Memory) string {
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

	// Teammate roster (excluding self).
	var teammates []store.Agent
	for _, a := range allAgents {
		if a.ID != self.ID && a.Available {
			teammates = append(teammates, a)
		}
	}
	if len(teammates) > 0 {
		fmt.Fprintf(&b, "\n# 团队同伴\n")
		fmt.Fprintf(&b, "| 同伴 | 呼叫方式 | 职责 |\n|---|---|---|\n")
		for _, t := range teammates {
			handle := "@" + t.Name
			if len(t.Aliases) > 0 {
				handle = "@" + strings.Join(t.Aliases, " / @")
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", t.DisplayName, handle, t.Role)
		}
	}

	fmt.Fprintf(&b, "\n# 协作与交接规则\n")
	fmt.Fprintf(&b, "- 只有确实需要某位同伴接力时，才在**新行行首**写 `@同伴名`（例如另起一行写 `@codex 请帮我审一下刚才的改动`）。\n")
	fmt.Fprintf(&b, "- 仅仅在句子中间提到同伴不会触发呼叫；不要为了客套或确认而反复互相 @。\n")
	fmt.Fprintf(&b, "- 若任务已完成或需要用户拍板，直接向用户汇报即可，不要再行首 @ 同伴。\n")

	// Global & agent-scoped memories.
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

// BuildTurnPrompt formats thread memories, incremental cross-agent history since lastSeenSeq,
// optional warnings/tags, and the trigger message.
func BuildTurnPrompt(
	self store.Agent,
	agentNames map[string]string,
	unseenHistory []store.Message,
	trigger store.Message,
	threadMemories []store.Memory,
	critique bool,
	pingPongWarning bool,
) string {
	var b strings.Builder

	if len(threadMemories) > 0 {
		fmt.Fprintf(&b, "[本帖记忆]\n")
		for _, m := range threadMemories {
			fmt.Fprintf(&b, "- %s: %s\n", m.Key, m.Content)
		}
		fmt.Fprintf(&b, "[/本帖记忆]\n\n")
	}

	// Include prior unseen messages (excluding trigger itself and self's own messages).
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
			if m.SenderType == store.SenderAgent {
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
		// Reverse back to chronological order.
		for l, r := 0, len(lines)-1; l < r; l, r = l+1, r-1 {
			lines[l], lines[r] = lines[r], lines[l]
		}
		fmt.Fprintf(&b, "[对话历史 - 你缺席期间的 %d 条消息]\n%s\n[/对话历史]\n\n", len(lines), strings.Join(lines, "\n"))
	}

	if critique {
		fmt.Fprintf(&b, "[模式提示] 用户开启了 #critique：请直指问题、隐患与反例，不要客套。\n\n")
	}
	if pingPongWarning {
		fmt.Fprintf(&b, "[防环提醒] 你和同伴已经连续短回复往返多次。若无新的实质代码/工具进展，请直接向用户总结结论，不要再行首 @ 同伴。\n\n")
	}

	sender := "用户"
	if trigger.SenderType == store.SenderAgent {
		if n, ok := agentNames[trigger.AgentID]; ok {
			sender = n + "（A2A 交接）"
		} else {
			sender = trigger.AgentID + "（A2A 交接）"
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
