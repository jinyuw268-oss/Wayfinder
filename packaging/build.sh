#!/usr/bin/env bash
# Wayfinder 打包:构建 OpenWrt 安装包。
#
# 步骤:来源核查门禁(不通过即停)→ 前端类型一致性 → 前端构建 → 面板二进制(linux/amd64,纯 Go 静态)
#       → 手机管理组件 → 内核(packaging/kernel/build.sh 调用 kernel/build.sh,或沿用 WAYFINDER_KERNEL_DIR)→ 许可文件 → 组装安装包
#       → 校验文件与自检 → 打印产物清单、大小与 SHA-256。
#
# 用法:packaging/build.sh [输出目录]   缺省 out/package;在 Linux(WSL)里以普通用户运行。
#       请从仓库根目录使用 bash build.sh。源码归档解压后由该入口提供独立的 Git 元数据。
#       输出目录须为空、不存在,或只有上次打包的产物;在仓库里时只能放在 out/ 或 .build-cache/ 下。
# 产物:wayfinder-<version>-linux-amd64.tar.gz 与 .sha256、install.sh(与包内的逐字节相同)、
#       wayfinder-kernel-src-<内核版本>.tar.gz 与 .sha256(内核对应源码,不进安装包);
#       wayfinder-remote-owner-<version>-x86_64.tar.gz 与 .sha256(内置管理组件的独立维护包);
#       另有解开的包目录 wayfinder-<version>-linux-amd64/,便于冒烟与检查(不算交付物)。
# 开始时先删掉输出目录里上次的这些产物;全部先在临时目录里做好并自检,成功后才换进输出目录,
# 任何一步失败都以非零码退出,输出目录里不留安装包(也不留上次的)。内核构建的输出留在
# .build-cache/kernel,之后可用 WAYFINDER_KERNEL_DIR 沿用。
#
# 环境变量:
#   WAYFINDER_GO            go 可执行文件(缺省 PATH 里的 go);按 go.mod 的 toolchain 行取对应版本的工具链
#   WAYFINDER_VERSION       覆盖 version
#   WAYFINDER_BUILD_CODE    覆盖 buildCode（正整数）
#   WAYFINDER_SKIP_WEB_BUILD  为 1 时沿用已构建的 web/dist/app(如前端已在 Windows 侧构建,
#                             仍需备妥 web/node_modules/uqr 供手机管理组件使用)
#   WAYFINDER_KERNEL_DIR    沿用上次内核构建的输出目录,跳过内核构建(核对它与当前的内核构建输入一致:kernel/versions.conf、
#                           面板 go.sum 里上游主模块的校验值、kernel/patches/、kernel/overlay/、两个内核构建脚本与
#                           许可登记表,不一致即失败)
#   WAYFINDER_OPENWRT_DIR   安装器与系统文件所在目录,缺省 packaging/openwrt(须含 install.sh 与 files/)
#   WAYFINDER_PRIVATE_DENYLIST  私有禁用清单(来源核查门禁使用)
#   TMPDIR                  临时目录(缺省 /tmp,须在 Linux 文件系统上;构建内核时约需 1.5 GB)
#
# 根目录 build.sh 缺省使用 0.1.0，直接运行本脚本时 version 缺省为 0.0.0-dev.<提交时间 UTC YYYYMMDDhhmmss>+<7 位提交号>;有 vX.Y.Z 形式的标签时取 git describe
# 的结果(去掉前导 v);工作区有未提交改动时末尾加 .dirty。buildCode 与 builtAt 都取提交时间(SOURCE_DATE_EPOCH),
# 同一提交两次打包的结果逐字节相同。
set -euo pipefail
export LC_ALL=C
umask 022

die() {
  echo "打包失败：$*" >&2
  exit 1
}
step() { echo "== $*"; }
sha256() { sha256sum "$1" | cut -d' ' -f1; }
usage() {
  awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0" >&2
  exit 2
}

