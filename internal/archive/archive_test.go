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
		b, _ := io.ReadAll(r.Body)
		gotPath, gotBody = r.Method+" "+r.URL.Path, string(b)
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
	if err := a.Put(context.Background(), "../x", nil); err == nil {
		t.Error("不正な ID を受け付けた")
	}
}
