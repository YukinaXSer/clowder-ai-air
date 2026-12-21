package companion

import (
	"strings"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestOrganizerPromptsIncludeThreeTierActFirstBoundary(t *testing.T) {
	now := time.Date(2026, 12, 20, 21, 0, 0, 0, time.UTC)

	zhSys, zhUsr := buildOrganizerPrompts(now, i18n.LocaleZhCN, Config{}, nil, nil, nil, nil, nil)
	for _, want := range []string{
		"先做再说 · 三档边界",
		"第一档",
		"clowder companion loop done <id>",
		"第二档",
		"8 分钟",
		"clowder topic spawn",
		"--project",
		"--standalone",
		"--prompt",
		"loop update",
		"第三档",
		"git push",
		"发版/打 tag",
		"删除非临时资产",
		"对外发消息",
		"大额算力",
		"绝不擅自越界",
		`"$CLOWDER_BIN" project list`,
		`"$CLOWDER_BIN" topic spawn`,
		"--then",
		`"$CLOWDER_BIN" companion loop done <id>`,
		`"$CLOWDER_BIN" companion loop snooze <id> --due "<RFC3339|2d>"`,
		`"$CLOWDER_BIN" companion loop rm <id>...`,
	} {
		if !strings.Contains(zhSys, want) {
			t.Errorf("zh organizer system prompt missing %q", want)
		}
	}
	if !strings.Contains(zhUsr, "先做再说 · 三档边界") {
		t.Errorf("zh organizer user prompt missing closing three-tier instruction")
	}

	enSys, enUsr := buildOrganizerPrompts(now, i18n.LocaleEn, Config{}, nil, nil, nil, nil, nil)
	for _, want := range []string{
		"Act-first · three-tier boundary",
		"Tier 1",
		"clowder companion loop done <id>",
		"Tier 2",
		"8-minute",
		"clowder topic spawn",
		"--project",
		"--standalone",
		"--prompt",
		"loop update",
		"Tier 3",
		"git push",
		"releases/tags",
		"deleting non-temporary assets",
		"external messages",
		"heavy compute",
		"never cross the line",
		`"$CLOWDER_BIN" project list`,
		`"$CLOWDER_BIN" topic spawn`,
		"--then",
		`"$CLOWDER_BIN" companion loop done <id>`,
		`"$CLOWDER_BIN" companion loop snooze <id> --due "<RFC3339|2d>"`,
		`"$CLOWDER_BIN" companion loop rm <id>...`,
	} {
		if !strings.Contains(enSys, want) {
			t.Errorf("en organizer system prompt missing %q", want)
		}
	}
	if !strings.Contains(enUsr, "act-first three-tier boundary") {
		t.Errorf("en organizer user prompt missing closing three-tier instruction")
	}
}

func TestOrganizerPromptsProtectRoleSummaryAndRejectLogs(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	agents := []store.Agent{
		{
			ID:          "pm",
			Name:        "统筹猫",
			DisplayName: "统筹猫",
			Adapter:     "antigravity",
			Available:   true,
			Profile: store.AgentProfile{
				Summary:    "PM 统筹与跨岗位验收",
				AutoUpdate: true,
			},
		},
	}

	zhSys, zhUsr := buildOrganizerPrompts(now, i18n.LocaleZhCN, Config{}, nil, nil, agents, nil, nil)
	for _, want := range []string{
		"严禁把单次需求、特定 PR 或一次性排查流水账写进去",
		"已有「一句话分工」时服务端会自动保留、不再覆写",
		"已有分工时勿传 `--summary` 覆写",
	} {
		if !strings.Contains(zhSys, want) {
			t.Errorf("zh organizer system prompt missing %q", want)
		}
	}
	if !strings.Contains(zhUsr, "一句话分工（已设定，自动整理保留不覆写）：PM 统筹与跨岗位验收") {
		t.Errorf("zh organizer user prompt missing protected summary annotation:\n%s", zhUsr)
	}

	enSys, enUsr := buildOrganizerPrompts(now, i18n.LocaleEn, Config{}, nil, nil, agents, nil, nil)
	for _, want := range []string{
		"never log one-off features, specific PRs, or single-ticket troubleshooting",
		"when a member already has a role summary, the server preserves it",
		"omit `--summary` when already set",
	} {
		if !strings.Contains(enSys, want) {
			t.Errorf("en organizer system prompt missing %q", want)
		}
	}
	if !strings.Contains(enUsr, "Role summary (set · preserved on auto-update): PM 统筹与跨岗位验收") {
		t.Errorf("en organizer user prompt missing protected summary annotation:\n%s", enUsr)
	}
}
