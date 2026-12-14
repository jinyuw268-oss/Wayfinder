#!/usr/bin/env bash
# 内核构建:取上游源码 → 核对 h1 校验值 → 打本仓库的补丁、放入新增文件 → 跑回归测试 →
# 构建 linux/amd64 纯 Go 静态二进制。固定输入见 kernel/versions.conf,目录约定见 kernel/README.md。
#
# 用法(Linux / WSL2;要能访问 Go 模块代理;部分回归测试要 root,建议 root 运行):
#   kernel/build.sh [--upstream-only] [--skip-tests] [--skip-build] [--race]
#     --upstream-only  不打补丁、不放新增文件,得到上游原样的构建(对照用)
#     --skip-tests     不跑回归测试
#     --skip-build     只准备源码并跑测试,不构建二进制
#     --race           回归测试加 -race(需要 C 编译器)
#   Windows 上:wsl -u root -e bash /mnt/<盘>/<仓库路径>/kernel/build.sh
#
# 环境变量:
#   GO                     引导用的 go(缺省 PATH 里的 go 或 /home/*/go-toolchain/go/bin/go);实际工具链由 versions.conf 钉死
#   WAYFINDER_KERNEL_WORK  工作目录(缺省 <仓库>/.build-cache/kernel,已被 .gitignore 忽略)
#   WAYFINDER_KERNEL_OUT   产物目录(缺省 <仓库>/out/kernel/linux-amd64)
#   KERNEL_TEST_FLAGS      追加给 go test 的参数(如 "-run TestX -v")
#
# 目录约定:
#   kernel/patches/<模块目录>/*.patch     对上游已有文件的修改,按文件名顺序打(-p1,不允许偏差)
#   kernel/overlay/<模块目录>/<相对路径>  新增文件,原样放进上游源码树,不得与上游已有文件同名
#   模块目录:sing-box(主模块)与 versions.conf 里 PATCH_MODULES 列出的依赖;依赖模块经 replace 指向打过补丁的副本
#   打完一个模块的补丁后,给改过的上游文件开头加一行修改声明,并在模块根目录写 WAYFINDER-MODIFICATIONS.md
#   (说明见 kernel/README.md「许可与标注」)
#
# 回归测试:overlay 里含 *_test.go 的包都在主模块里以内核同一组标签运行(跳过一条会改动默认网络命名空间的上游用例,
#   见下文 upstream_skip)。测试拿到的环境变量:
#   WAYFINDER_KERNEL_TEST_PORTS=2265-2269、WAYFINDER_KERNEL_TEST_NETNS_PREFIX(缺省 wf-kr-,调用方设了就用调用方的);
#   以 root 在 Linux 上运行时 WAYFINDER_KERNEL_TEST_ROOT=1(此时要 root 的用例不得跳过)。
#   测试前后比对默认网络命名空间的地址、路由、策略路由与 nft 表,并检查没有留下该前缀的命名空间。
set -euo pipefail
export LC_ALL=C.UTF-8

log() { printf '[kernel] %s\n' "$*"; }
die() {
  printf '[kernel] 错误:%s\n' "$*" >&2
  exit 1
}
usage() { sed -n '/^# 用法/,/^set -euo/{/^set -euo/d;s/^# \{0,1\}//;p}' "$0"; }

KERNEL="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
REPO="$(cd -- "$KERNEL/.." && pwd -P)"
# shellcheck source=versions.conf
. "$KERNEL/versions.conf"

upstream_only=0 skip_tests=0 skip_build=0 race=0
for arg in "$@"; do
  case $arg in
  --upstream-only) upstream_only=1 ;;
  --skip-tests) skip_tests=1 ;;
  --skip-build) skip_build=1 ;;
  --race) race=1 ;;
  -h | --help)
    usage
    exit 0
    ;;
  *) die "未知参数:$arg(--help 查看用法)" ;;
  esac
done

GO="${GO:-}"
if [[ -z $GO ]]; then
  GO="$(command -v go || true)"
  [[ -n $GO ]] || GO="$(ls -d /home/*/go-toolchain/go/bin/go 2>/dev/null | head -n1 || true)"
