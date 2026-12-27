package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tommykey-apps/claude-log/internal/archive"
	"github.com/tommykey-apps/claude-log/internal/index"
)

const record = `{"type":"user","sessionId":"3f2a9c1e-0000-4000-8000-000000000001","cwd":"/p/app","timestamp":"2026-12-01T00:00:01Z","message":{"role":"user","content":"セキュリティグループの受信ルールを確認"}}
{"type":"assistant","sessionId":"3f2a9c1e-0000-4000-8000-000000000001","cwd":"/p/app","timestamp":"2026-12-01T00:00:02Z","message":{"role":"assistant","content":[{"type":"text","text":"受信ルールは 0 件です"}]}}
{"type":"ai-title","aiTitle":"SG の確認","sessionId":"3f2a9c1e-0000-4000-8000-000000000001"}
`

func newServer(t *testing.T, allow ...netip.Prefix) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	x, err := index.Open(filepath.Join(dir, "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close() })
	s := &Server{Index: x, Archive: archive.Dir{Path: filepath.Join(dir, "a")},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Allow: allow}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, dir
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestIngestAndBrowse(t *testing.T) {
	ts, dir := newServer(t)

	// 0 件の画面
	if code, body := get(t, ts.URL+"/"); code != 200 || !strings.Contains(body, "まだ取り込まれていません") {
		t.Fatalf("空の画面: %d %s", code, body)
	}

	res, err := http.Post(ts.URL+"/sessions", "application/x-ndjson", strings.NewReader(record))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(b), `"messages":2`) {
		t.Fatalf("取り込み: %d %s", res.StatusCode, b)
	}
	if _, err := os.Stat(filepath.Join(dir, "a", "3f2a9c1e-0000-4000-8000-000000000001.jsonl")); err != nil {
		t.Errorf("原本がない: %v", err)
	}

	code, body := get(t, ts.URL+"/?q=受信ルール")
	if code != 200 || !strings.Contains(body, "1 件中 1〜1 件") || !strings.Contains(body, "<mark>受信ルール</mark>") {
		t.Errorf("検索: %d %s", code, body)
	}
	if code, body := get(t, ts.URL+"/?q=存在しない語句"); code != 200 || !strings.Contains(body, "一致する会話はありません") {
		t.Errorf("0 件: %d %s", code, body)
	}
	if code, body := get(t, ts.URL+"/sessions/3f2a9c1e-0000-4000-8000-000000000001"); code != 200 || !strings.Contains(body, "受信ルールは 0 件です") {
		t.Errorf("全文: %d %s", code, body)
	}
	if code, body := get(t, ts.URL+"/sessions/nope"); code != 404 || !strings.Contains(body, "見つかりません") {
		t.Errorf("ない会話: %d %s", code, body)
	}
	if code, _ := get(t, ts.URL+"/static/app.css"); code != 200 {
		t.Errorf("CSS: %d", code)
	}
}

func TestLavStylesheet(t *testing.T) {
	ts, _ := newServer(t)
	for _, path := range []string{"/", "/sessions/nope"} {
		if _, body := get(t, ts.URL+path); !strings.Contains(body, `href="/static/lav.css"`) {
			t.Errorf("%s に lav.css の参照がない", path)
		}
	}
	if code, css := get(t, ts.URL+"/static/lav.css"); code != 200 || !strings.Contains(css, "--lav-color-bg:") {
		t.Errorf("lav.css の背景色を取得できない: %d", code)
	}
}

func TestIngestRejects(t *testing.T) {
	ts, _ := newServer(t)
	for name, body := range map[string]string{
		"会話 ID がない":     `{"type":"mode"}`,
		"ファイル名に使えない ID": `{"type":"user","sessionId":"../../etc/passwd","message":{"role":"user","content":"x"}}`,
	} {
		res, err := http.Post(ts.URL+"/sessions", "application/x-ndjson", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == 200 {
			t.Errorf("%s: 200 が返った", name)
		}
	}
}

func TestCrossOriginPostRejected(t *testing.T) {
	ts, _ := newServer(t)
	req, _ := http.NewRequest("POST", ts.URL+"/sessions", strings.NewReader(record))
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("別オリジンの POST が %d", res.StatusCode)
	}
}

func TestAllow(t *testing.T) {
	ts, _ := newServer(t, netip.MustParsePrefix("100.64.0.0/10"))
	if code, body := get(t, ts.URL+"/"); code != 403 || !strings.Contains(body, "権限なし") {
		t.Errorf("許可外: %d %s", code, body)
	}
	ok, _ := newServer(t, netip.MustParsePrefix("127.0.0.0/8"))
	if code, _ := get(t, ok.URL+"/"); code != 200 {
		t.Errorf("許可内: %d", code)
	}
}
