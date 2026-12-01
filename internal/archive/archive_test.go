package archive

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestDirAndS3(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Query().Get("list-type") == "2":
			w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>b</Name><Prefix>sessions/</Prefix><KeyCount>2</KeyCount><IsTruncated>false</IsTruncated>` +
				`<Contents><Key>sessions/3f2a9c1e-0000-4000-8000-000000000001.jsonl</Key></Contents><Contents><Key>sessions/other.txt</Key></Contents></ListBucketResult>`))
		case r.Method == "GET":
			w.Write([]byte("原本"))
		default:
			b, _ := io.ReadAll(r.Body)
			gotPath, gotBody = r.Method+" "+r.URL.Path, string(b)
		}
	}))
	defer srv.Close()
	client := s3.New(s3.Options{
		Region:       "ap-northeast-3",
		BaseEndpoint: aws.String(srv.URL),
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider("k", "s", ""),
	})
	dir := t.TempDir()
	a := All{Dir{Path: dir}, S3{Client: client, Bucket: "b"}}

	if err := a.Put(context.Background(), "3f2a9c1e-0000-4000-8000-000000000001", []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "3f2a9c1e-0000-4000-8000-000000000001.jsonl")); err != nil || string(b) != "{}\n" {
		t.Errorf("ディレクトリ: %q %v", b, err)
	}
	if gotPath != "PUT /b/sessions/3f2a9c1e-0000-4000-8000-000000000001.jsonl" || gotBody != "{}\n" {
		t.Errorf("S3: %s %q", gotPath, gotBody)
	}
	s3a := S3{Client: client, Bucket: "b"}
	if ids, err := s3a.List(context.Background()); err != nil || len(ids) != 1 || ids[0] != "3f2a9c1e-0000-4000-8000-000000000001" {
		t.Errorf("S3 の一覧: %v %v", ids, err)
	}
	if b, err := s3a.Get(context.Background(), "3f2a9c1e-0000-4000-8000-000000000001"); err != nil || string(b) != "原本" {
		t.Errorf("S3 の取得: %q %v", b, err)
	}
	if ids, err := (Dir{Path: dir}).List(context.Background()); err != nil || len(ids) != 1 {
		t.Errorf("ディレクトリの一覧: %v %v", ids, err)
	}
	if err := a.Put(context.Background(), "../x", nil); err == nil {
		t.Error("不正な ID を受け付けた")
	}
}
