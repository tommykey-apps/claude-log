// Package archive は会話記録の原本 (JSONL) を保存する。
//
// 索引 (SQLite) が壊れても、原本から作り直せるようにするため。
// ディレクトリ (Dir) と S3 (S3) の置き場があり、All で両方に置ける。
package archive

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Archive は原本の置き場。
type Archive interface {
	Put(ctx context.Context, sessionID string, data []byte) error
}

// 会話 ID は UUID。ファイル名に使うので、それ以外の文字を拒む。
var validID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// Dir はディレクトリに <会話 ID>.jsonl として置く。
type Dir struct{ Path string }

func (d Dir) Put(_ context.Context, sessionID string, data []byte) error {
	if !validID.MatchString(sessionID) {
		return fmt.Errorf("archive: 会話 ID %q はファイル名に使えない", sessionID)
	}
	if err := os.MkdirAll(d.Path, 0o700); err != nil {
		return err
	}
	// 書きかけのファイルを残さないよう、一時ファイルに書いてから名前を変える
	tmp, err := os.CreateTemp(d.Path, ".put-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(d.Path, sessionID+".jsonl"))
}

// Source は原本を読み出せる置き場。索引を作り直すときに使う。
type Source interface {
	List(ctx context.Context) ([]string, error)
	Get(ctx context.Context, sessionID string) ([]byte, error)
}

func (d Dir) List(_ context.Context) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(d.Path, "*.jsonl"))
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, f := range files {
		ids = append(ids, strings.TrimSuffix(filepath.Base(f), ".jsonl"))
	}
	return ids, nil
}

func (d Dir) Get(_ context.Context, sessionID string) ([]byte, error) {
	if !validID.MatchString(sessionID) {
		return nil, fmt.Errorf("archive: 会話 ID %q はファイル名に使えない", sessionID)
	}
	return os.ReadFile(filepath.Join(d.Path, sessionID+".jsonl"))
}