fi
[[ -n $GO && -x $GO ]] || die "找不到 go:设置 GO 指向 go 可执行文件"
export GOTOOLCHAIN="$KERNEL_GO_TOOLCHAIN" GOFLAGS=-buildvcs=false GOWORK=off

WORK="${WAYFINDER_KERNEL_WORK:-$REPO/.build-cache/kernel}"
OUT="${WAYFINDER_KERNEL_OUT:-$REPO/out/kernel/linux-amd64}"
[[ -n $WORK && $WORK != / ]] || die "工作目录不合法:$WORK"
SRC="$WORK/src"
MAIN="${UPSTREAM_MODULE##*/}"

# ---- 取源码与核对 ------------------------------------------------------------

# sum_of <go.sum> <模块路径> <版本>:go.sum 里该版本源码的 h1 校验值。
sum_of() { awk -v m="$2" -v v="$3" '$1 == m && $2 == v { print $3; exit }' "$1"; }

# require_of <go.mod> <模块路径>:go.mod 里该模块的版本。
require_of() { awk -v m="$2" '$1 == m && $2 ~ /^v/ { print $2; exit }' "$1"; }

# h1_of_tree <目录> <模块路径@版本>:与 go.sum 相同的算法——按路径排序的「文件 SHA-256  路径」清单再取 SHA-256,base64。
h1_of_tree() {
  local hex
  hex="$(cd -- "$1" && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum |
    sed -E "s#^([0-9a-f]{64}) [ *]\./#\1  $2/#" | sha256sum | cut -c1-64)"
  # shellcheck disable=SC2059 # 格式串就是 \xHH 序列
  printf 'h1:%s\n' "$(printf "$(printf '%s' "$hex" | sed 's/../\\x&/g')" | base64)"
}

# module_dir <模块路径> <版本>:经 go mod download 取得(缺则下载并按校验和数据库核对),返回模块缓存里的目录。
module_dir() {
  local json dir
  json="$(cd -- "$WORK/fetch" && "$GO" mod download -json "$1@$2")" || die "取模块失败:$1@$2"
  dir="$(printf '%s\n' "$json" | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",\{0,1\}$/\1/p' | head -n1 | sed 's/\\\\/\\/g')"
  [[ -n $dir && -d $dir ]] || die "go mod download 没有给出 $1@$2 的源码目录"
  printf '%s\n' "$dir"
}

declare -a mod_names=() mod_paths=() mod_versions=() mod_sums=()

# copy_module <目录名> <模块路径> <版本> <期望 h1>:复制到 $SRC/<目录名>,核对后登记。
copy_module() {
  local from got
  from="$(module_dir "$2" "$3")"
  mkdir -p -- "$SRC/$1"
  cp -R -- "$from/." "$SRC/$1/"
  chmod -R u+w -- "$SRC/$1"
  got="$(h1_of_tree "$SRC/$1" "$2@$3")"
  [[ $got == "$4" ]] || die "$2@$3 的源码校验值不符:期望 $4,实得 $got"
  mod_names+=("$1") mod_paths+=("$2") mod_versions+=("$3") mod_sums+=("$4")
  log "取得 $2@$3($got),放在 ${SRC#"$REPO/"}/$1"
}

# ---- 补丁与新增文件 ----------------------------------------------------------

apply_patches() {
  local p
  [[ -d $KERNEL/patches/$1 ]] || return 0
  while IFS= read -r -d '' p; do
    log "打补丁 patches/$1/${p##*/}"
    patch --batch --forward --strip=1 --fuzz=0 --no-backup-if-mismatch --reject-file=- \
      --directory="$SRC/$1" --input="$p" || die "补丁打不上:patches/$1/${p##*/}"
  done < <(find "$KERNEL/patches/$1" -maxdepth 1 -type f -name '*.patch' -print0 | LC_ALL=C sort -z)
}

apply_overlay() {
  local f rel n=0
  [[ -d $KERNEL/overlay/$1 ]] || return 0
  while IFS= read -r -d '' f; do
    rel="${f#"$KERNEL/overlay/$1/"}"
    [[ ! -e $SRC/$1/$rel ]] || die "新增文件与上游文件同名:overlay/$1/$rel(修改上游文件请写补丁)"
    mkdir -p -- "$(dirname -- "$SRC/$1/$rel")"
    cp -- "$f" "$SRC/$1/$rel"
    n=$((n + 1))
  done < <(find "$KERNEL/overlay/$1" -type f -print0 | LC_ALL=C sort -z)
  log "放入新增文件 overlay/$1:$n 个"
}

