#!/usr/bin/env bash
# 手动兜底：正常情况下 pages.yml 会自动发布官网，见 docs/MAINTAINING.md。
# 发布官网到 jvideo.imfourj.cn：上传到新的 releases/site-<时间戳>，切换 current，保留最近 5 版。
# 只换静态文件，不动 nginx。请从已合并的 main 执行。
# 退回上一版：ssh ali-vps 'ln -sfn releases/<旧版目录> /var/www/jvideo-site/current'
set -euo pipefail
host="${JVIDEO_SITE_HOST:-ali-vps}"
root="$(cd "$(dirname "$0")/.." && pwd)"
out="$(mktemp -d "${TMPDIR:-/tmp}/jvideo-site.XXXXXX")"
trap 'rm -rf "$out"' EXIT

python3 "$root/website/build.py" "$out"
test -s "$out/index.html"
release="site-$(date +%Y%m%d-%H%M%S)"
COPYFILE_DISABLE=1 tar -czf - -C "$out" . | ssh "$host" "set -eu
  base=/var/www/jvideo-site; dir=\$base/releases/$release
  mkdir -p \"\$dir\"
  tar -xzf - -C \"\$dir\" --no-same-owner
  chmod -R u=rwX,go=rX \"\$dir\"
  test -s \"\$dir/index.html\"
  ln -sfn releases/$release \$base/current.new && mv -T \$base/current.new \$base/current
  cd \$base/releases && ls -1 | grep '^site-' | sort | head -n -5 | xargs -r rm -rf --"
echo "已发布 $release"
curl -fsS -o /dev/null -w 'https://jvideo.imfourj.cn/ %{http_code}\n' https://jvideo.imfourj.cn/ || echo "站点暂不可访问（首次部署需先配置证书和 nginx）"
