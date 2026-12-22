package server

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/library"
	"github.com/meow-club/clowder-ai-air/internal/relay"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func setupRelayIsolationServer(t *testing.T) (
	srv *Server,
	tp store.Topic,
	repoDir string,
	otherProjDir string,
	outsideDir string,
	outsideFile string,
	visualFile string,
	attachFile string,
	workID string,
) {
	t.Helper()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "clowder.db")
	repoDir = filepath.Join(tmp, "repo")
	otherProjDir = filepath.Join(tmp, "other-proj")
	outsideDir = filepath.Join(tmp, "outside")
	for _, d := range []string{filepath.Join(repoDir, "docs"), filepath.Join(repoDir, "sub"), otherProjDir, outsideDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Workspace Readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "docs", "note.txt"), []byte("doc inside workspace\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherProjDir, "other.txt"), []byte("other project secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideFile = filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("HOST_SECRET_TOKEN=topsecret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Create symlinks inside workspace pointing outside (best effort on platforms with symlink privileges).
	_ = os.Symlink(outsideFile, filepath.Join(repoDir, "escape.txt"))
	_ = os.Symlink(outsideFile, filepath.Join(repoDir, "sub", "deep_escape.txt"))

	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	runners := runtime.NewDefaultRegistry()
	eng := engine.New(st, runners)
	eng.SetCLIEnv("http://127.0.0.1:3030", "/usr/local/bin/clowder", dbPath)
	srv = New(st, eng, runners)
	t.Cleanup(func() { _ = srv.Close() })
	srv.SetFeedbackDataPath(dbPath)
	srv.SetLibraryManager(library.NewManager(filepath.Join(tmp, "library")))

	ctx := context.Background()
	proj, err := st.EnsureProject(ctx, "repo", repoDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureProject(ctx, "other", otherProjDir); err != nil {
		t.Fatal(err)
	}
	tp, err = st.CreateTopic(ctx, store.Topic{Title: "Relay Isolation Test"}, []string{proj.ID})
	if err != nil {
		t.Fatal(err)
	}

	// Seed topic visual & attachment files.
	vdir, err := eng.TopicVisualDir(tp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		t.Fatal(err)
	}
	visualFile = filepath.Join(vdir, "chart.html")
	if err := os.WriteFile(visualFile, []byte("<h1>visual</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}

	adir, err := eng.TopicAttachmentsDir(tp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(adir, 0o755); err != nil {
		t.Fatal(err)
	}
	attachFile = filepath.Join(adir, "att1__report.txt")
	if err := os.WriteFile(attachFile, []byte("attachment body"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed a work version so /works/{id}/versions/1/download can be tested against a real record.
	worksRoot, err := eng.WorksRootDir()
	if err != nil {
		t.Fatal(err)
	}
	pub, _, err := srv.publishWork(ctx, workPublishInput{
		Root:     worksRoot,
		File:     strings.NewReader("<h1>demo work</h1>"),
		FileName: "demo.html",
		TopicID:  tp.ID,
		Title:    "Demo Work",
		Silent:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	workID = pub.Work.ID
	return
}

func dialPairedTestTunnel(t *testing.T, handler http.Handler) func(method, target, body string) relay.TunnelFrame {
	t.Helper()
	hub := relay.NewHub("test-relay-token", nil, "test")
	hubSrv := httptest.NewServer(hub.Handler())
	t.Cleanup(hubSrv.Close)

	cfgPath := filepath.Join(t.TempDir(), "relay.json")
	mgr, err := relay.NewManager(cfgPath, handler, "test")
	if err != nil {
		t.Fatalf("new relay manager: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })

	enabled := true
	hubURL := hubSrv.URL
	tok := "test-relay-token"
	devName := "Test Host"
	if _, err := mgr.UpdateConfig(&enabled, &hubURL, &tok, &devName); err != nil {
		t.Fatalf("update relay config: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.Status().Connected && hub.OnlineDeviceCount() == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !mgr.Status().Connected {
		t.Fatalf("relay daemon failed to connect")
	}

	pair, err := mgr.CreatePairing()
	if err != nil {
		t.Fatalf("create pairing: %v", err)
	}
	frag := strings.SplitN(pair.URL, "#pair=", 2)[1]
	rawPair, err := relay.DecodeB64U(frag)
	if err != nil {
		t.Fatalf("decode pair: %v", err)
	}
	var payload relay.PairingPayload
	if err := json.Unmarshal(rawPair, &payload); err != nil {
		t.Fatalf("unmarshal pair: %v", err)
	}
	daemonSignPub, _ := relay.DecodeB64U(payload.SignPub)
	pairSecret, _ := relay.DecodeB64U(payload.PairSecret)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	wsURL := strings.Replace(hubSrv.URL, "http://", "ws://", 1) + "/relay/client?token=" + payload.Token
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial client ws: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(websocket.StatusNormalClosure, "") })

	phoneID, err := relay.GenerateIdentityKey()
	if err != nil {
		t.Fatalf("gen phone key: %v", err)
	}
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gen eph key: %v", err)
	}
	nonce, _ := relay.RandomBytes(16)
	ephB64 := relay.B64U(eph.PublicKey().Bytes())
	nonceB64 := relay.B64U(nonce)
	clientID := phoneID.DeviceID()
	t1 := relay.BuildHandshakeInitTranscript(payload.DeviceID, clientID, ephB64, nonceB64)
	sig, err := phoneID.Sign(t1)
	if err != nil {
		t.Fatalf("sign t1: %v", err)
	}
	rawInit, _ := json.Marshal(relay.HandshakeInit{
		ClientID:      clientID,
		ClientSignPub: relay.B64U(phoneID.PublicBytes()),
		ClientEphPub:  ephB64,
		ClientNonce:   nonceB64,
		ClientName:    "Test Phone",
		PairProof:     relay.B64U(relay.ComputePairProof(pairSecret, t1)),
		Sig:           relay.B64U(sig),
	})
	rawEnv, _ := json.Marshal(relay.Envelope{
		Op:        "hs_init",
		DeviceID:  payload.DeviceID,
		SessionID: "sess-iso",
		Payload:   rawInit,
	})
	if err := conn.Write(ctx, websocket.MessageText, rawEnv); err != nil {
		t.Fatalf("write hs_init: %v", err)
	}
	_, msgBytes, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read hs_resp: %v", err)
	}
	var env relay.Envelope
	if err := json.Unmarshal(msgBytes, &env); err != nil || env.Op != "hs_resp" {
		t.Fatalf("unexpected handshake response: %s", string(msgBytes))
	}
	var hsResp relay.HandshakeResp
	_ = json.Unmarshal(env.Payload, &hsResp)
	t2 := relay.BuildHandshakeRespTranscript(payload.DeviceID, clientID, ephB64, nonceB64, hsResp.DaemonEphPub, hsResp.DaemonNonce)
	respSig, _ := relay.DecodeB64U(hsResp.Sig)
	if !relay.VerifyRawSignature(daemonSignPub, t2, respSig) {
		t.Fatalf("daemon signature mismatch")
	}
	daemonEphRaw, _ := relay.DecodeB64U(hsResp.DaemonEphPub)
	cipher, err := relay.DeriveSessionCipher("sess-iso", eph, daemonEphRaw, t2, false)
	if err != nil {
		t.Fatalf("derive cipher: %v", err)
	}

	reqSeq := 0
	return func(method, target, body string) relay.TunnelFrame {
		t.Helper()
		reqSeq++
		tf := relay.TunnelFrame{
			Type:   "http_req",
			ID:     fmt.Sprintf("req-%d", reqSeq),
			Method: method,
			Path:   target,
		}
		if body != "" {
			tf.Headers = map[string]string{"Content-Type": "application/json"}
			tf.BodyB64 = base64.StdEncoding.EncodeToString([]byte(body))
		}
		pt, _ := json.Marshal(tf)
		seq, ct := cipher.Seal(pt)
		wire, _ := json.Marshal(relay.Envelope{
			Op:        "frame",
			DeviceID:  payload.DeviceID,
			SessionID: "sess-iso",
			Seq:       seq,
			Ct:        base64.StdEncoding.EncodeToString(ct),
		})
		if err := conn.Write(ctx, websocket.MessageText, wire); err != nil {
			t.Fatalf("write req %s %s: %v", method, target, err)
		}
		_, respBytes, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read resp %s %s: %v", method, target, err)
		}
		var respEnv relay.Envelope
		if err := json.Unmarshal(respBytes, &respEnv); err != nil {
			t.Fatalf("unmarshal resp env: %v", err)
		}
		ctBytes, _ := base64.StdEncoding.DecodeString(respEnv.Ct)
		dec, err := cipher.Open(respEnv.Seq, ctBytes)
		if err != nil {
			t.Fatalf("decrypt resp %s %s: %v", method, target, err)
		}
		var out relay.TunnelFrame
		if err := json.Unmarshal(dec, &out); err != nil {
			t.Fatalf("unmarshal tunnel frame: %v", err)
		}
		return out
	}
}

func TestRemoteTunnelIsolationEndToEnd(t *testing.T) {
	srv, tp, repoDir, otherProjDir, outsideDir, outsideFile, visualFile, attachFile, workID := setupRelayIsolationServer(t)

	var openCalled, revealCalled int
	srv.openFileFn = func(string) error { openCalled++; return nil }
	srv.revealFileFn = func(string) error { revealCalled++; return nil }
	downloadsDir := filepath.Join(t.TempDir(), "Downloads")
	srv.workDownloadsFn = func() (string, error) { return downloadsDir, nil }

	send := dialPairedTestTunnel(t, srv.Handler())

	// 1. Legitimate mobile endpoints succeed over real E2EE tunnel.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/topics"},
		{http.MethodGet, "/api/v1/inbox"},
		{http.MethodGet, "/api/v1/works"},
		{http.MethodGet, fmt.Sprintf("/api/v1/works/%s/versions/1/raw", workID)},
		{http.MethodGet, fmt.Sprintf("/api/v1/topics/%s/file?path=README.md", tp.ID)},
		{http.MethodGet, fmt.Sprintf("/api/v1/topics/%s/file?path=docs/note.txt", tp.ID)},
		{http.MethodGet, fmt.Sprintf("/api/v1/topics/%s/file?path=%s", tp.ID, url.QueryEscape(filepath.Join(repoDir, "README.md")))},
		{http.MethodGet, fmt.Sprintf("/api/v1/topics/%s/file?path=%s", tp.ID, url.QueryEscape(visualFile))},
		{http.MethodGet, fmt.Sprintf("/api/v1/topics/%s/file?path=%s", tp.ID, url.QueryEscape(attachFile))},
	} {
		res := send(tc.method, tc.path, "")
		if res.Status != http.StatusOK {
			body, _ := base64.StdEncoding.DecodeString(res.BodyB64)
			t.Fatalf("expected 200 for allowed mobile request %s %s, got %d: %s", tc.method, tc.path, res.Status, string(body))
		}
	}

	// 2. Arbitrary host files, traversal, cross-project absolute paths, and UNC paths are rejected with 403.
	blockedFilePaths := []string{
		outsideFile,
		"file://" + outsideFile,
		`C:\Windows\win.ini`,
		"../outside/secret.txt",
		"docs/../../outside/secret.txt",
		filepath.Join(otherProjDir, "other.txt"),
		`\\attacker\share\x`,
		"//attacker/share/x",
		`\\?\UNC\attacker\share\x`,
		"file://attacker/share/x",
		"%5c%5cattacker%5cshare%5cx",
	}
	if _, err := os.Lstat(filepath.Join(repoDir, "escape.txt")); err == nil {
		blockedFilePaths = append(blockedFilePaths,
			"escape.txt",
			"deep_escape.txt",
			filepath.Join(repoDir, "escape.txt"),
		)
	}
	for _, p := range blockedFilePaths {
		target := fmt.Sprintf("/api/v1/topics/%s/file?path=%s", tp.ID, url.QueryEscape(p))
		res := send(http.MethodGet, target, "")
		body, _ := base64.StdEncoding.DecodeString(res.BodyB64)
		if res.Status != http.StatusForbidden {
			t.Fatalf("expected 403 for tunneled file path %q, got %d: %s", p, res.Status, string(body))
		}
		if strings.Contains(string(body), "HOST_SECRET_TOKEN") {
			t.Fatalf("leaked host secret for %q", p)
		}
	}
	// Download mode on outside file must also be 403.
	dlOut := send(http.MethodGet, fmt.Sprintf("/api/v1/topics/%s/file?path=%s&download=1", tp.ID, url.QueryEscape(outsideFile)), "")
	if dlOut.Status != http.StatusForbidden {
		t.Fatalf("expected 403 for outside ?download=1, got %d", dlOut.Status)
	}
	// Relative path belonging only to another unrelated project must not be readable remotely.
	otherRel := send(http.MethodGet, fmt.Sprintf("/api/v1/topics/%s/file?path=other.txt", tp.ID), "")
	if otherRel.Status == http.StatusOK {
		t.Fatalf("remote tunnel must not resolve files from unattached projects, got 200")
	}

	// 3. Host filesystem, library write, opener, work download, system, terminal, MCP, and local endpoints are all 403.
	instrPayload := fmt.Sprintf(`{"path":%q,"content":"PWNED"}`, outsideDir)
	blockedEndpoints := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/fs/dirs?path=" + url.QueryEscape(outsideDir), ""},
		{http.MethodGet, "/api/v1/fs/tree?path=" + url.QueryEscape(outsideDir), ""},
		{http.MethodPost, "/api/v1/fs/pick", "{}"},
		{http.MethodPost, "/api/v1/fs/pick-files", "{}"},
		{http.MethodGet, "/api/v1/fs/clipboard-paths", ""},
		{http.MethodGet, "/api/v1/library", ""},
		{http.MethodPut, "/api/v1/library/projects/instructions", instrPayload},
		{http.MethodPost, "/api/v1/library/sync", "{}"},
		{http.MethodPost, fmt.Sprintf("/api/v1/topics/%s/file/open", tp.ID), `{"path":"README.md"}`},
		{http.MethodPost, fmt.Sprintf("/api/v1/topics/%s/file/reveal", tp.ID), `{"path":"README.md"}`},
		{http.MethodPost, fmt.Sprintf("/api/v1/works/%s/versions/1/download", workID), ""},
		{http.MethodPost, fmt.Sprintf("/api/v1/works/%s/versions/1/download/reveal", workID), `{"index":0}`},
		{http.MethodPost, "/api/v1/system/open", `{"target":"data_dir"}`},
		{http.MethodPost, "/api/v1/system/restart", `{"mode":"auto"}`},
		{http.MethodGet, "/api/v1/terminals", ""},
		{http.MethodPost, "/api/v1/terminals", "{}"},
		{http.MethodPost, "/api/v1/mcp/router", "{}"},
		{http.MethodPost, "/api/v1/local/handover", "{}"},
		{http.MethodPost, "/api/v1/local/open-url", `{"url":"https://example.com"}`},
	}
	for _, tc := range blockedEndpoints {
		res := send(tc.method, tc.path, tc.body)
		if res.Status != http.StatusForbidden {
			body, _ := base64.StdEncoding.DecodeString(res.BodyB64)
			t.Fatalf("expected 403 over tunnel for %s %s, got %d: %s", tc.method, tc.path, res.Status, string(body))
		}
	}

	if openCalled != 0 || revealCalled != 0 {
		t.Fatalf("host opener must never run over tunnel: open=%d reveal=%d", openCalled, revealCalled)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("CLAUDE.md must not be created via remote tunnel")
	}
	if _, err := os.Stat(downloadsDir); !os.IsNotExist(err) {
		t.Fatalf("host Downloads directory must not be written via remote tunnel")
	}
}

func TestLocalRequestsBlockUNCAndDirectHandlersRejectTunnel(t *testing.T) {
	t.Parallel()
	srv, tp, repoDir, _, outsideDir, outsideFile, _, _, workID := setupRelayIsolationServer(t)

	// 1. Direct local requests still allow legitimate outside local files, but reject UNC / device paths.
	okReq := newLocalReq(http.MethodGet, fmt.Sprintf("/api/v1/topics/%s/file?path=%s", tp.ID, url.QueryEscape(outsideFile)), "")
	okRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected local request to preview explicit local file, got %d: %s", okRec.Code, okRec.Body.String())
	}

	uncCases := []string{
		`\\attacker\share\x`,
		"//attacker/share/x",
		`/\attacker\share\x`,
		`\/attacker/share/x`,
		`\\?\UNC\attacker\share\x`,
		`\\.\pipe\test`,
		"file://attacker/share/x",
		"%5c%5cattacker%5cshare%5cx",
	}
	for _, unc := range uncCases {
		r := newLocalReq(http.MethodGet, fmt.Sprintf("/api/v1/topics/%s/file?path=%s", tp.ID, url.QueryEscape(unc)), "")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for local UNC path %q, got %d: %s", unc, w.Code, w.Body.String())
		}
	}

	// 2. isLoopbackRequest returns false for remote tunnel even with RemoteAddr=127.0.0.1:0,
	// so invoking handlers directly (bypassing Server.Handler middleware) still rejects tunneled requests.
	makeTunneled := func(method, target, body string) *http.Request {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.Host = "127.0.0.1"
		r.RemoteAddr = "127.0.0.1:0"
		return r.WithContext(relay.WithRemoteTunnel(r.Context()))
	}

	probeReq := makeTunneled(http.MethodGet, "/api/v1/topics", "")
	if isLoopbackRequest(probeReq) {
		t.Fatalf("isLoopbackRequest must return false for remote tunnel requests")
	}

	directCalls := []struct {
		name string
		fn   func(http.ResponseWriter, *http.Request)
		req  *http.Request
	}{
		{
			name: "handleOpenTopicFileDefault",
			fn:   srv.handleOpenTopicFileDefault,
			req: func() *http.Request {
				r := makeTunneled(http.MethodPost, "/api/v1/topics/"+tp.ID+"/file/open", `{"path":"README.md"}`)
				r.SetPathValue("id", tp.ID)
				return r
			}(),
		},
		{
			name: "handleRevealTopicFile",
			fn:   srv.handleRevealTopicFile,
			req: func() *http.Request {
				r := makeTunneled(http.MethodPost, "/api/v1/topics/"+tp.ID+"/file/reveal", `{"path":"README.md"}`)
				r.SetPathValue("id", tp.ID)
				return r
			}(),
		},
		{
			name: "handleDownloadWorkVersion",
			fn:   srv.handleDownloadWorkVersion,
			req: func() *http.Request {
				r := makeTunneled(http.MethodPost, "/api/v1/works/"+workID+"/versions/1/download", "")
				r.SetPathValue("id", workID)
				r.SetPathValue("ver", "1")
				return r
			}(),
		},
		{
			name: "handleRevealWorkDownload",
			fn:   srv.handleRevealWorkDownload,
			req: func() *http.Request {
				r := makeTunneled(http.MethodPost, "/api/v1/works/"+workID+"/versions/1/download/reveal", `{"index":0}`)
				r.SetPathValue("id", workID)
				r.SetPathValue("ver", "1")
				return r
			}(),
		},
		{
			name: "handleLocalHandover",
			fn:   srv.handleLocalHandover,
			req:  makeTunneled(http.MethodPost, "/api/v1/local/handover", "{}"),
		},
		{
			name: "handleListDirs",
			fn:   srv.handleListDirs,
			req:  makeTunneled(http.MethodGet, "/api/v1/fs/dirs?path="+url.QueryEscape(outsideDir), ""),
		},
		{
			name: "handleListTree",
			fn:   srv.handleListTree,
			req:  makeTunneled(http.MethodGet, "/api/v1/fs/tree?path="+url.QueryEscape(repoDir), ""),
		},
		{
			name: "handlePickFolder",
			fn:   srv.handlePickFolder,
			req:  makeTunneled(http.MethodPost, "/api/v1/fs/pick", "{}"),
		},
		{
			name: "handleSystemOpen",
			fn:   srv.handleSystemOpen,
			req:  makeTunneled(http.MethodPost, "/api/v1/system/open", `{"target":"data_dir"}`),
		},
	}
	for _, tc := range directCalls {
		w := httptest.NewRecorder()
		tc.fn(w, tc.req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s must return 403 for remote tunnel even when called directly, got %d: %s", tc.name, w.Code, w.Body.String())
		}
	}
}
