// Package server は HTTP の入口を持つ。
//
//	POST /sessions        会話記録 (JSONL) を受け取り、原本を保存して索引に入れる
//	GET  /                検索画面
//	GET  /sessions/{id}   会話の全文
//	/mcp                  MCP (Claude から検索するための口)
//
// 認証は持たない。誰が届くかはネットワーク (tailnet の中でだけ待ち受ける) で決める。
// 念のため、接続元のアドレスが Allow に入っていなければ 403 を返す。
package server

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"

	"github.com/tommykey-apps/claude-log/internal/archive"
	"github.com/tommykey-apps/claude-log/internal/index"
	"github.com/tommykey-apps/claude-log/internal/transcript"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// MaxBody は受け取る記録の上限。2026-12 時点で手元の最大の記録は 130MB。
const MaxBody = 512 << 20

const pageSize = 50

var jst = time.FixedZone("JST", 9*60*60)

var funcs = template.FuncMap{
	"when": func(t time.Time) string {
		if t.IsZero() {
			return "不明"
		}
		return t.In(jst).Format("2006-01-02 15:04")
	},
	"role": func(r string) string {
		if r == "assistant" {
			return "Claude"
		}
		return "自分"
	},
}

var pages = template.Must(template.New("").Funcs(funcs).ParseFS(templateFS, "templates/*.html"))

// Server は HTTP の入口。
type Server struct {
	Index   *index.Index
	Archive archive.Archive
	MCP     http.Handler
	Log     *slog.Logger
	// Allow は接続を受け付ける接続元。空なら制限しない
	Allow []netip.Prefix
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sessions", s.ingest)
	mux.HandleFunc("GET /{$}", s.search)
	mux.HandleFunc("GET /sessions/{id}", s.session)
	mux.Handle("GET /static/", http.FileServerFS(staticFS))
	if s.MCP != nil {
		mux.Handle("/mcp", s.MCP)
	}
	// ブラウザからの別オリジンの POST (CSRF) を拒む。curl などブラウザ以外は通る
	return s.allow(http.NewCrossOriginProtection().Handler(mux))
}

func (s *Server) allow(next http.Handler) http.Handler {
	if len(s.Allow) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		addr, perr := netip.ParseAddr(host)
		if err == nil && perr == nil {
			addr = addr.Unmap()
			for _, p := range s.Allow {
				if p.Contains(addr) {
					next.ServeHTTP(w, r)
					return
				}
			}
		}
		s.Log.Warn("許可していない接続元を拒否", "remote", r.RemoteAddr, "path", r.URL.Path)
		s.render(w, http.StatusForbidden, "forbidden.html", nil)
	})
}

func (s *Server) ingest(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "記録が大きすぎる", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "記録を読めない", http.StatusBadRequest)
		return
	}
	sess, err := transcript.Parse(bytes.NewReader(data))
	if err != nil {
		http.Error(w, "会話記録として読めない: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Archive.Put(r.Context(), sess.ID, data); err != nil {
		s.Log.Error("原本の保存に失敗", "session", sess.ID, "err", err)
		http.Error(w, "原本の保存に失敗した", http.StatusInternalServerError)
		return
	}
	if err := s.Index.Put(r.Context(), sess); err != nil {
		s.Log.Error("索引に失敗", "session", sess.ID, "err", err)
		http.Error(w, "索引に失敗した", http.StatusInternalServerError)
		return
	}
	s.Log.Info("取り込んだ", "session", sess.ID, "messages", len(sess.Messages))
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"session_id": sess.ID, "messages": len(sess.Messages)})
}

type searchPage struct {
	Q, Project string
	Oldest     bool
	Projects   []string
	Result     *index.Result
	Page       int
	Pages      int
	From, To   int
	PageLinks  []pageLink
	SortLink   string
	Error      string
}

type pageLink struct {
	N       int
	URL     string
	Current bool
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := searchPage{Q: q.Get("q"), Project: q.Get("project"), Oldest: q.Get("order") == "oldest", Page: 1}
	if n, err := strconv.Atoi(q.Get("page")); err == nil && n > 0 {
		p.Page = n
	}
	var err error
	if p.Projects, err = s.Index.Projects(r.Context()); err == nil {
		p.Result, err = s.Index.Search(r.Context(), index.Query{
			Text: p.Q, Project: p.Project, Oldest: p.Oldest, Limit: pageSize, Offset: (p.Page - 1) * pageSize,
		})
	}
	if err != nil {
		s.Log.Error("検索に失敗", "err", err)
		p.Error = "検索に失敗しました。時間をおいて再読み込みしてください。続く場合はサーバーのログを確認してください。"
		s.render(w, http.StatusInternalServerError, "search.html", p)
		return
	}
	p.Pages = max(1, int(math.Ceil(float64(p.Result.Total)/pageSize)))
	if len(p.Result.Hits) > 0 {
		p.From = (p.Page-1)*pageSize + 1
		p.To = p.From + len(p.Result.Hits) - 1
	}
	link := func(page int, oldest bool) string {
		v := url.Values{}
		if p.Q != "" {
			v.Set("q", p.Q)
		}
		if p.Project != "" {
			v.Set("project", p.Project)
		}
		if oldest {
			v.Set("order", "oldest")
		}
		if page > 1 {
			v.Set("page", strconv.Itoa(page))
		}
		if len(v) == 0 {
			return "/"
		}
		return "/?" + v.Encode()
	}
	for n := 1; n <= p.Pages; n++ {
		p.PageLinks = append(p.PageLinks, pageLink{N: n, URL: link(n, p.Oldest), Current: n == p.Page})
	}
	p.SortLink = link(1, !p.Oldest)
	s.render(w, http.StatusOK, "search.html", p)
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	sess, err := s.Index.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.Log.Error("会話の読み込みに失敗", "err", err)
		s.render(w, http.StatusInternalServerError, "session.html", map[string]any{
			"Error": "会話を読み込めませんでした。時間をおいて再読み込みしてください。"})
		return
	}
	if sess == nil {
		s.render(w, http.StatusNotFound, "session.html", map[string]any{
			"Error": "この会話は見つかりません。一覧に戻って探し直してください。"})
		return
	}
	s.render(w, http.StatusOK, "session.html", map[string]any{"S": sess})
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, name, data); err != nil {
		s.Log.Error("画面の生成に失敗", "page", name, "err", err)
		http.Error(w, "画面の生成に失敗した", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}