REPO="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
case "${1:-}" in -*) usage ;; esac
(($# <= 1)) || usage
OUT="$(realpath -m -- "${1:-$REPO/out/package}")"
case "$OUT" in
  "$REPO"/out/?* | "$REPO"/.build-cache/?*) ;;
  / | "$REPO" | "$REPO"/*) die "输出目录不能是 $OUT（在仓库里时只能放在 out/ 或 .build-cache/ 下）" ;;
esac
# 环境变量里的路径按调用时的当前目录换算成绝对路径(之后会切到仓库根目录)。
OWRT="$(realpath -m -- "${WAYFINDER_OPENWRT_DIR:-$REPO/packaging/openwrt}")"
KDIR_ARG=""
if [[ -n ${WAYFINDER_KERNEL_DIR:-} ]]; then KDIR_ARG="$(realpath -m -- "$WAYFINDER_KERNEL_DIR")"; fi
GO_IN="${WAYFINDER_GO:-go}"
if [[ $GO_IN == */* ]]; then GO_IN="$(realpath -m -- "$GO_IN")"; fi
cd "$REPO"

# 删掉输出目录里上次的产物(只删本脚本产出的那几类文件)。
clean_out() {
  local f
  for f in "$OUT"/wayfinder-*-linux-amd64.tar.gz "$OUT"/wayfinder-*-linux-amd64.tar.gz.sha256 \
    "$OUT"/wayfinder-remote-owner-*-x86_64.tar.gz "$OUT"/wayfinder-remote-owner-*-x86_64.tar.gz.sha256 \
    "$OUT"/wayfinder-kernel-src-*.tar.gz "$OUT"/wayfinder-kernel-src-*.tar.gz.sha256 "$OUT"/install.sh; do
    if [[ -f $f || -L $f ]]; then rm -f -- "$f"; fi
  done
  for f in "$OUT"/wayfinder-*-linux-amd64 "$OUT"/.wayfinder-publish.*; do
    if [[ -d $f && ! -L $f ]]; then rm -rf -- "$f"; fi
  done
}

# 失败或中断时:删临时目录;换进输出目录做到一半时,连已换进去的产物一起删掉。
W=""
PUB=""
PUBLISHING=0
cleanup() {
  if [[ -n $W && -d $W ]]; then
    chmod -R u+w "$W" 2>/dev/null || true
    rm -rf "$W"
  fi
  if [[ -n $PUB && -d $PUB ]]; then
    rm -rf "$PUB"
  fi
  if ((PUBLISHING)); then
    clean_out
  fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# 输出目录只能是空的、不存在的,或只有本脚本产出的文件(上次打包的输出);有别的文件就不碰它。
if [[ -e $OUT ]]; then
  [[ -d $OUT ]] || die "$OUT 不是目录"
  while IFS= read -r -d '' entry; do
    entry="${entry##*/}"
    case "$entry" in
      install.sh | wayfinder-*-linux-amd64 | wayfinder-*-linux-amd64.tar.gz | wayfinder-*-linux-amd64.tar.gz.sha256 | \
        wayfinder-remote-owner-*-x86_64.tar.gz | wayfinder-remote-owner-*-x86_64.tar.gz.sha256 | \
        wayfinder-kernel-src-*.tar.gz | wayfinder-kernel-src-*.tar.gz.sha256 | .wayfinder-publish.*) ;;
      *) die "输出目录 $OUT 里有不是本脚本产出的「$entry」，不覆盖（换一个空目录，或先清理）" ;;
    esac
  done < <(find "$OUT" -mindepth 1 -maxdepth 1 -print0)
fi

# 任何失败都不能让输出目录里留着安装包(包括上次的):先清掉上次的产物。
mkdir -p -- "$OUT"
clean_out

