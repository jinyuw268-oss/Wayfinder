#!/bin/sh
# Wayfinder（寻路）的 OpenWrt 安装器:安装、原地升级(保留数据,失败回退)、卸载与状态查看。
# POSIX sh,在 OpenWrt 24.10 的 busybox ash 下运行。
#
# 用法:
#   sh install.sh install   [--package <安装包>] [--port N] [--force] [--install-deps] [--migrate-from <旧数据目录>]
#                           [--reinstall] [--allow-downgrade]
#   sh install.sh upgrade   [--package <安装包>] [--port N] [--allow-downgrade] [--reinstall] [--install-deps]
#   sh install.sh uninstall [--purge]
#   sh install.sh status
#   sh install.sh help
#
# 安装包只接受本机文件 wayfinder-<版本>-linux-amd64.tar.gz,同一目录里须有它的 .sha256;在线地址一律拒绝。
# 不给 --package 时:本脚本所在目录就是解开的安装包(旁边有 manifest.json)就用该目录,否则用旁边唯一的安装包。
# 默认不联网:只有 --install-deps 才调用 opkg / apk 安装缺少的系统依赖;健康检查只访问 127.0.0.1。
#
# 退出码:0 成功;1 失败(未改动,或已回退到原状);2 用法错误;3 安装成功但迁移失败;4 回退失败,需要手动处理。
#
# 只给测试用的环境变量(正常使用不要设置):
#   WAYFINDER_HEALTH_WAIT       等健康检查通过的秒数,缺省 90
#   WAYFINDER_STOP_WAIT         等面板与内核进程退出的秒数,缺省 20
#   WAYFINDER_MEMINFO           代替 /proc/meminfo 的文件
#   WAYFINDER_OPENWRT_RELEASE   代替 /etc/openwrt_release 的文件
#
# 两段式:用户运行的这份安装器先核对安装包并解到 /opt/wayfinder 同一分区的暂存目录,再把控制交给暂存目录里
# 新包自己的 install.sh(内部参数 --staged <目录>),由新版安装器完成换入;安装锁随 exec 留在同一进程。

umask 022
PATH="$PATH:/usr/sbin:/usr/bin:/sbin:/bin"

WF_HOME=/opt/wayfinder
WF_INIT=/etc/init.d/wayfinder
WF_STRICT_INIT=/etc/init.d/wayfinder-strict
WF_STRICT_FILE=/etc/wayfinder-strict.nft
WF_UCI=/etc/config/wayfinder
WF_LINK=/usr/bin/wayfinder
WF_RUN=/var/run/wayfinder
WF_LOCK=/var/lock/wayfinder-install
ACL_REL=usr/share/rpcd/acl.d/luci-app-wayfinder.json
# 已知的系统文件(相对 /);卸载时与已装 SHA256SUMS 里的 files/ 条目合在一起处理
SYS_KNOWN="etc/init.d/wayfinder etc/init.d/wayfinder-strict lib/upgrade/keep.d/wayfinder-strict usr/share/luci/menu.d/luci-app-wayfinder.json $ACL_REL www/luci-static/resources/view/wayfinder/main.js"
PROG_ITEMS="bin share install.sh manifest.json SHA256SUMS"
HEALTH_PATH=/api/wayfinder/v1/health
RELEASE_FILE="${WAYFINDER_OPENWRT_RELEASE:-/etc/openwrt_release}"
MEMINFO="${WAYFINDER_MEMINFO:-/proc/meminfo}"
HEALTH_WAIT="${WAYFINDER_HEALTH_WAIT:-90}"
STOP_WAIT="${WAYFINDER_STOP_WAIT:-20}"

CMD="" PKG="" PORT="" FORCE=0 INSTALL_DEPS=0 MIGRATE_FROM="" ALLOW_DOWNGRADE=0 REINSTALL=0 PURGE=0 STAGED=""
SRCDIR="" SRC="" TOP="" STAGE="" CREATED_PARENT="" LOCKED=0 TX=0 STATE="" HOME_REAL="" PARENT="" DATA_REAL=""
OLD="" SNAP="" HAD_DATA=0 DATA_IS_MP=0 CREATED_HOME=0 CREATED_DATA=0 UCI_EXISTED=0 FOREIGN_BAK=""
WAS_RUNNING=0 WAS_ENABLED=0 ACL_CHANGED=0 MIGRATE_RC=0 ROLLBACK_RC=1 FW_DEV0=""
M_NAME="" M_SCHEMA="" M_VERSION="" M_CODE="" M_ARCH="" M_MINOWRT="" M_BYTES="" M_KVER=""
INSTALLED=0 OLD_VERSION="" OLD_CODE=""

# ---- 输出 --------------------------------------------------------------------

say() {
	echo "[wayfinder] $*"
	logger -t wayfinder-install -- "$*" 2>/dev/null
}

warn() {
	say "警告：$*"
}

err() {
	echo "[wayfinder] 错误：$*" >&2
	logger -t wayfinder-install -p user.err -- "错误：$*" 2>/dev/null
}

# die <退出码> <原因>
die() {
	err "$2"
	exit "$1"
}

# 运行命令,输出每行加前缀;退出码取命令本身的
run_prefixed() {
	(
		# shellcheck disable=SC3040 # busybox ash 支持 pipefail
		set -o pipefail 2>/dev/null
		"$@" 2>&1 | sed 's/^/[wayfinder]   /'
	)
}

usage() {
	sed 's/^/[wayfinder] /' <<'EOF'
用法：
  sh install.sh install   [--package <安装包>] [--port N] [--force] [--install-deps] [--migrate-from <旧数据目录>]
                          [--reinstall] [--allow-downgrade]
  sh install.sh upgrade   [--package <安装包>] [--port N] [--allow-downgrade] [--reinstall] [--install-deps]
  sh install.sh uninstall [--purge]
  sh install.sh status
  sh install.sh help
install    全新安装；已经装过时等同 upgrade
upgrade    原地升级：保留数据与改过的设置，任何一步失败都回退到原版本
uninstall  卸载程序，删掉防火墙里本服务登记的 tun 网卡；保留 /opt/wayfinder/data 与 /etc/config/wayfinder，
           加 --purge 连它们一起删除
status     查看已装版本、服务状态、端口、数据目录与健康检查
安装包只接受本机文件，同一目录里须有它的 .sha256。退出码：0 成功；1 失败（未改动或已回退）；2 用法错误；
3 安装成功但迁移失败；4 回退失败，需要手动处理。
EOF
}

usage_error() {
	err "$1"
	usage >&2
	exit 2
}

# 拒绝在线来源时说明受控的离线升级办法
offline_hint() {
	say "只接受离线安装包。受控的升级办法："
	say "  1. 在电脑上下载 wayfinder-<版本>-linux-amd64.tar.gz、它的 .sha256 与 install.sh 三个文件；"
	say "  2. 在电脑上核对 SHA-256:sha256sum -c wayfinder-<版本>-linux-amd64.tar.gz.sha256;"
	say "  3. 用 scp -O 把三个文件拷到路由器数据盘上的同一目录，再运行"
	say "     sh /opt/wayfinder/install.sh upgrade --package <该目录>/wayfinder-<版本>-linux-amd64.tar.gz"
}

# ---- 参数 --------------------------------------------------------------------

