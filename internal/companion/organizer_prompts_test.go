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

	zhSys, zhUsr := buildOrganizerPrompts(now, i18n.LocaleZhCN, Config{}, nil, nil, nil, nil, nil, store.CommonsLessonsSnapshot{})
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

	enSys, enUsr := buildOrganizerPrompts(now, i18n.LocaleEn, Config{}, nil, nil, nil, nil, nil, store.CommonsLessonsSnapshot{})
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

	zhSys, zhUsr := buildOrganizerPrompts(now, i18n.LocaleZhCN, Config{}, nil, nil, agents, nil, nil, store.CommonsLessonsSnapshot{})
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

	enSys, enUsr := buildOrganizerPrompts(now, i18n.LocaleEn, Config{}, nil, nil, agents, nil, nil, store.CommonsLessonsSnapshot{})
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

func TestOrganizerPromptsIncludeLessonsGatesAndOverview(t *testing.T) {
	now := time.Date(2026, 12, 21, 19, 0, 0, 0, time.UTC)
	snap := store.CommonsLessonsSnapshot{
		TableExists: true,
		TotalCount:  12,
		Recurring: []store.CommonsLesson{
			{ID: 42, Day: "2026-12-20", AgentName: "斑斑·丰", OccurrenceCount: 3, Situation: "下游打补丁", Should: "先追上游根因"},
		},
		Recent: []store.CommonsLesson{
			{ID: 50, Day: "2026-12-21", AgentName: "砚砚", OccurrenceCount: 1, Situation: "发版顺手更本机", Should: "发版只交付远端产物"},
		},
	}

	zhSys, zhUsr := buildOrganizerPrompts(now, i18n.LocaleZhCN, Config{}, nil, nil, nil, nil, nil, snap)
	for _, want := range []string{
		"教训沉淀与复发升级",
		"两道严选门禁",
		"occurrence_count = occurrence_count + 1",
		"不为控条数删除历史记录",
		"优先结构执法",
		"CREATE TABLE IF NOT EXISTS lessons",
	} {
		if !strings.Contains(zhSys, want) {
			t.Errorf("zh organizer system prompt missing %q", want)
		}
	}
	for _, want := range []string{
		"共享教训档案概览",
		"当前累计教训：12 条",
		"`#42` [x3 · 2026-12-20 · 斑斑·丰] 下游打补丁 → 先追上游根因",
		"`#50` [x1 · 2026-12-21 · 砚砚] 发版顺手更本机 → 发版只交付远端产物",
	} {
		if !strings.Contains(zhUsr, want) {
			t.Errorf("zh organizer user prompt missing %q:\n%s", want, zhUsr)
		}
	}

	enSys, enUsr := buildOrganizerPrompts(now, i18n.LocaleEn, Config{}, nil, nil, nil, nil, nil, snap)
	for _, want := range []string{
		"Lessons capture & recurring escalation",
		"Two strict gates",
		"occurrence_count = occurrence_count + 1",
		"never delete old lessons to cap row count",
		"prefer structural enforcement",
		"CREATE TABLE IF NOT EXISTS lessons",
	} {
		if !strings.Contains(enSys, want) {
			t.Errorf("en organizer system prompt missing %q", want)
		}
	}
	for _, want := range []string{
		"Shared Lessons Archive",
		"Total archived lessons: 12",
		"`#42` [x3 · 2026-12-20 · 斑斑·丰] 下游打补丁 -> 先追上游根因",
		"`#50` [x1 · 2026-12-21 · 砚砚] 发版顺手更本机 -> 发版只交付远端产物",
	} {
		if !strings.Contains(enUsr, want) {
			t.Errorf("en organizer user prompt missing %q:\n%s", want, enUsr)
		}
	}

	_, emptyZhUsr := buildOrganizerPrompts(now, i18n.LocaleZhCN, Config{}, nil, nil, nil, nil, nil, store.CommonsLessonsSnapshot{})
	if !strings.Contains(emptyZhUsr, "暂无教训记录") {
		t.Errorf("empty zh organizer user prompt missing empty lessons note:\n%s", emptyZhUsr)
	}
	_, emptyEnUsr := buildOrganizerPrompts(now, i18n.LocaleEn, Config{}, nil, nil, nil, nil, nil, store.CommonsLessonsSnapshot{})
	if !strings.Contains(emptyEnUsr, "no lessons archived yet") {
		t.Errorf("empty en organizer user prompt missing empty lessons note:\n%s", emptyEnUsr)
	}
}