# ---- 修改声明(GPL-3.0 第 5 条 a 款、Apache-2.0 第 4 条 b 款) --------------------------------

MODIFICATIONS=WAYFINDER-MODIFICATIONS.md

# patch_description <补丁>:补丁开头的说明(第一个 --- 行之前,去掉末尾空行)。
patch_description() { awk '/^--- /{exit} {print}' "$1" | sed -e :a -e '/^\n*$/{$d;N;ba' -e '}'; }

# patch_files <补丁>:补丁改动的文件(模块内相对路径)。
patch_files() { sed -n 's#^+++ b/\([^[:space:]]*\).*#\1#p' "$1"; }

# mark_modified <目录名> <模块路径> <版本>:在这个模块里被补丁改过的每个上游文件开头加一行修改声明(改了哪些补丁、
# 年月),并在模块根目录写 WAYFINDER-MODIFICATIONS.md:每个补丁的说明与改动的文件、新增的文件。在打完该模块的
# 全部补丁之后、放入新增文件之前调用(补丁的上下文按上游原文,不能先插声明)。
mark_modified() {
  local p rel name notice
  local -A by_file=()
  local -a files=()
  [[ -d $KERNEL/patches/$1 ]] || return 0
  while IFS= read -r -d '' p; do
    name="${p##*/}"
    name="${name%.patch}"
    while IFS= read -r rel; do
      [[ -n ${by_file[$rel]:-} ]] || files+=("$rel")
      by_file[$rel]="${by_file[$rel]:+${by_file[$rel]}、}$name"
    done < <(patch_files "$p")
  done < <(find "$KERNEL/patches/$1" -maxdepth 1 -type f -name '*.patch' -print0 | LC_ALL=C sort -z)
  for rel in "${files[@]}"; do
    [[ $rel == *.go ]] || die "被补丁改过的文件不是 Go 源码,不知道怎么写修改声明:$1/$rel"
    notice="// 本文件经 Wayfinder 修改(${KERNEL_MODIFIED}):${by_file[$rel]};各补丁的说明见本模块根目录的 $MODIFICATIONS。"
    { printf '%s\n\n' "$notice" && cat -- "$SRC/$1/$rel"; } >"$SRC/$1/$rel.wayfinder" || die "写修改声明失败:$1/$rel"
    mv -f -- "$SRC/$1/$rel.wayfinder" "$SRC/$1/$rel"
  done
  {
    printf '# Wayfinder 对 %s %s 的修改\n\n' "$2" "$3"
    printf '本目录是上游 %s %s 的源码,叠加了 Wayfinder 的补丁与新增文件,用于构建内核 %s;修改日期 %s。\n' \
      "$2" "$3" "$version" "$KERNEL_MODIFIED"
    printf '被补丁改过的文件开头都有一行修改声明;补丁与新增文件的原件在 Wayfinder 仓库的 kernel/patches/%s/ 与\n' "$1"
    printf 'kernel/overlay/%s/。\n\n## 补丁(按打补丁的顺序)\n' "$1"
    while IFS= read -r -d '' p; do
      printf '\n### %s\n\n' "${p##*/}"
      patch_description "$p"
      printf '\n改动的文件:%s\n' "$(patch_files "$p" | awk 'NR > 1 { printf "、" } { printf "`%s`", $0 }')"
    done < <(find "$KERNEL/patches/$1" -maxdepth 1 -type f -name '*.patch' -print0 | LC_ALL=C sort -z)
    if [[ -d $KERNEL/overlay/$1 ]]; then
      printf '\n## 新增的文件\n\n'
      (cd -- "$KERNEL/overlay/$1" && find . -type f | LC_ALL=C sort | sed 's#^\./#- `#; s#$#`#')
    fi
  } >"$SRC/$1/$MODIFICATIONS"
  log "修改声明:patches/$1 改过的 ${#files[@]} 个文件,清单写进 ${SRC#"$REPO/"}/$1/$MODIFICATIONS"
}