parse_args() {
	[ $# -gt 0 ] || usage_error "缺少命令"
	CMD="$1"
	shift
	case "$CMD" in
	install | upgrade | uninstall | status | help) ;;
	-h | --help) CMD=help ;;
	*) usage_error "未知命令：$CMD" ;;
	esac
	while [ $# -gt 0 ]; do
		case "$1" in
		--package | --port | --migrate-from | --staged)
			[ $# -ge 2 ] || usage_error "$1 需要一个值"
			case "$1" in
			--package) PKG="$2" ;;
			--port) PORT="$2" ;;
			--migrate-from) MIGRATE_FROM="$2" ;;
			*) STAGED="$2" ;;
			esac
			shift 2
			;;
		--package=*) PKG="${1#*=}"; shift ;;
		--port=*) PORT="${1#*=}"; shift ;;
		--migrate-from=*) MIGRATE_FROM="${1#*=}"; shift ;;
		--force) FORCE=1; shift ;;
		--install-deps) INSTALL_DEPS=1; shift ;;
		--allow-downgrade) ALLOW_DOWNGRADE=1; shift ;;
		--reinstall) REINSTALL=1; shift ;;
		--purge) PURGE=1; shift ;;
		*) usage_error "未知参数：$1" ;;
		esac
	done
	case "$CMD" in
	install | upgrade)
		[ "$PURGE" = 0 ] || usage_error "--purge 只用于 uninstall"
		if [ "$CMD" = upgrade ]; then
			[ "$FORCE" = 0 ] || usage_error "--force 只用于 install"
			[ -z "$MIGRATE_FROM" ] || usage_error "--migrate-from 只用于 install（全新安装）"
		fi
		;;
	uninstall)
		if [ -n "$PKG$PORT$MIGRATE_FROM$STAGED" ] || [ "$FORCE$INSTALL_DEPS$ALLOW_DOWNGRADE$REINSTALL" != 0000 ]; then
			usage_error "uninstall 只接受 --purge"
		fi
		;;
	*)
		if [ -n "$PKG$PORT$MIGRATE_FROM$STAGED" ] || [ "$FORCE$INSTALL_DEPS$ALLOW_DOWNGRADE$REINSTALL$PURGE" != 00000 ]; then
			usage_error "$CMD 不接受参数"
		fi
		;;
	esac
	if [ -n "$PORT" ]; then
		case "$PORT" in
		0* | *[!0-9]*) usage_error "端口须为 1–65535 的整数：$PORT" ;;
		esac
		if [ ${#PORT} -gt 5 ] || [ "$PORT" -gt 65535 ]; then
			usage_error "端口须为 1–65535 的整数：$PORT"
		fi
	fi
	case "$PKG" in
	*://* | [Hh][Tt][Tt][Pp]:* | [Hh][Tt][Tt][Pp][Ss]:* | [Ff][Tt][Pp]:* | [Ff][Tt][Pp][Ss]:* | [Ss][Ff][Tt][Pp]:* | \
		[Ss][Cc][Pp]:* | [Rr][Ss][Yy][Nn][Cc]:* | [Tt][Ff][Tt][Pp]:*)
		err "--package 只接受本机上的安装包文件，不接受在线地址：$PKG"
		offline_hint
		exit 2
		;;
	esac
}

# ---- 安装锁与退出清理 --------------------------------------------------------

# 打印 /proc/<pid>/stat 的第 22 项(进程启动时间),用来识别 PID 被复用的陈旧锁
proc_starttime() {
	local s
	s="$(cat "/proc/$1/stat" 2>/dev/null)"
	[ -n "$s" ] || return 1
	s="${s##*) }"
	# shellcheck disable=SC2086 # 按空白拆成字段
	set -- $s
	[ $# -ge 20 ] || return 1
	shift 19
	echo "$1"
}

lock_acquire() {
	local me owner pid i=0
	me="$$ $(proc_starttime $$)"
	mkdir -p "${WF_LOCK%/*}"
	while [ "$i" -lt 3 ]; do
		i=$((i + 1))
		if mkdir "$WF_LOCK" 2>/dev/null; then
			echo "$me" >"$WF_LOCK/owner"
			LOCKED=1
			return 0
		fi
		owner="$(cat "$WF_LOCK/owner" 2>/dev/null)"
		if [ -z "$owner" ]; then
			sleep 1
			owner="$(cat "$WF_LOCK/owner" 2>/dev/null)"
		fi
		# exec 交接后仍是同一进程(同一 PID 与启动时间)
		if [ "$owner" = "$me" ]; then
			LOCKED=1
			return 0
		fi
		pid="${owner%% *}"
		if [ -n "$pid" ] && [ "$(proc_starttime "$pid")" = "${owner#* }" ]; then
			die 1 "另一个安装器正在运行（PID ${pid}），等它结束后再试"
		fi
		warn "清理陈旧的安装锁 ${WF_LOCK}（记录的进程 ${pid:-?} 已不在）"
		rm -rf "$WF_LOCK"
	done
	die 1 "无法取得安装锁 $WF_LOCK"
}

# shellcheck disable=SC2329 # 由退出时的 trap 调用
lock_release() {
	[ "$LOCKED" = 1 ] || return 0
	LOCKED=0
	if [ "$(cat "$WF_LOCK/owner" 2>/dev/null)" = "$$ $(proc_starttime $$)" ]; then
		rm -rf "$WF_LOCK"
	fi
}

# shellcheck disable=SC2329 # 由退出时的 trap 调用
on_exit() {
	local rc=$?
	trap - EXIT
	if [ "$TX" = 1 ]; then
		err "安装器被中断，开始回退"
		rollback_tx
		rc="$ROLLBACK_RC"
	fi
	[ -z "$STAGE" ] || rm -rf "$STAGE"
	[ -z "$CREATED_PARENT" ] || rmdir "$CREATED_PARENT" 2>/dev/null
	lock_release
	exit "$rc"
}

set_traps() {
	trap on_exit EXIT
	trap 'exit 1' INT TERM HUP
	trap '' PIPE
}

# ---- 路径、进程与服务 --------------------------------------------------------

# 读取 manifest 字段:$1 = 文件,$2 = jsonfilter 表达式
mf() {
	jsonfilter -i "$1" -e "$2" 2>/dev/null
}

# 目录 $1 里除 data 以外没有别的条目
only_data() {
	local f
	for f in "$1"/* "$1"/.[!.]* "$1"/..?*; do
		[ -e "$f" ] || [ -L "$f" ] || continue
		[ "${f##*/}" = data ] || return 1
	done
	return 0
}

# /opt/wayfinder 的现状:absent / installed / leftover(卸载后只剩 data/)/ foreign
classify_home() {
	if [ ! -e "$WF_HOME" ] && [ ! -L "$WF_HOME" ]; then
		echo absent
	elif [ -d "$WF_HOME" ] && [ "$(mf "$WF_HOME/manifest.json" '@.name')" = wayfinder ]; then
		echo installed
	elif [ -d "$WF_HOME" ] && only_data "$WF_HOME"; then
		echo leftover
	else
		echo foreign
	fi
}

# 安装目录、它的上级目录(暂存与备份放这里,与安装目录同一分区)和数据目录,都取 readlink -f 之后的真实路径
resolve_paths() {
	HOME_REAL="$WF_HOME"
	DATA_REAL="$WF_HOME/data"
	if [ "$STATE" != foreign ]; then
		HOME_REAL="$(readlink -f "$WF_HOME" 2>/dev/null)"
		[ -n "$HOME_REAL" ] || HOME_REAL="$WF_HOME"
		DATA_REAL="$(readlink -f "$WF_HOME/data" 2>/dev/null)"
		[ -n "$DATA_REAL" ] || DATA_REAL="$HOME_REAL/data"
	fi
	PARENT="${HOME_REAL%/*}"
	[ -n "$PARENT" ] || PARENT=/
}

# 打印绝对路径 $1 所在的挂载点(/proc/mounts 里是它自身或其上级目录的最长挂载点)
mount_point() {
	awk -v p="$1" '
		function unesc(s) { gsub(/\\040/, " ", s); gsub(/\\011/, "\t", s); gsub(/\\134/, "\\", s); return s }
		{
			m = unesc($2)
			if (m == "/" || p == m || index(p, m "/") == 1)
				if (length(m) > length(best)) best = m
		}
		END { if (best != "") print best }' /proc/mounts
}

free_kb() {
	df -Pk "$1" 2>/dev/null | awk 'NR == 2 { print $4 }'
}

