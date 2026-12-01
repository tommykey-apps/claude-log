package archive

import (
	"bytes"
	"context"
	"fmt"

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
		Key:         aws.String("sessions/" + sessionID + ".jsonl"),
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
