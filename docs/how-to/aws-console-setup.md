# AWS コンソールでの基盤構築手順

claude-log を置く基盤を、Amazon Web Services (AWS) のコンソールから手で作る手順。
リージョンは大阪 (ap-northeast-3)。コンソールは英語表示を前提にする。

画面のラベルは、2026-12-01 に実物の画面か公式ドキュメントで照合した。照合できなかったものには「未確認」と書く。
ID・アカウント番号・自宅の IP はこの文書に書かない。`<...>` は自分の値に置き換える。

## 完成形

構成図は [../architecture.svg](../architecture.svg)。

```
VPC claude-log-vpc 10.20.0.0/16
 ├ claude-log-igw            インターネットゲートウェイ
 ├ claude-log-rtb-public     0.0.0.0/0 → igw、S3 → エンドポイント
 ├ claude-log-subnet         10.20.0.0/24 (ap-northeast-3a)
 │  └ EC2 (後で作る)          claude-log-sg: 受信ルール 0件
 └ claude-log-vpce-s3        S3 ゲートウェイエンドポイント
S3 バケット claude-log-<アカウント ID>-ap-northeast-3-an
 └ バケットポリシー: エンドポイント経由でない読み書き削除を拒否
IAM ロール claude-log-ec2-role
 └ AmazonSSMManagedInstanceCore + バケットの一覧・読み・書き
```

## 1. VPC

`VPC` → `Create VPC`

画面を開いた直後は `Resources to create` が `VPC only` になっている。`VPC and more` に切り替えると、AZ とサブネットの項目が出る。

| ラベル | 値 | 理由 |
|---|---|---|
| `Resources to create` | `VPC and more` | |
| `Name tag auto-generation` | `Auto-generate` にチェック、`claude-log` | 作られる全リソースの名前の頭に付く |
| `IPv4 CIDR block` | `10.20.0.0/16` | 自宅 LAN (192.168.1.0/24)・Docker (172.17〜22)・Tailscale (100.64.0.0/10)・既定 VPC (172.31.0.0/16)・infra-shared の定義 (10.0.0.0/16) と重ならない |
| `IPv6 CIDR block` / `Tenancy` | `No IPv6 CIDR block` / `Default` | |
| `Number of Availability Zones (AZs)` | 1 | EC2 は1台 |
| `Number of public subnets` / `Number of private subnets` | 1 / 0 | 外向きに出るためにパブリックが要る。プライベートに置くものはない |
| `NAT gateways ($)` | `None` | 月約 $45 かかる。パブリックサブネットなら不要 |
| `VPC endpoints` | `S3 Gateway` (既定) | 無料。S3 への通信を VPC 内に閉じる |

2026-12-01 の作業では、ウィザードで AZ とサブネットの項目が出ず、VPC と S3 エンドポイントだけが作られた。その場合は手順 2〜5 で残りを足す。

## 2. サブネット

`Subnets` → `Create subnet`

| ラベル | 値 |
|---|---|
| `VPC ID` | `claude-log-vpc`。選ぶと `Subnet settings` が出る |
| `Subnet name` | `claude-log-subnet` |
| `Availability Zone` | `ap-northeast-3a` |
| `IPv4 VPC CIDR block` | `10.20.0.0/16` |
| `IPv4 subnet CIDR block` | `10.20.0.0/24` (使える IP は 251 個) |

## 3. インターネットゲートウェイ

1. `Internet gateways` → `Create internet gateway` → `Name tag` に `claude-log-igw` → `Create internet gateway`
2. 一覧で選び、`Actions` → `Attach to VPC` → `claude-log-vpc`

## 4. ルートテーブル

1. `Route tables` → `Create route table` → `Name` に `claude-log-rtb-public`、`VPC` に `claude-log-vpc` → `Create route table`
2. `Routes` タブ → `Edit routes` → `Add route` → 宛先 `0.0.0.0/0`、ターゲット `Internet Gateway` の `claude-log-igw` → `Save changes`
3. `Subnet associations` タブ → `Edit subnet associations` → `claude-log-subnet` にチェックして保存

既定のルートテーブル (`Main` が `Yes`) には手を加えない。

## 5. S3 エンドポイントをルートテーブルにつなぐ