# git 信息只读取:全程不取可选锁(GIT_OPTIONAL_LOCKS=0),不改写 index。Windows 侧建的 worktree 在 WSL 里时,
# .git 文件写的是 D:/… 路径,换算后只在调用 git 与来源核查时经 GIT_DIR / GIT_WORK_TREE 传入;
# 不导出这两个变量,免得 go 取模块时调用的 git 用到它们。
GITD=""
gitenv() {
  if [[ -n $GITD ]]; then
    GIT_DIR="$GITD" GIT_WORK_TREE="$REPO" GIT_OPTIONAL_LOCKS=0 "$@"
  else
    GIT_OPTIONAL_LOCKS=0 "$@"
  fi
}
setup_git() {
  if [[ -n ${WAYFINDER_ARCHIVE_GIT:-} ]]; then GITD="$WAYFINDER_ARCHIVE_GIT"; return 0; fi
  local gd
  [[ "$(git -C "$REPO" rev-parse --show-toplevel 2>/dev/null)" == "$REPO" ]] && return 0
  if [[ ! -f $REPO/.git ]] || ! command -v wslpath >/dev/null 2>&1; then return 1; fi
  gd="$(sed -n 's/^gitdir: //p' "$REPO/.git" | head -n1)"
  [[ $gd =~ ^[A-Za-z]:[\\/] ]] || return 1
  gd="$(wslpath -u "$gd")" || return 1
  [[ "$(GIT_DIR="$gd" GIT_WORK_TREE="$REPO" git rev-parse --show-toplevel 2>/dev/null)" == "$REPO" ]] || return 1
  GITD="$gd"
}

# ---- 输入:git 信息、版本、工具链、目录 ----------------------------------------
if ! setup_git || ! full="$(gitenv git rev-parse --verify -q 'HEAD^{commit}')"; then
  die "需要 git 工作区（$REPO 不在 git 工作区里，或还没有提交）"
fi
ctime="$(gitenv git log -1 --format=%ct HEAD)" || die "git log 失败"
status="$(gitenv git status --porcelain --untracked-files=normal)" || die "git status 失败"
if [[ -n $status ]]; then dirty=1; else dirty=0; fi
desc="$(gitenv git describe --tags --match 'v[0-9]*.[0-9]*.[0-9]*' --exclude 'v*[!0-9.]*' HEAD 2>/dev/null || true)"
commit="${full:0:12}"
if [[ -n ${WAYFINDER_VERSION:-} ]]; then
  version="$WAYFINDER_VERSION"
else
  if [[ $desc =~ ^v([0-9]+\.[0-9]+\.[0-9]+(-[0-9]+-g[0-9a-f]+)?)$ ]]; then
    version="${BASH_REMATCH[1]}"
  else
    version="0.0.0-dev.$(date -u -d "@$ctime" +%Y%m%d%H%M%S)+${full:0:7}"
  fi
  if ((dirty)); then version+=".dirty"; fi
fi
[[ $version =~ ^[0-9A-Za-z.+-]+$ ]] || die "version「$version」只能含 [0-9A-Za-z.+-]"
build_code="${WAYFINDER_BUILD_CODE:-$ctime}"
[[ $build_code =~ ^[1-9][0-9]{0,17}$ ]] || die "WAYFINDER_BUILD_CODE 应为正整数"
export SOURCE_DATE_EPOCH="$ctime"
built_at="$(date -u -d "@$ctime" +%Y-%m-%dT%H:%M:%SZ)"
if ((dirty)); then dirty_flag=true; else dirty_flag=false; fi

