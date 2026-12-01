// Package restore は原本から索引を作り直す。
//
// EC2 やディスクを作り直したとき、空の索引で起動すると、S3 (なければローカル) の原本から索引を作る。
package restore

import (
	"context"
	"fmt"
	"log/slog"

	"bytes"
	"github.com/tommykey-apps/claude-log/internal/archive"
	"github.com/tommykey-apps/claude-log/internal/index"
	"github.com/tommykey-apps/claude-log/internal/transcript"
)

// IfEmpty は索引が空のときだけ、src の原本をすべて索引に入れる。
// copyTo を渡すと原本をそこにも置く (S3 からローカルへ戻すため)。
func IfEmpty(ctx context.Context, x *index.Index, src archive.Source, copyTo archive.Archive, log *slog.Logger) error {
	n, err := x.Count(ctx)
	if err != nil || n > 0 {
		return err
	}
	ids, err := src.List(ctx)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	log.Info("索引が空なので原本から作り直す", "sessions", len(ids))
	var failed int
	for _, id := range ids {
		data, err := src.Get(ctx, id)
		if err == nil {
			err = put(ctx, x, copyTo, data)
		}
		if err != nil {
			failed++
			log.Error("作り直しに失敗", "session", id, "err", err)
		}
	}
	log.Info("索引を作り直した", "sessions", len(ids)-failed, "failed", failed)
	if failed > 0 {
		return fmt.Errorf("restore: %d 件中 %d 件を作り直せなかった", len(ids), failed)
	}
	return nil
}

func put(ctx context.Context, x *index.Index, copyTo archive.Archive, data []byte) error {
	sess, err := transcript.Parse(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if copyTo != nil {
		if err := copyTo.Put(ctx, sess.ID, data); err != nil {
			return err
		}
	}
	return x.Put(ctx, sess)
}
