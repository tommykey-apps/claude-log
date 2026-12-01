# claude-log

Claude Code の会話記録を保存して検索するアプリ。自分の Tailscale 端末 (自宅 PC と iPhone) からだけ開ける。

## 構成図

![構成図](docs/architecture.svg)

1. 自宅 PC の Claude Code が、会話の終わりに SessionEnd フックで会話記録をアプリへ送る。Claude 自身も MCP で過去の会話を検索する
2. iPhone のブラウザで `http://claude-log/` を開く。どちらも Tailscale の WireGuard 経由で、EC2 のセキュリティグループは受信ルールを持たない
3. アプリは索引 (SQLite FTS5) と原本を EBS に置き、原本を S3 ゲートウェイエンドポイント経由で S3 にも置く。S3 のバケットはエンドポイント経由以外の読み書きを拒否する。EBS を失っても、空の索引で起動すると S3 の原本から索引を作り直す
4. `v` で始まるタグを push すると、GitHub Actions が OIDC で IAM ロール claude-log-deploy-role に入り、SSM ドキュメント claude-log-deploy を EC2 で実行してリリースに入れ替える

> [docs/architecture.drawio](docs/architecture.drawio) を draw.io で開くと編集できる。
> 図を更新したら `xvfb-run -a drawio -x -f svg -o docs/architecture.svg docs/architecture.drawio` で書き出して commit する。

## 基盤の作り方

[docs/how-to/aws-console-setup.md](docs/how-to/aws-console-setup.md) (ネットワーク・保存先・権限)

## EC2 へのデプロイ

[docs/how-to/ec2-deploy.md](docs/how-to/ec2-deploy.md)。`v1.2.3` の形のタグを push すると GitHub Actions がデプロイする。

## PC の設定

`go build -o ~/.local/bin/claude-log ./cmd/claude-log` で入れ、`~/.claude/settings.json` に次を足す。Claude から検索するには `claude mcp add --transport http --scope user claude-log http://claude-log/mcp` で登録する。過去の記録は `claude-log import -server http://claude-log` でまとめて送る。

```json
"hooks": {
  "SessionEnd": [
    { "hooks": [{ "type": "command", "command": "claude-log push -server http://claude-log", "timeout": 120 }] }
  ]
}
```
