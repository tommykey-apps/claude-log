package archive

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// S3 はバケットに sessions/<会話 ID>.jsonl として置く。
// 同じ会話は再開のたびに上書きされる。古い版はバケットのバージョニングで残る。
type S3 struct {
	Client *s3.Client
	Bucket string
}

func (a S3) Put(ctx context.Context, sessionID string, data []byte) error {
	if !validID.MatchString(sessionID) {
		return fmt.Errorf("archive: 会話 ID %q はキーに使えない", sessionID)
	}
	_, err := a.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(a.Bucket),
		Key:         aws.String(s3Prefix + sessionID + ".jsonl"),
		Body:        bytes.NewReader(data),
		ContentType: aws.String("application/x-ndjson"),
	})
	if err != nil {
		return fmt.Errorf("archive: S3 への保存に失敗: %w", err)
	}
	return nil
}

// All はすべての置き場に順に置く。1つでも失敗したらエラーを返す。
type All []Archive

func (all All) Put(ctx context.Context, sessionID string, data []byte) error {
	for _, a := range all {
		if err := a.Put(ctx, sessionID, data); err != nil {
			return err
		}
	}
	return nil
}

const s3Prefix = "sessions/"

func (a S3) List(ctx context.Context) ([]string, error) {
	var ids []string
	p := s3.NewListObjectsV2Paginator(a.Client, &s3.ListObjectsV2Input{Bucket: aws.String(a.Bucket), Prefix: aws.String(s3Prefix)})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("archive: S3 の一覧に失敗: %w", err)
		}
		for _, o := range page.Contents {
			k := strings.TrimPrefix(aws.ToString(o.Key), s3Prefix)
			if id, ok := strings.CutSuffix(k, ".jsonl"); ok && validID.MatchString(id) {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

func (a S3) Get(ctx context.Context, sessionID string) ([]byte, error) {
	out, err := a.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(a.Bucket), Key: aws.String(s3Prefix + sessionID + ".jsonl")})
	if err != nil {
		return nil, fmt.Errorf("archive: S3 からの取得に失敗: %w", err)
	}
	defer out.Body.Close()
	return io.ReadAll(out.Body)
}