want_go="$(awk '$1 == "toolchain" { print $2 }' go.mod)"
[[ $want_go =~ ^go[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] || die "go.mod 里没有 toolchain 行"
goroot="$(GOTOOLCHAIN="$want_go" GOFLAGS='' "$GO_IN" env GOROOT)" ||
  die "取不到 Go 工具链 $want_go（WAYFINDER_GO=$GO_IN）"
GO="$goroot/bin/go"
export GOTOOLCHAIN=local GOWORK=off GOFLAGS=-buildvcs=false PATH="$goroot/bin:$PATH"
[[ "$("$GO" env GOVERSION)" == "$want_go" ]] || die "$GO 不是 $want_go"

[[ -d $OWRT ]] || die "安装器目录不存在：$OWRT（WAYFINDER_OPENWRT_DIR，缺省 packaging/openwrt）"
[[ -f $OWRT/install.sh ]] || die "$OWRT 里没有 install.sh"
[[ -d $OWRT/files ]] || die "$OWRT 里没有 files/ 目录"
KDIR=""
if [[ -n $KDIR_ARG ]]; then
  [[ -d $KDIR_ARG ]] || die "WAYFINDER_KERNEL_DIR 不存在：$WAYFINDER_KERNEL_DIR"
  KDIR="$(cd -- "$KDIR_ARG" && pwd -P)"
fi

top="wayfinder-$version-linux-amd64"
owner="wayfinder-remote-owner-$version-x86_64.tar.gz"
echo "   version=$version buildCode=$build_code commit=$commit dirty=$dirty_flag builtAt=$built_at"
W="$(mktemp -d "${TMPDIR:-/tmp}/wayfinder-package.XXXXXX")"
S="$W/stage/$top"
mkdir -p "$S/bin" "$S/share/licenses" "$W/out"

# ---- 门禁与前端 ---------------------------------------------------------------
step "来源核查门禁"
gitenv env GOPROXY=off "$GO" run ./tools/repocheck || die "来源核查未通过"

step "前端类型与接口清单一致性"
"$GO" run ./tools/apigen -check || die "前端类型与接口清单不一致"

step "前端构建"
if [[ ${WAYFINDER_SKIP_WEB_BUILD:-} == 1 ]]; then
  [[ -f web/dist/app/index.html ]] || die "web/dist/app 不存在，不能跳过前端构建"
  echo "   沿用已构建的 web/dist/app"
else
  npm --prefix web ci --no-fund --no-audit || die "npm ci 失败"
  npm --prefix web run build || die "前端构建失败"
fi
[[ -f web/dist/app/third-party-licenses.md ]] || die "web/dist/app/third-party-licenses.md 不存在（前端构建会写出它）"

TOOL="$W/wfpkg"
env -u GOOS -u GOARCH -u GOAMD64 CGO_ENABLED=0 "$GO" build -o "$TOOL" ./packaging/package || die "打包辅助工具构建失败"

# ---- 面板与内核 ---------------------------------------------------------------
step "面板二进制（linux/amd64，纯 Go 静态）"
pkg=wayfinder/internal/buildinfo
env -u GOEXPERIMENT -u GOFIPS140 CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 "$GO" build -trimpath -buildvcs=false \
  -ldflags "-s -w -buildid= -X $pkg.Version=$version -X $pkg.Commit=$commit -X $pkg.BuildTime=$built_at" \
  -o "$S/bin/wayfinder" ./cmd/wayfinder || die "面板构建失败"
"$TOOL" elf -go "$want_go" "$S/bin/wayfinder" || die "面板不是按要求构建的 linux/amd64 静态可执行文件"

step "手机管理组件"
env -u GOEXPERIMENT -u GOFIPS140 CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 "$GO" build -trimpath -buildvcs=false \
  -ldflags "-s -w -buildid= -X $pkg.Version=$version -X $pkg.Commit=$commit -X $pkg.BuildTime=$built_at" \
  -o "$W/wayfinder-remote" ./cmd/wayfinder-remote || die "管理入口构建失败"
"$TOOL" elf -go "$want_go" "$W/wayfinder-remote" || die "管理入口静态文件核对失败"
python3 -B packaging/openwrt-remote-product/build-owner-extension.py --arch x86_64 \
  --ingress "$W/wayfinder-remote" --ingress-sha256 "$(sha256 "$W/wayfinder-remote")" \
  --output "$W/out/$owner" || die "管理扩展打包失败，请检查 Python 3 和 web/node_modules/uqr"
(cd "$W/out" && sha256sum "$owner" >"$owner.sha256")
cp "$W/out/$owner" "$S/share/phone-owner.tar.gz"

step "内核"
if [[ -n $KDIR ]]; then
  echo "   沿用 $KDIR"
else
  KDIR="$REPO/.build-cache/kernel"
  WAYFINDER_GO="$GO" bash packaging/kernel/build.sh "$KDIR" || die "内核构建失败"
fi
kinfo="$("$TOOL" kernel-check -dir "$KDIR" -repo "$REPO")" ||
  die "内核输出目录 $KDIR 与当前输入不一致或不完整（重新构建内核：不设 WAYFINDER_KERNEL_DIR）"
kver="$(sed -n 1p <<<"$kinfo")"
ksrc="$(sed -n 2p <<<"$kinfo")"
kgo="$(sed -n 3p <<<"$kinfo")"
cp "$KDIR/kernel" "$S/bin/kernel"
cp "$KDIR/THIRD_PARTY_KERNEL.md" "$KDIR/KERNEL-SOURCE.md" "$S/share/licenses/"
cp "$KDIR/$ksrc" "$KDIR/$ksrc.sha256" "$W/out/"
echo "   内核 $kver，源码包 $ksrc"

# ---- 许可、安装器与组装 -------------------------------------------------------
step "许可文件"
cp LICENSE "$S/share/licenses/LICENSE"
gitenv env GOPROXY=off "$GO" run ./tools/repocheck -go-notices "$S/share/licenses/THIRD_PARTY_GO.md" || die "面板 Go 依赖许可汇总失败"
cp web/dist/app/third-party-licenses.md "$S/share/licenses/THIRD_PARTY_WEB.md"

step "安装器与系统文件（来自 $OWRT）"
cp "$OWRT/install.sh" "$S/install.sh"
cp -R "$OWRT/files" "$S/files"

step "组装安装包"
"$TOOL" meta -dir "$S" -version "$version" -build-code "$build_code" -commit "$commit" -dirty="$dirty_flag" \
  -built-at "$built_at" -kernel-info "$KDIR/kernel-info.json" || die "写 manifest.json / SHA256SUMS 失败"
"$TOOL" tar -dir "$W/stage" -top "$top" -mtime "$SOURCE_DATE_EPOCH" -exec 'bin/*,install.sh,files/etc/init.d/*' -shebang -ustar \
  -out "$W/out/$top.tar.gz" || die "打包失败"
(cd "$W/out" && sha256sum "$top.tar.gz" >"$top.tar.gz.sha256")
cp "$S/install.sh" "$W/out/install.sh"
chmod 0755 "$W/out/install.sh"

# ---- 自检:只看实际发出去的 tar.gz ---------------------------------------------
step "自检"
[[ "$(tar -tzf "$W/out/$top.tar.gz" | cut -d/ -f1 | sort -u)" == "$top" ]] || die "tar 里应只有一个顶层目录 $top"
[[ "$(tar --numeric-owner -tvzf "$W/out/$top.tar.gz" | awk '{ print $2 }' | sort -u)" == 0/0 ]] || die "tar 里的属主应为 0:0"
tar -xzf "$W/out/$top.tar.gz" -C "$W/out"
D="$W/out/$top"
"$TOOL" check -dir "$D" -version "$version" -kernel-info "$KDIR/kernel-info.json" || die "manifest.json 核对未通过"
(cd "$D" && sha256sum --check --strict --quiet SHA256SUMS) || die "SHA256SUMS 核对未通过"
listed="$(sed -E 's/^[0-9a-f]{64}  //' "$D/SHA256SUMS")"
actual="$(cd "$D" && find . -type f ! -path ./SHA256SUMS | sed 's#^\./##' | sort)"
[[ $listed == "$actual" ]] || die "包内文件与 SHA256SUMS 的清单不一致（清单外有文件，或清单未按路径排序）"
[[ -z "$(cd "$D" && find . ! -type f ! -type d)" ]] || die "包里只能有普通文件与目录"
(
  cd "$D"
  for f in bin/* install.sh files/etc/init.d/*; do
    if [[ -e $f && "$(stat -c %a "$f")" != 755 ]]; then die "$f 的权限应为 0755"; fi
  done
)
(cd "$W/out" && sha256sum --check --strict --quiet "$top.tar.gz.sha256" "$ksrc.sha256" "$owner.sha256") || die "外层 .sha256 核对未通过"
mkdir "$W/owner"
tar -xzf "$W/out/$owner" -C "$W/owner"
cmp -s "$W/out/$owner" "$D/share/phone-owner.tar.gz" || die "主包与独立管理组件不一致"
(
  cd "$W/owner"
  sha256sum --check --strict --quiet SHA256SUMS || die "管理扩展内层摘要核对失败"
  cmp -s wayfinder-remote "$W/wayfinder-remote" || die "管理入口与构建结果不一致"
  [[ $(cat arch) == x86_64 && -x install.sh && -x service && -x wayfinder-remote ]] || die "管理扩展架构或权限不符"
)
cmp -s "$W/out/install.sh" "$D/install.sh" || die "独立的 install.sh 与包内的不同"
"$TOOL" elf -go "$want_go" "$D/bin/wayfinder" || die "bin/wayfinder 不是按要求构建的 linux/amd64 静态可执行文件"
"$TOOL" elf -go "$kgo" "$D/bin/kernel" || die "bin/kernel 不是按要求构建的 linux/amd64 静态可执行文件"
if [[ $(uname -s) == Linux && $(uname -m) == x86_64 ]]; then
  got="$("$D/bin/wayfinder" version)" || die "bin/wayfinder version 运行失败"
  [[ $got == "wayfinder $version (commit $commit, built $built_at, $want_go)" ]] || die "bin/wayfinder version 输出「$got」与 manifest 不符"
  echo "   $got"
  got="$("$D/bin/kernel" version)" || die "bin/kernel version 运行失败"
  got="${got%%$'\n'*}"
  [[ $got == "wayfinder-kernel version $kver" ]] || die "bin/kernel version 首行是「$got」，应为「wayfinder-kernel version $kver」"
  echo "   $got"
fi

# ---- 换进输出目录 -------------------------------------------------------------
step "换进输出目录 $OUT"
PUB="$OUT/.wayfinder-publish.$$"
mkdir "$PUB"
cp -R "$W/out/." "$PUB/"
PUBLISHING=1
for f in "$ksrc" "$ksrc.sha256" "$owner" "$owner.sha256" install.sh "$top" "$top.tar.gz.sha256" "$top.tar.gz"; do
  mv -- "$PUB/$f" "$OUT/$f"
done
PUBLISHING=0
rmdir "$PUB"
PUB=""

step "完成：$OUT"
for f in "$top.tar.gz" "$top.tar.gz.sha256" install.sh "$ksrc" "$ksrc.sha256" "$owner" "$owner.sha256"; do
  printf '   %s  %s 字节  sha256 %s\n' "$f" "$(stat -c %s "$OUT/$f")" "$(sha256 "$OUT/$f")"
done
printf '   包内 bin/wayfinder %s 字节，bin/kernel %s 字节；包内文件共 %s 字节（installedBytes）\n' \
  "$(stat -c %s "$D/bin/wayfinder")" "$(stat -c %s "$D/bin/kernel")" "$(find "$D" -type f -printf '%s\n' | awk '{ s += $1 } END { print s }')"
echo "   version=$version buildCode=$build_code kernel=$kver"