# $1 是否位于 Wayfinder 的程序目录(安装目录、旧文件备份与暂存目录里的 bin/)
wf_owned() {
	case "$1" in
	"$WF_HOME"/bin/* | "$HOME_REAL"/bin/* | "$PARENT"/.wayfinder-old.*/bin/* | "$PARENT"/.wayfinder-stage.*/*/bin/*) return 0 ;;
	esac
	return 1
}

# 列出面板与内核进程:/proc/<pid>/exe 指向程序目录(含已被替换的 "(deleted)"),
# 或由 sh / ash / bash 运行的脚本本身在程序目录里
wf_pids() {
	local d exe a0 a1
	for d in /proc/[0-9]*; do
		[ "${d#/proc/}" != "$$" ] || continue
		exe="$(readlink "$d/exe" 2>/dev/null)" || continue
		if ! wf_owned "$exe"; then
			case "$exe" in */busybox | */sh | */ash | */bash) ;; *) continue ;; esac
			a0="" a1=""
			{ read -r a0; read -r a1; } <<-EOF
			$(tr '\000' '\n' <"$d/cmdline" 2>/dev/null)
			EOF
			case "${a0##*/}" in sh | ash | bash) ;; *) continue ;; esac
			wf_owned "$a1" || continue
		fi
		echo "${d#/proc/}"
	done
}

svc_registered() {
	ubus call service list '{"name":"wayfinder"}' 2>/dev/null | jsonfilter -e '@.wayfinder.instances.*' >/dev/null 2>&1
}

svc_pid() {
	ubus call service list '{"name":"wayfinder"}' 2>/dev/null | jsonfilter -e '@.wayfinder.instances.*.pid' 2>/dev/null | head -n 1
}

rc_enabled() {
	local l
	for l in /etc/rc.d/S[0-9][0-9]wayfinder; do
		[ -L "$l" ] && return 0
	done
	return 1
}

# 停服务并确认面板与内核进程都已退出:先交给 init(procd)停,剩下的先 TERM、后 KILL
stop_all() {
	local i=0 pids
	[ ! -x "$WF_INIT" ] || "$WF_INIT" stop >/dev/null 2>&1
	if svc_registered; then
		ubus call service delete '{"name":"wayfinder"}' >/dev/null 2>&1
	fi
	while :; do
		pids="$(wf_pids)"
		[ -n "$pids" ] || return 0
		# shellcheck disable=SC2086 # PID 列表只含数字
		if [ "$i" -eq 0 ]; then
			kill -TERM $pids 2>/dev/null
		elif [ "$i" -eq $((STOP_WAIT / 2)) ]; then
			kill -KILL $pids 2>/dev/null
		elif [ "$i" -ge "$STOP_WAIT" ]; then
			err "进程 $(printf '%s ' $pids)在 $STOP_WAIT 秒内没有退出"
			return 1
		fi
		sleep 1
		i=$((i + 1))
	done
}

health_ok() {
	local out
	out="$(
		unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY all_proxy ALL_PROXY
		wget -q -T 3 -O - "http://127.0.0.1:$1$HEALTH_PATH" 2>/dev/null
	)" || return 1
	case "$out" in
	*'"ok":true'* | *'"ok": true'*) return 0 ;;
	esac
	return 1
}

# wait_health <端口> <秒数>
wait_health() {
	local end
	end=$(($(date +%s) + $2))
	while :; do
		health_ok "$1" && return 0
		[ "$(date +%s)" -lt "$end" ] || return 1
		sleep 1
	done
}

# 列出 TCP 的 LISTEN(0A)端口里是否有 $1
port_in_use() {
	local hex f files=""
	hex="$(printf '%04X' "$1")"
	for f in /proc/net/tcp /proc/net/tcp6; do
		[ ! -r "$f" ] || files="$files $f"
	done
	[ -n "$files" ] || return 1
	# shellcheck disable=SC2086 # 文件列表
	awk -v h=":$hex" '$4 == "0A" && substr($2, length($2) - 4) == h { found = 1 } END { exit !found }' $files
}

# ---- 核对 --------------------------------------------------------------------

need_root() {
	[ "$(id -u 2>/dev/null)" = 0 ] || die 1 "需要以 root 运行"
}

check_platform() {
	local c missing=""
	[ -f "$RELEASE_FILE" ] || die 1 "找不到 ${RELEASE_FILE}，这台机器不是 OpenWrt"
	for c in uci ubus jsonfilter sha256sum tar gzip wget; do
		command -v "$c" >/dev/null 2>&1 || missing="$missing $c"
	done
	[ -f /etc/rc.common ] || missing="$missing /etc/rc.common"
	[ -z "$missing" ] || die 1 "缺少必需的命令：$missing"
}

# 读 manifest.json 的字段到 M_*,并核对 name、schema、version 字符集、整数字段与架构
check_manifest() {
	local f="$1"
	M_NAME="$(mf "$f" '@.name')"
	M_SCHEMA="$(mf "$f" '@.schema')"
	M_VERSION="$(mf "$f" '@.version')"
	M_CODE="$(mf "$f" '@.buildCode')"
	M_ARCH="$(mf "$f" '@.arch')"
	M_MINOWRT="$(mf "$f" '@.minOpenWrt')"
	M_BYTES="$(mf "$f" '@.installedBytes')"
	M_KVER="$(mf "$f" '@.kernel.version')"
	if [ "$M_NAME" != wayfinder ]; then
		err "安装包的 manifest.name 是「${M_NAME}」，不是 wayfinder"
		return 1
	fi
	if [ "$M_SCHEMA" != 1 ]; then
		err "不支持的 manifest.schema：$M_SCHEMA"
		return 1
	fi
	case "$M_VERSION" in
	'' | *[!0-9A-Za-z.+-]*) err "manifest.version 不合法：$M_VERSION"; return 1 ;;
	esac
	case "$M_CODE$M_BYTES" in
	*[!0-9]*) err "manifest 的 buildCode 或 installedBytes 不是整数"; return 1 ;;
	esac
	if [ -z "$M_CODE" ] || [ -z "$M_BYTES" ] || [ ${#M_CODE} -gt 18 ] || [ ${#M_BYTES} -gt 18 ]; then
		err "manifest 的 buildCode 或 installedBytes 缺失或过大"
		return 1
	fi
	if [ "$M_ARCH" != "$(uname -m)" ]; then
		err "安装包的架构是 ${M_ARCH}，本机是 $(uname -m)"
		return 1
	fi
	return 0
}

# check_space <目录> <installedBytes>:可用空间须 ≥ installedBytes×2 + 16 MB
check_space() {
	local avail need
	avail="$(free_kb "$1")"
	case "$avail" in
	'' | *[!0-9]*) warn "读不到 $1 所在分区的可用空间，跳过空间检查"; return 0 ;;
	esac
	need=$(($2 * 2 / 1024 + 16384))
	if [ "$avail" -lt "$need" ]; then
		err "$1 所在分区可用 $((avail / 1024)) MB，至少需要 $((need / 1024)) MB"
		return 1
	fi
	return 0
}

read_installed() {
	INSTALLED=0
	[ "$STATE" = installed ] || return 0
	INSTALLED=1
	OLD_VERSION="$(mf "$WF_HOME/manifest.json" '@.version')"
	OLD_CODE="$(mf "$WF_HOME/manifest.json" '@.buildCode')"
	case "$OLD_CODE" in '' | *[!0-9]*) OLD_CODE=0 ;; esac
}

# 已装时按 buildCode 判断升级 / 重装 / 降级;$1 = quiet 时不打印结论
decide_version() {
	[ "$INSTALLED" = 1 ] || return 0
	if [ "$M_CODE" -gt "$OLD_CODE" ]; then
		[ "$1" = quiet ] || say "将从 $OLD_VERSION 升级到 $M_VERSION"
	elif [ "$M_CODE" -eq "$OLD_CODE" ]; then
		[ "$REINSTALL" = 1 ] || die 1 "已装的就是这个版本（${OLD_VERSION}，buildCode ${OLD_CODE}）；要重装请加 --reinstall"
		[ "$1" = quiet ] || say "将重装 $M_VERSION"
	else
		[ "$ALLOW_DOWNGRADE" = 1 ] ||
			die 1 "安装包 ${M_VERSION}（buildCode ${M_CODE}）比已装的 ${OLD_VERSION}（buildCode ${OLD_CODE}）旧；要降级请加 --allow-downgrade"
		[ "$1" = quiet ] || say "将从 $OLD_VERSION 降级到 $M_VERSION"
	fi
}

