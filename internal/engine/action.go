package engine

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

var (
	reActionFence    = regexp.MustCompile("(?s)```clowder-action\\s*(\\{.*?\\})\\s*```\\s*$")
	reActionTag      = regexp.MustCompile("(?s)<clowder-action>\\s*(\\{.*?\\})\\s*</clowder-action>\\s*$")
	reAnyActionFence = regexp.MustCompile("(?s)```clowder-action\\s*(\\{.*?\\})\\s*```")
	reAnyActionTag   = regexp.MustCompile("(?s)<clowder-action>\\s*(\\{.*?\\})\\s*</clowder-action>")
)

const maxTrailingProseRunesAfterAction = 300

// ExtractActionBlock parses and strips a single trailing explicit Layer 1 action block
// from an agent reply. Returns (cleanText, nil) when no valid block is present.
func ExtractActionBlock(reply, speakerAgentID string, agents []store.Agent) (string, *store.ActionIntent) {
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" {
		return reply, nil
	}

	if loc := reActionFence.FindStringSubmatchIndex(trimmed); loc != nil {
		if act, ok := parseActionIntentJSON(trimmed[loc[2]:loc[3]], speakerAgentID, agents); ok {
			return strings.TrimSpace(trimmed[:loc[0]]), act
		}
	}
	if loc := reActionTag.FindStringSubmatchIndex(trimmed); loc != nil {
		if act, ok := parseActionIntentJSON(trimmed[loc[2]:loc[3]], speakerAgentID, agents); ok {
			return strings.TrimSpace(trimmed[:loc[0]]), act
		}
	}

	// Fallback: tolerate a single trailing closing sentence after the final action block
	// (common when a model appends a status note after emitting ```clowder-action```),
	// while ignoring earlier blocks embedded in long prose or code-heavy explanations.
	var bestLoc []int
	for _, re := range []*regexp.Regexp{reAnyActionFence, reAnyActionTag} {
		matches := re.FindAllStringSubmatchIndex(trimmed, -1)
		if len(matches) == 0 {
			continue
		}
		last := matches[len(matches)-1]
		if bestLoc == nil || last[0] > bestLoc[0] {
			bestLoc = last
		}
	}
	if bestLoc == nil {
		return reply, nil
	}

	after := strings.TrimSpace(trimmed[bestLoc[1]:])
	if !isShortTrailingProse(after) {
		return reply, nil
	}
	act, ok := parseActionIntentJSON(trimmed[bestLoc[2]:bestLoc[3]], speakerAgentID, agents)
	if !ok {
		return reply, nil
	}

	before := strings.TrimRight(trimmed[:bestLoc[0]], " \t\r\n")
	switch {
	case before == "":
		return after, act
	case after == "":
		return before, act
	default:
		return before + "\n\n" + after, act
	}
}

func isShortTrailingProse(after string) bool {
	if after == "" {
		return true
	}
	if utf8.RuneCountInString(after) > maxTrailingProseRunesAfterAction {
		return false
	}
	if strings.Contains(after, "```") || strings.Contains(strings.ToLower(after), "<clowder-action") {
		return false
	}
	return true
}

func parseActionIntentJSON(rawJSON, speakerAgentID string, agents []store.Agent) (*store.ActionIntent, bool) {
	var act store.ActionIntent
	if err := json.Unmarshal([]byte(rawJSON), &act); err != nil {
		return nil, false
	}

	act.Action = strings.ToLower(strings.TrimSpace(act.Action))
	act.Title = strings.TrimSpace(act.Title)
	act.Goal = strings.TrimSpace(act.Goal)
	act.EndlessGoal = strings.TrimSpace(act.EndlessGoal)
	if act.Action == "" && (act.Title != "" || act.EndlessGoal != "") {
		act.Action = "done"
	}
	switch act.Action {
	case "handoff", "parallel", "done":
	default:
		return nil, false
	}

	// Normalize target agent aliases to canonical available agent IDs.
	if len(act.Targets) > 0 {
		act.Targets = resolveUniqueTargets(act.Targets, speakerAgentID, agents)
	}
	if act.ThenNotify != "" && strings.ToLower(strings.TrimSpace(act.ThenNotify)) != "human" {
		if id := resolveSingleAgent(act.ThenNotify, agents); id != "" {
			act.ThenNotify = id
		} else {
			act.ThenNotify = "human"
		}
	}

	return &act, true
}

func resolveUniqueTargets(rawTargets []string, speakerAgentID string, agents []store.Agent) []string {
	resolved := make([]string, 0, len(rawTargets))
	seen := map[string]bool{}
	for _, raw := range rawTargets {
		if id := resolveSingleAgent(raw, agents); id != "" && id != speakerAgentID && !seen[id] {
			seen[id] = true
			resolved = append(resolved, id)
		}
	}
	return resolved
}

// mergeTurnActions reconciles an action parsed from reply text with a pending action
// recorded mid-turn (via `$CLOWDER_BIN handoff` or an earlier Steer-sealed segment).
func mergeTurnActions(textAct, pendingAct *store.ActionIntent) *store.ActionIntent {
	if textAct == nil {
		if pendingAct == nil {
			return nil
		}
		cp := *pendingAct
		cp.Targets = append([]string(nil), pendingAct.Targets...)
		return &cp
	}
	if pendingAct == nil {
		return textAct
	}
	if textAct.Action == "done" && (pendingAct.Action == "handoff" || pendingAct.Action == "parallel") {
		cp := *pendingAct
		cp.Targets = append([]string(nil), pendingAct.Targets...)
		if cp.Title == "" && textAct.Title != "" {
			cp.Title = textAct.Title
		}
		if cp.EndlessGoal == "" && textAct.EndlessGoal != "" {
			cp.EndlessGoal = textAct.EndlessGoal
		}
		return &cp
	}
	if (textAct.Title == "" && pendingAct.Title != "") || (textAct.EndlessGoal == "" && pendingAct.EndlessGoal != "") {
		cp := *textAct
		cp.Targets = append([]string(nil), textAct.Targets...)
		if cp.Title == "" {
			cp.Title = pendingAct.Title
		}
		if cp.EndlessGoal == "" {
			cp.EndlessGoal = pendingAct.EndlessGoal
		}
		return &cp
	}
	return textAct
}

func resolveSingleAgent(raw string, agents []store.Agent) string {
	needle := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "@")))
	if needle == "" {
		return ""
	}
	for _, a := range agents {
		if !a.IsCallable() {
			continue
		}
		if strings.ToLower(a.ID) == needle || strings.ToLower(a.Name) == needle || strings.ToLower(a.DisplayName) == needle {
			return a.ID
		}
		for _, alias := range a.Aliases {
			if strings.ToLower(strings.TrimPrefix(strings.TrimSpace(alias), "@")) == needle {
				return a.ID
			}
		}
	}
	return ""
}
