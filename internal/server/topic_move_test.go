package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/procutil"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func moveAPI(t *testing.T, s *Server, id string, input topicMoveRequest, want int, dst any) {
	t.Helper()
	data, _ := json.Marshal(input)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/topics/"+id+"/project-move", strings.NewReader(string(data)))
	r.Host = "127.0.0.1:3030"
	r.RemoteAddr = "127.0.0.1:3030"
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("move %d, want %d: %s", w.Code, want, w.Body.String())
	}
	if dst != nil {
		if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
}

func moveProject(t *testing.T, s *Server, name string) store.Project {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.store.EnsureProject(t.Context(), name, dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func moveTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func moveWork(t *testing.T, s *Server, id, slug, src, body string) workPublication {
	t.Helper()
	root, err := s.engineWorksRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	pub, _, err := s.publishWork(t.Context(), workPublishInput{Root: root, TopicID: id, FileName: filepath.Base(src), SourcePath: src, File: strings.NewReader(body), Slug: slug})
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

func checkMovedURL(t *testing.T, s *Server, path, want string) {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("GET", path, nil)
	r.Host = "127.0.0.1:3030"
	s.Handler().ServeHTTP(rec, r)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
	}
}

func TestTopicMoveFilesAndHistory(t *testing.T) {
	s, st, eng, _, _ := newAttachmentTestServer(t)
	ctx := t.Context()
	old, target, ref := moveProject(t, s, "old"), moveProject(t, s, "new"), moveProject(t, s, "ref")
	tp, err := st.CreateTopic(ctx, store.Topic{Title: "../案例:设计", Pinned: true}, []string{old.ID, ref.ID, target.ID})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(old.Path, "report.md")
	moveTestFile(t, src, "v2")
	moveTestFile(t, filepath.Join(old.Path, "untouched"), "other")
	moveWork(t, s, tp.ID, "report", src, "v1")
	pub := moveWork(t, s, tp.ID, "report", src, "v2")
	visuals, _ := eng.TopicVisualDir(tp.ID)
	chart := filepath.Join(visuals, "chart.html")
	moveTestFile(t, chart, "<h1>visual</h1>")
	resp := uploadMultipartFile(t, s.Handler(), tp.ID, "素材.txt", []byte("attached"))
	var att store.Attachment
	if err = json.Unmarshal(resp.Body.Bytes(), &att); err != nil {
		t.Fatal(err)
	}
	msg, err := st.CreateMessage(ctx, store.Message{TopicID: tp.ID, SenderType: store.SenderUser, Status: store.StatusComplete, Attachments: []store.Attachment{att}})
	if err != nil {
		t.Fatal(err)
	}
	req := topicMoveRequest{ProjectID: target.ID}
	var preview topicMovePlan
	moveAPI(t, s, tp.ID, req, 200, &preview)
	if len(preview.Files) != 4 || !procutil.SamePath(filepath.Dir(preview.Dir), target.Path) {
		t.Fatalf("preview %+v", preview)
	}
	if _, err = os.Stat(preview.Dir); !os.IsNotExist(err) {
		t.Fatal("preview created directory")
	}
	req.Token, req.Confirm, req.MoveOriginals = preview.Token, true, true
	var res topicMoveResult
	moveAPI(t, s, tp.ID, req, 200, &res)
	if len(res.Retained) > 0 || !res.Topic.Pinned || len(res.Topic.Projects) != 2 || res.Topic.Projects[0].ID != target.ID || res.Topic.Projects[1].ID != ref.ID {
		t.Fatalf("result: %+v", res)
	}
	for _, path := range []string{src, chart, att.Path} {
		if _, err = os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("not moved %s", path)
		}
	}
	for _, f := range preview.Files {
		if _, err = os.Stat(filepath.Join(res.Dir, f.To)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Stat(filepath.Join(old.Path, "untouched")); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetMessage(ctx, msg.ID)
	if err != nil || len(got.Attachments) != 1 || !procutil.HasPathPrefix(got.Attachments[0].Path, res.Dir) {
		t.Fatalf("message %+v %v", got, err)
	}
	w, err := st.GetWork(ctx, pub.Work.ID)
	if err != nil || w.ProjectName != target.Name || !procutil.HasPathPrefix(w.Latest.SourcePath, res.Dir) {
		t.Fatalf("work %+v %v", w, err)
	}
	checkHistory := func() {
		checkMovedURL(t, s, "/api/v1/works/"+w.ID+"/versions/1/raw", "v1")
		checkMovedURL(t, s, "/api/v1/works/"+w.ID+"/versions/2/raw", "v2")
		checkMovedURL(t, s, att.URL, "attached")
		checkMovedURL(t, s, "/api/v1/topics/"+tp.ID+"/visuals/chart.html", "visual")
		checkMovedURL(t, s, "/api/v1/topics/"+tp.ID+"/file?path="+url.QueryEscape(src), "v2")
	}
	checkHistory()
	moveAPI(t, s, tp.ID, req, 409, nil)
	// A second move carries over edits and aliases without nested copies.
	moveTestFile(t, w.Latest.SourcePath, "v2 edited")
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: old.ID}, 200, &preview)
	if len(preview.Files) != 4 {
		t.Fatalf("duplicate files: %v", preview.Files)
	}
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: old.ID, Token: preview.Token, Confirm: true}, 200, &res)
	checkHistory()
	checkMovedURL(t, s, "/api/v1/topics/"+tp.ID+"/file?path="+url.QueryEscape(src), "v2 edited")
	if err = st.DeleteTopic(ctx, tp.ID); err != nil {
		t.Fatal(err)
	}
	eng.CleanupTopicDirs(tp.ID)
	if _, err = os.Stat(filepath.Join(res.Dir, "visuals", "chart.html")); err != nil {
		t.Fatal("project data removed", err)
	}
}

