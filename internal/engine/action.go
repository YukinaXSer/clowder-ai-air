package engine

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

var (
	reActionFence = regexp.MustCompile("(?s)```clowder-action\\s*(\\{.*?\\})\\s*```\\s*$")
	reActionTag   = regexp.MustCompile("(?s)<clowder-action>\\s*(\\{.*?\\})\\s*</clowder-action>\\s*$")
)

// ExtractActionBlock parses and strips a single trailing explicit Layer 1 action block
// from an agent reply. Returns (cleanText, nil) when no valid block is present.
func ExtractActionBlock(reply, speakerAgentID string, agents []store.Agent) (string, *store.ActionIntent) {
	trimmed := strings.TrimSpace(reply)
	if trimmed == "" {
		return reply, nil
	}

	var rawJSON string
	var clean string

	if loc := reActionFence.FindStringSubmatchIndex(trimmed); loc != nil {
		rawJSON = trimmed[loc[2]:loc[3]]
		clean = strings.TrimSpace(trimmed[:loc[0]])
	} else if loc := reActionTag.FindStringSubmatchIndex(trimmed); loc != nil {
		rawJSON = trimmed[loc[2]:loc[3]]
		clean = strings.TrimSpace(trimmed[:loc[0]])
	} else {
		return reply, nil
	}

	var act store.ActionIntent
	if err := json.Unmarshal([]byte(rawJSON), &act); err != nil {
		return reply, nil
	}

	act.Action = strings.ToLower(strings.TrimSpace(act.Action))
	act.Title = strings.TrimSpace(act.Title)
	if act.Action == "" && act.Title != "" {
		act.Action = "done"
	}
	switch act.Action {
	case "handoff", "parallel", "done":
	default:
		return reply, nil
	}

	// Normalize target agent aliases to canonical available agent IDs.
	if len(act.Targets) > 0 {
		resolved := make([]string, 0, len(act.Targets))
		seen := map[string]bool{}
		for _, raw := range act.Targets {
			if id := resolveSingleAgent(raw, agents); id != "" && id != speakerAgentID && !seen[id] {
				seen[id] = true
				resolved = append(resolved, id)
			}
		}
		act.Targets = resolved
	}
	if act.ThenNotify != "" && strings.ToLower(strings.TrimSpace(act.ThenNotify)) != "human" {
		if id := resolveSingleAgent(act.ThenNotify, agents); id != "" {
			act.ThenNotify = id
		} else {
			act.ThenNotify = "human"
		}
	}

	return clean, &act
}

func resolveSingleAgent(raw string, agents []store.Agent) string {
	needle := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "@")))
	if needle == "" {
		return ""
	}
	for _, a := range agents {
		if !a.Available {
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
