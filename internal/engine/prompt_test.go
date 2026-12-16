package engine

import (
	"strings"
	"testing"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestBuildSystemPromptOSCLISyntax(t *testing.T) {
	self := store.Agent{ID: "codex", Name: "codex", DisplayName: "砚砚", Adapter: "codex", Available: true}
	peer := store.Agent{ID: "claude", Name: "claude", DisplayName: "宪宪", Adapter: "claude", Available: true}
	topic := store.Topic{ID: "t1", LeadAgentID: "codex"}

	winPrompt := buildSystemPromptForOS(self, topic, []store.Agent{self, peer}, true, nil, "windows")
	for _, want := range []string{
		`& "$env:CLOWDER_BIN" ping`,
		`& "$env:CLOWDER_BIN" handoff`,
		`& "$env:CLOWDER_BIN" db`,
		`& "$env:CLOWDER_BIN" peer send`,
		`& "$env:CLOWDER_BIN" work publish`,
		`$env:CLOWDER_VISUAL_DIR`,
		`"clowder:$($env:CLOWDER_TOPIC_ID)"`,
	} {
		if !strings.Contains(winPrompt, want) {
			t.Errorf("windows system prompt missing %q", want)
		}
	}

	unixPrompt := buildSystemPromptForOS(self, topic, []store.Agent{self, peer}, true, nil, "darwin")
	for _, want := range []string{
		`"$CLOWDER_BIN" ping`,
		`"$CLOWDER_BIN" handoff`,
		`"$CLOWDER_BIN" db`,
		`$CLOWDER_VISUAL_DIR`,
		`"clowder:$CLOWDER_TOPIC_ID"`,
	} {
		if !strings.Contains(unixPrompt, want) {
			t.Errorf("darwin system prompt missing %q", want)
		}
	}
	if strings.Contains(unixPrompt, `$env:CLOWDER_BIN`) {
		t.Errorf("darwin system prompt should not contain PowerShell syntax")
	}
}