func TestTopicMoveStandaloneAndStalePreview(t *testing.T) {
	s, st, _, _, _ := newAttachmentTestServer(t)
	target := moveProject(t, s, "new")
	tp, err := st.CreateTopic(t.Context(), store.Topic{Title: "Loose"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := topicMoveRequest{ProjectID: target.ID}
	var preview topicMovePlan
	moveAPI(t, s, tp.ID, req, 200, &preview)
	if preview.Dir != "" || len(preview.Files) > 0 {
		t.Fatal("empty topic should not create folders")
	}
	folder := filepath.Join(t.TempDir(), "design")
	file := filepath.Join(folder, "img", "image.png")
	moveTestFile(t, file, "test")
	s.pickDirFn = func(context.Context) (string, error) { return folder, nil }
	req.Token, req.Pick = preview.Token, "folder"
	moveAPI(t, s, tp.ID, req, 200, &preview)
	if len(preview.Files) != 1 || preview.Files[0].To != filepath.Join("files", "design", "img", "image.png") {
		t.Fatalf("folder %v", preview)
	}
	moveTestFile(t, file, "changed")
	req.Token, req.Confirm, req.Pick = preview.Token, true, ""
	moveAPI(t, s, tp.ID, req, 409, nil)
	if _, err = os.Stat(preview.Dir); !os.IsNotExist(err) {
		t.Fatal("stale preview caused writes")
	}
	current, err := st.GetTopic(t.Context(), tp.ID)
	if err != nil || len(current.Projects) > 0 {
		t.Fatal("topic incorrectly associated")
	}
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: target.ID}, 200, &preview)
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: target.ID, Token: preview.Token, Confirm: true}, 200, nil)
	current, err = st.GetTopic(t.Context(), tp.ID)
	if err != nil || len(current.Projects) != 1 || current.Projects[0].ID != target.ID {
		t.Fatal("association lost")
	}
}

func TestTopicMovePreservesForeignAndModifiedSources(t *testing.T) {
	s, st, _, _, _ := newAttachmentTestServer(t)
	old, target := moveProject(t, s, "old"), moveProject(t, s, "new")
	tp, err := st.CreateTopic(t.Context(), store.Topic{Title: "Existing"}, []string{old.ID})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateTopic(t.Context(), store.Topic{Title: "Other"}, []string{old.ID})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(old.Path, "source.md")
	updated := filepath.Join(old.Path, "modified.md")
	moveTestFile(t, src, "same")
	moveTestFile(t, updated, "edited")
	moveWork(t, s, other.ID, "other", src, "same")
	moveWork(t, s, tp.ID, "own", src, "same")
	moveWork(t, s, tp.ID, "modified", updated, "before")
	moveWork(t, s, tp.ID, "missing", filepath.Join(old.Path, "missing.md"), "snapshot")
	dest, _, err := moveDestination(tp, target.Path)
	if err != nil {
		t.Fatal(err)
	}
	moveTestFile(t, filepath.Join(dest, "existing.md"), "mine")
	var p topicMovePlan
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: target.ID}, 200, &p)
	if len(p.Files) != 3 || procutil.SamePath(dest, p.Dir) {
		t.Fatalf("bad plan %+v", p)
	}
	for _, f := range p.Files {
		if f.Kind != "snapshot" {
			t.Fatalf("unsafe original %+v", f)
		}
	}
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: target.ID, Token: p.Token, Confirm: true, MoveOriginals: true}, 200, nil)
	for path, want := range map[string]string{src: "same", updated: "edited", filepath.Join(dest, "existing.md"): "mine"} {
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Fatal("changed", path, err)
		}
	}
}

