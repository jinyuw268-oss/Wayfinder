#!/usr/bin/env bash
# 内核的打包环节(内核本身由 kernel/build.sh 构建):调用 kernel/build.sh 构建内核,
# 再产出内核对应源码包、许可说明、源码说明与 kernel-info.json。
#
# 用法:
#   packaging/kernel/build.sh <输出目录>
#       从本仓库构建:核对 kernel/ 的补丁与新增文件(位置、文件名与补丁格式)→ 用新建的 Go 模块缓存运行
#       kernel/build.sh --skip-tests(取上游源码并核对 h1、按文件名顺序打补丁、放入新增文件、构建 linux/amd64
#       纯 Go 静态二进制)→ 核对内核 → 打对应源码包(打过补丁的源码树、只留构建用到的包的模块缓存、kernel/ 的
#       补丁与新增文件)→ 写许可说明 → 解开源码包,断网、空构建缓存重建,须与 kernel/build.sh 构建的逐字节相同
#       → 核对解开的源码包里 kernel/build.sh 写的修改声明 → 写源码说明与 kernel-info.json。
#       全部先在临时目录里做好,成功后才换进输出目录(输出目录须为空、不存在或上次内核构建的输出)。
#       kernel/build.sh 的回归测试要 root 与网络命名空间,不在这里跑(见 kernel/README.md)。
#   build.sh --rebuild <解开的源码包目录> <输出的内核文件>
#       在对应源码包里使用:按 REBUILD 记录的参数离线构建,结果须与记录的 SHA-256 相同。
#
# 输出目录:kernel、BUILD-INFO.txt(kernel/build.sh 的构建记录)、kernel-info.json、THIRD_PARTY_KERNEL.md、
#           KERNEL-SOURCE.md、wayfinder-kernel-src-<内核版本>.tar.gz 与 .sha256。
#
# 环境变量:
#   WAYFINDER_GO  引导用的 go(缺省 PATH 里的 go)。辅助工具按 go.mod 的 toolchain 行取工具链,内核按 kernel/versions.conf
#                 的 KERNEL_GO_TOOLCHAIN;--rebuild 时按 REBUILD 的 go 行(GOTOOLCHAIN 未设置时自动取该版本)
#   TMPDIR        临时目录(缺省 /tmp,须在 Linux 文件系统上;构建期间约需 1.5 GB)
# 构建用的 Go 模块先从本机的 Go 模块缓存取,没有的再按 GOPROXY 下载(全部约 105 MB)。
set -euo pipefail
export LC_ALL=C
umask 022
unset GOROOT

die() {
  echo "内核构建失败：$*" >&2
  exit 1
}
step() { echo "== 内核：$*"; }
sha256() { sha256sum "$1" | cut -d' ' -f1; }

