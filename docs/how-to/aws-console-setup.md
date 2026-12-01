# ネットワークと保存先の作り方

claude-log の土台 (ネットワーク・保存先・権限) を、Amazon Web Services (AWS) のコンソールから手で作る手順。サーバー本体とデプロイの仕組みは [ec2-deploy.md](ec2-deploy.md) に分けた。

リージョンは大阪 (ap-northeast-3)、コンソールは英語表示。画面のラベルは 2026-12-01 に実物の画面か公式の文書で照合した。照合できなかったものには「未確認」と書く。

ID・アカウント番号・自宅のインターネットプロトコル (Internet Protocol, IP) アドレスは書かない。`<...>` は自分の値に置き換える。

## 完成形

構成図は [../architecture.svg](../architecture.svg)。この文書で作るのは `★` の付いたもの。

```
仮想プライベートクラウド (VPC) claude-log-vpc 10.20.0.0/16  ★1
 ├ claude-log-igw         インターネットゲートウェイ  ★3
 ├ claude-log-rtb-public  0.0.0.0/0 → igw、S3 → エンドポイント  ★4
 ├ claude-log-subnet      10.20.0.0/24 (ap-northeast-3a)  ★2
 │  └ EC2 claude-log      セキュリティグループ claude-log-sg (受信ルール 0 件)  ★6 / EC2 は ec2-deploy.md
 └ claude-log-vpce-s3     S3 ゲートウェイエンドポイント  ★1・★5
S3 バケット claude-log-<アカウント ID>-ap-northeast-3-an  ★7
 ├ バケットポリシー: エンドポイント経由でない読み書き削除を拒否
 └ ライフサイクルルール: 古い版を 30 日で削除
IAM ロール claude-log-ec2-role (EC2 に付ける)  ★8
IAM ユーザー tommykey (コンソール用、自宅の外から全拒否)  ★9
デプロイ用の IAM ロール・SSM ドキュメント  → ec2-deploy.md
```

略語は、VPC が Virtual Private Cloud、EC2 が Elastic Compute Cloud (サーバー)、S3 が Simple Storage Service (保存先)、IAM が Identity and Access Management (権限)、SSM が Systems Manager (遠隔操作)。

## 1. 仮想プライベートクラウド (Virtual Private Cloud, VPC)

`VPC` → `Create VPC`

画面を開いた直後は `Resources to create` が `VPC only` になっている。`VPC and more` に切り替えると、アベイラビリティーゾーン (Availability Zone, AZ) とサブネットの項目が出る。

| ラベル | 値 | 理由 |
|---|---|---|
| `Resources to create` | `VPC and more` | |
| `Name tag auto-generation` | `Auto-generate` にチェック、`claude-log` | 作られる全リソースの名前の頭に付く |
| `IPv4 CIDR block` | `10.20.0.0/16` | 自宅のネットワーク (192.168.1.0/24)・Docker (172.17〜22)・Tailscale (100.64.0.0/10)・既定の VPC (172.31.0.0/16)・infra-shared の定義 (10.0.0.0/16) と重ならない |
| `IPv6 CIDR block` / `Tenancy` | `No IPv6 CIDR block` / `Default` | |
| `Number of Availability Zones (AZs)` | 1 | サーバーは1台 |
| `Number of public subnets` / `Number of private subnets` | 1 / 0 | 外向きに出るためにパブリックが要る。プライベートに置くものはない |
| `NAT gateways ($)` | `None` | 月約 $45 かかる。パブリックサブネットなら不要 |
| `VPC endpoints` | `S3 Gateway` (既定) | 無料。保存先 (Simple Storage Service, S3) への通信を VPC の中に閉じる |

2026-12-01 の作業では、ウィザードで AZ とサブネットの項目が出ず、VPC と S3 のエンドポイントだけが作られた。その場合は手順 2〜5 で残りを足す。

## 2. サブネット

`Subnets` → `Create subnet`

| ラベル | 値 |
|---|---|
| `VPC ID` | `claude-log-vpc`。選ぶと `Subnet settings` が出る |
| `Subnet name` | `claude-log-subnet` |
| `Availability Zone` | `ap-northeast-3a` |
| `IPv4 VPC CIDR block` | `10.20.0.0/16` |
| `IPv4 subnet CIDR block` | `10.20.0.0/24` (使えるアドレスは 251 個) |

## 3. インターネットゲートウェイ

1. `Internet gateways` → `Create internet gateway` → `Name tag` に `claude-log-igw` → `Create internet gateway`
2. 一覧で選び、`Actions` → `Attach to VPC` → `claude-log-vpc`

