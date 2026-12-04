#!/bin/bash
# 把上游 MyDouyin 在用的 mygo / openhongguo 版本同步进 Jvideo 自己的 fork，
# 再把 go.mod 的 replace 指到 fork 的新提交。
#
#   ./scripts/sync-dep.sh openhongguo          # 跟随上游 MyDouyin go.mod 里的版本
#   ./scripts/sync-dep.sh mygo <commit-sha>    # 指定任意提交（需在同一 fork 网络内）
#   ./scripts/sync-dep.sh openhongguo --dry-run
#
# 流程：能快进就快进 fork 的 jvideo 分支；两边分叉时用 GitHub 合并接口生成合并提交，
# 有冲突就停下并给出手工处理步骤。全程不 clone 仓库，只调用 GitHub API。
set -euo pipefail

usage() { sed -n '2,10p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-0}"; }

dep="${1:-}"; shift || true
target=""; dry_run=0
for arg in "$@"; do
  case "$arg" in
    --dry-run) dry_run=1 ;;
    -h|--help) usage ;;
    *) target="$arg" ;;
  esac
done

case "$dep" in
  openhongguo) module="github.com/beilunyang/openhongguo"; fork="deepfry666/openhongguo"; upstream_fork="margbug01/openhongguo" ;;
  mygo)        module="github.com/egoist/mygo";            fork="deepfry666/mygo";        upstream_fork="margbug01/mygo" ;;
  -h|--help|"") usage 1 ;;
  *) echo "未知依赖: $dep（只支持 openhongguo / mygo）" >&2; exit 1 ;;
esac
branch="jvideo"
repo_root=$(cd "$(dirname "$0")/.." && pwd)

command -v gh >/dev/null || { echo "需要 GitHub CLI (gh)" >&2; exit 1; }

if [[ -z "$target" ]]; then
  # 上游 MyDouyin go.mod: replace <module> => github.com/margbug01/<dep> v0.0.0-<time>-<sha12>
  line=$(gh api repos/margbug01/MyDouyin/contents/go.mod -H 'Accept: application/vnd.github.raw' \
    | grep -E "^replace ${module//./\\.} => " || true)
  [[ -n "$line" ]] || { echo "上游 MyDouyin 的 go.mod 已不再 replace $module，请手动指定提交" >&2; exit 1; }
  short=${line##*-}
  target=$(gh api "repos/$upstream_fork/commits/$short" --jq .sha)
  echo "上游 MyDouyin 使用: $line"
fi
target=$(gh api "repos/$fork/commits/$target" --jq .sha)  # 规范成完整 SHA，同时确认 fork 网络里能找到

current=$(gh api "repos/$fork/branches/$branch" --jq .commit.sha)
status=$(gh api "repos/$fork/compare/$current...$target" --jq .status)
echo "$fork@$branch 当前 ${current:0:12}，目标 ${target:0:12}，关系: $status"

new_head="$current"
case "$status" in
  identical|behind)
    echo "fork 已包含目标提交，无需更新分支" ;;
  ahead)
    if (( dry_run )); then echo "[dry-run] 将快进 $branch 到 ${target:0:12}"; else
      gh api -X PATCH "repos/$fork/git/refs/heads/$branch" -f sha="$target" -F force=false >/dev/null
      echo "已快进 $branch"
    fi
    new_head="$target" ;;
  diverged)
    if (( dry_run )); then echo "[dry-run] 将把 ${target:0:12} 合并进 $branch"; else
      if ! new_head=$(gh api "repos/$fork/merges" -f base="$branch" -f head="$target" \
          -f commit_message="merge: 同步 ${upstream_fork} ${target:0:12}" --jq .sha 2>/dev/null); then
        cat >&2 <<EOF
合并冲突，需要手工处理：
  git clone --filter=blob:none -b $branch https://github.com/$fork.git && cd ${fork#*/}
  git fetch https://github.com/$upstream_fork.git $target
  git merge FETCH_HEAD   # 解决冲突后 git push origin $branch
然后重新运行: $0 $dep \$(git rev-parse HEAD)
EOF
        exit 2
      fi
      echo "已合并，新提交 ${new_head:0:12}"
    fi ;;
  *) echo "无法判断提交关系: $status" >&2; exit 1 ;;
esac

if (( dry_run )); then exit 0; fi

cd "$repo_root"
go mod edit -replace "$module=github.com/$fork@$new_head"
# 直连 GitHub 计算伪版本，避免公共代理缓存了旧的解析结果。
GOPROXY=direct go mod tidy
go build ./...
echo
grep -E "^replace ${module//./\\.} " go.mod
echo "完成。请运行测试后提交 go.mod / go.sum。"
