#!/bin/bash
# EC2 で最初に1回だけ実行する。Session Manager から:
#   curl -fsSL https://raw.githubusercontent.com/tommykey-apps/claude-log/main/deploy/setup.sh | sudo bash
set -euo pipefail

# Tailscale の公式の導入スクリプト (Amazon Linux 2023 に対応)
curl -fsSL https://tailscale.com/install.sh | sh
systemctl enable --now tailscaled

# 表示される URL をブラウザで開き、自分の Tailscale アカウントで承認する
tailscale up --hostname claude-log

echo "tailnet のアドレス: $(tailscale ip -4)"
echo "次は GitHub でタグを push してデプロイする (docs/how-to/ec2-deploy.md)"
