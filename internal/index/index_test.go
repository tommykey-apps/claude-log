package index

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/tommykey-apps/claude-log/internal/transcript"
)

func session(id, project string, day int, texts ...string) *transcript.Session {
	t := time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC)
	s := &transcript.Session{ID: id, Project: project, Title: id + " の題名", Started: t, Ended: t}
	for i, x := range texts {
		s.Messages = append(s.Messages, transcript.Message{Seq: i, Role: "user", Time: t, Text: x})
	}
	return s
}

func open(t *testing.T) *Index {
	t.Helper()
	x, err := Open(filepath.Join(t.TempDir(), "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close() })
	ctx := context.Background()
	for _, s := range []*transcript.Session{
		session("a", "/p/one", 1, "VPC のサブネットを作る", "セキュリティグループは受信ルール 0件"),
		session("b", "/p/two", 2, "S3 のバケットポリシーで拒否する"),
		session("c", "/p/one", 3, "サブネットの CIDR を決める"),
	} {
		if err := x.Put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	return x
}

func ids(r *Result) []string {
	var out []string
	for _, h := range r.Hits {
		out = append(out, h.ID)
	}
	return out
}

func TestSearch(t *testing.T) {
	x := open(t)
	ctx := context.Background()
	cases := []struct {
		name string
		q    Query
		want []string
	}{
		{"和文 3 文字以上は FTS5", Query{Text: "サブネット"}, []string{"c", "a"}},
		{"2 文字は LIKE", Query{Text: "拒否"}, []string{"b"}},
		{"英字は大文字小文字を区別しない", Query{Text: "cidr"}, []string{"c"}},
		{"空は全件、新しい順", Query{}, []string{"c", "b", "a"}},
		{"古い順", Query{Oldest: true}, []string{"a", "b", "c"}},
		{"プロジェクトで絞る", Query{Text: "サブネット", Project: "/p/two"}, nil},
		{"0 件", Query{Text: "存在しない語句"}, nil},
		{"ページ送り", Query{Limit: 1, Offset: 1}, []string{"b"}},
		{"範囲外のページ", Query{Limit: 10, Offset: 99}, nil},
		{"引用符を含む", Query{Text: `"VPC`}, nil},
		{"LIKE の特殊文字", Query{Text: "%"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := x.Search(ctx, c.q)
			if err != nil {
				t.Fatal(err)
			}
			if got := ids(r); !equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestSnippetAndCount(t *testing.T) {
	x := open(t)
	r, err := x.Search(context.Background(), Query{Text: "サブネット"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Total != 2 {
		t.Errorf("Total = %d", r.Total)
	}
	h := r.Hits[1] // a
	if h.Snippet.Match != "サブネット" || h.Snippet.Before != "VPC の" || h.Matches != 1 {
		t.Errorf("%+v", h)
	}
}

func TestPutReplaces(t *testing.T) {
	x := open(t)
	ctx := context.Background()
	if err := x.Put(ctx, session("a", "/p/one", 1, "書き換えた本文")); err != nil {
		t.Fatal(err)
	}
	s, err := x.Get(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Messages) != 1 || s.Messages[0].Text != "書き換えた本文" {
		t.Errorf("%+v", s.Messages)
	}
	if r, _ := x.Search(ctx, Query{Text: "サブネット"}); !equal(ids(r), []string{"c"}) {
		t.Errorf("古い発言が残っている: %v", ids(r))
	}
	if s, _ := x.Get(ctx, "nope"); s != nil {
		t.Errorf("ない ID で %+v", s)
	}
}

func TestContinuedHidden(t *testing.T) {
	x := open(t)
	ctx := context.Background()
	old := session("old", "/p/one", 4, "引き継ぎ前の発言")
	old.ContinuedIn = "new"
	if err := x.Put(ctx, old); err != nil {
		t.Fatal(err)
	}
	// 引き継ぎ先がまだないうちは出す
	if r, _ := x.Search(ctx, Query{Text: "引き継ぎ前"}); !equal(ids(r), []string{"old"}) {
		t.Errorf("引き継ぎ先がない: %v", ids(r))
	}
	if err := x.Put(ctx, session("new", "/p/one", 4, "引き継ぎ前の発言", "続き")); err != nil {
		t.Fatal(err)
	}
	if r, _ := x.Search(ctx, Query{Text: "引き継ぎ前"}); !equal(ids(r), []string{"new"}) {
		t.Errorf("引き継ぎ後: %v", ids(r))
	}
	if s, _ := x.Get(ctx, "old"); s == nil {
		t.Error("引き継ぎ元も ID では読める")
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