# test_packages <目录名> <模块路径>:overlay 里含 *_test.go 的包(导入路径)。
test_packages() {
  local d
  [[ -d $KERNEL/overlay/$1 ]] || return 0
  while IFS= read -r d; do
    printf '%s%s\n' "$2" "${d#.}"
  done < <(cd -- "$KERNEL/overlay/$1" && find . -type f -name '*_test.go' -printf '%h\n' | LC_ALL=C sort -u)
}

net_snapshot() {
  {
    ip -br addr
    ip route
    ip -6 route
    ip rule
    ip -6 rule
    if command -v nft >/dev/null; then nft list tables; fi
  } 2>/dev/null || true
}

# ---- 流程 --------------------------------------------------------------------

start=$SECONDS
log "上游 $UPSTREAM_MODULE@$UPSTREAM_VERSION,工具链 $KERNEL_GO_TOOLCHAIN,引导 go:$GO"
rm -rf -- "$SRC"
mkdir -p -- "$SRC" "$WORK/fetch"
# 取模块用一个空模块做当前目录,免得 go 命令向上找到面板的 go.mod。
printf 'module wayfinder-kernel-fetch\n\ngo 1.25\n' >"$WORK/fetch/go.mod"

want="$(sum_of "$REPO/go.sum" "$UPSTREAM_MODULE" "$UPSTREAM_VERSION")"
[[ -n $want ]] || die "面板 go.sum 里没有 $UPSTREAM_MODULE $UPSTREAM_VERSION 的校验值"
copy_module "$MAIN" "$UPSTREAM_MODULE" "$UPSTREAM_VERSION" "$want"

if ((upstream_only == 0)); then
  for entry in $PATCH_MODULES; do
    name="${entry%%=*}" path="${entry#*=}"
    ver="$(require_of "$SRC/$MAIN/go.mod" "$path")"
    [[ -n $ver ]] || die "上游 go.mod 没有依赖 $path"
    want="$(sum_of "$SRC/$MAIN/go.sum" "$path" "$ver")"
    [[ -n $want ]] || die "上游 go.sum 里没有 $path $ver 的校验值"
    copy_module "$name" "$path" "$ver" "$want"
  done
  version="${UPSTREAM_VERSION#v}-wayfinder.$KERNEL_REVISION"
  for i in "${!mod_names[@]}"; do
    apply_patches "${mod_names[$i]}"
    mark_modified "${mod_names[$i]}" "${mod_paths[$i]}" "${mod_versions[$i]}"
    apply_overlay "${mod_names[$i]}"
    if [[ ${mod_names[$i]} != "$MAIN" ]]; then
      (cd -- "$SRC/$MAIN" && "$GO" mod edit -replace="${mod_paths[$i]}=../${mod_names[$i]}")
    fi
  done
else
  log "--upstream-only:不打补丁、不放新增文件"
  version="${UPSTREAM_VERSION#v}-wayfinder.upstream"
fi
log "源码就绪(${SECONDS}s),版本串 $version"

ldflags_upstream="$(tr -d '\r\n' <"$SRC/$MAIN/release/LDFLAGS")"

