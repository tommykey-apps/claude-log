package mcpserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tommykey-apps/claude-log/internal/index"
	"github.com/tommykey-apps/claude-log/internal/transcript"
)

func client(t *testing.T) *mcp.ClientSession {
	t.Helper()
	x, err := index.Open(filepath.Join(t.TempDir(), "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close() })
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	x.Put(context.Background(), &transcript.Session{ID: "s1", Project: "/p", Title: "VPC の作業", Started: at, Ended: at,
		Messages: []transcript.Message{
			{Seq: 0, Role: "user", Time: at, Text: "サブネットの CIDR は?"},
			{Seq: 1, Role: "assistant", Time: at, Text: "10.20.0.0/24 です"},
		}})
	ts := httptest.NewServer(Handler(New(x)))
	t.Cleanup(ts.Close)
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: ts.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if out != nil && !r.IsError {
		b, _ := json.Marshal(r.StructuredContent)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func TestSearchAndGet(t *testing.T) {
	cs := client(t)

	var s SearchOut
	call(t, cs, "search_sessions", map[string]any{"query": "サブネット"}, &s)
	if s.Total != 1 || s.Hits[0].SessionID != "s1" || !strings.Contains(s.Hits[0].Snippet, "サブネット") {
		t.Fatalf("%+v", s)
	}
	if s.Hits[0].Started != "2026-12-01 09:00" {
		t.Errorf("日本時間になっていない: %s", s.Hits[0].Started)
	}

	var g GetOut
	call(t, cs, "get_session", map[string]any{"session_id": "s1"}, &g)
	if !strings.Contains(g.Text, "[自分 2026-12-01 09:00]") || !strings.Contains(g.Text, "10.20.0.0/24") || g.Truncated {
		t.Errorf("%+v", g)
	}

	call(t, cs, "get_session", map[string]any{"session_id": "s1", "max_chars": 30}, &g)
	if !g.Truncated || strings.Contains(g.Text, "10.20.0.0/24") {
		t.Errorf("省略されていない: %+v", g)
	}

	if r := call(t, cs, "get_session", map[string]any{"session_id": "nope"}, nil); !r.IsError {
		t.Errorf("ない会話でエラーにならない")
	}
}
