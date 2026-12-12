package engine

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

type RoutingMode string

const (
	ModeExecute RoutingMode = "execute" // serial
	ModeIdeate  RoutingMode = "ideate"  // parallel
)

const MaxA2AFanout = 2

type RoutingDecision struct {
	TargetAgentIDs []string    `json:"targetAgentIds"`
	Mode           RoutingMode `json:"mode"`
	Critique       bool        `json:"critique"`
	Explicit       bool        `json:"explicit"`
}

var (
	reFencedCode = regexp.MustCompile("(?s)```.*?```")
	reInlineCode = regexp.MustCompile("`[^`]+`")
	reURL        = regexp.MustCompile(`https?://\S+`)
	reEmail      = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reListPrefix = regexp.MustCompile(`^(?:>\s*)*(?:[-*+]\s+|\d+[.)]\s+)?`)
)

type aliasEntry struct {
	aliasLower string
	runeLen    int
	agentID    string
}

func buildAliasTable(agents []store.Agent) []aliasEntry {
	var list []aliasEntry
	seen := map[string]bool{}
	for _, a := range agents {
		if !a.Available {
			continue
		}
		candidates := append([]string{a.ID, a.Name}, a.Aliases...)
		for _, c := range candidates {
			c = strings.TrimSpace(strings.TrimPrefix(c, "@"))
			if c == "" {
				continue
			}
			low := strings.ToLower(c)
			key := low + "\x00" + a.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			list = append(list, aliasEntry{
				aliasLower: low,
				runeLen:    utf8.RuneCountInString(low),
				agentID:    a.ID,
			})
		}
	}
	// Longest alias first prevents @opus matching @opus-45.
	sort.Slice(list, func(i, j int) bool {
		if list[i].runeLen != list[j].runeLen {
			return list[i].runeLen > list[j].runeLen
		}
		return list[i].aliasLower < list[j].aliasLower
	})
	return list
}

func isTokenBoundary(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-'
}

func isValidMentionStart(s string, atIdx int) bool {
	if atIdx == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:atIdx])
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.'
}

func stripNonMentionText(s string) string {
	s = reFencedCode.ReplaceAllString(s, " ")
	s = reInlineCode.ReplaceAllString(s, " ")
	s = reURL.ReplaceAllString(s, " ")
	s = reEmail.ReplaceAllString(s, " ")
	return s
}

func hasTag(text, tag string) bool {
	low := strings.ToLower(stripNonMentionText(text))
	target := "#" + strings.ToLower(tag)
	pos := 0
	for {
		i := strings.Index(low[pos:], target)
		if i < 0 {
			return false
		}
		abs := pos + i
		after := abs + len(target)
		if isValidMentionStart(low, abs) && isTokenBoundary(low, after) {
			return true
		}
		pos = abs + 1
	}
}

// ParseUserMentions extracts ordered, deduplicated available agent IDs from user text.
func ParseUserMentions(text string, agents []store.Agent, threadParticipants []string) []string {
	clean := stripNonMentionText(text)
	low := strings.ToLower(clean)
	table := buildAliasTable(agents)

	availSet := map[string]bool{}
	availOrder := make([]string, 0, len(agents))
	for _, a := range agents {
		if a.Available {
			availSet[a.ID] = true
			availOrder = append(availOrder, a.ID)
		}
	}

	var matched []string
	added := map[string]bool{}
	add := func(id string) {
		if availSet[id] && !added[id] {
			added[id] = true
			matched = append(matched, id)
		}
	}

	for i := 0; i < len(low); i++ {
		if low[i] != '@' || !isValidMentionStart(low, i) {
			continue
		}
		rest := low[i+1:]

		// Group aliases: @all / @全体
		for _, grp := range []string{"all", "全体"} {
			if strings.HasPrefix(rest, grp) && isTokenBoundary(rest, len(grp)) {
				for _, id := range availOrder {
					add(id)
				}
				i += len(grp)
				goto nextChar
			}
		}
		// Group aliases: @thread / @本帖
		for _, grp := range []string{"thread", "本帖"} {
			if strings.HasPrefix(rest, grp) && isTokenBoundary(rest, len(grp)) {
				if len(threadParticipants) > 0 {
					for _, id := range threadParticipants {
						add(id)
					}
				} else {
					for _, id := range availOrder {
						add(id)
					}
				}
				i += len(grp)
				goto nextChar
			}
		}

		for _, entry := range table {
			if strings.HasPrefix(rest, entry.aliasLower) && isTokenBoundary(rest, len(entry.aliasLower)) {
				add(entry.agentID)
				i += len(entry.aliasLower)
				break
			}
		}
	nextChar:
	}

	return matched
}