check_state() {
	case "$CMD:$STATE" in
	upgrade:absent | upgrade:leftover) die 1 "还没有安装 Wayfinder，请用 install" ;;
	upgrade:foreign) die 1 "$WF_HOME 不是 Wayfinder 的安装目录，不能升级" ;;
	install:foreign)
		[ "$FORCE" = 1 ] || die 1 "$WF_HOME 已存在，但不是 Wayfinder 的安装（没有 name 为 wayfinder 的 manifest.json）。确认可以挪走后加 --force，它会被整体挪到 $WF_HOME.bak.<时间>"
		;;
	esac
	if [ -n "$MIGRATE_FROM" ]; then
		[ "$STATE" != installed ] || die 2 "--migrate-from 只用于全新安装；已经装过时请停止服务后手动运行 wayfinder migrate-legacy"
		[ -e "$MIGRATE_FROM" ] || die 2 "--migrate-from 指定的路径不存在：$MIGRATE_FROM"
	fi
}

# 找安装包:--package 给的文件;否则本脚本所在目录(解开的安装包)或其中唯一的安装包
locate_package() {
	local here n=0 f
	if [ -n "$PKG" ]; then
		if [ ! -f "$PKG" ]; then
			err "找不到安装包文件：$PKG"
			offline_hint
			exit 1
		fi
		return 0
	fi
	here="$(cd "$(dirname "$0")" 2>/dev/null && pwd -P)"
	if [ "$here" = "$HOME_REAL" ] || [ "$here" = "$WF_HOME" ]; then
		err "请用 --package 指定新版安装包（已装目录里的 install.sh 只负责核对与交接）"
		offline_hint
		exit 2
	fi
	if [ -f "$here/manifest.json" ]; then
		SRCDIR="$here"
		return 0
	fi
	for f in "$here"/wayfinder-*-linux-amd64.tar.gz; do
		[ -f "$f" ] || continue
		n=$((n + 1))
		PKG="$f"
	done
	if [ "$n" != 1 ]; then
		err "请用 --package 指定安装包（本脚本所在目录 $here 里有 $n 个安装包）"
		offline_hint
		exit 2
	fi
}

# 外层校验:<安装包>.sha256 为 sha256sum 格式的一行,文件名须与安装包相同
verify_outer() {
	local p="$1" s="$1.sha256" want name got
	[ -f "$s" ] || die 1 "找不到校验文件 ${s}（须与安装包放在同一目录）"
	read -r want name <"$s"
	name="${name#\*}"
	case "$want" in
	'' | *[!0-9a-f]*) die 1 "校验文件 $s 的格式不对" ;;
	esac
	[ ${#want} = 64 ] || die 1 "校验文件 $s 的格式不对"
	[ "$name" = "${p##*/}" ] || die 1 "校验文件 $s 写的是 ${name}，不是 ${p##*/}"
	got="$(sha256sum "$p" 2>/dev/null | awk '{ print $1 }')"
	[ "$got" = "$want" ] || die 1 "安装包的 SHA-256 与 $s 不符：安装包损坏或被改动"
	say "外层校验通过：${p##*/}"
}

# 核对 tar 的条目(只允许唯一顶层目录下的普通文件与目录),先读 manifest 判断能否安装,再解到暂存目录
stage_tgz() {
	local p="$1"
	tar -tzf "$p" >"$STAGE/.list" 2>/dev/null || die 1 "$p 不是有效的 tar.gz"
	TOP="$(sed -n '1{s#/.*##;p;}' "$STAGE/.list")"
	case "$TOP" in
	wayfinder-*-linux-amd64) ;;
	*) die 1 "安装包的顶层目录「${TOP}」不是 wayfinder-<版本>-linux-amd64" ;;
	esac
	awk -v t="$TOP" '
		$0 != t && $0 != t "/" && index($0, t "/") != 1 { bad = 1 }
		("/" $0 "/") ~ /\/\.\.?\// { bad = 1 }
		END { exit bad }' "$STAGE/.list" || die 1 "安装包里有顶层目录以外的路径，或路径里带 . / .."
	tar -tvzf "$p" 2>/dev/null | awk '
		{ c = substr($0, 1, 1) }
		(c != "-" && c != "d") || index($0, " -> ") { bad = 1 }
		END { exit bad }' || die 1 "安装包里只能有普通文件与目录（不能有链接或设备文件）"
	tar -xzOf "$p" "$TOP/manifest.json" >"$STAGE/.manifest" 2>/dev/null || die 1 "安装包里没有 $TOP/manifest.json"
	check_manifest "$STAGE/.manifest" || exit 1
	[ "$TOP" = "wayfinder-$M_VERSION-linux-amd64" ] || die 1 "顶层目录 $TOP 与 manifest.version $M_VERSION 不符"
	check_space "$PARENT" "$M_BYTES" || exit 1
	read_installed
	decide_version quiet
	say "解包到暂存目录 $STAGE …"
	tar -xzf "$p" -C "$STAGE" 2>/dev/null || die 1 "解包失败（空间不足或安装包损坏）"
	cmp -s "$STAGE/.manifest" "$STAGE/$TOP/manifest.json" || die 1 "解包前后的 manifest.json 不一致"
}

# 不给 --package、本脚本所在目录就是解开的安装包时:复制到暂存目录再核对
stage_dir() {
	local d="$1"
	check_manifest "$d/manifest.json" || exit 1
	TOP="wayfinder-$M_VERSION-linux-amd64"
	check_space "$PARENT" "$M_BYTES" || exit 1
	read_installed
	decide_version quiet
	[ -z "$(find "$d" ! -type f ! -type d 2>/dev/null)" ] || die 1 "$d 里只能有普通文件与目录"
	say "复制到暂存目录 $STAGE …"
	if ! mkdir "$STAGE/$TOP" || ! cp -a "$d/." "$STAGE/$TOP/"; then
		die 1 "复制到暂存目录失败"
	fi
}

# 核对解开的安装包目录:SHA256SUMS 全过且没有清单外的文件、manifest、必需文件、冒烟
verify_dir() {
	local d="$1" f listed actual out kout
	if [ ! -f "$d/SHA256SUMS" ] || [ ! -f "$d/manifest.json" ]; then
		err "安装包里缺少 SHA256SUMS 或 manifest.json"
		return 1
	fi
	if [ -n "$(find "$d" ! -type f ! -type d 2>/dev/null)" ]; then
		err "安装包里只能有普通文件与目录"
		return 1
	fi
	if ! awk '
		!/^[0-9a-f]{64}  [A-Za-z0-9._+\/-]+$/ { bad = 1 }
		$2 == "SHA256SUMS" || $2 ~ /^\// || ("/" $2 "/") ~ /\/\.\.?\// { bad = 1 }
		END { exit bad }' "$d/SHA256SUMS"; then
		err "SHA256SUMS 的格式不对"
		return 1
	fi
	if ! (cd "$d" && sha256sum -c -s SHA256SUMS) 2>/dev/null; then
		err "SHA256SUMS 核对没有通过：安装包内容被改动或不完整"
		return 1
	fi
	listed="$(sed 's/^[0-9a-f]*  //' "$d/SHA256SUMS" | sort)"
	actual="$(cd "$d" && find . -type f ! -path ./SHA256SUMS | sed 's#^\./##' | sort)"
	if [ "$listed" != "$actual" ]; then
		err "安装包里有 SHA256SUMS 清单以外的文件"
		return 1
	fi
	check_manifest "$d/manifest.json" || return 1
	for f in bin/wayfinder bin/kernel install.sh files/etc/init.d/wayfinder files/etc/config/wayfinder share/licenses/LICENSE; do
		if [ ! -f "$d/$f" ]; then
			err "安装包里缺少 $f"
			return 1
		fi
	done
	for f in bin/wayfinder bin/kernel install.sh files/etc/init.d/wayfinder; do
		if [ ! -x "$d/$f" ]; then
			err "安装包里的 $f 没有可执行权限"
			return 1
		fi
	done
	out="$("$d/bin/wayfinder" version 2>/dev/null)"
	# shellcheck disable=SC2086 # 按空白拆出版本串
	set -- $out
	if [ "$1" != wayfinder ] || [ "$2" != "$M_VERSION" ]; then
		err "冒烟没有通过：bin/wayfinder version 打印「${out}」，与 manifest.version $M_VERSION 不符"
		return 1
	fi
	if ! kout="$("$d/bin/kernel" version 2>/dev/null)"; then
		err "冒烟没有通过：bin/kernel version 运行失败"
		return 1
	fi
	kout="$(printf '%s\n' "$kout" | head -n 1)"
	say "核对通过：wayfinder ${M_VERSION}（buildCode ${M_CODE}），$kout"
	return 0
}

