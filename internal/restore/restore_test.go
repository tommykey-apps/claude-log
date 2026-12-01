package restore

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/tommykey-apps/claude-log/internal/archive"
	"github.com/tommykey-apps/claude-log/internal/index"
)

const rec = `{"type":"user","sessionId":"3f2a9c1e-0000-4000-8000-000000000001","cwd":"/p","timestamp":"2026-12-01T00:00:01Z","message":{"role":"user","content":"サブネットの確認"}}` + "\n"

func TestIfEmpty(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := archive.Dir{Path: filepath.Join(dir, "src")}
	if err := src.Put(ctx, "3f2a9c1e-0000-4000-8000-000000000001", []byte(rec)); err != nil {
		t.Fatal(err)
	}
	x, err := index.Open(filepath.Join(dir, "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	dst := archive.Dir{Path: filepath.Join(dir, "dst")}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	if err := IfEmpty(ctx, x, src, dst, log); err != nil {
		t.Fatal(err)
	}
	r, _ := x.Search(ctx, index.Query{Text: "サブネット"})
	if r.Total != 1 {
		t.Errorf("作り直した索引で見つからない: %d", r.Total)
	}
	if _, err := os.Stat(filepath.Join(dir, "dst", "3f2a9c1e-0000-4000-8000-000000000001.jsonl")); err != nil {
		t.Errorf("原本が写されていない: %v", err)
	}

	// 索引が空でなければ何もしない (原本を消しても失敗しない)
	os.RemoveAll(filepath.Join(dir, "src"))
	if err := IfEmpty(ctx, x, src, nil, log); err != nil {
		t.Errorf("空でない索引で: %v", err)
	}
}