func TestTopicMoveRejectsInvalidRequests(t *testing.T) {
	s, st, eng, _, _ := newAttachmentTestServer(t)
	target := moveProject(t, s, "new")
	tp, err := st.CreateTopic(t.Context(), store.Topic{Title: "topic"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: "unknown"}, 404, nil)
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: target.ID, Confirm: true}, 409, nil)
	r := httptest.NewRequest("POST", "/api/v1/topics/"+tp.ID+"/project-move", nil)
	rec := httptest.NewRecorder()
	r.Host = "127.0.0.1:3030"
	s.Handler().ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Fatal("remote request allowed")
	}
	dir, _ := eng.TopicVisualDir(tp.ID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(target.Path, filepath.Join(dir, "escape")); err == nil {
		moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: target.ID}, 409, nil)
	}
	tp.Status = store.TopicWorking
	if _, err = st.UpdateTopic(t.Context(), tp); err != nil {
		t.Fatal(err)
	}
	if _, err = s.planTopicMove(t.Context(), tp.ID, target.ID, nil); err == nil || errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "运行") {
		t.Fatal("busy topic", err)
	}
}

func TestTopicMoveRollbackAndRetry(t *testing.T) {
	s, st, _, _, _ := newAttachmentTestServer(t)
	project := moveProject(t, s, "to")
	topic, err := st.CreateTopic(t.Context(), store.Topic{Title: "散落文件"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "assets")
	src := filepath.Join(source, "icons", "details.svg")
	moveTestFile(t, src, "example")
	if err = os.MkdirAll(filepath.Join(source, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	s.pickDirFn = func(context.Context) (string, error) { return source, nil }
	preview := func() topicMovePlan {
		var plan topicMovePlan
		moveAPI(t, s, topic.ID, topicMoveRequest{ProjectID: project.ID}, 200, &plan)
		moveAPI(t, s, topic.ID, topicMoveRequest{ProjectID: project.ID, Token: plan.Token, Pick: "folder"}, 200, &plan)
		return plan
	}
	confirm := func(plan topicMovePlan, status int) {
		moveAPI(t, s, topic.ID, topicMoveRequest{ProjectID: project.ID, Token: plan.Token, Confirm: true}, status, nil)
	}
	plan := preview()
	// Inject a database failure after the verified copy, inside the transaction.
	db, err := sql.Open("sqlite", st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER deny_move BEFORE INSERT ON settings WHEN new.key LIKE 'topic_file_home/%'
		BEGIN SELECT RAISE(ABORT,'reject test move'); END`); err != nil {
		t.Fatal(err)
	}
	confirm(plan, 409)
	if _, err = os.Stat(plan.Dir); !os.IsNotExist(err) {
		t.Fatal("incomplete folder left after rollback")
	}
	if _, err = os.Stat(src); err != nil {
		t.Fatal("lost original", err)
	}
	current, err := st.GetTopic(t.Context(), topic.ID)
	if err != nil || len(current.Projects) != 0 {
		t.Fatal("failed move committed")
	}
	if _, err = db.Exec("DROP TRIGGER deny_move"); err != nil {
		t.Fatal(err)
	}
	confirm(preview(), 200)
	if _, err = os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("original not retired")
	}
	for _, path := range []string{"icons/details.svg", "empty"} {
		if _, err = os.Stat(filepath.Join(plan.Dir, "files", "assets", path)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTopicMoveCopyOptionAndConcurrentUpload(t *testing.T) {
	s, st, _, _, _ := newAttachmentTestServer(t)
	old, dest := moveProject(t, s, "old"), moveProject(t, s, "new")
	tp, err := st.CreateTopic(t.Context(), store.Topic{Title: "test"}, []string{old.ID})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(old.Path, "subdir", "draft.md")
	moveTestFile(t, src, "draft")
	moveWork(t, s, tp.ID, "draft", src, "draft")
	p, err := s.planTopicMove(t.Context(), tp.ID, dest.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := uploadMultipartFile(t, s.Handler(), tp.ID, "late.txt", []byte("late")); rec.Code != 201 {
		t.Fatal(rec.Body.String())
	}
	if _, err = s.commitMove(t.Context(), p, true); !errors.Is(err, store.ErrMoveChanged) {
		t.Fatalf("lost upload: %v", err)
	}
	var preview topicMovePlan
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: dest.ID}, 200, &preview)
	moveAPI(t, s, tp.ID, topicMoveRequest{ProjectID: dest.ID, Token: preview.Token, Confirm: true, MoveOriginals: false}, 200, nil)
	for _, path := range []string{src, filepath.Join(preview.Dir, "files", "subdir", "draft.md")} {
		if b, err := os.ReadFile(path); err != nil || string(b) != "draft" {
			t.Fatalf("missing copy %s %v", path, err)
		}
	}
}