# ---- 第一段:核对并解到暂存目录,再交给新版安装器 -------------------------------

phase1() {
	need_root
	check_platform
	lock_acquire
	set_traps
	STATE="$(classify_home)"
	check_state
	resolve_paths
	locate_package
	[ -z "$PKG" ] || verify_outer "$PKG"
	if [ ! -d "$PARENT" ]; then
		mkdir -p "$PARENT" || die 1 "无法创建 $PARENT"
		CREATED_PARENT="$PARENT"
	fi
	STAGE="$PARENT/.wayfinder-stage.$$"
	rm -rf "$STAGE"
	mkdir "$STAGE" || die 1 "无法创建暂存目录 $STAGE"
	[ -z "$CREATED_PARENT" ] || echo "$CREATED_PARENT" >"$STAGE/.created"
	if [ -n "$PKG" ]; then
		stage_tgz "$PKG"
	else
		stage_dir "$SRCDIR"
	fi
	verify_dir "$STAGE/$TOP" || exit 1
	say "交给 $M_VERSION 的安装器继续"
	# shellcheck disable=SC2093 # exec 失败时才会走到下一行
	exec /bin/sh "$STAGE/$TOP/install.sh" "$@" --staged "$STAGE/$TOP"
	die 1 "无法运行 $STAGE/$TOP/install.sh"
}

# ---- 第二段的前置检查 ----------------------------------------------------------

# 数字点分版本:$1 < $2 时返回 0
ver_lt() {
	local a="$1" b="$2" x y
	while [ -n "$a$b" ]; do
		x="${a%%.*}"
		y="${b%%.*}"
		if [ "$a" = "$x" ]; then a=""; else a="${a#*.}"; fi
		if [ "$b" = "$y" ]; then b=""; else b="${b#*.}"; fi
		x="${x:-0}"
		y="${y:-0}"
		case "$x$y" in *[!0-9]*) return 1 ;; esac
		[ "$x" -ge "$y" ] || return 0
		[ "$x" -eq "$y" ] || return 1
	done
	return 1
}

check_release() {
	local rel
	rel="$(sed -n "s/^DISTRIB_RELEASE=['\"]\{0,1\}\([^'\"]*\)['\"]\{0,1\}\$/\1/p" "$RELEASE_FILE" | head -n 1)"
	case "$rel" in
	'' | [Ss][Nn][Aa][Pp][Ss][Hh][Oo][Tt]*) return 0 ;;
	esac
	if [ -n "$M_MINOWRT" ] && ver_lt "$rel" "$M_MINOWRT"; then
		warn "OpenWrt $rel 低于安装包要求的 ${M_MINOWRT}，可能无法正常运行"
	fi
}

check_memory() {
	local kb
	kb="$(awk '/^MemTotal:/ { print $2; exit }' "$MEMINFO" 2>/dev/null)"
	case "$kb" in '' | *[!0-9]*) return 0 ;; esac
	# 1 GB 内存的设备 MemTotal 通常略低于 1024 MiB,按 960 MiB 判断
	[ "$kb" -ge 983040 ] || warn "内存约 $((kb / 1024)) MB，不足 1 GB，面板与内核可能运行吃力"
}

missing_required() {
	[ -c /dev/net/tun ] || [ -d /sys/module/tun ] || printf ' kmod-tun'
	command -v nft >/dev/null 2>&1 || printf ' nftables-json'
}

missing_optional() {
	ip -V 2>/dev/null | grep -q iproute2 || printf ' ip-full'
	[ -d /sys/module/veth ] || printf ' kmod-veth'
}

# TUN 与 nft 是必需依赖;ip-full、kmod-veth 只给诊断用。默认只列出缺什么与安装命令,--install-deps 才联网安装
check_deps() {
	local need opt pm="" cmd=""
	need="$(missing_required)"
	opt="$(missing_optional)"
	[ -n "$need$opt" ] || return 0
	if command -v opkg >/dev/null 2>&1; then
		pm=opkg
		cmd="opkg update && opkg install$need$opt"
	elif command -v apk >/dev/null 2>&1; then
		pm=apk
		cmd="apk update && apk add$need$opt"
	fi
	[ -z "$opt" ] || say "可选依赖（诊断用）没有装：$opt"
	[ -z "$need" ] || err "缺少必需的系统依赖：$need"
	if [ "$INSTALL_DEPS" = 1 ] && [ -n "$pm" ]; then
		say "按 --install-deps 联网安装：$cmd"
		# shellcheck disable=SC2086 # 包名列表
		if [ "$pm" = opkg ]; then
			run_prefixed opkg update && run_prefixed opkg install $need $opt
		else
			run_prefixed apk update && run_prefixed apk add $need $opt
		fi || warn "依赖安装命令没有全部成功"
		need="$(missing_required)"
		[ -z "$need" ] || die 1 "装完后仍缺少必需的系统依赖：$need"
	elif [ -n "$need" ]; then
		[ -z "$cmd" ] || say "安装命令：${cmd}（也可以在本安装器的参数里加 --install-deps）"
		exit 1
	elif [ -n "$cmd" ]; then
		say "需要时可运行：$cmd"
	fi
}

check_port() {
	local cur want
	cur="$(uci -q get wayfinder.main.port)"
	if [ "$STATE" = installed ]; then
		if [ -z "$PORT" ] || [ "$PORT" = "$cur" ]; then
			return 0
		fi
		want="$PORT"
	else
		want="${PORT:-$cur}"
		case "$want" in '' | *[!0-9]*) want=2026 ;; esac
	fi
	if port_in_use "$want"; then
		die 1 "端口 $want 已被占用，请用 --port 换一个"
	fi
}

check_snapshot_space() {
	local used avail dir
	[ "$STATE" != foreign ] && [ -d "$DATA_REAL" ] || return 0
	used="$(du -sk "$DATA_REAL" 2>/dev/null | awk '{ print $1 }')"
	dir="${DATA_REAL%/*}"
	avail="$(free_kb "${dir:-/}")"
	case "$used$avail" in '' | *[!0-9]*) return 0 ;; esac
	if [ "$avail" -lt $((used + 1024)) ]; then
		die 1 "${dir:-/} 所在分区放不下数据快照（约需 $(((used + 1024) / 1024)) MB）"
	fi
}

# ---- 第二段:换入,失败回退 ----------------------------------------------------

sys_list() {
	sed -n 's#^[0-9a-f]\{64\}  files/##p' "$1" | grep -v -x 'etc/config/wayfinder'
}

in_list() {
	case " $2 " in *" $1 "*) return 0 ;; esac
	return 1
}

# 记下系统文件 /$1 的原状(存在就复制到备份目录),供回退
backup_sys() {
	local rel="$1"
	if [ -e "/$rel" ] || [ -L "/$rel" ]; then
		mkdir -p "$OLD/sys/${rel%/*}" && cp -a "/$rel" "$OLD/sys/$rel" || return 1
		echo "1 $rel" >>"$OLD/sys.list"
	else
		echo "0 $rel" >>"$OLD/sys.list"
	fi
}

install_sys() {
	local rel="$1" dst="/$1"
	backup_sys "$rel" || return 1
	mkdir -p "${dst%/*}" || return 1
	cp -p "$SRC/files/$rel" "$dst.wf-new.$$" && mv -f "$dst.wf-new.$$" "$dst"
}

