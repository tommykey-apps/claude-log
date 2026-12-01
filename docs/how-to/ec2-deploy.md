# Elastic Compute Cloud (EC2) に載せる

[aws-console-setup.md](aws-console-setup.md) の 1〜9 が済んでいる前提。コンソールは大阪リージョン (ap-northeast-3)、英語表示。

## 完成形

```
自分の端末 (tailnet) ──http://claude-log/──▶ EC2 claude-log (tailscale0 の 80 番だけで待ち受け)

git tag v0.1.0 && git push --tags
  └▶ GitHub Actions (deploy.yml)
       1. テストしてビルドし、GitHub のリリースに置く
       2. OpenID Connect (OIDC) で IAM ロール claude-log-deploy-role に入る
       3. Systems Manager (SSM) のドキュメント claude-log-deploy を EC2 で実行する
            └▶ EC2 がリリースを取得し、入れ替えて再起動する
```

GitHub Actions は EC2 に直接つなげない (セキュリティグループの受信ルールが 0 件のため)。EC2 の中の SSM Agent が外向きの通信で命令を取りに行くので、受信ルールを開けずにデプロイできる。

料金は月 $12.4 ほど。内訳は t4g.micro が $0.0109/時、パブリック IPv4 アドレスが $0.005/時、8 GiB の gp3 が $0.096/GB・月 (いずれも大阪の Price List API の値、2026-12 時点)。

## 1. EC2 を起動する

EC2 → Instances → Launch instances。

| 欄 | 値 | 理由 |
|---|---|---|
| Name and tags → Name | `claude-log` | デプロイ用ロールは、この Name タグが付いたインスタンスにだけ命令を送れる |
| Application and OS Images → Quick Start | Amazon Linux | SSM Agent が最初から入っている |
| Amazon Machine Image (AMI) | Amazon Linux 2023 (既定のまま) | 同上 |
| Architecture | 64-bit (Arm) | t4g (Graviton) は Arm 専用。同じ性能の x86 より安い |
| Instance type | t4g.micro | Arm を選ぶと t4g.small が入るので変える。メモリ 1 GiB で足りる |
| Key pair (login) → Key pair name | Proceed without a key pair (Not recommended) | ログインは Session Manager で行う。SSH は使わないので鍵は要らない |
| Network settings → Edit → VPC | claude-log-vpc | |
| Subnet | claude-log-subnet | |
| Auto-assign public IP | Enable | NAT ゲートウェイがないので、外 (SSM・GitHub・Tailscale) へ出るにはパブリック IP が要る。受信は セキュリティグループで全部閉じている |
| Firewall (security groups) | Select existing security group → claude-log-sg | 受信ルール 0 件のもの。新しく作らない |
| Configure storage | 8 GiB gp3 (既定のまま) | 今の記録は原本と索引を合わせて 1 GB ほど |
| Advanced details → IAM instance profile | claude-log-ec2-role | SSM で操作できるようにする |
| Advanced details → Credit specification | Standard | 既定の Unlimited は CPU を使い続けると追加料金がかかる。Standard なら速度が落ちるだけ |
| Advanced details → Metadata version | V2 only (token required) (既定のまま) | |

右の Summary で Launch instance。

## 2. EC2 に Tailscale を入れる

EC2 → Instances → claude-log を選ぶ → Connect → In web browser → Choose how to connect で SSM Session Manager を選ぶ → Connect。最初に選ばれている EC2 Instance Connect は SSH (22 番) を使うので、受信ルール 0 件のこの構成ではつながらない。起動から数分は SSM Agent が登録されておらず、つながらないことがある。開いた端末で:

```sh
curl -fsSL https://raw.githubusercontent.com/tommykey-apps/claude-log/main/deploy/setup.sh | sudo bash
```

途中で `https://login.tailscale.com/a/...` が表示される。PC か iPhone で開いて承認すると、tailnet に `claude-log` という名前で入る。

Tailscale の管理画面 (Machines) で claude-log の「…」→ Disable key expiry。既定では 180 日で鍵が切れ、承認し直すまで tailnet から外れる。

## 3. GitHub Actions を AWS に信頼させる

IAM → Identity providers → Add provider (IAM の画面の表記は未確認、AWS の文書に基づく)。

| 欄 | 値 | 理由 |
|---|---|---|
| Provider type | OpenID Connect | GitHub Actions は実行のたびに OIDC のトークンを発行する。これを使えば、長く有効なアクセスキーを GitHub に置かなくて済む |
| Provider URL | `https://token.actions.githubusercontent.com` | GitHub の発行元 |
| Audience | `sts.amazonaws.com` | `configure-aws-credentials` が要求する値 |

## 4. デプロイ用の IAM ロールを作る

IAM → Roles → Create role → Trusted entity type で Custom trust policy を選び、`~/claude-log-deploy-trust.json` の中身を貼る。

信頼するのは、このリポジトリの `v` で始まるタグで動いた GitHub Actions だけ。main への push やプルリクエストでは入れない。

条件の `sub` は `repo:tommykey-apps@<組織の ID>/claude-log@<リポジトリの ID>:ref:refs/tags/v*` の形にする。このリポジトリは ID 入りの変わらない形式 (immutable subject) のトークンを発行するため、`repo:tommykey-apps/claude-log:...` では一致しない。形式は `gh api repos/tommykey-apps/claude-log/actions/oidc/customization/sub` の `sub_claim_prefix` で確かめられる。

権限は付けずに作り、名前は `claude-log-deploy-role`。作った後に Add permissions → Create inline policy → JSON で `~/claude-log-deploy-policy.json` を貼り、名前を `claude-log-deploy` にする。

| 許可 | 範囲 | 理由 |
|---|---|---|
| ssm:SendCommand | ドキュメント claude-log-deploy だけ | 任意のコマンドは実行させない |
| ssm:SendCommand | Name タグが claude-log の EC2 だけ | ほかのインスタンスには送れない |
| ssm:ListCommands / ListCommandInvocations | すべて | 実行結果を読む。この2つは対象を絞れない |

## 5. SSM ドキュメントを作る

Systems Manager → Documents → Create document → Command or Session。

| 欄 | 値 |
|---|---|
| Name | `claude-log-deploy` |
| Target type | `/AWS::EC2::Instance` |
| Document type | Command |
| Content | JSON を選び、[deploy/ssm-document.json](../../deploy/ssm-document.json) の中身で置き換える |

Create document。

## 6. 初回のデプロイ

ここから先は Claude が行う。

0. EC2 に `/etc/claude-log.env` を置き、`CLAUDE_LOG_S3_BUCKET=<バケット名>` と書く。原本を S3 にも置くようになる (バケット名はアカウント番号を含むため、リポジトリに置かない)

1. 作ったロールの ARN を GitHub のリポジトリのシークレット `AWS_DEPLOY_ROLE_ARN` に入れる (アカウント番号を公開しないためシークレットにする)
2. `v0.1.0` のタグを push する
3. PC で `claude-log import -server http://claude-log` を実行し、過去の記録を入れる
