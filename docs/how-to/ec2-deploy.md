# サーバーの作り方とデプロイ

claude-log を動かすサーバー (Elastic Compute Cloud, EC2) と、GitHub Actions からのデプロイの仕組みを作る手順。[aws-console-setup.md](aws-console-setup.md) が済んでいる前提。

リージョンは大阪 (ap-northeast-3)、コンソールは英語表示。2026-12-01 は手順 1 だけをコンソールで行い、2〜6 は Claude が CLI で行った。画面のラベルは、手順 1 と 5 は実物の画面で照合した。2〜4 は公式の文書に基づき、画面では未確認。

## 完成形

```
自分の端末 (tailnet) ──http://claude-log/──▶ EC2 claude-log (tailscale0 の 80 番だけで待ち受け)
                                                ├ 索引 (SQLite) と原本: EBS の /var/lib/claude-log
                                                └ 原本: S3 バケットにも置く

git tag v1.2.3 && git push origin v1.2.3
  └▶ GitHub Actions (deploy.yml)
       1. テストしてビルドし、GitHub のリリースに置く
       2. OIDC で IAM ロール claude-log-deploy-role に入る
       3. SSM ドキュメント claude-log-deploy を EC2 で実行する
            └▶ EC2 がリリースを取得し、入れ替えて再起動する
```

略語は、EBS が Elastic Block Store (サーバーのディスク)、S3 が Simple Storage Service (保存先)、OIDC が OpenID Connect (トークンによる認証)、IAM が Identity and Access Management (権限)、SSM が Systems Manager (遠隔操作)。

GitHub Actions はサーバーに直接つなげない (セキュリティグループの受信ルールが 0 件のため)。サーバーの中の遠隔操作の常駐プログラム (Systems Manager (SSM) Agent) が、外向きの通信で命令を取りに行く。そのため受信ルールを開けずにデプロイできる。

料金は月 $12.4 ほど。内訳は t4g.micro が $0.0109/時、パブリック IPv4 アドレスが $0.005/時、8 ギビバイトの gp3 が 1 ギガバイトあたり月 $0.096 (いずれも大阪の Price List API の値、2026-12 時点)。

## 1. サーバーを起動する

`EC2` → `Instances` → `Launch instances`

| 欄 | 値 | 理由 |
|---|---|---|
| `Name and tags` → `Name` | `claude-log` | デプロイ用のロールは、この Name タグが付いたインスタンスにだけ命令を送れる |
| `Application and OS Images` → `Quick Start` | `Amazon Linux` | 遠隔操作 (Systems Manager, SSM) の常駐プログラムが最初から入っている |
| `Amazon Machine Image (AMI)` | `Amazon Linux 2023` (既定のまま) | 同上 |
| `Architecture` | `64-bit (Arm)` | t4g (Graviton) は Arm 専用。同じ性能の x86 より安い |
| `Instance type` | `t4g.micro` | Arm を選ぶと t4g.small が入るので変える。メモリ 1 ギビバイトで足りる |
| `Key pair (login)` → `Key pair name` | `Proceed without a key pair (Not recommended)` | ログインは Session Manager で行う。SSH は使わないので鍵は要らない |
| `Network settings` → `Edit` → `VPC` | `claude-log-vpc` | |
| `Subnet` | `claude-log-subnet` | |
| `Auto-assign public IP` | `Enable` | アドレス変換ゲートウェイ (Network Address Translation (NAT) ゲートウェイ) がないので、外 (遠隔操作・GitHub・Tailscale) へ出るにはパブリックなアドレスが要る。受信はセキュリティグループで全部閉じている |
| `Firewall (security groups)` | `Select existing security group` → `claude-log-sg` | 受信ルール 0 件のもの。新しく作らない |
| `Configure storage` | 8 GiB gp3 (既定のまま) | 今の記録は原本と索引を合わせて 1 ギガバイトほど |
| `Advanced details` → `IAM instance profile` | `claude-log-ec2-role` | 遠隔操作と保存先 (Simple Storage Service, S3) への読み書きを許す |
| `Advanced details` → `Credit specification` | `Standard` | 既定の `Unlimited` は CPU を使い続けると追加料金がかかる。`Standard` なら速度が落ちるだけ |
| `Advanced details` → `Metadata version` | `V2 only (token required)` (既定のまま) | |

右の `Summary` で `Launch instance`。

## 2. サーバーに Tailscale を入れる

`EC2` → `Instances` → `claude-log` を選ぶ → `Connect` → `In web browser` → `Choose how to connect` で `SSM Session Manager` を選ぶ → `Connect`。

最初に選ばれている `EC2 Instance Connect` は SSH (22 番) を使うので、受信ルール 0 件のこの構成ではつながらない。起動から4分ほどは遠隔操作 (Systems Manager, SSM) の常駐プログラムが登録されておらず、つながらない。

開いた端末で次を実行する。

```sh
curl -fsSL https://raw.githubusercontent.com/tommykey-apps/claude-log/main/deploy/setup.sh | sudo bash
```

途中で `https://login.tailscale.com/a/...` が表示される。PC か iPhone で開いて承認すると、tailnet に `claude-log` という名前で入る。

Tailscale の管理画面 (`Machines`) で `claude-log` の `…` → `Disable key expiry`。既定では 180 日で鍵が切れ、承認し直すまで tailnet から外れる。

