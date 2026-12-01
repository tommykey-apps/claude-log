// Package mcpserver は Claude から過去の会話を検索するための MCP サーバー。
//
// 道具は2つ:
//   - search_sessions: 語句で会話を探し、会話 ID・題名・一致箇所を返す
//   - get_session: 会話 ID を指定して全文を返す
package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tommykey-apps/claude-log/internal/index"
)

var jst = time.FixedZone("JST", 9*60*60)

type SearchIn struct {
	Query   string `json:"query" jsonschema:"探す語句。3文字以上は全文検索、2文字以下は部分一致。空なら新しい会話から順に返す"`
	Project string `json:"project,omitempty" jsonschema:"会話を始めたディレクトリの絶対パスで絞る (完全一致)"`
	Limit   int    `json:"limit,omitempty" jsonschema:"返す件数。既定 10、最大 50"`
}

type SearchHit struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	Project   string `json:"project"`
	Started   string `json:"started" jsonschema:"開始日時 (日本時間)"`
	Matches   int    `json:"matches" jsonschema:"一致した発言の数"`
	Snippet   string `json:"snippet" jsonschema:"最初に一致した発言の前後"`
}

type SearchOut struct {
	Total int         `json:"total" jsonschema:"一致した会話の総数"`
	Hits  []SearchHit `json:"hits"`
}

type GetIn struct {
	SessionID string `json:"session_id" jsonschema:"search_sessions が返した会話 ID"`
	MaxChars  int    `json:"max_chars,omitempty" jsonschema:"返す本文の上限文字数。既定 20000。超えた分は省く"`
}

type GetOut struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	Project   string `json:"project"`
	Started   string `json:"started"`
	Ended     string `json:"ended"`
	Text      string `json:"text" jsonschema:"発言を時刻順に並べた本文。[自分] と [Claude] で話者を示す"`
	Truncated bool   `json:"truncated"`
}

// New は MCP サーバーを作る。
func New(x *index.Index) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "claude-log", Version: "0.1.0"}, nil)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "search_sessions",
		Description: "過去の Claude Code の会話を語句で探す。以前に決めたこと、試したこと、調べたことを思い出すときに使う。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in SearchIn) (*mcp.CallToolResult, SearchOut, error) {
		limit := in.Limit
		if limit <= 0 {
			limit = 10
		}
		limit = min(limit, 50)
		r, err := x.Search(ctx, index.Query{Text: in.Query, Project: in.Project, Limit: limit})
		if err != nil {
			return nil, SearchOut{}, err
		}
		out := SearchOut{Total: r.Total, Hits: []SearchHit{}}
		for _, h := range r.Hits {
			out.Hits = append(out.Hits, SearchHit{
				SessionID: h.ID, Title: h.Title, Project: h.Project, Started: when(h.Started),
				Matches: h.Matches, Snippet: h.Snippet.Before + h.Snippet.Match + h.Snippet.After,
			})
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_session",
		Description: "会話 ID を指定して、過去の会話の本文を読む。先に search_sessions で会話 ID を探す。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in GetIn) (*mcp.CallToolResult, GetOut, error) {
		sess, err := x.Get(ctx, in.SessionID)
		if err != nil {
			return nil, GetOut{}, err
		}
		if sess == nil {
			return nil, GetOut{}, fmt.Errorf("会話 ID %q は見つからない", in.SessionID)
		}
		max := in.MaxChars
		if max <= 0 {
			max = 20000
		}
		var b strings.Builder
		used, truncated := 0, false
		for _, m := range sess.Messages {
			who := "自分"
			if m.Role == "assistant" {
				who = "Claude"
			}
			part := fmt.Sprintf("[%s %s]\n%s\n\n", who, when(m.Time), m.Text)
			n := len([]rune(part))
			if used+n > max {
				truncated = true
				break
			}
			used += n
			b.WriteString(part)
		}
		return nil, GetOut{
			SessionID: sess.ID, Title: sess.Title, Project: sess.Project,
			Started: when(sess.Started), Ended: when(sess.Ended),
			Text: strings.TrimSpace(b.String()), Truncated: truncated,
		}, nil
	})
	return s
}

// Handler は Streamable HTTP の入口。リクエストごとに独立して処理する (stateless)。
func Handler(s *mcp.Server) http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func when(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(jst).Format("2006-01-02 15:04")
}
