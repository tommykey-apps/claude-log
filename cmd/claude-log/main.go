// claude-log は Claude Code の会話記録を保存して検索する。
//
//	claude-log serve  -addr 127.0.0.1:8080 -data ./data [-allow 100.64.0.0/10,127.0.0.0/8]
//	claude-log serve  -iface tailscale0 -port 80 -data /var/lib/claude-log -allow 100.64.0.0/10
//	claude-log import -server http://127.0.0.1:8080 [-dir ~/.claude/projects]
//	claude-log push   -server http://127.0.0.1:8080   (Claude Code の SessionEnd フックから呼ぶ)
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/tommykey-apps/claude-log/internal/archive"
	"github.com/tommykey-apps/claude-log/internal/index"
	"github.com/tommykey-apps/claude-log/internal/mcpserver"
	"github.com/tommykey-apps/claude-log/internal/restore"
	"github.com/tommykey-apps/claude-log/internal/server"
)

// version はビルド時に -ldflags "-X main.version=..." で入れる
var version = "dev"

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "import":
		err = importAll(os.Args[2:])
	case "push":
		err = push(os.Args[2:])
	case "version":
		fmt.Println(version)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "claude-log:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "使い方: claude-log serve|import|push|version [オプション]  (各コマンドに -h で詳細)")
	os.Exit(2)
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "待ち受けるアドレス")
	iface := fs.String("iface", "", "指定すると、このネットワークインターフェースの IPv4 アドレスで待ち受ける (-addr より優先)")
	port := fs.String("port", "8080", "-iface を使うときのポート")
	data := fs.String("data", "data", "索引と原本を置くディレクトリ")
	allow := fs.String("allow", "", "受け付ける接続元 (CIDR をカンマ区切り)。空なら制限しない")
	bucket := fs.String("s3-bucket", os.Getenv("CLAUDE_LOG_S3_BUCKET"), "原本も置く S3 バケット。空なら data の下にだけ置く (既定は環境変数 CLAUDE_LOG_S3_BUCKET)")
	fs.Parse(args)

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	prefixes, err := parsePrefixes(*allow)
	if err != nil {
		return err
	}
	if *iface != "" {
		ip, err := ifaceIPv4(*iface)
		if err != nil {
			return err
		}
		*addr = net.JoinHostPort(ip, *port)
	}
	if err := os.MkdirAll(*data, 0o700); err != nil {
		return err
	}
	x, err := index.Open(filepath.Join(*data, "index.db"))
	if err != nil {
		return err
	}
	defer x.Close()

	local := archive.Dir{Path: filepath.Join(*data, "archive")}
	arc := archive.All{local}
	var src archive.Source = local
	var copyTo archive.Archive
	if *bucket != "" {
		// リージョンは EC2 のインスタンスメタデータから取る (環境変数 AWS_REGION があればそちら)
		cfg, err := config.LoadDefaultConfig(context.Background(), config.WithEC2IMDSRegion())
		if err != nil {
			return fmt.Errorf("AWS の設定を読めない: %w", err)
		}
		remote := archive.S3{Client: s3.NewFromConfig(cfg), Bucket: *bucket}
		arc = append(arc, remote)
		// ディスクごと失ったときは S3 から索引と手元の原本を作り直す
		src, copyTo = remote, local
	}
	if err := restore.IfEmpty(context.Background(), x, src, copyTo, log); err != nil {
		return err
	}
	s := &server.Server{
		Index:   x,
		Archive: arc,
		MCP:     mcpserver.Handler(mcpserver.New(x)),
		Log:     log,
		Allow:   prefixes,
	}
	srv := &http.Server{Addr: *addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	log.Info("待ち受け開始", "addr", *addr, "data", *data, "allow", *allow, "s3", *bucket != "")
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ifaceIPv4 はネットワークインターフェースの IPv4 アドレスを返す。
// tailscale0 はログイン前だとアドレスがないので、その場合はエラーにして systemd に再起動させる。
func ifaceIPv4(name string) (string, error) {
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return "", fmt.Errorf("インターフェース %s がない: %w", name, err)
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return "", err
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return n.IP.String(), nil
		}
	}
	return "", fmt.Errorf("インターフェース %s に IPv4 アドレスがない", name)
}

func parsePrefixes(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		pf, err := netip.ParsePrefix(p)
		if err != nil {
			return nil, fmt.Errorf("-allow の %q を CIDR として読めない: %w", p, err)
		}
		out = append(out, pf)
	}
	return out, nil
}

// importAll は dir の下の会話記録 (<project>/<session>.jsonl) をすべて送る。
// サブエージェントの記録 (<session>/subagents/) は送らない。
func importAll(args []string) error {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	srv := fs.String("server", "http://127.0.0.1:8080", "claude-log serve の URL")
	home, _ := os.UserHomeDir()
	dir := fs.String("dir", filepath.Join(home, ".claude", "projects"), "会話記録のディレクトリ")
	fs.Parse(args)

	files, err := filepath.Glob(filepath.Join(*dir, "*", "*.jsonl"))
	if err != nil {
		return err
	}
	var failed int
	for i, f := range files {
		n, err := send(*srv, f)
		if err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "[%d/%d] 失敗 %s: %v\n", i+1, len(files), f, err)
			continue
		}
		fmt.Printf("[%d/%d] %s (%d 発言)\n", i+1, len(files), filepath.Base(f), n)
	}
	if failed > 0 {
		return fmt.Errorf("%d 件中 %d 件の送信に失敗した", len(files), failed)
	}
	return nil
}

// push は SessionEnd フックの入力 (標準入力の JSON) から記録のパスを読み、送る。
// フックが失敗しても Claude Code の終了を妨げないよう、失敗は標準エラーに出すだけにする。
func push(args []string) error {
	fs := flag.NewFlagSet("push", flag.ExitOnError)
	srv := fs.String("server", "http://127.0.0.1:8080", "claude-log serve の URL")
	fs.Parse(args)

	var in struct {
		TranscriptPath string `json:"transcript_path"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return fmt.Errorf("フックの入力を読めない: %w", err)
	}
	if in.TranscriptPath == "" {
		return errors.New("フックの入力に transcript_path がない")
	}
	// claude -p などの記録を残さない実行でもフックは呼ばれる。その場合は送るものがない
	if _, err := os.Stat(in.TranscriptPath); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	_, err := send(*srv, in.TranscriptPath)
	return err
}

func send(srv, path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	res, err := client.Post(strings.TrimRight(srv, "/")+"/sessions", "application/x-ndjson", bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("%s: %s", res.Status, strings.TrimSpace(string(body)))
	}
	var out struct {
		Messages int `json:"messages"`
	}
	json.Unmarshal(body, &out)
	return out.Messages, nil
}