// ResolveUserRouting implements Clowder's mention + fallback precedence and serial/parallel mode rules.
func ResolveUserRouting(
	content string,
	thread store.Thread,
	agents []store.Agent,
	history []store.Message,
) RoutingDecision {
	ideateTag := hasTag(content, "ideate")
	executeTag := hasTag(content, "execute")
	critiqueTag := hasTag(content, "critique")

	availSet := map[string]bool{}
	var firstAvail string
	for _, a := range agents {
		if a.Available {
			availSet[a.ID] = true
			if firstAvail == "" {
				firstAvail = a.ID
			}
		}
	}

	// Collect thread participants (preferred + anyone who has spoken).
	partSet := map[string]bool{}
	var participants []string
	addPart := func(id string) {
		if availSet[id] && !partSet[id] {
			partSet[id] = true
			participants = append(participants, id)
		}
	}
	for _, id := range thread.PreferredAgentIDs {
		addPart(id)
	}
	for _, m := range history {
		if m.SenderType == store.SenderAgent && m.AgentID != "" {
			addPart(m.AgentID)
		}
	}

	targets := ParseUserMentions(content, agents, participants)
	explicit := len(targets) > 0

	if !explicit {
		// 1. #ideate with multiple preferred agents
		var validPreferred []string
		for _, id := range thread.PreferredAgentIDs {
			if availSet[id] {
				validPreferred = append(validPreferred, id)
			}
		}
		if ideateTag && len(validPreferred) > 1 {
			targets = validPreferred
		}
	}
	if len(targets) == 0 {
		// 2. Most recent user-mentioned available agent in history
		for i := len(history) - 1; i >= 0; i-- {
			if history[i].SenderType == store.SenderUser {
				prev := ParseUserMentions(history[i].Content, agents, participants)
				if len(prev) > 0 {
					targets = prev
					break
				}
			}
		}
	}
	if len(targets) == 0 {
		// 3. Most recently active available agent in thread
		for i := len(history) - 1; i >= 0; i-- {
			m := history[i]
			if m.SenderType == store.SenderAgent && m.Status == store.StatusComplete && availSet[m.AgentID] {
				targets = []string{m.AgentID}
				break
			}
		}
	}
	if len(targets) == 0 {
		// 4. First valid preferred agent
		for _, id := range thread.PreferredAgentIDs {
			if availSet[id] {
				targets = []string{id}
				break
			}
		}
	}
	if len(targets) == 0 && firstAvail != "" {
		// 5. Global default first available agent
		targets = []string{firstAvail}
	}

	mode := ModeExecute
	switch {
	case ideateTag:
		mode = ModeIdeate
	case executeTag:
		mode = ModeExecute
	case len(targets) >= 2:
		mode = ModeIdeate
	default:
		mode = ModeExecute
	}

	return RoutingDecision{
		TargetAgentIDs: targets,
		Mode:           mode,
		Critique:       critiqueTag,
		Explicit:       explicit,
	}
}

// ParseA2ALineStartMentions extracts strict line-start @mentions from a completed
// agent reply. Mid-sentence mentions, code blocks, and self-mentions are ignored.
// Fan-out is capped at MaxA2AFanout (2).
func ParseA2ALineStartMentions(reply, speakerAgentID string, agents []store.Agent) []string {
	stripped := reFencedCode.ReplaceAllString(reply, "")
	table := buildAliasTable(agents)

	var targets []string
	added := map[string]bool{}

	for _, rawLine := range strings.Split(stripped, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		line = reListPrefix.ReplaceAllString(line, "")
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "@") {
			continue
		}
		rest := strings.ToLower(line[1:])
		for _, entry := range table {
			if strings.HasPrefix(rest, entry.aliasLower) && isTokenBoundary(rest, len(entry.aliasLower)) {
				if entry.agentID != speakerAgentID && !added[entry.agentID] {
					added[entry.agentID] = true
					targets = append(targets, entry.agentID)
					if len(targets) >= MaxA2AFanout {
						return targets
					}
				}
				break
			}
		}
	}
	return targets
}