## 4. ルートテーブル

1. `Route tables` → `Create route table` → `Name` に `claude-log-rtb-public`、`VPC` に `claude-log-vpc` → `Create route table`
2. `Routes` タブ → `Edit routes` → `Add route` → 宛先 `0.0.0.0/0`、ターゲット `Internet Gateway` の `claude-log-igw` → `Save changes`
3. `Subnet associations` タブ → `Edit subnet associations` → `claude-log-subnet` にチェックして保存

既定のルートテーブル (`Main` が `Yes`) には手を加えない。

## 5. 保存先のエンドポイントをルートテーブルにつなぐ

左メニュー `PrivateLink and Lattice` → `Endpoints` → `claude-log-vpce-s3` → `Actions` → `Manage route tables` → `claude-log-rtb-public` にチェックして保存。

つなぐと、ルートテーブルに `pl-...` (Simple Storage Service (S3) のアドレス群) → エンドポイント の行が自動で入る。

## 6. セキュリティグループ

`Security groups` → `Create security group`

| ラベル | 値 |
|---|---|
| `Security group name` | `claude-log-sg` |
| `Description` | `claude log EC2` |
| `VPC` | `claude-log-vpc` |
| `Inbound rules` | 追加しない |
| `Outbound rules` | 既定 (すべて許可) のまま |

受信ルールが 0 件なので、インターネットからサーバーには何も届かない。自分の端末からは Tailscale (外向きの通信で張る暗号化トンネル) で届く。

仮想プライベートクラウド (Virtual Private Cloud, VPC) と一緒に自動で作られる `default` は、受信ルールを消したうえで使わない (AWS Security Hub の EC2.2)。

## 7. 保存先のバケット

`S3` → `Create bucket`。名前は `claude-log-<アカウント ID>`、バージョニングは有効。コンソールが末尾に `-ap-northeast-3-an` を付けた (理由は未確認)。以下ではこの付いた名前を使う。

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

管理者権限のユーザーでも、PC からの読み書きは `explicit deny in a resource-based policy` で拒否される。一覧表示は制限していない。

`Management` → `Create lifecycle rule` で、古い版を消すルールを足す (2026-12-01 は CLI の `put-bucket-lifecycle-configuration` で作ったので、画面の表記は未確認)。

| 項目 | 値 | 理由 |
|---|---|---|
| ルール名 | `expire-old-versions-30d` | |
| 対象 | バケット全体 | |
| 操作 | 現行でない版を 30 日後に削除 | 会話は再開のたびに記録全体を上書きするので、古い版が溜まり続ける。30 日あれば、誤って上書きした版を取り戻せる |

## 8. サーバーに付けるロール

権限管理 (Identity and Access Management, IAM) の画面のラベルは公式の文書で照合した。画面では未確認。

1. `IAM` → `Roles` → `Create role`
2. `Trusted entity type`: `AWS service`、`Service or use case`: `EC2` → `Next`
3. `Permissions policies`: `AmazonSSMManagedInstanceCore` → `Next`。遠隔操作 (Systems Manager, SSM) でログインとデプロイができるようになる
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

バケットポリシーには拒否だけを書き、ロールのポリシーには許可だけを書く。Amazon Web Services (AWS) は「どこかで許可され、どこにも拒否がない」ときだけ通すので、両方が要る。一覧 (`s3:ListBucket`) は、索引を原本から作り直すときに使う。

## 9. コンソールを自宅からだけ使えるようにする

root ユーザーには権限管理 (Identity and Access Management, IAM) のポリシーが適用されない。このアカウントは Organizations の管理アカウントなので、サービスコントロールポリシー (Service Control Policy, SCP) も適用されない。そのため、コンソール用の IAM ユーザー `tommykey` を作り、そこに制限を掛けた。

1. `IAM` → `Policies` → `Create policy` → `JSON` に次を貼り、名前を `deny-outside-home` にする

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

2. IAM ユーザー `tommykey` を作り、コンソールアクセスを有効にし、`AdministratorAccess` と `deny-outside-home` を直接付け、多要素認証 (Multi-Factor Authentication, MFA) を設定する (2026-12-01 はパスキーで設定)
3. root ユーザーのまま別のブラウザで `tommykey` としてログインし、一覧が見えることを確かめる
4. モバイル回線で `tommykey` としてログインし、一覧が拒否されることを確かめる

ログイン画面そのものは隠せない。自宅のインターネットプロトコル (Internet Protocol, IP) アドレスが変わったら、root ユーザーで `deny-outside-home` を書き換える。
