package engine

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func writeCommons(t *testing.T, data, sql string) {
	t.Helper()
	if err := store.RunCommons(t.Context(), data, sql, false, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestCommonsTurnAndHandoff(t *testing.T) {
	data := filepath.Join(t.TempDir(), "instance.db")
	writeCommons(t, data, `CREATE TABLE notes(content,keywords);
	INSERT INTO notes VALUES ('画像A',NULL),('浅色纸面',' 设计， UI 、布局'),('先查锁竞争','SQLite'),('不应出现',' ,、 '),('历史误匹配','用户');
	CREATE VIEW context AS SELECT * FROM notes`)
	var runs []runtime.RunRequest
	eng, st := setupTestEngine(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		runs = append(runs, req)
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "session-" + req.AgentID})
		text := "完毕"
		if req.AgentID == "claude" && req.SessionID == "" {
			text = "请复核。\n```clowder-action\n{\"action\":\"handoff\",\"targets\":[\"codex\"],\"goal\":\"检查 sqlite\"}\n```"
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: text})
	}, nil)
	eng.SetCLIEnv("http://localhost", "clowder", data)
	tp, err := st.CreateTopic(t.Context(), store.Topic{Title: "设计"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	send := func(content string) {
		t.Helper()
		if _, err := eng.PostUserMessage(t.Context(), PostInput{TopicID: tp.ID, Content: content}); err != nil {
			t.Fatal(err)
		}
		eng.Wait()
	}
	send("@claude 改 ui")
	writeCommons(t, data, "UPDATE notes SET content='画像B' WHERE keywords IS NULL")
	send("@claude 继续")
	writeCommons(t, data, "DROP VIEW context; CREATE VIEW context AS SELECT 1")
	send("@claude 再继续")
	if len(runs) != 4 {
		t.Fatalf("got %d runs", len(runs))
	}
	for i, req := range runs {
		if strings.Contains(req.SystemPrompt, "画像") || strings.Contains(req.Prompt, "不应出现") || strings.Contains(req.Prompt, "历史误匹配") ||
			strings.Contains(req.Prompt, "画像A") != (i < 2) || strings.Contains(req.Prompt, "画像B") != (i == 2) ||
			strings.Contains(req.Prompt, "浅色纸面") != (i == 0) || strings.Contains(req.Prompt, "先查锁竞争") != (i == 1) ||
			strings.Contains(req.Prompt, "[共同记忆") != (i < 3) {
			t.Fatalf("run %d: %s", i, req.Prompt)
		}
	}
	if runs[2].SessionID != "session-claude" {
		t.Fatal("missing resumed session")
	}
	msgs, err := st.ListMessages(t.Context(), tp.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range msgs {
		if strings.Contains(msg.Content, "画像") {
			t.Fatal("memory persisted in chat")
		}
	}
}

func TestCommonsBudget(t *testing.T) {
	data := filepath.Join(t.TempDir(), "instance.db")
	// Each quoted bullet adds five characters. Two 507-character bodies fill 1024 exactly.
	writeCommons(t, data, `CREATE VIEW context(content,keywords) AS
	SELECT printf('%0507d',1),'' UNION ALL SELECT printf('%0507d',2),' '
	UNION ALL SELECT '溢',NULL UNION ALL SELECT '相关资料','命中'
	UNION ALL SELECT '   ',NULL`)
	got := withCommons(t.Context(), data, "命中", "原消息")
	if !strings.Contains(got, "相关资料") || strings.Contains(got, "溢") || !strings.Contains(got, strings.Repeat("0", 506)+"2") || !strings.HasSuffix(got, "原消息") {
		t.Fatal(got)
	}
}