左メニュー `PrivateLink and Lattice` → `Endpoints` → `claude-log-vpce-s3` → `Actions` → `Manage route tables` → `claude-log-rtb-public` にチェックして保存。

つなぐと、ルートテーブルに `pl-...` (S3 のアドレス群) → エンドポイント の行が自動で入る。

## 6. セキュリティグループ

`Security groups` → `Create security group`

| ラベル | 値 |
|---|---|
| `Security group name` | `claude-log-sg` |
| `Description` | `claude log EC2` |
| `VPC` | `claude-log-vpc` |
| `Inbound rules` | 追加しない |
| `Outbound rules` | 既定 (すべて許可) のまま |

VPC と一緒に自動で作られる `default` は、受信ルールを消したうえで使わない (AWS Security Hub の EC2.2)。

## 7. S3 バケット

S3 → `Create bucket`。名前は `claude-log-<アカウント ID>`、バージョニングは有効。
コンソールが末尾に `-ap-northeast-3-an` を付けた (理由は未確認)。以下ではこの付いた名前を使う。

`Permissions` → `Bucket policy` → `Edit` に次を貼る。

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "DenyObjectAccessOutsideVpce",
      "Effect": "Deny",
      "Principal": "*",
      "Action": ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
      "Resource": "arn:aws:s3:::<バケット名>/*",
      "Condition": {
        "StringNotEquals": { "aws:SourceVpce": "<claude-log-vpce-s3 の ID>" }
      }
    }
  ]
}
```

管理者権限の IAM ユーザーでも、PC からの書き込みは `explicit deny in a resource-based policy` で拒否される。一覧表示は制限していない。

あとから CLI で、古い版を 30 日で消すライフサイクルルール `expire-old-versions-30d` を足した。会話は再開のたびに記録全体を上書きするので、古い版が溜まり続けるのを防ぐ。30 日あれば、誤って上書きした版を取り戻せる。

## 8. IAM ロール

ラベルは公式ドキュメントで照合した。画面では未確認。

1. IAM → `Roles` → `Create role`
2. `Trusted entity type`: `AWS service`、`Service or use case`: `EC2` → `Next`
3. `Permissions policies`: `AmazonSSMManagedInstanceCore` → `Next`
4. `Role name`: `claude-log-ec2-role` → `Create role`
5. 作ったロール → `Permissions` → `Add permissions` → `Create inline policy` → `JSON` に次を貼り、名前を `claude-log-s3` にする

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": ["s3:ListBucket"], "Resource": "arn:aws:s3:::<バケット名>" },
    { "Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject"], "Resource": "arn:aws:s3:::<バケット名>/*" }
  ]
}
```

バケットポリシーは拒否だけを書き、ロールのポリシーは許可だけを書く。AWS は「どこかで許可され、どこにも拒否がない」ときだけ通すので、両方が要る。

## 9. コンソールの IP 制限

root ユーザーには IAM ポリシーが適用されない。このアカウントは Organizations の管理アカウントなので SCP も適用されない。
そのため、コンソール用の IAM ユーザー `tommykey` を作り、そこに制限を掛けた。

1. IAM → ポリシーの作成 → JSON に次を貼り、名前を `deny-outside-home` にする

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "DenyOutsideHome",
      "Effect": "Deny",
      "Action": "*",
      "Resource": "*",
      "Condition": {
        "NotIpAddress": { "aws:SourceIp": ["<自宅 IPv4>/32", "<自宅 IPv6 の先頭 64 ビット>::/64"] },
        "Bool": { "aws:ViaAWSService": "false" }
      }
    }
  ]
}
```

2. IAM ユーザー `tommykey` を作り、コンソールアクセスを有効にし、`AdministratorAccess` と `deny-outside-home` を直接付け、MFA を設定する
3. root ユーザーのまま別のブラウザで `tommykey` としてログインし、一覧が見えることを確かめる
4. モバイル回線で `tommykey` としてログインし、一覧が拒否されることを確かめる

ログイン画面そのものは隠せない。自宅の IP が変わったら root ユーザーで `deny-outside-home` を書き換える。

## 10. EC2

[ec2-deploy.md](ec2-deploy.md) に分けた。
