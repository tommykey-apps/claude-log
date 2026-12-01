# claude-log

Claude Code の会話記録を保存して検索するアプリ。自分の Tailscale 端末 (自宅 PC と iPhone) からだけ開ける。

## 構成図

![構成図](docs/architecture.svg)

1. 自宅 PC の Claude Code が、セッションの終わりに会話記録をアプリへ送る。Claude 自身も MCP で過去の会話を検索する
2. iPhone のブラウザから検索画面を開く。どちらも Tailscale の WireGuard 経由で、EC2 のセキュリティグループは受信ルールを持たない
3. アプリは原本を S3 ゲートウェイエンドポイント経由で S3 に保存し、索引を EBS 上の SQLite FTS5 に置く。S3 のバケットはエンドポイント経由以外の読み書きを拒否する

> [docs/architecture.drawio](docs/architecture.drawio) を draw.io で開くと編集できる。
> 図を更新したら `xvfb-run -a drawio -x -f svg -o docs/architecture.svg docs/architecture.drawio` で書き出して commit する。

## 基盤の作り方

[docs/how-to/aws-console-setup.md](docs/how-to/aws-console-setup.md)

## EC2 へのデプロイ

[docs/how-to/ec2-deploy.md](docs/how-to/ec2-deploy.md)。`v1.2.3` の形のタグを push すると GitHub Actions がデプロイする。