# abs_go:WAYFINDER_GO 含路径时换算成绝对路径(之后会切换目录)。
abs_go() {
  local g="${WAYFINDER_GO:-go}"
  if [[ $g == */* ]]; then g="$(realpath -m -- "$g")"; fi
  printf '%s\n' "$g"
}

# info_get <REBUILD> <键>:取单行键值。
info_get() {
  local v
  v="$(sed -n "s/^$2: //p" "$1" | head -n1)"
  [[ -n $v ]] || die "$1 里没有 $2"
  printf '%s\n' "$v"
}

# esc <模块路径或版本>:Go 模块缓存里的写法(大写字母写成 ! 加小写)。
# shellcheck disable=SC2001 # 每个大写字母要换成 ! 加小写,参数展开做不到
esc() { sed 's/[A-Z]/!\L&/g' <<<"$1"; }

rebuild() {
  local dir out want goroot kgo have src pkg tags ldflags kv want_sha have_sha
  local -a envs flags
  dir="$(cd "$1" && pwd -P)" || die "目录不存在：$1"
  out="$2"
  [[ $out == /* ]] || out="$PWD/$out"
  [[ -f $dir/REBUILD && -d $dir/src && -d $dir/modcache ]] || die "$dir 不是解开的内核源码包（缺 REBUILD、src/ 或 modcache/）"
  want="$(info_get "$dir/REBUILD" go)"
  goroot="$(cd / && GOTOOLCHAIN="${GOTOOLCHAIN:-$want}" GOFLAGS='' "$(abs_go)" env GOROOT)" || die "取不到 Go 工具链 $want"
  kgo="$goroot/bin/go"
  have="$(cd / && GOTOOLCHAIN=local GOFLAGS='' "$kgo" env GOVERSION)" || die "go 无法运行：$kgo"
  [[ $have == "$want" ]] || die "需要 Go 工具链 $want，当前是 $have"
  src="$(info_get "$dir/REBUILD" dir)"
  pkg="$(info_get "$dir/REBUILD" package)"
  tags="$(info_get "$dir/REBUILD" tags)"
  ldflags="$(info_get "$dir/REBUILD" ldflags)"
  read -r -a envs <<<"$(info_get "$dir/REBUILD" env)"
  read -r -a flags <<<"$(info_get "$dir/REBUILD" flags)"
  for kv in "${envs[@]}"; do
    [[ $kv =~ ^[A-Z0-9_]+=[A-Za-z0-9_.-]*$ ]] || die "REBUILD 的 env 项不合法：$kv"
  done
  [[ $src =~ ^src/[A-Za-z0-9._-]+$ && -d $dir/$src ]] || die "REBUILD 的 dir 不合法：$src"
  (cd "$dir/$src" && env -u GOOS -u GOARCH -u GOAMD64 -u CGO_ENABLED -u GOEXPERIMENT -u GOFIPS140 "${envs[@]}" \
    GOFLAGS='-mod=readonly -buildvcs=false' GOPROXY=off GOWORK=off GOTOOLCHAIN=local GOMODCACHE="$dir/modcache" \
    "$kgo" build "${flags[@]}" -tags "$tags" -ldflags "$ldflags" -o "$out" "$pkg") || die "go build 失败"
  want_sha="$(info_get "$dir/REBUILD" kernel-sha256)"
  have_sha="$(sha256 "$out")"
  [[ $have_sha == "$want_sha" ]] || die "重建的内核 SHA-256 是 $have_sha，REBUILD 记录的是 $want_sha"
  echo "重建的内核与 REBUILD 记录的相同：$have_sha"
}

W=""
PARTIAL=""
cleanup() {
  if [[ -n $W && -d $W ]]; then
    chmod -R u+w "$W" 2>/dev/null || true
    rm -rf "$W"
  fi
  if [[ -n $PARTIAL && -d $PARTIAL ]]; then
    rm -rf "$PARTIAL"
  fi
}

build_from_repo() {
  local REPO BOOT outdir want_go goroot TOOL info KGOV kver kroot KGO
  REPO="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)"
  BOOT="$(abs_go)"
  mkdir -p "$(dirname -- "$1")"
  outdir="$(cd "$(dirname -- "$1")" && pwd -P)/$(basename -- "$1")"
  case "$outdir" in
    "$REPO"/out/?* | "$REPO"/.build-cache/?*) ;;
    / | "$REPO" | "$REPO"/*) die "输出目录不能是 $outdir（在仓库里时只能放在 out/ 或 .build-cache/ 下）" ;;
  esac
  if [[ -e $outdir ]]; then
    [[ -d $outdir ]] || die "$outdir 不是目录"
    if [[ -n "$(ls -A "$outdir")" && ! -f $outdir/kernel-info.json ]]; then
      die "$outdir 不是空目录，也不是上次内核构建的输出目录，不覆盖"
    fi
  fi
  cd "$REPO"

  W="$(mktemp -d "${TMPDIR:-/tmp}/wayfinder-kernel.XXXXXX")"
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM

  step "辅助工具"
  want_go="$(awk '$1 == "toolchain" { print $2 }' go.mod)"
  [[ $want_go =~ ^go[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] || die "go.mod 里没有 toolchain 行"
  goroot="$(cd / && GOTOOLCHAIN="$want_go" GOFLAGS='' "$BOOT" env GOROOT)" || die "取不到 Go 工具链 $want_go（WAYFINDER_GO=$BOOT）"
  TOOL="$W/wfpkg"
  env -u GOOS -u GOARCH -u GOAMD64 CGO_ENABLED=0 GOTOOLCHAIN=local GOWORK=off GOFLAGS=-buildvcs=false \
    "$goroot/bin/go" build -o "$TOOL" ./packaging/package || die "辅助工具构建失败"

  step "核对 kernel/ 的补丁与新增文件"
  info="$("$TOOL" kernel-inputs -repo "$REPO")" || die "kernel/ 的补丁或新增文件不合要求"
  KGOV="$(sed -n 1p <<<"$info")"
  kver="$(sed -n 2p <<<"$info")"
  echo "   $(sed -n 3p <<<"$info")；内核版本 $kver，工具链 $KGOV"
  kroot="$(cd / && GOTOOLCHAIN="$KGOV" GOFLAGS='' "$BOOT" env GOROOT)" || die "取不到内核的 Go 工具链 $KGOV"
  KGO="$kroot/bin/go"
  [[ "$(cd / && GOTOOLCHAIN=local GOFLAGS='' "$KGO" env GOVERSION)" == "$KGOV" ]] || die "$KGO 不是 $KGOV"

  step "kernel/build.sh --skip-tests（新建的 Go 模块缓存）"
  local MC="$W/modcache" KW="$W/kernel-work" KO="$W/kernel-out" umc proxy
  umc="$(cd / && GOFLAGS='' "$KGO" env GOMODCACHE)"
  proxy="$(cd / && GOFLAGS='' "$KGO" env GOPROXY)"
  if [[ -d $umc/cache/download ]]; then proxy="file://$umc/cache/download,$proxy"; fi
  env -u GOOS -u GOARCH -u GOAMD64 -u CGO_ENABLED -u GOEXPERIMENT -u GOFIPS140 -u GOFLAGS \
    GO="$KGO" GOMODCACHE="$MC" GOPROXY="$proxy" WAYFINDER_KERNEL_WORK="$KW" WAYFINDER_KERNEL_OUT="$KO" \
    bash "$REPO/kernel/build.sh" --skip-tests || die "kernel/build.sh 失败"
  [[ -f $KO/kernel && -f $KO/BUILD-INFO.txt && -d $KW/src ]] || die "kernel/build.sh 没有产出 kernel、BUILD-INFO.txt 或源码树"

  step "核对内核"
  local main up_mod up_ver first kernel_sha
  [[ "$(sed -n 's/^version=//p' "$KO/BUILD-INFO.txt")" == "$kver" ]] ||
    die "kernel/build.sh 记下的版本串不是按 kernel/versions.conf 得到的 $kver"
  read -r main up_mod up_ver _ < <(sed -n 's/^module=//p' "$KO/BUILD-INFO.txt" | head -n1) ||
    die "BUILD-INFO.txt 里没有 module 行"
  "$TOOL" elf -go "$KGOV" "$KO/kernel" || die "内核不是按要求构建的 linux/amd64 静态可执行文件"
  if [[ $(uname -s) == Linux && $(uname -m) == x86_64 ]]; then
    first="$("$KO/kernel" version)" || die "内核 version 运行失败"
    first="${first%%$'\n'*}"
    [[ $first == "wayfinder-kernel version $kver" ]] || die "内核 version 首行是「$first」，应为「wayfinder-kernel version $kver」"
    echo "   $first"
  fi
  kernel_sha="$(sha256 "$KO/kernel")"

  local top="wayfinder-kernel-src-$kver"
  local src_name="$top.tar.gz"
  local P="$W/pkg/$top"
  local -a kenv=(CGO_ENABLED=0 GOOS=linux GOARCH=amd64)
  local kpkg=./cmd/sing-box tags ldflags nmod npkg removed removed_bytes
  tags="$(sed -n 's/^tags=//p' "$KO/BUILD-INFO.txt")"
  ldflags="$(sed -n 's/^ldflags=//p' "$KO/BUILD-INFO.txt")"
  step "对应源码包：源码树与模块缓存"
  mkdir -p "$P/kernel" "$W/out"
  mv "$KW/src" "$P/src"
  chmod -R u+w "$MC"
  mv "$MC" "$P/modcache"
  (cd "$P/src/$main" && env -u GOAMD64 -u GOEXPERIMENT -u GOFIPS140 "${kenv[@]}" GOFLAGS=-mod=readonly GOPROXY=off \
    GOWORK=off GOTOOLCHAIN=local GOMODCACHE="$P/modcache" "$KGO" list -deps -tags "$tags" \
    -f '{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{if .Replace}}{{.Replace.Dir}}{{else}}{{.Dir}}{{end}}{{"\t"}}{{if .Replace}}replace{{else}}cache{{end}}{{"\t"}}{{$.Dir}}{{range $.EmbedFiles}}{{"\t"}}{{.}}{{end}}{{end}}{{end}}' \
    "$kpkg") | sed '/^$/d' >"$W/deps.txt" || die "go list 失败"
  awk -F'\t' '$4 == "cache" { out = $3 "\t" $5; for (i = 6; i <= NF; i++) out = out "\t" $i; print out }' "$W/deps.txt" >"$W/keep.txt"
  awk -F'\t' '{ print $1 "\t" $2 "\t" $3 }' "$W/deps.txt" | sort -u >"$W/mods.txt"
  read -r nmod npkg removed removed_bytes < <("$TOOL" prune-modcache -dir "$P/modcache" -keep "$W/keep.txt") ||
    die "裁剪模块缓存失败"
  echo "   模块缓存保留 $nmod 个模块的 $npkg 个包，删去 $removed 个文件（$((removed_bytes / 1048576)) MiB）"
  cp "$REPO/kernel/build.sh" "$REPO/kernel/versions.conf" "$REPO/kernel/README.md" "$P/kernel/"
  cp -R "$REPO/kernel/patches" "$REPO/kernel/overlay" "$P/kernel/"
  cp "$KO/BUILD-INFO.txt" "$P/BUILD-INFO.txt"
  cp "$REPO/packaging/kernel/build.sh" "$P/build.sh"
  {
    echo "# Wayfinder 内核的离线重建参数(由 packaging/kernel/build.sh 生成)。"
    echo "# 内核由上游 sing-box(GPL-3.0-or-later)的源码加本仓库的补丁与新增文件(kernel/)构建,自称 wayfinder-kernel;"
    echo "# 感谢 sing-box 的作者与贡献者。本项目与 sing-box 上游没有隶属关系,也未获其认可或背书。"
    echo "# src/ 是 kernel/build.sh 准备好的源码树;modcache/ 是构建用到的其余 Go 模块(只留编进内核的包与许可文件);"
    echo "# BUILD-INFO.txt 是 kernel/build.sh 的构建记录。"
    echo "# 离线重建:在本目录运行 bash build.sh --rebuild . kernel(需要 go 行所列的 Go 工具链),"
    echo "# 结果的 SHA-256 应与 kernel-sha256 相同。"
    echo "kernel-version: $kver"
    echo "go: $KGOV"
    echo "dir: src/$main"
    echo "package: $kpkg"
    echo "env: ${kenv[*]}"
    echo "flags: -trimpath"
    echo "tags: $tags"
    echo "ldflags: $ldflags"
    echo "kernel-sha256: $kernel_sha"
  } >"$P/REBUILD"

  step "许可说明"
  "$TOOL" kernel-notices -bin "$KO/kernel" -main "$up_mod@$up_ver" -main-dir "$P/src/$main" -mods "$W/mods.txt" \
    -table "$REPO/packaging/kernel/licenses.txt" -allowed "$REPO/provenance/components.json" \
    -out "$W/out/THIRD_PARTY_KERNEL.md" || die "内核许可核对未通过"

  # 仅裁剪本次打包临时目录中的第三方副本，保留源码、嵌入资源与许可。
  # 下文用源码包离线重建并逐字节比对，缺少任何构建输入都会停止打包。
  find "$P/src" "$P/modcache" -type f \
    \( -name '*_test.go' -o -path '*/testdata/*' -o -path '*/.github/*' \
       -o -name '*.pem' -o -name '*.crt' -o -name '*.key' -o -name '*.p12' \
       -o -name '*.dll' -o -name '*.sys' -o -name '*.exe' -o -name '*.fuzz' \
       -o -name '*.png' -o -name '*.gif' -o -name '*.svg' -o -name '*.code-workspace' \
       -o -name '*.sublime-project' -o -name '.editorconfig' -o -name '*.sh' \
       -o -name '*.py' -o -name '*.yml' -o -name '*.yaml' -o -name '.mailmap' \) \
    ! -iname '*license*' ! -iname '*notice*' ! -iname '*copying*' -delete
  step "对应源码包 $src_name"
  local mod_time origin src_sha
  IFS=$'\t' read -r mod_time origin < <("$TOOL" modinfo -file "$P/modcache/cache/download/$(esc "$up_mod")/@v/$(esc "$up_ver").info") ||
    die "读不出上游 $up_mod@$up_ver 的版本时间"
  "$TOOL" tar -dir "$W/pkg" -top "$top" -mtime "$mod_time" -exec build.sh,kernel/build.sh -shebang \
    -out "$W/out/$src_name" >/dev/null || die "打源码包失败"
  src_sha="$(sha256 "$W/out/$src_name")"
  printf '%s  %s\n' "$src_sha" "$src_name" >"$W/out/$src_name.sha256"

  step "源码包自证：解开后断网、空构建缓存重建"
  mkdir -p "$W/verify/gocache"
  [[ "$(tar -tzf "$W/out/$src_name" | cut -d/ -f1 | sort -u)" == "$top" ]] || die "源码包里应只有一个顶层目录 $top"
  tar -xzf "$W/out/$src_name" -C "$W/verify"
  env GOENV=off GOPROXY=off GOCACHE="$W/verify/gocache" GOTOOLCHAIN=local WAYFINDER_GO="$KGO" \
    bash "$W/verify/$top/build.sh" --rebuild "$W/verify/$top" "$W/verify/kernel" || die "源码包断网重建失败"
  cmp -s "$KO/kernel" "$W/verify/kernel" || die "源码包重建的内核与 kernel/build.sh 构建的不同"

  step "源码包里的修改声明"
  local notices kmodified notice_rows
  notices="$("$TOOL" kernel-modified -dir "$W/verify/$top")" || die "源码包里的修改声明不全，或与 BUILD-INFO.txt 不符"
  kmodified="$(sed -n 's/^modified=//p' "$KO/BUILD-INFO.txt")"
  echo "   修改日期 $kmodified；被补丁改过的文件：$(awk -F'\t' '{ printf "%s%s %s 个", (NR > 1 ? "、" : ""), $1, $2 }' <<<"$notices")"
  notice_rows="$(awk -F'\t' '{ printf "| %s | %s | `src/%s/WAYFINDER-MODIFICATIONS.md` |\n", $1, $2, $1 }' <<<"$notices")"
  chmod -R u+w "$W/verify" && rm -rf "$W/verify"

  step "源码说明与 kernel-info.json"
  local mod_rows patch_rows="" d names n_ov commit_md=""
  mod_rows="$(sed -n 's/^module=//p' "$KO/BUILD-INFO.txt" | awk '{ printf "| %s | %s | `%s` |\n", $2, $3, $4 }')"
  while read -r d _; do
    names="$(sed -n "s#^patches=[0-9a-f]* kernel/patches/$d/##p" "$KO/BUILD-INFO.txt" | paste -sd' ' -)"
    n_ov="$(grep -c "^overlay=[0-9a-f]* kernel/overlay/$d/" "$KO/BUILD-INFO.txt" || true)"
    patch_rows+="| $d | ${names:-(无)} | $n_ov |"$'\n'
  done < <(sed -n 's/^module=//p' "$KO/BUILD-INFO.txt")
  [[ $origin == - ]] || commit_md="$up_mod $up_ver 对应上游提交 \`$origin\`。"
  cat >"$W/out/KERNEL-SOURCE.md" <<EOF
# 内核对应源码说明

Wayfinder 的内核 \`bin/kernel\` 由上游 sing-box(GPL-3.0-or-later)的源码构建:上游源码原样取用,其上叠加本仓库自写的
补丁与新增文件(仓库的 \`kernel/\` 目录,由 \`kernel/build.sh\` 构建)。内核自称 wayfinder-kernel(\`kernel version\` 与管理接口
\`/version\` 报的程序名),内核二进制与安装包也不以 sing-box 命名。感谢 sing-box 的作者与贡献者;本项目与 sing-box 上游
没有隶属关系,也未获其认可或背书。内核的完整对应源码是下文所列的源码包,与安装包一同发布;GPL-3.0 全文见同目录的
\`LICENSE\`,内核链接的各 Go 模块的许可见 \`THIRD_PARTY_KERNEL.md\`。

## 上游源码

| 模块 | 版本 | 校验值(h1) |
| --- | --- | --- |
$mod_rows

主模块的校验值与面板 \`go.sum\` 一致,其余取自上游的 \`go.sum\`;\`kernel/build.sh\` 取用时逐个核对。$commit_md
sing-box 的许可另附加条款:衍生作品不得使用其名称或暗示与其关联。

## 补丁与新增文件

按上表的模块顺序,每个模块先按文件名顺序打补丁(\`patch -p1\`,上下文不允许偏差),再放入新增文件:

| 模块目录 | 补丁(按顺序) | 新增文件数 |
| --- | --- | --- |
${patch_rows}
每个文件的 SHA-256 见文末的构建记录;补丁与新增文件的原文在源码包的 \`kernel/\` 目录里。

## 修改声明

按 GPL-3.0 第 5 条 a 款(nftables 按 Apache-2.0 第 4 条 b 款),改过的文件要注明修改与日期。\`kernel/build.sh\` 打完补丁后,
在 \`src/\` 里每个被补丁改过的上游文件开头加一行修改声明,写明修改日期 $kmodified 与改动这个文件的补丁;并在每个打过补丁的
模块根目录写一份修改清单 \`WAYFINDER-MODIFICATIONS.md\`,列出各补丁的说明、改动的文件与新增的文件。修改日期取
\`kernel/versions.conf\` 的 \`KERNEL_MODIFIED\`,也记在构建记录的 \`modified\`。打包时按构建记录与补丁逐个核对过这些声明与清单:

| 模块目录 | 被补丁改过的文件数 | 修改清单 |
| --- | --- | --- |
$notice_rows

## 构建参数

| 项 | 值 |
| --- | --- |
| 内核版本 | $kver |
| Go 工具链 | $KGOV |
| 环境 | \`${kenv[*]}\` |
| 构建标签 | \`$tags\` |
| ldflags | \`$ldflags\` |
| 其他参数 | \`-trimpath\` |
| 主包 | \`$kpkg\`(在源码包的 \`src/$main\` 里) |
| 内核 SHA-256 | \`$kernel_sha\` |

## 源码包

| 项 | 值 |
| --- | --- |
| 文件名 | $src_name |
| SHA-256 | \`$src_sha\` |

源码包里有:

- \`src/\`:\`kernel/build.sh\` 准备好的源码树,即上游 sing-box 与打过补丁的依赖模块(主模块的 \`go.mod\` 用 replace 指向它们),
  带修改声明与修改清单(见「修改声明」);
- \`modcache/\`:构建用到的其余 Go 模块(Go 模块缓存的格式),只保留编进内核的包与各模块的许可、说明文件;
- \`kernel/\`:本仓库的补丁(\`patches/\`)、新增文件(\`overlay/\`)、版本文件 \`versions.conf\`、构建脚本 \`build.sh\` 与说明
  \`README.md\`,联网时可以用它从上游源码从头构建;
- \`BUILD-INFO.txt\`:\`kernel/build.sh\` 的构建记录;\`REBUILD\`:离线重建的参数;\`build.sh\`:重建脚本
  (\`packaging/kernel/build.sh\` 的副本)。

离线重建:解开源码包,在顶层目录运行 \`bash build.sh --rebuild . kernel\`(需要 Go 工具链 $KGOV,不需要联网),
得到的内核与 \`bin/kernel\` 逐字节相同。

## 构建记录(BUILD-INFO.txt)

\`\`\`text
$(cat "$KO/BUILD-INFO.txt")
\`\`\`
EOF
  cp "$KO/kernel" "$KO/BUILD-INFO.txt" "$W/out/"
  "$TOOL" kernel-info -dir "$W/out" -repo "$REPO" -source "$src_name" || die "写 kernel-info.json 失败"
  "$TOOL" kernel-check -dir "$W/out" -repo "$REPO" >/dev/null || die "内核输出目录自检未通过"

  step "换进输出目录 $outdir"
  PARTIAL="$outdir.partial.$$"
  rm -rf "$PARTIAL"
  mv "$W/out" "$PARTIAL"
  rm -rf "$outdir"
  mv "$PARTIAL" "$outdir"
  PARTIAL=""
  echo "   内核 $kver:$(stat -c %s "$outdir/kernel") 字节，SHA-256 $kernel_sha"
  echo "   源码包 $src_name:$(stat -c %s "$outdir/$src_name") 字节，SHA-256 $src_sha"
}

usage() {
  awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0" >&2
  exit 2
}

case "${1:-}" in
  --rebuild)
    (($# == 3)) || usage
    rebuild "$2" "$3"
    ;;
  "" | -*) usage ;;
  *)
    (($# == 1)) || usage
    build_from_repo "$1"
    ;;
esac