remove_sys() {
	backup_sys "$1" && rm -f "/$1"
}

snapshot_data() {
	HAD_DATA=1
	SNAP="${DATA_REAL%/*}/.wayfinder-data-snap.$$"
	[ "$(mount_point "$DATA_REAL")" != "$DATA_REAL" ] || DATA_IS_MP=1
	rm -rf "$SNAP"
	cp -a "$DATA_REAL" "$SNAP"
}

clear_dir() {
	local f
	for f in "$1"/* "$1"/.[!.]* "$1"/..?*; do
		[ -e "$f" ] || [ -L "$f" ] || continue
		rm -rf "$f" || return 1
	done
}

restore_data() {
	if [ "$HAD_DATA" = 0 ]; then
		[ "$CREATED_DATA" = 0 ] || rm -rf "$DATA_REAL"
		return 0
	fi
	[ -d "$SNAP" ] || return 1
	if [ "$DATA_IS_MP" = 1 ]; then
		clear_dir "$DATA_REAL" && cp -a "$SNAP/." "$DATA_REAL/" && rm -rf "$SNAP"
		return
	fi
	rm -rf "$DATA_REAL.wf-bad.$$"
	if [ -e "$DATA_REAL" ] || [ -L "$DATA_REAL" ]; then
		mv "$DATA_REAL" "$DATA_REAL.wf-bad.$$" || return 1
	fi
	mv "$SNAP" "$DATA_REAL" && rm -rf "$DATA_REAL.wf-bad.$$"
}

backup_uci() {
	[ -f "$WF_UCI" ] || return 0
	UCI_EXISTED=1
	cp -p "$WF_UCI" "$OLD/uci"
}

restore_uci() {
	uci -q revert wayfinder 2>/dev/null
	if [ "$UCI_EXISTED" = 1 ]; then
		cp -p "$OLD/uci" "$WF_UCI"
	else
		rm -f "$WF_UCI"
	fi
}

# 打印名为 lan 的防火墙区域的 uci 写法(@zone[N]),没有时返回非零(与 init 脚本里的 wf_lan_zone 相同)
lan_zone() {
	local i=0
	while uci -q get "firewall.@zone[$i]" >/dev/null; do
		if [ "$(uci -q get "firewall.@zone[$i].name")" = lan ]; then
			echo "@zone[$i]"
			return 0
		fi
		i=$((i + 1))
	done
	return 1
}

# 撤销 init 脚本登记进防火墙 lan 区域的 tun 网卡(wayfinder.main.firewall_device 记的那个)并删掉这条记录;
# 区域里有变化才 reload 防火墙。用户自己加进区域的网卡不动。firewall 或 wayfinder 的 uci 配置里有别人暂存而
# 未提交的改动时不改(uci commit 会把它们一起提交),返回非零。
firewall_unregister() {
	local z rec changed=0
	command -v uci >/dev/null 2>&1 || return 0
	rec="$(uci -q get wayfinder.main.firewall_device)"
	[ -n "$rec" ] || return 0
	if [ -n "$(uci -q changes firewall)$(uci -q changes wayfinder)" ]; then
		warn "防火墙或 wayfinder 的 uci 配置有暂存未提交的改动（uci changes），没有改动防火墙"
		return 1
	fi
	if z="$(lan_zone)"; then
		case " $(uci -q get "firewall.$z.device") " in
		*" $rec "*)
			if ! uci -q del_list "firewall.$z.device=$rec" || ! uci -q commit firewall; then
				uci -q revert firewall
				return 1
			fi
			changed=1
			;;
		esac
	fi
	uci -q delete wayfinder.main.firewall_device
	uci -q commit wayfinder
	[ "$changed" = 1 ] || return 0
	say "已从防火墙的 lan 区域删掉 tun 网卡 ${rec}，重新加载防火墙"
	[ ! -x /etc/init.d/firewall ] || /etc/init.d/firewall reload >/dev/null 2>&1
	return 0
}

# 保留用户改过的值,只补新增项;给了 --port 才改端口;全新安装时数据目录不在根文件系统上就写 data_mount
merge_uci() {
	local def="$SRC/files/etc/config" o v mp
	if [ ! -f "$WF_UCI" ]; then
		cp "$def/wayfinder" "$WF_UCI" && chmod 0644 "$WF_UCI" || return 1
	fi
	uci -q get wayfinder.main >/dev/null || uci set wayfinder.main=wayfinder || return 1
	# 先一次读出缺省值(之后的 uci set 会留下待提交的改动,不能再混着读);空值的项不补
	uci -c "$def" -q show wayfinder.main >"$OLD/uci-defaults" || return 1
	while IFS='=' read -r o v; do
		o="${o#wayfinder.main.}"
		case "$o" in '' | *[!A-Za-z0-9_]*) continue ;; esac
		v="${v#\'}"
		v="${v%\'}"
		[ -n "$v" ] || continue
		uci -q get "wayfinder.main.$o" >/dev/null && continue
		uci set "wayfinder.main.$o=$v" || return 1
		say "uci 补上新增项 $o=$v"
	done <"$OLD/uci-defaults"
	[ -z "$PORT" ] || uci set "wayfinder.main.port=$PORT" || return 1
	if [ "$1" = 1 ]; then
		mp="$(mount_point "$DATA_REAL")"
		if [ -n "$mp" ] && [ "$mp" != / ]; then
			uci set "wayfinder.main.data_mount=$mp" || return 1
			say "数据目录在挂载点 $mp 上，已写入 uci 的 data_mount（开机时先等它挂上再启动面板）"
		fi
	fi
	uci commit wayfinder
}

# 清 LuCI 缓存;$1 = 1 时 ACL 有变化,重载 rpcd(它收到 SIGHUP 后重新启动、重读 ACL 并保留会话)
refresh_luci() {
	rm -f /tmp/luci-indexcache* 2>/dev/null
	rm -rf /tmp/luci-modulecache 2>/dev/null
	if [ "$1" = 1 ] && [ -x /etc/init.d/rpcd ]; then
		/etc/init.d/rpcd reload >/dev/null 2>&1 && say "ACL 有变化，已重载 rpcd"
	fi
}

run_migrate() {
	local out last reason
	say "首次启动前从 $MIGRATE_FROM 迁移旧数据…"
	out="$("$WF_HOME/bin/wayfinder" migrate-legacy --data "$WF_HOME/data" "$MIGRATE_FROM" 2>"$OLD/migrate.err")"
	[ -z "$out" ] || printf '%s\n' "$out" | sed 's/^/[wayfinder]   /'
	last="$(printf '%s\n' "$out" | tail -n 1)"
	case "$last" in
	'RESULT ok '*)
		say "迁移完成：${last#RESULT ok }"
		return 0
		;;
	'RESULT fail '*) reason="${last#RESULT fail }" ;;
	*) reason="$(tail -n 1 "$OLD/migrate.err" 2>/dev/null)" ;;
	esac
	MIGRATE_RC=3
	warn "迁移没有成功（${reason:-原因不明}），安装照常继续。之后可以手动重试："
	say "  /etc/init.d/wayfinder stop"
	say "  $WF_HOME/bin/wayfinder migrate-legacy --data $WF_HOME/data '$MIGRATE_FROM'"
	say "  /etc/init.d/wayfinder start"
}

manual_steps() {
	say "现状：旧版本的程序文件、系统文件与配置备份在 $OLD"
	[ -z "$SNAP" ] || say "      数据快照在 $SNAP"
	[ -z "$FOREIGN_BAK" ] || say "      原有的目录在 $FOREIGN_BAK"
	say "手动恢复："
	say "  1. /etc/init.d/wayfinder stop"
	say "  2. 把 $OLD 里的 bin、share、install.sh、manifest.json、SHA256SUMS 放回 $HOME_REAL"
	say "  3. 按 $OLD/sys.list 把 $OLD/sys/ 下的文件放回 / 下同样的位置（标 0 的是新装的，删掉）"
	[ -z "$SNAP" ] || say "  4. 用 $SNAP 换回数据目录 $DATA_REAL"
	say "  5. 有 $OLD/uci 时把它复制回 /etc/config/wayfinder，然后 /etc/init.d/wayfinder start"
}

rollback_tx() {
	local ok=1 x e rel port
	trap '' INT TERM HUP
	TX=0
	say "回退到安装前的状态…"
	stop_all || ok=0
	if [ -f "$OLD/prog.list" ]; then
		while read -r x; do
			[ -n "$x" ] || continue
			rm -rf "${HOME_REAL:?}/$x"
			if [ -e "$OLD/$x" ]; then
				mv "$OLD/$x" "$HOME_REAL/$x" || ok=0
			fi
		done <"$OLD/prog.list"
	fi
	if [ -f "$OLD/sys.list" ]; then
		while read -r e rel; do
			[ -n "$rel" ] || continue
			rm -f "/$rel"
			if [ "$e" = 1 ]; then
				cp -a "$OLD/sys/$rel" "/$rel" || ok=0
			else
				rmdir "/${rel%/*}" 2>/dev/null
			fi
		done <"$OLD/sys.list"
	fi
	# 新版的 init 改了防火墙登记(如全新安装时登记了 tun 网卡)才撤销;原版本起来后由它自己的 init 重新登记
	if [ "$(uci -q get wayfinder.main.firewall_device)" != "$FW_DEV0" ]; then
		firewall_unregister || warn "没能撤销防火墙 lan 区域里登记的 tun 网卡，请在防火墙设置里手动删掉"
	fi
	restore_uci || ok=0
	restore_data || ok=0
	[ "$CREATED_HOME" = 0 ] || rm -rf "$WF_HOME"
	if [ -n "$FOREIGN_BAK" ]; then
		mv "$FOREIGN_BAK" "$WF_HOME" || ok=0
	fi
	if [ -x "$WF_INIT" ]; then
		"$WF_INIT" disable >/dev/null 2>&1
		if [ "$WAS_ENABLED" = 1 ]; then
			"$WF_INIT" enable >/dev/null 2>&1 || ok=0
		fi
	else
		rm -f /etc/rc.d/S??wayfinder /etc/rc.d/K??wayfinder
	fi
	refresh_luci "$ACL_CHANGED"
	if [ "$WAS_RUNNING" = 1 ]; then
		port="$(uci -q get wayfinder.main.port)"
		"$WF_INIT" start >/dev/null 2>&1
		if wait_health "${port:-2026}" "$HEALTH_WAIT"; then
			say "原版本已重新启动，健康检查通过"
		else
			err "原版本重新启动后健康检查没有通过"
			ok=0
		fi
	fi
	if [ "$ok" = 1 ]; then
		rm -rf "$OLD"
		if [ -n "$OLD_VERSION" ]; then
			say "已回退，仍是原来的 $OLD_VERSION"
		else
			say "已回退，系统保持安装前的状态"
		fi
		ROLLBACK_RC=1
	else
		err "回退没有完全成功，需要手动处理"
		manual_steps
		ROLLBACK_RC=4
	fi
}

tx_fail() {
	err "$1"
	rollback_tx
	exit "$ROLLBACK_RC"
}

summary() {
	local port ip
	port="$(uci -q get wayfinder.main.port)"
	ip="$(uci -q get network.lan.ipaddr)"
	ip="${ip%%/*}"
	if [ "$1" = 1 ]; then
		say "安装完成：Wayfinder（寻路）${M_VERSION}（buildCode ${M_CODE}）"
	else
		say "升级完成：Wayfinder（寻路）${M_VERSION}（buildCode ${M_CODE}）"
	fi
	say "访问地址：http://${ip:-<路由器地址>}:${port:-2026}/"
	say "查看状态：sh $WF_HOME/install.sh status"
	say "升级：把新版的三个文件放到同一目录，运行 sh $WF_HOME/install.sh upgrade --package <安装包>"
	say "卸载：sh $WF_HOME/install.sh uninstall（保留数据与设置；加 --purge 一并删除）"
}

transact() {
	local fresh=0 x rel port enabled new_sys old_sys=""
	if strict_protected && [ ! -x "$SRC/files/etc/init.d/wayfinder-strict" ]; then
		die 1 "仍有严格代理设备；先显式解除或替换防护，不能装入缺少独立开机阻断的版本"
	fi
	[ "$STATE" = installed ] || fresh=1
	# 升级后是否重启,取决于升级前面板是否真的在运行(进程在),而不只是 procd 里登记过
	if [ -n "$(svc_pid)" ] || [ -n "$(wf_pids)" ]; then
		WAS_RUNNING=1
	fi
	! rc_enabled || WAS_ENABLED=1
	FW_DEV0="$(uci -q get wayfinder.main.firewall_device)"
	OLD="$PARENT/.wayfinder-old.$$"
	rm -rf "$OLD"
	mkdir -p "$OLD/sys" || die 1 "无法创建备份目录 $OLD"
	: >"$OLD/prog.list"
	: >"$OLD/sys.list"
	TX=1
	if [ "$fresh" = 0 ] || [ -n "$(wf_pids)" ]; then
		say "停止服务…"
		stop_all || tx_fail "面板或内核进程没有退出"
	fi
	if [ "$STATE" != foreign ] && [ -d "$DATA_REAL" ]; then
		say "给数据目录 $DATA_REAL 做快照…"
		snapshot_data || tx_fail "数据快照失败"
	fi
	backup_uci || tx_fail "备份 /etc/config/wayfinder 失败"
	if [ "$STATE" = foreign ]; then
		x="$WF_HOME.bak.$(date +%Y%m%d%H%M%S)"
		mv "$WF_HOME" "$x" || tx_fail "无法把 $WF_HOME 挪到 $x"
		FOREIGN_BAK="$x"
		say "已把原有的 $WF_HOME 整体挪到 $FOREIGN_BAK"
	fi
	if [ ! -d "$HOME_REAL" ]; then
		mkdir -p "$HOME_REAL" || tx_fail "无法创建 $HOME_REAL"
		CREATED_HOME=1
	fi
	say "换入程序文件…"
	for x in $PROG_ITEMS; do
		if [ -e "$HOME_REAL/$x" ]; then
			mv "$HOME_REAL/$x" "$OLD/$x" || tx_fail "无法移走旧的 $HOME_REAL/$x"
		fi
		# 旧文件已移进备份目录后才记下,回退时只动记下的条目
		echo "$x" >>"$OLD/prog.list"
		mv "$SRC/$x" "$HOME_REAL/$x" || tx_fail "无法放入新的 $HOME_REAL/$x"
	done
	if [ ! -d "$DATA_REAL" ]; then
		CREATED_DATA=1
		if ! mkdir -p "$DATA_REAL" || ! chmod 0700 "$DATA_REAL"; then
			tx_fail "无法创建数据目录 $DATA_REAL"
		fi
	fi
	say "安装系统文件…"
	new_sys="$(sys_list "$HOME_REAL/SHA256SUMS" | tr '\n' ' ')"
	[ ! -f "$OLD/SHA256SUMS" ] || old_sys="$(sys_list "$OLD/SHA256SUMS" | tr '\n' ' ')"
	for rel in $new_sys; do
		if [ "$rel" = "$ACL_REL" ] && ! cmp -s "$SRC/files/$rel" "/$rel"; then
			ACL_CHANGED=1
		fi
		install_sys "$rel" || tx_fail "无法写入 /$rel"
	done
	for rel in $old_sys; do
		! in_list "$rel" "$new_sys" || continue
		[ "$rel" != "$ACL_REL" ] || ACL_CHANGED=1
		remove_sys "$rel" || tx_fail "无法删除旧版本的 /$rel"
	done
	backup_sys "${WF_LINK#/}" || tx_fail "备份 $WF_LINK 失败"
	ln -sf "$WF_HOME/bin/wayfinder" "$WF_LINK" || tx_fail "无法创建 $WF_LINK"
	merge_uci "$fresh" || tx_fail "写 /etc/config/wayfinder 失败"
	"$WF_INIT" disable >/dev/null 2>&1
	if [ "$fresh" = 1 ] || [ "$WAS_ENABLED" = 1 ]; then
		"$WF_INIT" enable >/dev/null 2>&1 || tx_fail "设开机自启失败"
	fi
	refresh_luci "$ACL_CHANGED"
	[ -z "$MIGRATE_FROM" ] || run_migrate
	port="$(uci -q get wayfinder.main.port)"
	enabled="$(uci -q get wayfinder.main.enabled)"
	if [ "$fresh" = 0 ] && [ "$WAS_RUNNING" = 0 ]; then
		say "升级前服务没有运行，升级后保持停止（需要时运行 /etc/init.d/wayfinder start）"
	elif [ "$enabled" != 1 ]; then
		warn "uci 里 wayfinder.main.enabled 不是 1，不启动服务"
	else
		say "启动服务，等健康检查（最多 $HEALTH_WAIT 秒）…"
		"$WF_INIT" start >/dev/null 2>&1
		wait_health "${port:-2026}" "$HEALTH_WAIT" ||
			tx_fail "$HEALTH_WAIT 秒内健康检查没有通过（http://127.0.0.1:${port:-2026}${HEALTH_PATH}），日志见 logread -e wayfinder"
		say "健康检查通过"
	fi
	TX=0
	rm -rf "$OLD" "$SNAP" "$STAGE"
	STAGE=""
	summary "$fresh"
	[ "$MIGRATE_RC" = 0 ] || exit 3
	exit 0
}

phase2() {
	local created
	SRC="$STAGED"
	need_root
	check_platform
	lock_acquire
	set_traps
	case "$SRC" in /*) ;; *) die 2 "--staged 须为绝对路径" ;; esac
	[ -f "$SRC/manifest.json" ] || die 1 "$SRC 不是解开的安装包"
	STATE="$(classify_home)"
	resolve_paths
	case "${SRC%/*}" in
	"$PARENT"/.wayfinder-stage.*)
		STAGE="${SRC%/*}"
		created="$(cat "$STAGE/.created" 2>/dev/null)"
		[ "$created" != "$PARENT" ] || CREATED_PARENT="$PARENT"
		;;
	esac
	check_state
	verify_dir "$SRC" || exit 1
	read_installed
	decide_version
	check_release
	check_memory
	check_deps
	check_port
	check_snapshot_space
	transact
}

# ---- 卸载与状态 ----------------------------------------------------------------

clean_nft() {
	local kw fam name
	command -v nft >/dev/null 2>&1 || return 0
	nft list tables 2>/dev/null | while read -r kw fam name; do
		[ "$kw" = table ] || continue
		case "$name" in
		*wayfinder*) nft delete table "$fam" "$name" 2>/dev/null && say "已删除残留的 nft 表 $fam $name" ;;
		esac
	done
}

purge_data() {
	if [ -e "$DATA_REAL" ]; then
		if [ "$(mount_point "$DATA_REAL")" = "$DATA_REAL" ]; then
			warn "数据目录 $DATA_REAL 是一个挂载点，没有删除；需要时请手动清理"
		elif rm -rf "$DATA_REAL"; then
			say "已删除数据目录 $DATA_REAL"
		fi
	fi
	[ ! -L "$WF_HOME/data" ] || rm -f "$WF_HOME/data"
	uci -q revert wayfinder 2>/dev/null
	if [ -f "$WF_UCI" ] && rm -f "$WF_UCI"; then
		say "已删除 /etc/config/wayfinder"
	fi
	rmdir "$HOME_REAL" 2>/dev/null
	if [ -L "$WF_HOME" ] && [ ! -e "$HOME_REAL" ]; then
		rm -f "$WF_HOME"
	fi
}

strict_protected() {
	[ -e "$WF_STRICT_FILE" ] || return 1
	! grep -Fqx '# wayfinder strict guard v1 []' "$WF_STRICT_FILE"
}

do_uninstall() {
	local rel x acl=0 sys
	need_root
	lock_acquire
	set_traps
	STATE="$(classify_home)"
	resolve_paths
	[ "$STATE" != foreign ] || die 1 "$WF_HOME 不是 Wayfinder 的安装目录，不卸载"
	if [ "$STATE" = absent ] && [ ! -e "$WF_INIT" ] && [ ! -f "$WF_UCI" ]; then
		say "没有发现已安装的 Wayfinder"
		exit 0
	fi
	strict_protected && die 1 "仍有严格代理设备；请先显式解除或替换防护，再卸载"
	[ ! -x "$WF_STRICT_INIT" ] || "$WF_STRICT_INIT" disable >/dev/null 2>&1
	say "停止服务并关闭开机自启…"
	stop_all || die 1 "面板或内核进程没有退出，卸载中止（什么都没删）"
	[ ! -x "$WF_INIT" ] || "$WF_INIT" disable >/dev/null 2>&1
	rm -f /etc/rc.d/S??wayfinder /etc/rc.d/K??wayfinder
	sys="$SYS_KNOWN"
	[ ! -f "$HOME_REAL/SHA256SUMS" ] || sys="$(sys_list "$HOME_REAL/SHA256SUMS" | tr '\n' ' ') $sys"
	for rel in $sys; do
		[ -e "/$rel" ] || [ -L "/$rel" ] || continue
		rm -f "/$rel" || die 1 "无法删除 /$rel"
		say "已删除 /$rel"
		[ "$rel" != "$ACL_REL" ] || acl=1
	done
	rmdir /www/luci-static/resources/view/wayfinder 2>/dev/null
	case "$(readlink "$WF_LINK" 2>/dev/null)" in
	"$WF_HOME"/* | "$HOME_REAL"/*) rm -f "$WF_LINK" && say "已删除 $WF_LINK" ;;
	esac
	for x in $PROG_ITEMS; do
		rm -rf "${HOME_REAL:?}/$x"
	done
	say "已删除 $HOME_REAL 下的程序文件"
	rm -rf "$WF_RUN"
	refresh_luci "$acl"
	clean_nft
	firewall_unregister || warn "没能删掉防火墙 lan 区域里登记的 tun 网卡，请在防火墙设置里手动删掉"
	if [ "$PURGE" = 1 ]; then
		purge_data
	else
		say "保留了数据目录 $WF_HOME/data 与配置 /etc/config/wayfinder，重新安装后数据还在（加 --purge 可一并删除）"
	fi
	say "卸载完成"
	exit 0
}

do_status() {
	local pid port mp dm f="$WF_HOME/manifest.json"
	STATE="$(classify_home)"
	resolve_paths
	if [ "$STATE" != installed ]; then
		say "没有安装 Wayfinder（$WF_HOME:${STATE}）"
		exit 1
	fi
	say "已装版本：$(mf "$f" '@.version')（buildCode $(mf "$f" '@.buildCode')，内核 $(mf "$f" '@.kernel.version')）"
	pid="$(svc_pid)"
	if [ -n "$pid" ]; then
		say "服务：运行中（PID ${pid}）"
	else
		say "服务：未运行"
	fi
	if rc_enabled; then
		say "开机自启：已开启"
	else
		say "开机自启：未开启"
	fi
	port="$(uci -q get wayfinder.main.port)"
	port="${port:-2026}"
	say "端口：$port"
	mp="$(mount_point "$DATA_REAL")"
	dm="$(uci -q get wayfinder.main.data_mount)"
	say "数据目录：${DATA_REAL}（所在挂载点 ${mp:-?}${dm:+；配置的数据盘 $dm}）"
	if health_ok "$port"; then
		say "健康检查：通过（http://127.0.0.1:$port${HEALTH_PATH}）"
	else
		say "健康检查：没有通过"
	fi
	exit 0
}

# ---- 入口 --------------------------------------------------------------------

parse_args "$@"
case "$CMD" in
help)
	usage
	exit 0
	;;
status) do_status ;;
uninstall) do_uninstall ;;
*)
	if [ -n "$STAGED" ]; then
		phase2
	else
		phase1 "$@"
	fi
	;;
esac