## 3. GitHub Actions を信頼させる

`IAM` → `Identity providers` → `Add provider`

| 欄 | 値 | 理由 |
|---|---|---|
| `Provider type` | `OpenID Connect` | GitHub Actions は実行のたびにトークン (OpenID Connect, OIDC) を発行する。これを使えば、長く有効なアクセスキーを GitHub に置かなくて済む |
| `Provider URL` | `https://token.actions.githubusercontent.com` | GitHub の発行元 |
| `Audience` | `sts.amazonaws.com` | `configure-aws-credentials` が要求する値 |

1つのアカウントに同じ発行元は1つしか登録できない。アカウント内で GitHub Actions を使う全アプリが共用し、管理は tommykey-apps/infra-global の Terraform が持つ。既にあればこの手順は飛ばす。

## 4. デプロイ用のロールを作る

`IAM` → `Roles` → `Create role` → `Trusted entity type` で `Custom trust policy` を選び、次を貼る。

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": { "Federated": "arn:aws:iam::<アカウント番号>:oidc-provider/token.actions.githubusercontent.com" },
      "Action": "sts:AssumeRoleWithWebIdentity",
      "Condition": {
        "StringEquals": { "token.actions.githubusercontent.com:aud": "sts.amazonaws.com" },
        "StringLike": { "token.actions.githubusercontent.com:sub": "repo:tommykey-apps@<組織の ID>/claude-log@<リポジトリの ID>:ref:refs/tags/v*" }
      }
    }
  ]
}
```

このロールに入れるのは、このリポジトリの `v` で始まるタグで動いた GitHub Actions だけ。main への push やプルリクエストでは入れない。

`sub` に ID が入るのは、このリポジトリが ID 入りの変わらない形式 (immutable subject) のトークンを発行するため。`repo:tommykey-apps/claude-log:...` では一致しない。形式は `gh api repos/tommykey-apps/claude-log/actions/oidc/customization/sub` の `sub_claim_prefix` で確かめられる。

権限は付けずに作り、名前は `claude-log-deploy-role`。作った後に `Add permissions` → `Create inline policy` → `JSON` で次を貼り、名前を `claude-log-deploy` にする。

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "RunOnlyTheDeployDocument",
      "Effect": "Allow",
      "Action": "ssm:SendCommand",
      "Resource": "arn:aws:ssm:ap-northeast-3:<アカウント番号>:document/claude-log-deploy"
    },
    {
      "Sid": "OnlyOnTheClaudeLogInstance",
      "Effect": "Allow",
      "Action": "ssm:SendCommand",
      "Resource": "arn:aws:ec2:ap-northeast-3:<アカウント番号>:instance/*",
      "Condition": { "StringEquals": { "ssm:resourceTag/Name": "claude-log" } }
    },
    {
      "Sid": "ReadCommandResult",
      "Effect": "Allow",
      "Action": ["ssm:ListCommands", "ssm:ListCommandInvocations"],
      "Resource": "*"
    }
  ]
}
```

| 許可 | 範囲 | 理由 |
|---|---|---|
| `ssm:SendCommand` | ドキュメント `claude-log-deploy` だけ | 任意のコマンドは実行させない |
| `ssm:SendCommand` | Name タグが `claude-log` のインスタンスだけ | ほかのインスタンスには送れない |
| `ssm:ListCommands` / `ssm:ListCommandInvocations` | すべて | 実行結果を読む。この2つは対象を絞れない |

## 5. デプロイ用のドキュメントを作る

`Systems Manager` → `Documents` → `Create document` → `Command or Session`

| 欄 | 値 |
|---|---|
| `Name` | `claude-log-deploy` |
| `Target type` | `/AWS::EC2::Instance` |
| `Document type` | `Command` |
| `Content` | `JSON` を選び、[deploy/ssm-document.json](../../deploy/ssm-document.json) の中身で置き換える |

`Create document`。`YAML` を選ばないのは、画面の編集欄に貼ると字下げが崩れることがあるため。

## 6. 初回のデプロイ

1. サーバーに `/etc/claude-log.env` を置き、`CLAUDE_LOG_S3_BUCKET=<バケット名>` と書く。原本を保存先のバケット (Simple Storage Service, S3) にも置くようになる。バケット名はアカウント番号を含むため、リポジトリには置かない
2. 作ったロールの Amazon Resource Name (ARN) を、GitHub のリポジトリのシークレット `AWS_DEPLOY_ROLE_ARN` に入れる。アカウント番号を公開しないためシークレットにする
3. `v0.1.0` のようなタグを push する。GitHub Actions の `deploy` が成功すれば、`http://claude-log/` が開ける
4. PC で `claude-log import -server http://claude-log` を実行し、過去の記録を入れる

## 作り直すとき

サーバーやディスクを作り直したときは、Tailscale の管理画面で古い `claude-log` を消してから、手順 1・2・6 の 1 をやり直してタグを push する。古いものが残っていると、新しいサーバーの名前が `claude-log-1` になる。索引が空の状態で起動すると、保存先のバケット (Simple Storage Service, S3) の原本から索引を作り直す。2026-12-01 に、34 件が 12 秒で戻ることを確かめた。