if ((skip_tests == 0)); then
  declare -a pkgs=()
  for i in "${!mod_names[@]}"; do
    while IFS= read -r p; do pkgs+=("$p"); done < <(test_packages "${mod_names[$i]}" "${mod_paths[$i]}")
  done
  if ((upstream_only == 1 || ${#pkgs[@]} == 0)); then
    log "没有回归测试可跑"
  else
    export WAYFINDER_KERNEL_TEST_PORTS=2265-2269
    export WAYFINDER_KERNEL_TEST_NETNS_PREFIX="${WAYFINDER_KERNEL_TEST_NETNS_PREFIX:-wf-kr-}"
    if [[ $(uname -s) == Linux && $(id -u) == 0 ]]; then export WAYFINDER_KERNEL_TEST_ROOT=1; fi
    # 上游 sing-tun 的 TestNetworkUpdateMonitorReceiveOverrun 以 root 运行时在默认网络命名空间里建一块网卡并写入
    # 4096 条路由(测的是上游的网络变化监视,本仓库没有改动),会干扰同时在跑的其它测试与服务,不跑它。
    upstream_skip='^TestNetworkUpdateMonitorReceiveOverrun$'
    declare -a test_flags=(-count=1 -skip "$upstream_skip")
    cgo=0
    if ((race == 1)); then test_flags+=(-race) cgo=1; fi
    # shellcheck disable=SC2206 # 有意按空白拆开
    [[ -z ${KERNEL_TEST_FLAGS:-} ]] || test_flags+=($KERNEL_TEST_FLAGS)
    log "回归测试(root=${WAYFINDER_KERNEL_TEST_ROOT:-0},跳过上游用例 $upstream_skip):${pkgs[*]}"
    before="$(net_snapshot)"
    set +e
    (cd -- "$SRC/$MAIN" && CGO_ENABLED=$cgo "$GO" test "${test_flags[@]}" -tags "$KERNEL_TAGS" \
      -ldflags "$ldflags_upstream" "${pkgs[@]}")
    rc=$?
    set -e
    after="$(net_snapshot)"
    if [[ $before != "$after" ]]; then
      diff <(printf '%s\n' "$before") <(printf '%s\n' "$after") >&2 || true
      die "默认网络命名空间在测试前后不一致"
    fi
    if command -v ip >/dev/null; then
      leftover="$(ip netns list 2>/dev/null | awk '{print $1}' | grep -E "^$WAYFINDER_KERNEL_TEST_NETNS_PREFIX" || true)"
      [[ -z $leftover ]] || die "测试留下了网络命名空间:$leftover"
    fi
    ((rc == 0)) || die "回归测试失败(go test 退出码 $rc)"
    log "回归测试通过(${SECONDS}s),默认网络命名空间未变"
  fi
fi

if ((skip_build == 1)); then
  log "--skip-build:不构建二进制(共 $((SECONDS - start))s)"
  exit 0
fi

mkdir -p -- "$OUT"
bin="$OUT/kernel"
ldflags="-X 'github.com/sagernet/sing-box/constant.Version=$version' $ldflags_upstream -s -w -buildid="
log "构建 linux/amd64:标签 $KERNEL_TAGS"
(cd -- "$SRC/$MAIN" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 "$GO" build -trimpath -tags "$KERNEL_TAGS" \
  -ldflags "$ldflags" -o "$bin" ./cmd/sing-box)

"$GO" version -m "$bin" | grep -q 'CGO_ENABLED=0' || die "产物不是 CGO_ENABLED=0 构建"
if command -v readelf >/dev/null; then
  if readelf -l "$bin" | grep -q INTERP; then die "产物带动态链接器,不是静态构建"; fi
fi

{
  printf 'version=%s\n' "$version"
  if ((upstream_only == 0)); then printf 'modified=%s\n' "$KERNEL_MODIFIED"; fi
  printf 'go=%s\n' "$("$GO" env GOVERSION)"
  printf 'target=linux/amd64 cgo=0 static=true\n'
  printf 'tags=%s\n' "$KERNEL_TAGS"
  printf 'ldflags=%s\n' "$ldflags"
  for i in "${!mod_names[@]}"; do
    printf 'module=%s %s %s %s\n' "${mod_names[$i]}" "${mod_paths[$i]}" "${mod_versions[$i]}" "${mod_sums[$i]}"
  done
  if ((upstream_only == 0)); then
    for d in patches overlay; do
      [[ -d $KERNEL/$d ]] || continue
      (cd -- "$REPO" && find "kernel/$d" -type f -print0 | LC_ALL=C sort -z | xargs -0 -r sha256sum) |
        sed -E "s#^([0-9a-f]{64}) [ *]#$d=\1 #"
    done
  fi
  printf 'binary-sha256=%s\n' "$(sha256sum "$bin" | cut -c1-64)"
} >"$OUT/BUILD-INFO.txt"

if [[ $(uname -s) == Linux && $(uname -m) == x86_64 ]]; then
  "$bin" version | sed 's/^/[kernel] | /'
fi
log "完成:${bin#"$REPO/"}($(du -h "$bin" | cut -f1),共 $((SECONDS - start))s),构建信息见 BUILD-INFO.txt"
