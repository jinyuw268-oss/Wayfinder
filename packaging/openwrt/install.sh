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
OLD="" SNAP="" SNAP_DIR="" DATA_BAD_DIR="" DATA_MOUNT="" DATA_IS_MP=0
DATA_ORIGINAL=unknown DATA_BACKUP=none DATA_TOUCHED=0 DATA_CREATED=0
UCI_ORIGINAL=unknown UCI_BACKUP=none UCI_TOUCHED=0 UCI_CREATED=0
PHONE_INSTALL=0
# 只在事务前确认一次，之后不随 UCI_FILE_EXPECTED 变化。
UCI_INITIAL_STATE=unknown UCI_INITIAL_FINGERPRINT=""
UCI_OWNER=none UCI_FILE_EXPECTED="" UCI_PENDING_EXPECTED="" UCI_PENDING_BYTES=""
UCI_QUERY=unknown UCI_DECISION="" UCI_OPAQUE_EXPECTED=""
SAFE06_CAPTURED=0 SAFE06_MOUNT_FAILED=0 SAFE06_CFG_USED=0
SAFE06_CFG_INDEX="" SAFE06_CFG_KIND=unknown SAFE06_CFG_VALUE="" SAFE06_CFG_FINGERPRINT=""
SAFE06_BASE_HOME="" SAFE06_BASE_HOME_LINK=unknown SAFE06_BASE_DATA="" SAFE06_BASE_LINK=unknown SAFE06_BASE_EXISTS=unknown
SAFE06_BASE_MOUNT="" SAFE06_BASE_MP=unknown SAFE06_BASE_PARENT="" SAFE06_BASE_PARENT_MOUNT="" SAFE06_BASE_CFG_MOUNT=""
SAFE06_NOW_HOME="" SAFE06_NOW_HOME_LINK=unknown SAFE06_NOW_DATA="" SAFE06_NOW_LINK=unknown SAFE06_NOW_EXISTS=unknown
SAFE06_NOW_MOUNT="" SAFE06_NOW_MP=unknown SAFE06_NOW_PARENT="" SAFE06_NOW_PARENT_MOUNT="" SAFE06_NOW_CFG_MOUNT=""
CREATED_HOME=0 HOME_CREATE_INTENT=0 FOREIGN_BAK="" FOREIGN_MOVE_INTENT=0
SERVICE_TOUCHED=0 AUTOSTART_TOUCHED=0 PROG_PENDING=0
SYS_PENDING=0 SYS_PLAN_READY=0 J_PARENT_TOUCHED=0
J_PROG_ROWS="" J_SYS_ROWS="" J_PROG_DONE="" J_SYS_DONE="" J_SYS_EXPECTED="" J_OLD_SUM_ORIGINAL=unknown
J_KIND="" J_PATH="" J_STAGE="" J_ORIGINAL=unknown J_BACKUP=none J_INTENT=0 J_CREATED=0 J_CONFIRMED=0 J_OLD_TYPE=unknown J_NEW_TYPE=unknown
WAS_RUNNING=0 WAS_ENABLED=unknown ACL_CHANGED=0 MIGRATE_RC=0 ROLLBACK_RC=1 FW_DEV0=""
AUTOSTART_ACTIONS=unconfirmed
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

# 事务纯判定：仅接收符号原态/动作结果。status 与卸载仍使用原 rc_enabled。
tx_autostart_target() {
	case "$1:$2" in
	1:0 | 1:1 | 0:1) printf '%s\n' 1 ;;
	0:0) printf '%s\n' 0 ;;
	*) printf '%s\n' manual ;;
	esac
}

# 参数三：forward 是计划申请动作（入口恒 1），rollback 是实际 AUTOSTART_TOUCHED。
# 计划未申请不放行；实际触及只在调用 disable 前登记。
tx_autostart_plan() {
	case "$1:$2:$3:$4:$5:$6" in
	forward:1:1:[01]:yes:[01] | rollback:1:1:[01]:yes:[01]) printf '%s\n' apply ;;
	rollback:1:0:0:yes:0 | rollback:1:0:0:no:0 | rollback:1:0:1:yes:1) printf '%s\n' keep ;;
	rollback:1:1:0:no:[01]) printf '%s\n' clear_links ;;
	*) printf '%s\n' manual ;;
	esac
}

tx_autostart_finish() {
	case "$1:$2:$3:$4" in
	1:0:confirmed:0 | 1:0:not_required:0 | 1:1:confirmed:1 | 1:1:not_required:1) printf '%s\n' continue ;;
	*) printf '%s\n' manual ;;
	esac
}

# 已确认读取成功且非空，才能得出启用或禁用；失败和空值均未知。
tx_enabled_signal() {
	case "$1:$2" in
	ok:one) printf '%s\n' 1 ;;
	ok:other) printf '%s\n' 0 ;;
	*) printf '%s\n' unknown ;;
	esac
}

tx_start_plan() {
	case "$1:$2:$3:$4:$5:$6" in
	forward:1:0:0:[01]:[01] | forward:1:[01]:[01]:0:[01]) printf '%s\n' skip ;;
	forward:1:1:[01]:1:[01] | forward:1:0:1:1:[01]) printf '%s\n' start ;;
	rollback:1:na:1:na:1) printf '%s\n' start ;;
	rollback:1:na:0:na:[01] | rollback:1:na:[01]:na:0) printf '%s\n' skip ;;
	*) printf '%s\n' manual ;;
	esac
}

tx_service_finish() {
	case "$1:$2:$3:$4:$5" in
	1:skip:na:na:continue | 1:start:ok:ok:continue) printf '%s\n' cleanup ;;
	*) printf '%s\n' manual ;;
	esac
}

# 确认本服务的既有 S/K 启停链接。只接受原 init 路径或标准相对链接。
tx_owned_rc_link() {
	local target
	[ -L "$1" ] || return 1
	target="$(readlink "$1")" || return 1
	case "$target" in
	"$WF_INIT" | ../init.d/wayfinder) return 0 ;;
	*) return 1 ;;
	esac
}

tx_autostart_state() {
	local l enabled=0
	if ! { [ -d /etc/rc.d ] && [ -r /etc/rc.d ] && [ -x /etc/rc.d ] &&
		ls -a /etc/rc.d >/dev/null 2>&1; }; then
		printf '%s\n' unknown
		return
	fi
	for l in /etc/rc.d/S[0-9][0-9]wayfinder /etc/rc.d/K[0-9][0-9]wayfinder; do
		[ -e "$l" ] || [ -L "$l" ] || continue
		if ! tx_owned_rc_link "$l"; then
			printf '%s\n' unknown
			return
		fi
		case "$l" in /etc/rc.d/S[0-9][0-9]wayfinder) enabled=1 ;; esac
	done
	printf '%s\n' "$enabled"
}

# 仅用于回退到原关闭且无可用 init 的分支，拒绝处理来源不明的对象。
tx_clear_owned_rc_links() {
	local l
	case "$(tx_autostart_state)" in 0 | 1) ;; *) return 1 ;; esac
	for l in /etc/rc.d/S[0-9][0-9]wayfinder /etc/rc.d/K[0-9][0-9]wayfinder; do
		[ -e "$l" ] || [ -L "$l" ] || continue
		tx_owned_rc_link "$l" || return 1
		rm -f "$l" || return 1
		[ ! -e "$l" ] && [ ! -L "$l" ] || return 1
	done
	[ "$(tx_autostart_state)" = 0 ]
}

tx_apply_autostart() {
	local phase="$1" prior_ok="$2" planned_or_touched="$3" target="$4" init=unknown current plan
	AUTOSTART_ACTIONS=unconfirmed
	if [ -f "$WF_INIT" ] && [ -x "$WF_INIT" ]; then
		init=yes
	elif confirmed_absent "$WF_INIT"; then
		init=no
	fi
	current="$(tx_autostart_state)"
	plan="$(tx_autostart_plan "$phase" "$prior_ok" "$planned_or_touched" "$target" "$init" "$current")"
	case "$plan" in
	keep) AUTOSTART_ACTIONS=not_required ;;
	apply)
		[ "$phase" != forward ] || AUTOSTART_TOUCHED=1
		"$WF_INIT" disable >/dev/null 2>&1 || return 1
		if [ "$target" = 1 ]; then
			"$WF_INIT" enable >/dev/null 2>&1 || return 1
		fi
		AUTOSTART_ACTIONS=confirmed ;;
	clear_links)
		tx_clear_owned_rc_links || return 1
		AUTOSTART_ACTIONS=confirmed ;;
	*) return 1 ;;
	esac
	[ "$(tx_autostart_finish "$prior_ok" "$target" "$AUTOSTART_ACTIONS" "$(tx_autostart_state)")" = continue ]
}


# 停服务并确认面板与内核进程都已退出:先交给 init(procd)停,剩下的先 TERM、后 KILL
stop_all() {
	local i=0 pids stop_rc=0
	phone_control guard || return 1
	[ ! -x "$WF_INIT" ] || "$WF_INIT" stop >/dev/null 2>&1 || stop_rc=$?
	if svc_registered; then
		ubus call service delete '{"name":"wayfinder"}' >/dev/null 2>&1
	fi
	while :; do
		pids="$(wf_pids)"
		if [ -z "$pids" ]; then
			phone_control stopped "$stop_rc"
			return $?
		fi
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

# 纯值判定：表状态、记录态、原态、备份态、写意图、新件归属、单步确认。
journal_restore_action() {
	case "$1:$2:$3:$4:$5:$6:$7" in
	empty:untouched:unknown:none:0:0:1 | complete:untouched:unknown:none:0:0:1) printf '%s\n' keep ;;
	complete:recorded:present:ready:0:0:1 | complete:recorded:absent:none:0:0:1) printf '%s\n' keep ;;
	complete:recorded:present:ready:1:0:1) printf '%s\n' restore ;;
	complete:recorded:absent:none:1:1:1) printf '%s\n' remove_created ;;
	*) printf '%s\n' manual ;;
	esac
}

# 缺失需由可访问祖先确认；仅用于本轮已经过路径范围校验的对象。
journal_absent() {
	local p="$1" parent
	[ ! -e "$p" ] && [ ! -L "$p" ] || return 1
	parent="${p%/*}"
	[ -n "$parent" ] || parent=/
	while [ ! -e "$parent" ] && [ ! -L "$parent" ]; do
		[ "$parent" != / ] || return 1
		parent="${parent%/*}"
		[ -n "$parent" ] || parent=/
	done
	[ -d "$parent" ] && [ -r "$parent" ] && [ -x "$parent" ]
}

# 程序支持普通文件、目录及既有链接；系统文件仅支持普通文件或链接。
journal_type() {
	if [ -L "$2" ]; then printf '%s\n' link
	elif [ -f "$2" ]; then printf '%s\n' file
	elif [ "$1" = prog ] && [ -d "$2" ]; then printf '%s\n' dir
	elif journal_absent "$2"; then printf '%s\n' absent
	else printf '%s\n' unknown
	fi
}

journal_same_object() {
	local kind="$1" a b
	[ "$(journal_type "$kind" "$2")" = "$4" ] &&
		[ "$(journal_type "$kind" "$3")" = "$4" ] || return 1
	case "$4" in
	file) cmp -s "$2" "$3" ;;
	link)
		a="$(readlink "$2" && printf '.')" && b="$(readlink "$3" && printf '.')" && [ "$a" = "$b" ]
		;;
	dir) [ "$kind" = prog ] ;;
	*) return 1 ;;
	esac
}

# 只有独占事务目录内的两个空表都建立后才能进入事务。
journal_init() {
	[ -n "$OLD" ] && [ -d "$OLD" ] && [ ! -L "$OLD" ] || return 1
	( set -C; : >"$OLD/prog.list" ) 2>/dev/null &&
		( set -C; : >"$OLD/sys.list" ) 2>/dev/null || return 1
	J_PROG_ROWS="" J_SYS_ROWS="" J_PROG_DONE="" J_SYS_DONE="" J_SYS_EXPECTED=""
	PROG_PENDING=0 SYS_PENDING=0 SYS_PLAN_READY=0 J_PARENT_TOUCHED=0 J_OLD_SUM_ORIGINAL=unknown
}

# 任何未完成步骤均保留待决状态；只有完成记录和内存账本一致才清除。
journal_begin() {
	[ "$PROG_PENDING:$SYS_PENDING" = 0:0 ] || return 1
	case "$1" in
	prog)
		in_list "$2" "$PROG_ITEMS" && ! in_list "$2" "$J_PROG_DONE" || return 1
		PROG_PENDING=1 ;;
	sys)
		[ "$SYS_PLAN_READY" = 1 ] && in_list "$2" "$J_SYS_EXPECTED" && ! in_list "$2" "$J_SYS_DONE" || return 1
		SYS_PENDING=1 ;;
	*) return 1 ;;
	esac
	J_KIND="$1" J_PATH="$2" J_STAGE=observe
	J_ORIGINAL=unknown J_BACKUP=none J_INTENT=0 J_CREATED=0 J_CONFIRMED=0 J_OLD_TYPE=unknown J_NEW_TYPE=unknown
}

journal_observe() {
	J_OLD_TYPE="$(journal_type "$J_KIND" "$1")"
	case "$J_OLD_TYPE" in
	file | link | dir) J_ORIGINAL=present ;;
	absent) J_ORIGINAL=absent ;;
	*) return 1 ;;
	esac
}

# 一条完成记录：原态、备份态、写意图、新件归属、单步确认、原/后类型、路径。
# 不用空备份位置推定原本不存在。内存账本、完成路径和磁盘字节须彼此匹配。
journal_commit() {
	local row
	[ "$J_CONFIRMED" = 1 ] &&
		[ "$(journal_restore_action complete recorded "$J_ORIGINAL" "$J_BACKUP" "$J_INTENT" "$J_CREATED" "$J_CONFIRMED")" != manual ] || return 1
	row="$J_ORIGINAL $J_BACKUP $J_INTENT $J_CREATED $J_CONFIRMED $J_OLD_TYPE $J_NEW_TYPE $J_PATH"
	J_STAGE=record
	case "$J_KIND" in
	prog)
		[ -f "$OLD/prog.list" ] && [ ! -L "$OLD/prog.list" ] &&
			printf '%s\n' "$row" >>"$OLD/prog.list" || return 1
		if [ -n "$J_PROG_ROWS" ]; then J_PROG_ROWS="$J_PROG_ROWS
$row"; else J_PROG_ROWS="$row"; fi
		J_PROG_DONE="$J_PROG_DONE $J_PATH"
		[ "$J_PATH" != SHA256SUMS ] || J_OLD_SUM_ORIGINAL="$J_ORIGINAL"
		PROG_PENDING=0 ;;
	sys)
		[ -f "$OLD/sys.list" ] && [ ! -L "$OLD/sys.list" ] &&
			printf '%s\n' "$row" >>"$OLD/sys.list" || return 1
		if [ -n "$J_SYS_ROWS" ]; then J_SYS_ROWS="$J_SYS_ROWS
$row"; else J_SYS_ROWS="$row"; fi
		J_SYS_DONE="$J_SYS_DONE $J_PATH"
		SYS_PENDING=0 ;;
	*) return 1 ;;
	esac
	J_KIND="" J_PATH="" J_STAGE=""
}

journal_program_replace() {
	local name="$1" dst="$HOME_REAL/$1" bak="$OLD/$1" src="$SRC/$1" wanted
	journal_begin prog "$name" && journal_observe "$dst" || return 1
	wanted="$(journal_type prog "$src")"
	case "$wanted" in dir | file) ;; *) return 1 ;; esac
	if [ "$J_ORIGINAL" = present ]; then
		# 原件移出本身是写入；备份发布前的任何一步不确认都人工处理。
		journal_absent "$bak" || return 1
		J_STAGE=move_original J_BACKUP=copying J_INTENT=1
		mv "$dst" "$bak" &&
			[ "$(journal_type prog "$bak")" = "$J_OLD_TYPE" ] &&
			journal_absent "$dst" || return 1
		J_BACKUP=ready
	fi
	journal_absent "$dst" || return 1
	J_STAGE=place_new J_INTENT=1
	mv "$src" "$dst" && [ "$(journal_type prog "$dst")" = "$wanted" ] || return 1
	J_NEW_TYPE="$wanted"
	[ "$J_ORIGINAL" != absent ] || J_CREATED=1
	J_CONFIRMED=1
	journal_commit
}

# 系统路径仅来自原有新、旧包清单的 files/ 范围及既有 WF_LINK。
# 读取返回值单独确认，空表与缺表/非完整行分开，不改卸载所用 sys_list。
journal_sys_paths() {
	local manifest="$1" line name rel seen="" paths=""
	[ -f "$manifest" ] && [ ! -L "$manifest" ] && [ -r "$manifest" ] || return 1
	awk '
		!/^[0-9a-f]{64}  [A-Za-z0-9._+\/-]+$/ { bad = 1 }
		$2 ~ /^\// || ("/" $2 "/") ~ /\/\.\.?\// { bad = 1 }
		END { exit bad }' "$manifest" || return 1
	while :; do
		line=""
		if ! IFS= read -r line; then [ -z "$line" ] || return 1; break; fi
		name="${line#*  }"
		case "$name" in
		files/etc/config/wayfinder) continue ;;
		files/*)
			rel="${name#files/}"
			case "$rel" in "" | /* | */ | *//* ) return 1 ;; esac
			! in_list "$rel" "$seen" || return 1
			seen="$seen $rel"
			paths="$paths $rel" ;;
		esac
	done <"$manifest" || return 1
	printf '%s\n' "$paths"
}

journal_set_sys_expected() {
	local rel link="${WF_LINK#/}"
	J_SYS_EXPECTED=""
	for rel in $1 $2; do
		[ "$rel" != "$link" ] || return 1
		in_list "$rel" "$J_SYS_EXPECTED" || J_SYS_EXPECTED="$J_SYS_EXPECTED $rel"
	done
	J_SYS_EXPECTED="$J_SYS_EXPECTED $link"
	SYS_PLAN_READY=1
}

# 先核原态和完成备份；备份不发布前禁止触及系统原文件。
backup_sys() {
	local rel="$1" dst="/$1" bak="$OLD/sys/$1"
	journal_begin sys "$rel" && journal_observe "$dst" || return 1
	if [ "$J_ORIGINAL" = present ]; then
		J_STAGE=backup_copy J_BACKUP=copying
		mkdir -p "$OLD/sys/${rel%/*}" && journal_absent "$bak" &&
			cp -a "$dst" "$bak" && journal_same_object sys "$dst" "$bak" "$J_OLD_TYPE" || return 1
		J_BACKUP=ready
	fi
}

install_sys() {
	local rel="$1" dst="/$1" tmp="/$1.wf-new.$$"
	backup_sys "$rel" || return 1
	# 若本次创建系统父目录，不能无依据自动删目录或声称完整回退。
	if [ ! -d "${dst%/*}" ]; then
		journal_absent "${dst%/*}" || return 1
		J_PARENT_TOUCHED=1
		mkdir -p "${dst%/*}" || return 1
	fi
	journal_absent "$tmp" || return 1
	[ "$(journal_type sys "$dst")" = "$J_OLD_TYPE" ] || return 1
	J_STAGE=write_system J_INTENT=1
	cp -p "$SRC/files/$rel" "$tmp" && mv -f "$tmp" "$dst" &&
		[ "$(journal_type sys "$dst")" = file ] && cmp -s "$SRC/files/$rel" "$dst" || return 1
	J_NEW_TYPE=file
	[ "$J_ORIGINAL" != absent ] || J_CREATED=1
	J_CONFIRMED=1
	journal_commit
}

remove_sys() {
	local rel="$1" dst="/$1"
	backup_sys "$rel" || return 1
	[ "$(journal_type sys "$dst")" = "$J_OLD_TYPE" ] || return 1
	if [ "$J_ORIGINAL" = present ]; then
		J_STAGE=remove_system J_INTENT=1
		rm -f "$dst" && journal_absent "$dst" || return 1
	fi
	J_NEW_TYPE=absent J_CONFIRMED=1
	journal_commit
}

journal_install_link() {
	local rel="${WF_LINK#/}" actual expected="$WF_HOME/bin/wayfinder"
	backup_sys "$rel" || return 1
	[ "$(journal_type sys "$WF_LINK")" = "$J_OLD_TYPE" ] || return 1
	J_STAGE=write_link J_INTENT=1
	ln -sf "$expected" "$WF_LINK" &&
		[ -L "$WF_LINK" ] && actual="$(readlink "$WF_LINK" && printf '.')" &&
		[ "$actual" = "$(printf '%s\n.' "$expected")" ] || return 1
	J_NEW_TYPE=link
	[ "$J_ORIGINAL" != absent ] || J_CREATED=1
	J_CONFIRMED=1
	journal_commit
}

# 只接受本轮规范记录，非预期路径、重复、不完整行均判失败。
journal_parse_row() {
	local row="$1"
	IFS=' ' read -r JR_ORIGINAL JR_BACKUP JR_INTENT JR_CREATED JR_CONFIRMED JR_OLD_TYPE JR_NEW_TYPE JR_PATH JR_EXTRA <<EOF
$row
EOF
	[ -z "$JR_EXTRA" ] && [ "$row" = "$JR_ORIGINAL $JR_BACKUP $JR_INTENT $JR_CREATED $JR_CONFIRMED $JR_OLD_TYPE $JR_NEW_TYPE $JR_PATH" ] &&
		[ -n "$JR_PATH" ] || return 1
	JR_ACTION="$(journal_restore_action complete recorded "$JR_ORIGINAL" "$JR_BACKUP" "$JR_INTENT" "$JR_CREATED" "$JR_CONFIRMED")"
	[ "$JR_ACTION" != manual ] || return 1
	case "$JR_ORIGINAL:$JR_OLD_TYPE" in present:file | present:link | present:dir | absent:absent) ;; *) return 1 ;; esac
	case "$JR_NEW_TYPE" in file | link | dir | absent) ;; *) return 1 ;; esac
	[ "$JR_ACTION" != remove_created ] || [ "$JR_NEW_TYPE" != absent ] || return 1
	[ "$JR_ACTION" != keep ] || [ "$JR_OLD_TYPE" = "$JR_NEW_TYPE" ] || return 1
}

journal_rows_valid() {
	local kind="$1" file expected done permit row actual="" seen=""
	[ -n "$OLD" ] && [ -d "$OLD" ] && [ ! -L "$OLD" ] || return 1
	case "$kind" in
	prog) file="$OLD/prog.list"; expected="$J_PROG_ROWS"; done="$J_PROG_DONE"; permit="$PROG_ITEMS" ;;
	sys) file="$OLD/sys.list"; expected="$J_SYS_ROWS"; done="$J_SYS_DONE"; permit="$J_SYS_EXPECTED" ;;
	*) return 1 ;;
	esac
	[ -f "$file" ] && [ ! -L "$file" ] && [ -r "$file" ] || return 1
	while :; do
		row=""
		if ! IFS= read -r row; then [ -z "$row" ] || return 1; break; fi
		journal_parse_row "$row" && in_list "$JR_PATH" "$permit" && ! in_list "$JR_PATH" "$seen" || return 1
		[ "$kind" != sys ] || { [ "$JR_OLD_TYPE" != dir ] && [ "$JR_NEW_TYPE" != dir ]; } || return 1
		seen="$seen $JR_PATH"
		if [ -n "$actual" ]; then actual="$actual
$row"; else actual="$row"; fi
	done <"$file" || return 1
	[ "$actual" = "$expected" ] && [ "$seen" = "$done" ]
}

journal_paths_for_row() {
	case "$1" in
	prog) JR_DST="$HOME_REAL/$JR_PATH"; JR_BAK="$OLD/$JR_PATH" ;;
	sys) JR_DST="/$JR_PATH"; JR_BAK="$OLD/sys/$JR_PATH" ;;
	*) return 1 ;;
	esac
}

journal_row_ready() {
	journal_paths_for_row "$1" || return 1
	[ "$(journal_type "$1" "$JR_DST")" = "$JR_NEW_TYPE" ] || return 1
	if [ "$JR_ORIGINAL" = present ]; then
		[ "$JR_BACKUP" = ready ] && [ "$(journal_type "$1" "$JR_BAK")" = "$JR_OLD_TYPE" ] || return 1
	fi
}

journal_preflight_group() {
	local kind="$1" rows row
	case "$kind" in prog) rows="$J_PROG_ROWS" ;; sys) rows="$J_SYS_ROWS" ;; *) return 1 ;; esac
	[ -n "$rows" ] || return 0
	while IFS= read -r row; do
		journal_parse_row "$row" && journal_row_ready "$kind" || return 1
	done <<EOF
$rows
EOF
}

journal_restore_group() {
	local kind="$1" rows row
	case "$kind" in prog) rows="$J_PROG_ROWS" ;; sys) rows="$J_SYS_ROWS" ;; *) return 1 ;; esac
	[ -n "$rows" ] || return 0
	while IFS= read -r row; do
		journal_parse_row "$row" && journal_row_ready "$kind" || return 1
		case "$JR_ACTION" in
		keep) continue ;;
		restore | remove_created)
			# 两表已完整预核；逐项再核发布备份及当前状态后才准处置。
			if [ "$JR_NEW_TYPE" != absent ]; then
				case "$kind" in prog) rm -rf "${JR_DST:?}" || return 1 ;; sys) rm -f "${JR_DST:?}" || return 1 ;; esac
			fi
			journal_absent "$JR_DST" || return 1
			if [ "$JR_ACTION" = restore ]; then
				cp -a "$JR_BAK" "$JR_DST" && journal_same_object "$kind" "$JR_BAK" "$JR_DST" "$JR_OLD_TYPE" || return 1
			fi ;;
		*) return 1 ;;
		esac
	done <<EOF
$rows
EOF
}

journal_tables_ready() {
	[ "$PROG_PENDING:$SYS_PENDING:$J_PARENT_TOUCHED" = 0:0:0 ] &&
		journal_rows_valid prog && journal_rows_valid sys &&
		journal_preflight_group prog && journal_preflight_group sys
}

# 正常退出前也复核全部预期路径和账本，不能因后续成功掩盖记录缺失。
journal_forward_complete() {
	local name
	[ "$PROG_PENDING:$SYS_PENDING:$SYS_PLAN_READY" = 0:0:1 ] &&
		journal_rows_valid prog && journal_rows_valid sys &&
		journal_preflight_group prog && journal_preflight_group sys || return 1
	for name in $PROG_ITEMS; do in_list "$name" "$J_PROG_DONE" || return 1; done
	for name in $J_SYS_EXPECTED; do in_list "$name" "$J_SYS_DONE" || return 1; done
}

journal_manual_reports() {
	local kind rows row
	for kind in prog sys; do
		if journal_rows_valid "$kind"; then
			case "$kind" in prog) rows="$J_PROG_ROWS" ;; sys) rows="$J_SYS_ROWS" ;; esac
			[ -n "$rows" ] || continue
			while IFS= read -r row; do
				journal_parse_row "$row" && journal_paths_for_row "$kind" || continue
				say "已核记录：$kind/$JR_PATH 原态=$JR_ORIGINAL 备份=$JR_BACKUP 写意图=$JR_INTENT 本轮新建=$JR_CREATED"
				if [ "$JR_ORIGINAL:$JR_BACKUP" = present:ready ] && [ "$(journal_type "$kind" "$JR_BAK")" = "$JR_OLD_TYPE" ]; then
					say "记录为就绪且仍为原类型的材料（须人工再核可恢复性）：$JR_BAK"
				fi
			done <<EOF
$rows
EOF
		else
			say "$kind 清单缺失或与本轮账本不符；不把其中未确认的对象列作可用备份。"
		fi
	done
	if [ "$PROG_PENDING:$SYS_PENDING" != 0:0 ]; then
		say "未决步骤：$J_KIND/$J_PATH 阶段=$J_STAGE 原态=$J_ORIGINAL 备份=$J_BACKUP 写意图=$J_INTENT 本轮新建=$J_CREATED 单步确认=$J_CONFIRMED；保留材料，不自动处置。"
	fi
	[ "$J_PARENT_TOUCHED" = 0 ] || say "本轮可能创建系统父目录；未经独立核实不自动移除，也不宣称完整回退。"
}

# 纯判定：原态、备份发布态、可能写入、确认本次新建；返回动作，不访问系统。
backup_restore_action() {
	case "$1:$2:$3:$4" in
	unknown:none:0:0 | unknown:copying:0:0 | unknown:ready:0:0) printf '%s\n' keep ;;
	invalid:none:0:0 | invalid:copying:0:0 | invalid:ready:0:0) printf '%s\n' keep ;;
	absent:none:0:0 | absent:copying:0:0 | absent:ready:0:0) printf '%s\n' keep ;;
	present:none:0:0 | present:copying:0:0 | present:ready:0:0) printf '%s\n' keep ;;
	present:ready:1:0) printf '%s\n' restore ;;
	absent:none:1:1) printf '%s\n' remove_created ;;
	*) printf '%s\n' manual ;;
	esac
}

uci_pending_action() {
	case "$1:$2:$3" in
	preflight:clean:none) printf '%s\n' allow ;;
	preflight:*) printf '%s\n' refuse ;;
	write:clean:none | write:pending:ours | opaque:clean:none) printf '%s\n' allow ;;
	commit:clean:none) printf '%s\n' none ;;
	commit:pending:ours) printf '%s\n' commit ;;
	restore:clean:none) printf '%s\n' restore_file ;;
	restore:pending:ours) printf '%s\n' revert_owned ;;
	*) printf '%s\n' manual ;;
	esac
}

u_fail() {
	UCI_OWNER=unknown
	return 1
}

# The three fixed paths are a reference-platform conflict guard, not proof of
# the deployed device's libuci build or all effective delta search paths.
uci_source_action() {
	case "$1:$2:$3:$4:$5:$6" in
	preflight-installed:present:absent:absent:clean:none | preflight-installed:present:absent:empty:clean:none) printf '%s\n' allow ;;
	preflight-new:present:absent:absent:clean:none | preflight-new:present:absent:empty:clean:none) printf '%s\n' allow ;;
	guard:present:absent:absent:clean:none | guard:present:absent:empty:clean:none | guard:present:absent:nonempty:pending:ours) printf '%s\n' allow ;;
	after-set:present:absent:absent:clean:inflight | after-set:present:absent:empty:clean:inflight | after-set:present:absent:nonempty:pending:inflight) printf '%s\n' allow ;;
	after-clean:present:absent:absent:clean:inflight | after-clean:present:absent:empty:clean:inflight) printf '%s\n' allow ;;
	finish-present:present:absent:absent:clean:inflight | finish-present:present:absent:empty:clean:inflight) printf '%s\n' allow ;;
	*) printf '%s\n' refuse ;;
	esac
}

# No arbitrary path input; inspect only the package's fixed reference objects.
# A parent that cannot be inspected, a link at the direct config/delta
# directory, or an unexpected object is unknown, not absence.
u_reference_object() {
	local dir path
	case "$1" in
	main) dir=/etc/config ;;
	priority) dir=/var/run/uci ;;
	stage) dir=/tmp/.uci ;;
	*) return 1 ;;
	esac
	path="$dir/wayfinder"
	if [ -L "$dir" ]; then
		return 1
	elif [ ! -e "$dir" ]; then
		[ "$1" != main ] && confirmed_absent "$dir" || return 1
		printf '%s\n' absent
		return
	fi
	[ -d "$dir" ] && [ -r "$dir" ] && [ -x "$dir" ] || return 1
	if [ -f "$path" ] && [ ! -L "$path" ] && [ -r "$path" ]; then
		if [ "$1" = stage ]; then
			if [ -s "$path" ]; then printf '%s\n' nonempty; else printf '%s\n' empty; fi
		else
			printf '%s\n' present
		fi
	elif confirmed_absent "$path"; then
		printf '%s\n' absent
	else
		return 1
	fi
}

# Fixed reference path observations are rechecked around the existing named
# query; neither matching observations nor a clean result establish vendor or
# additional savedir mapping. That independent deployed-device gate stays open.
u_reference_snapshot() {
	local main priority stage
	main="$(u_reference_object main)" &&
		priority="$(u_reference_object priority)" &&
		stage="$(u_reference_object stage)" || return 1
	printf '%s:%s:%s\n' "$main" "$priority" "$stage"
}

# A first install has no package to query yet. Only accept confirmed absence
# of both the main file and any override or saved edits. An empty delta file
# can remain after a commit. A failed changes query never proves absence.
uci_missing_action() {
	case "$1:$2:$3:$4:$5" in
	preflight-new:none:unknown:absent:absent | preflight-new:none:unknown:absent:empty) printf '%s\n' allow ;;
	guard:none:absent:absent:absent | guard:none:absent:absent:empty) printf '%s\n' allow ;;
	finish-absent:inflight:absent:absent:absent | finish-absent:inflight:absent:absent:empty) printf '%s\n' allow ;;
	*) printf '%s\n' refuse ;;
	esac
}

u_query() {
	local phase="${1:-guard}" before after main priority stage
	UCI_QUERY=unknown
	UCI_PENDING_BYTES=""
	before="$(u_reference_snapshot)" || return 1
	main="${before%%:*}"
	priority="${before#*:}"
	stage="${priority#*:}"
	priority="${priority%%:*}"
	case "$before" in
	absent:*)
		case "$STATE" in absent | leftover | foreign) ;; *) return 1 ;; esac
		case "$phase" in
		finish-absent)
			[ "$UCI_ORIGINAL:$UCI_CREATED:$UCI_TOUCHED" = absent:1:1 ] || return 1 ;;
		*) [ "$UCI_FILE_EXPECTED" = absent ] || return 1 ;;
		esac
		[ "$(uci_missing_action "$phase" "$UCI_OWNER" "$(u_initial_state)" "$priority" "$stage")" = allow ] &&
			[ -z "$UCI_PENDING_EXPECTED" ] && confirmed_absent "$WF_UCI" &&
			after="$(u_reference_snapshot)" && [ "$before" = "$after" ] || return 1
		UCI_QUERY=clean
		return 0 ;;
	present:absent:absent | present:absent:empty | present:absent:nonempty) ;;
	*) return 1 ;;
	esac
	if ! UCI_PENDING_BYTES="$(uci -q changes wayfinder 2>/dev/null)"; then
		UCI_PENDING_BYTES=""
		return 1
	fi
	after="$(u_reference_snapshot)" || { UCI_PENDING_BYTES=""; return 1; }
	[ "$before" = "$after" ] || { UCI_PENDING_BYTES=""; return 1; }
	if [ -z "$UCI_PENDING_BYTES" ]; then UCI_QUERY=clean; else UCI_QUERY=pending; fi
	[ "$(uci_source_action "$phase" "$main" "$priority" "$stage" "$UCI_QUERY" "$UCI_OWNER")" = allow ] || {
		UCI_QUERY=unknown
		UCI_PENDING_BYTES=""
		return 1
	}
}

# 纯值：原状态已核实、原件/目标和副本相对不变初始摘要的比较结果。
# depend 只核备份；当前配置的合法可变指纹由 u_guard 独立验证。
uci_backup_binding_action() {
	case "$1:$2:$3:$4" in
	publish:present:match:match) printf '%s\n' ready ;;
	depend:present:na:match) printf '%s\n' allow ;;
	restored:present:match:match) printf '%s\n' verified ;;
	absent:absent:na:na) printf '%s\n' no_original ;;
	*) printf '%s\n' manual ;;
	esac
}

# 只接受主配置或当前独占事务内的备份这两个固定对象。
u_regular_fingerprint() {
	local path h
	case "$1" in
	primary) path="$WF_UCI" ;;
	backup)
		[ -n "$OLD" ] && [ -d "$OLD" ] && [ ! -L "$OLD" ] || return 1
		path="$OLD/uci" ;;
	*) return 1 ;;
	esac
	[ -f "$path" ] && [ ! -L "$path" ] || return 1
	h="$(sha256sum "$path" 2>/dev/null)" || return 1
	h="${h%% *}"
	[ "${#h}" = 64 ] || return 1
	case "$h" in *[!0123456789abcdefABCDEF]*) return 1 ;; esac
	printf 'present:%s\n' "$h"
}

u_fingerprint() {
	if [ -f "$WF_UCI" ] && [ ! -L "$WF_UCI" ]; then
		u_regular_fingerprint primary
	elif confirmed_absent "$WF_UCI"; then
		printf '%s\n' absent
	else
		return 1
	fi
}

u_initial_state() {
	local h
	case "$UCI_INITIAL_STATE:$UCI_INITIAL_FINGERPRINT" in
	present:present:*)
		h="${UCI_INITIAL_FINGERPRINT#present:}"
		if [ "${#h}" = 64 ]; then
			case "$h" in
			*[!0123456789abcdefABCDEF]*) ;;
			*) printf '%s\n' present; return ;;
			esac
		fi ;;
	absent:absent) printf '%s\n' absent; return ;;
	esac
	printf '%s\n' unknown
}

u_capture_initial() {
	local current
	[ "$UCI_INITIAL_STATE" = unknown ] && [ -z "$UCI_INITIAL_FINGERPRINT" ] || return 1
	current="$(u_fingerprint)" && [ -n "$current" ] &&
		[ "$current" = "$UCI_FILE_EXPECTED" ] || return 1
	case "$current" in
	present:*) UCI_INITIAL_STATE=present ;;
	absent) UCI_INITIAL_STATE=absent ;;
	*) return 1 ;;
	esac
	UCI_INITIAL_FINGERPRINT="$current"
	[ "$(u_initial_state)" != unknown ]
}

# 仅用于事务前、停服前、备份前或未触及且无需备份的原态确认。
u_initial_current_ready() {
	local current
	[ "$(u_initial_state)" != unknown ] &&
		current="$(u_fingerprint)" && [ -n "$current" ] &&
		[ "$current" = "$UCI_INITIAL_FINGERPRINT" ] &&
		[ "$current" = "$UCI_FILE_EXPECTED" ]
}

u_compare_initial() {
	local current
	if [ "$(u_initial_state)" != present ] ||
		! current="$(u_regular_fingerprint "$1")" || [ -z "$current" ]; then
		printf '%s\n' unknown
	elif [ "$current" = "$UCI_INITIAL_FINGERPRINT" ]; then
		printf '%s\n' match
	else
		printf '%s\n' different
	fi
}

u_preflight() {
	UCI_FILE_EXPECTED="$(u_fingerprint)" || { u_fail; return 1; }
	local source_phase=preflight-new
	[ "$STATE" != installed ] || source_phase=preflight-installed
	u_query "$source_phase" || { u_fail; return 1; }
	[ "$(uci_pending_action preflight "$UCI_QUERY" "$UCI_OWNER")" = allow ] || { u_fail; return 1; }
}

u_guard() {
	local current
	case "$UCI_OWNER" in none | ours) ;; *) u_fail; return 1 ;; esac
	current="$(u_fingerprint)" && [ "$current" = "$UCI_FILE_EXPECTED" ] && u_query || { u_fail; return 1; }
	[ "$UCI_PENDING_BYTES" = "$UCI_PENDING_EXPECTED" ] || { u_fail; return 1; }
	# 已有写意图时，继续依赖的备份每次都按不变初始摘要复核。
	if [ "$UCI_TOUCHED" = 1 ]; then
		case "$(u_initial_state)" in
		present) uci_backup_ready || { u_fail; return 1; } ;;
		absent)
			[ "$UCI_BACKUP" = none ] &&
				[ "$(uci_backup_binding_action absent absent na na)" = no_original ] ||
				{ u_fail; return 1; } ;;
		*) u_fail; return 1 ;;
		esac
	fi
	UCI_DECISION="$(uci_pending_action "$1" "$UCI_QUERY" "$UCI_OWNER")"
	case "$UCI_DECISION" in allow | none | commit | restore_file | revert_owned) return 0 ;; esac
	u_fail
}

# Only filter an already captured in-memory string. Never log or persist it.
u_other_pending() {
	local key="$1" line
	printf '%s\n' "$2" | while IFS= read -r line; do
		case "$line" in "$key="*) ;; *) printf '%s\n' "$line" ;; esac
	done
}

u_set() {
	local key="${1%%=*}" expected="${1#*=}" before current value after before_other after_other
	u_guard write || return 1
	before="$UCI_PENDING_BYTES"
	UCI_OWNER=inflight
	uci set "$1" || { u_fail; return 1; }
	current="$(u_fingerprint)" && [ "$current" = "$UCI_FILE_EXPECTED" ] && u_query after-set || { u_fail; return 1; }
	after="$UCI_PENDING_BYTES"
	before_other="$(u_other_pending "$key" "$before")" && after_other="$(u_other_pending "$key" "$after")" &&
		[ "$before_other" = "$after_other" ] || { u_fail; return 1; }
	value="$(uci -q get "$key" 2>/dev/null)" && [ "$value" = "$expected" ] || { u_fail; return 1; }
	UCI_PENDING_EXPECTED="$after"
	if [ "$UCI_QUERY" = pending ]; then UCI_OWNER=ours; else UCI_OWNER=none; fi
}

u_finish_file() {
	local current
	[ "$UCI_OWNER" = inflight ] && u_query "finish-$1" && [ "$UCI_QUERY" = clean ] && current="$(u_fingerprint)" || { u_fail; return 1; }
	case "$1:$current" in present:present:* | absent:absent) ;; *) u_fail; return 1 ;; esac
	UCI_FILE_EXPECTED="$current"
	UCI_PENDING_EXPECTED=""
	UCI_OWNER=none
}

u_begin_file() {
	u_guard opaque || return 1
	UCI_OWNER=inflight
}

u_begin_opaque() {
	local before
	u_guard opaque || return 1
	before="$(uci -q show wayfinder 2>/dev/null)" || { u_fail; return 1; }
	UCI_OPAQUE_EXPECTED="$(u_other_pending wayfinder.main.firewall_device "$before")" || { u_fail; return 1; }
	UCI_OWNER=inflight
}

u_end_opaque() {
	local after after_other
	[ "$1" = 0 ] && [ "$UCI_OWNER" = inflight ] && u_query after-clean && [ "$UCI_QUERY" = clean ] &&
		after="$(uci -q show wayfinder 2>/dev/null)" || { u_fail; return 1; }
	after_other="$(u_other_pending wayfinder.main.firewall_device "$after")" &&
		[ "$after_other" = "$UCI_OPAQUE_EXPECTED" ] || { u_fail; return 1; }
	u_finish_file present || return 1
	UCI_OPAQUE_EXPECTED=""
}

u_commit() {
	local before after
	u_guard commit || return 1
	[ "$UCI_DECISION" = none ] && return 0
	[ "$UCI_DECISION" = commit ] || { u_fail; return 1; }
	before="$(uci -q show wayfinder 2>/dev/null)" || { u_fail; return 1; }
	u_guard commit && [ "$UCI_DECISION" = commit ] || { u_fail; return 1; }
	UCI_OWNER=inflight
	uci commit wayfinder || { u_fail; return 1; }
	u_query after-clean && [ "$UCI_QUERY" = clean ] && after="$(uci -q show wayfinder 2>/dev/null)" &&
		[ "$after" = "$before" ] || { u_fail; return 1; }
	u_finish_file present
}

u_prepare_restore() {
	local current
	u_guard restore || return 1
	[ "$UCI_DECISION" = restore_file ] && return 0
	[ "$UCI_DECISION" = revert_owned ] || { u_fail; return 1; }
	UCI_OWNER=inflight
	uci -q revert wayfinder 2>/dev/null || { u_fail; return 1; }
	current="$(u_fingerprint)" && [ "$current" = "$UCI_FILE_EXPECTED" ] &&
		u_query after-clean && [ "$UCI_QUERY" = clean ] || { u_fail; return 1; }
	UCI_PENDING_EXPECTED=""
	UCI_OWNER=none
}

# 父目录可核实且路径既非现有对象也非链接，才判定缺失。
confirmed_absent() {
	local parent="${1%/*}"
	[ -n "$parent" ] || parent=/
	[ -d "$parent" ] && [ -r "$parent" ] && [ -x "$parent" ] &&
		[ ! -e "$1" ] && [ ! -L "$1" ]
}

snapshot_ready() {
	[ "$DATA_BACKUP" = ready ] && [ -n "$SNAP_DIR" ] && [ -d "$SNAP_DIR" ] &&
		[ ! -L "$SNAP_DIR" ] && [ "$SNAP" = "$SNAP_DIR/data" ] &&
		[ -d "$SNAP" ] && [ ! -L "$SNAP" ]
}

snapshot_data() {
	safe06_recheck snapshot_parent || return 1
	DATA_BACKUP=copying
	SNAP_DIR="$(mktemp -d "${DATA_REAL%/*}/.wayfinder-data-snap.XXXXXX")" || return 1
	SNAP="$SNAP_DIR/data"
	safe06_recheck snapshot_copy || return 1
	cp -a "$DATA_REAL" "$SNAP" && [ -d "$SNAP" ] && [ ! -L "$SNAP" ] || return 1
	safe06_recheck snapshot_copy || return 1
	DATA_BACKUP=ready
}

prepare_data_backup() {
	safe06_recheck pre_data_write || return 1
	if [ -d "$DATA_REAL" ] && [ ! -L "$DATA_REAL" ] && [ "$DATA_REAL" != / ]; then
		DATA_ORIGINAL=present
		if [ "$STATE" = installed ]; then
			[ "$SAFE06_NOW_EXISTS:$SAFE06_BASE_EXISTS" = present:present ] &&
				[ "$SAFE06_NOW_DATA" = "$DATA_REAL" ] &&
				[ -n "$SAFE06_NOW_MOUNT" ] && [ "$SAFE06_NOW_MOUNT" = "$SAFE06_BASE_MOUNT" ] ||
				{ safe06_mark_mount_failure || :; return 1; }
			case "$SAFE06_NOW_MP:$SAFE06_BASE_MP" in
			1:1)
				[ "$SAFE06_NOW_MOUNT" = "$DATA_REAL" ] || { safe06_mark_mount_failure || :; return 1; }
				;;
			0:0)
				[ "$SAFE06_NOW_MOUNT" != "$DATA_REAL" ] || { safe06_mark_mount_failure || :; return 1; }
				;;
			*) safe06_mark_mount_failure || :; return 1 ;;
			esac
			DATA_MOUNT="$SAFE06_NOW_MOUNT"
			DATA_IS_MP="$SAFE06_NOW_MP"
		else
			DATA_MOUNT="$(mount_point "$DATA_REAL")"
			[ -n "$DATA_MOUNT" ] || return 1
			[ "$DATA_MOUNT" != "$DATA_REAL" ] || DATA_IS_MP=1
		fi
		say "给数据目录 $DATA_REAL 做快照…"
		snapshot_data
	elif [ -e "$DATA_REAL" ] || [ -L "$DATA_REAL" ] || [ -L "$WF_HOME/data" ]; then
		DATA_ORIGINAL=invalid
		return 1
	elif confirmed_absent "$DATA_REAL" ||
		{ [ "$DATA_REAL" = "$HOME_REAL/data" ] && confirmed_absent "$HOME_REAL"; }; then
		DATA_ORIGINAL=absent
	else
		return 1
	fi
}

begin_data_write() {
	safe06_recheck pre_data_write || return 1
	case "$DATA_ORIGINAL:$DATA_BACKUP" in
	present:ready)
		if [ "$STATE" = installed ]; then
			snapshot_ready || return 1
			[ -d "$DATA_REAL" ] && [ ! -L "$DATA_REAL" ] &&
				[ "$SAFE06_NOW_EXISTS:$SAFE06_BASE_EXISTS" = present:present ] &&
				[ "$SAFE06_NOW_DATA" = "$DATA_REAL" ] &&
				[ -n "$SAFE06_NOW_MOUNT" ] && [ "$SAFE06_NOW_MOUNT" = "$DATA_MOUNT" ] &&
				[ "$SAFE06_NOW_MOUNT" = "$SAFE06_BASE_MOUNT" ] &&
				[ "$SAFE06_NOW_MP" = "$SAFE06_BASE_MP" ] && [ "$DATA_IS_MP" = "$SAFE06_BASE_MP" ] ||
				{ safe06_mark_mount_failure || :; return 1; }
		else
			snapshot_ready && [ -d "$DATA_REAL" ] && [ ! -L "$DATA_REAL" ] &&
				[ "$(mount_point "$DATA_REAL")" = "$DATA_MOUNT" ] || return 1
		fi
		;;
	absent:none)
		if [ "$DATA_CREATED" = 1 ]; then
			if [ "$STATE" = installed ]; then
				[ -d "$DATA_REAL" ] && [ ! -L "$DATA_REAL" ] &&
					[ "$SAFE06_NOW_EXISTS:$SAFE06_BASE_EXISTS" = present:absent ] &&
					[ "$SAFE06_NOW_DATA" = "$DATA_REAL" ] &&
					[ -n "$DATA_MOUNT" ] && [ -n "$SAFE06_NOW_MOUNT" ] &&
					[ "$SAFE06_NOW_MOUNT" = "$DATA_MOUNT" ] && [ "$SAFE06_NOW_MOUNT" = "$SAFE06_BASE_MOUNT" ] &&
					[ "$SAFE06_NOW_MP:$SAFE06_BASE_MP" = 0:0 ] && [ "$DATA_IS_MP" = 0 ] ||
					{ safe06_mark_mount_failure || :; return 1; }
			else
				[ -d "$DATA_REAL" ] && [ ! -L "$DATA_REAL" ] &&
					[ -n "$DATA_MOUNT" ] && [ "$(mount_point "$DATA_REAL")" = "$DATA_MOUNT" ] || return 1
			fi
		else
			confirmed_absent "$DATA_REAL" || return 1
		fi
		;;
	*) return 1 ;;
	esac
	DATA_TOUCHED=1
}

clear_dir() {
	local f
	for f in "$1"/* "$1"/.[!.]* "$1"/..?*; do
		[ -e "$f" ] || [ -L "$f" ] || continue
		rm -rf "$f" || return 1
	done
}

restore_data() {
	local mp action
	safe06_recheck rollback_data || return 1
	action="$(backup_restore_action "$DATA_ORIGINAL" "$DATA_BACKUP" "$DATA_TOUCHED" "$DATA_CREATED")"
	case "$action" in
	keep) return 0 ;;
	manual) return 1 ;;
	esac
	if [ "$STATE" = installed ]; then
		[ -n "$DATA_REAL" ] && [ "$DATA_REAL" != / ] && [ ! -L "$DATA_REAL" ] &&
			[ "$SAFE06_NOW_DATA" = "$DATA_REAL" ] &&
			[ -n "$DATA_MOUNT" ] && [ -n "$SAFE06_NOW_MOUNT" ] &&
			[ "$SAFE06_NOW_MOUNT" = "$DATA_MOUNT" ] && [ "$SAFE06_NOW_MOUNT" = "$SAFE06_BASE_MOUNT" ] &&
			[ "$SAFE06_NOW_MP" = "$SAFE06_BASE_MP" ] && [ "$DATA_IS_MP" = "$SAFE06_BASE_MP" ] ||
			{ safe06_mark_mount_failure || :; return 1; }
		mp="$SAFE06_NOW_MOUNT"
	else
		[ -n "$DATA_REAL" ] && [ "$DATA_REAL" != / ] && [ ! -L "$DATA_REAL" ] || return 1
		mp="$(mount_point "$DATA_REAL")"
		[ -n "$DATA_MOUNT" ] && [ "$mp" = "$DATA_MOUNT" ] || return 1
	fi
	if [ "$action" = remove_created ]; then
		[ "$mp" != "$DATA_REAL" ] || return 1
		if [ -e "$DATA_REAL" ]; then
			safe06_recheck rollback_data || return 1
			[ -d "$DATA_REAL" ] && rm -rf "$DATA_REAL" || return 1
		fi
		confirmed_absent "$DATA_REAL" || return 1
		SAFE06_ROLLBACK_DATA_REMOVED=1
		safe06_recheck rollback_data_removed
		return
	fi
	safe06_recheck rollback_data || return 1
	snapshot_ready || return 1
	if [ "$DATA_IS_MP" = 1 ]; then
		[ -d "$DATA_REAL" ] && [ "$mp" = "$DATA_REAL" ] || return 1
		# 挂载点不移动；完整快照保留至整个回退确认。
		safe06_recheck rollback_data && clear_dir "$DATA_REAL" &&
			safe06_recheck rollback_data && cp -a "$SNAP/." "$DATA_REAL/" &&
			safe06_recheck rollback_data
		return
	fi
	[ "$mp" != "$DATA_REAL" ] || return 1
	if [ -e "$DATA_REAL" ]; then
		[ -d "$DATA_REAL" ] || return 1
		safe06_recheck rollback_data || return 1
		DATA_BAD_DIR="$(mktemp -d "${DATA_REAL%/*}/.wayfinder-data-bad.XXXXXX")" || return 1
		safe06_recheck rollback_data || return 1
		mv "$DATA_REAL" "$DATA_BAD_DIR/data" || return 1
		SAFE06_ROLLBACK_DATA_MOVED=1
	fi
	safe06_recheck rollback_data_replace || return 1
	confirmed_absent "$DATA_REAL" && cp -a "$SNAP" "$DATA_REAL" &&
		[ -d "$DATA_REAL" ] && [ ! -L "$DATA_REAL" ] || return 1
	SAFE06_ROLLBACK_DATA_MOVED=0
	safe06_recheck rollback_data
}

uci_backup_ready() {
	[ "$UCI_ORIGINAL" = present ] && [ "$UCI_BACKUP" = ready ] &&
		[ "$(uci_backup_binding_action depend "$(u_initial_state)" na "$(u_compare_initial backup)")" = allow ]
}

backup_uci() {
	u_initial_current_ready || return 1
	case "$(u_initial_state)" in
	present)
		UCI_ORIGINAL=present
		UCI_BACKUP=copying
		[ -n "$OLD" ] && [ -d "$OLD" ] && [ ! -L "$OLD" ] &&
			confirmed_absent "$OLD/uci" && cp -p "$WF_UCI" "$OLD/uci" || return 1
		# 原件、副本均须是常规文件，且同时匹配已固定的初始摘要。
		[ "$(uci_backup_binding_action publish "$(u_initial_state)" "$(u_compare_initial primary)" "$(u_compare_initial backup)")" = ready ] || return 1
		UCI_BACKUP=ready ;;
	absent)
		[ "$(uci_backup_binding_action absent "$(u_initial_state)" na na)" = no_original ] &&
			confirmed_absent "$WF_UCI" || return 1
		UCI_ORIGINAL=absent ;;
	*) return 1 ;;
	esac
}

# 已就绪的备份不以变更后的当前配置作为判定参照。
# 没有开始复制且未触及时，只在原对象本身仍可核实时允许清理；
# 已有副本但复制/摘要不明时一律保留材料。
uci_backup_cleanup_ready() {
	case "$(u_initial_state)" in
	present)
		if [ "$UCI_BACKUP" = ready ]; then
			uci_backup_ready
		else
			[ "$UCI_BACKUP:$UCI_TOUCHED:$UCI_CREATED" = none:0:0 ] &&
				u_initial_current_ready
		fi ;;
	absent)
		[ "$UCI_BACKUP" = none ] &&
			[ "$(uci_backup_binding_action absent "$(u_initial_state)" na na)" = no_original ] || return 1
		case "$UCI_TOUCHED:$UCI_CREATED" in
		0:0) u_initial_current_ready ;;
		1:1) return 0 ;;
		*) return 1 ;;
		esac ;;
	*) return 1 ;;
	esac
}

begin_uci_write() {
	u_guard write || return 1
	case "$UCI_ORIGINAL:$UCI_BACKUP" in
	present:ready) uci_backup_ready && [ -f "$WF_UCI" ] && [ ! -L "$WF_UCI" ] || return 1 ;;
	absent:none)
		[ "$(uci_backup_binding_action absent "$(u_initial_state)" na na)" = no_original ] || return 1
		if [ "$UCI_CREATED" = 1 ]; then
			[ -f "$WF_UCI" ] && [ ! -L "$WF_UCI" ] || return 1
		else
			confirmed_absent "$WF_UCI" || return 1
		fi
		;;
	*) return 1 ;;
	esac
	UCI_TOUCHED=1
}

uci_restore_action() {
	local action
	action="$(backup_restore_action "$UCI_ORIGINAL" "$UCI_BACKUP" "$UCI_TOUCHED" "$UCI_CREATED")"
	case "$action" in
	restore) uci_backup_ready || action=manual ;;
	remove_created)
		[ "$(uci_backup_binding_action absent "$(u_initial_state)" na na)" = no_original ] || action=manual ;;
	esac
	case "$action" in
	restore | remove_created)
		if [ -L "$WF_UCI" ] || { [ -e "$WF_UCI" ] && [ ! -f "$WF_UCI" ]; }; then
			action=manual
		fi
		;;
	esac
	printf '%s\n' "$action"
}

restore_uci() {
	local action
	action="$(uci_restore_action)"
	case "$action" in
	keep) return 0 ;;
	manual) return 1 ;;
	esac
	u_prepare_restore && u_begin_file || return 1
	if [ "$action" = restore ]; then
		uci_backup_ready || { u_fail; return 1; }
		cp -p "$OLD/uci" "$WF_UCI" && cmp -s "$OLD/uci" "$WF_UCI" &&
			[ "$(uci_backup_binding_action restored "$(u_initial_state)" "$(u_compare_initial primary)" "$(u_compare_initial backup)")" = verified ] &&
			u_finish_file present || { u_fail; return 1; }
	else
		rm -f "$WF_UCI" && confirmed_absent "$WF_UCI" &&
			u_finish_file absent || { u_fail; return 1; }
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

# Only fixed symbolic decisions; all actual configuration data stays in memory.
uci_merge_main_action() {
	case "$1:$2" in
	complete:present) printf '%s\n' keep ;;
	complete:missing) printf '%s\n' create ;;
	*) printf '%s\n' stop ;;
	esac
}

uci_merge_option_action() {
	case "$1:$2:$3" in
	complete:present:yes | complete:present:no) printf '%s\n' keep ;;
	complete:missing:yes) printf '%s\n' fill ;;
	complete:missing:no) printf '%s\n' keep ;;
	*) printf '%s\n' stop ;;
	esac
}

# Parse only the actual package template's supported single named section and
# simple single-quoted scalar syntax. Output structural key/class, not values.
uci_merge_template_scan() {
	local line rest key raw value flag sections=0 seen=' ' out=''
	[ "$#" = 1 ] && [ -n "$1" ] || return 1
	while IFS= read -r line; do
		case "$line" in
		"config wayfinder 'main'")
			[ "$sections" = 0 ] && [ -z "$out" ] || return 1
			sections=1
			;;
		"	option "*)
			[ "$sections" = 1 ] || return 1
			rest="${line#"	option "}"
			key="${rest%% *}"
			case "$key" in '' | *[!A-Za-z0-9_]*) return 1 ;; esac
			[ "$rest" != "$key" ] || return 1
			case "$seen" in *" $key "*) return 1 ;; esac
			raw="${rest#"$key "}"
			case "$raw" in \'*\') ;; *) return 1 ;; esac
			value="${raw#\'}"
			value="${value%\'}"
			# This package uses only simple scalar defaults; unsupported forms
			# are not silently interpreted as a missing or empty option.
			case "$value" in *[!A-Za-z0-9_./:-]*) return 1 ;; esac
			flag=no
			[ -z "$value" ] || flag=yes
			seen="$seen$key "
			out="$out
$key:$flag"
			;;
		*) return 1 ;;
		esac
	done <<WF_M_TEMPLATE_TEXT
$1
WF_M_TEMPLATE_TEXT
	[ "$sections" = 1 ] && [ -n "$out" ] || return 1
	printf '%s\n' "${out#?}"
}

# Successful complete UCI package output is supplied by the guarded caller.
# Parse every record without eval or value interpretation; reject any list,
# ambiguous quote, anonymous section, duplicate, or unexpected package.
uci_merge_old_scan() {
	local line left right rest section key value sections=' ' slots=' ' main=missing keys='' count=0
	[ "$#" = 1 ] && [ -n "$1" ] || return 1
	while IFS= read -r line; do
		case "$line" in wayfinder.*=*) ;; *) return 1 ;; esac
		left="${line%%=*}"
		right="${line#*=}"
		rest="${left#wayfinder.}"
		case "$rest" in
		*.*)
			section="${rest%%.*}"
			key="${rest#*.}"
			case "$section" in '' | *[!A-Za-z0-9_]*) return 1 ;; esac
			case "$key" in '' | *[!A-Za-z0-9_]*) return 1 ;; esac
			case "$sections" in *" $section "*) ;; *) return 1 ;; esac
			case "$slots" in *" $section.$key "*) return 1 ;; esac
			case "$right" in \'*\') ;; *) return 1 ;; esac
			value="${right#\'}"
			value="${value%\'}"
			case "$value" in *\'* | *\"* | *\\* | *[![:print:]]*) return 1 ;; esac
			slots="$slots$section.$key "
			[ "$section" != main ] || keys="$keys
key:$key"
			;;
		*)
			section="$rest"
			case "$section" in '' | *[!A-Za-z0-9_]*) return 1 ;; esac
			case "$right" in '' | *[!A-Za-z0-9_]*) return 1 ;; esac
			case "$sections" in *" $section "*) return 1 ;; esac
			sections="$sections$section "
			count=$((count + 1))
			if [ "$section" = main ]; then
				main=conflict
				[ "$right" != wayfinder ] || main=present
			fi
			;;
		esac
	done <<WF_M_OLD_TEXT
$1
WF_M_OLD_TEXT
	# A zero/empty enumeration never proves that main is missing.
	[ "$count" -gt 0 ] || return 1
	printf '%s%s\n' "main:$main" "$keys"
}

# Exact key lookup in the validated symbolic index. An index that does not
# confidently identify one main state is not a missing key.
uci_merge_known_key() {
	local line key first=1 main='' seen=' ' found=missing
	[ "$#" = 2 ] && [ -n "$1" ] || return 1
	case "$2" in '' | *[!A-Za-z0-9_]*) return 1 ;; esac
	while IFS= read -r line; do
		if [ "$first" = 1 ]; then
			case "$line" in
			main:present) main=present ;;
			main:missing) main=missing ;;
			*) return 1 ;;
			esac
			first=0
			continue
		fi
		[ "$main" = present ] || return 1
		case "$line" in key:*) key="${line#key:}" ;; *) return 1 ;; esac
		case "$key" in '' | *[!A-Za-z0-9_]*) return 1 ;; esac
		case "$seen" in *" $key "*) return 1 ;; esac
		seen="$seen$key "
		[ "$key" != "$2" ] || found=present
	done <<WF_M_KEY_TEXT
$1
WF_M_KEY_TEXT
	[ "$first" = 0 ] || return 1
	printf '%s\n' "$found"
}

# Internal value retrieval from the same already validated captured template;
# this value is consumed only by u_set, never emitted to logs/evidence.
uci_merge_template_value() {
	local line raw value validated
	[ "$#" = 2 ] || return 1
	case "$2" in '' | *[!A-Za-z0-9_]*) return 1 ;; esac
	validated="$(uci_merge_template_scan "$1")" && [ -n "$validated" ] || return 1
	while IFS= read -r line; do
		case "$line" in
		"	option $2 "*)
			raw="${line#"	option $2 "}"
			value="${raw#\'}"
			value="${value%\'}"
			printf '%s\n' "$value"
			return 0
			;;
		esac
	done <<WF_M_VALUE_TEXT
$1
WF_M_VALUE_TEXT
	return 1
}

# SAFE06 pure rules: no external commands or path I/O.
safe06_path_valid() {
	[ "$#" = 1 ] || return 1
	case "$1" in
	/) return 0 ;;
	/*) ;;
	*) return 1 ;;
	esac
	case "$1" in
	*/ | *//* | */./* | */. | */../* | */.. | *\\* | *[![:print:]]*) return 1 ;;
	esac
	return 0
}

safe06_path_contains() {
	[ "$#" = 2 ] && safe06_path_valid "$1" && safe06_path_valid "$2" || return 1
	[ "$2" != / ] || return 0
	case "$1" in
	"$2" | "$2"/*) return 0 ;;
	esac
	return 1
}

# kind, configured value, its observed mount, resolved data, its longest
# mount, resolved snapshot parent, its longest mount, existence, resolution.
safe06_mount_path_action() {
	local kind config config_mount data data_mount parent parent_mount exists resolution expected_parent
	if [ "$#" != 9 ]; then printf '%s\n' stop; return; fi
	kind="$1" config="$2" config_mount="$3" data="$4" data_mount="$5"
	parent="$6" parent_mount="$7" exists="$8" resolution="$9"
	if [ "$resolution" != confirmed ] || [ "$data" = / ] ||
		! safe06_path_contains "$data" "$data_mount" ||
		! safe06_path_contains "$parent" "$parent_mount"; then
		printf '%s\n' stop
		return
	fi
	expected_parent="${data%/*}"
	[ -n "$expected_parent" ] || expected_parent=/
	if [ "$parent" != "$expected_parent" ]; then printf '%s\n' stop; return; fi
	case "$exists" in
	present) ;;
	absent)
		if [ "$data" = "$data_mount" ] || [ "$data_mount" != "$parent_mount" ]; then
			printf '%s\n' stop
			return
		fi
		;;
	*) printf '%s\n' stop; return ;;
	esac
	case "$kind" in
	missing | empty)
		[ -z "$config" ] && [ -z "$config_mount" ] || { printf '%s\n' stop; return; }
		;;
	nonempty)
		[ -n "$config" ] || { printf '%s\n' stop; return; }
		[ "$config" = / ] || config="${config%/}"
		if ! safe06_path_valid "$config" || [ "$config_mount" != "$config" ] ||
			[ "$data_mount" != "$config" ]; then
			printf '%s\n' stop
			return
		fi
		;;
	*) printf '%s\n' stop; return ;;
	esac
	printf '%s\n' allow
}

# Match exactly the old complete structure and its index. In kind mode only
# emit classification; in value mode return only the identified nonempty
# package key for the caller's memory. Never interpret configuration text.
safe06_config_probe() {
	local snapshot index mode actual key_state line raw value found=0
	[ "$#" = 3 ] || return 1
	snapshot="$1" index="$2" mode="$3"
	case "$mode" in kind | value) ;; *) return 1 ;; esac
	actual="$(uci_merge_old_scan "$snapshot")" && [ "$actual" = "$index" ] || return 1
	key_state="$(uci_merge_known_key "$index" data_mount)" || return 1
	case "$key_state" in
	missing)
		[ "$mode" = kind ] || return 1
		printf '%s\n' missing
		return
		;;
	present) ;;
	*) return 1 ;;
	esac
	while IFS= read -r line; do
		case "$line" in
		wayfinder.main.data_mount=*)
			[ "$found" = 0 ] || return 1
			raw="${line#wayfinder.main.data_mount=}"
			case "$raw" in \'*\') ;; *) return 1 ;; esac
			value="${raw#\'}"
			value="${value%\'}"
			found=1
			;;
		esac
	done <<WF_SAFE06_CFG_TEXT
$snapshot
WF_SAFE06_CFG_TEXT
	[ "$found" = 1 ] || return 1
	if [ "$mode" = value ]; then
		[ -n "$value" ] || return 1
		printf '%s\n' "$value"
	elif [ -z "$value" ]; then
		printf '%s\n' empty
	else
		printf '%s\n' nonempty
	fi
}

# phase, original existence, own create, original data is mount point,
# confirmed rollback move, confirmed rollback removal.
safe06_expected_state() {
	local phase original created is_mp moved removed
	if [ "$#" != 6 ]; then printf '%s\n' unknown; return; fi
	phase="$1" original="$2" created="$3" is_mp="$4" moved="$5" removed="$6"
	case "$original:$created:$is_mp:$moved:$removed" in
	present:0:0:0:0 | present:0:1:0:0 | present:0:0:1:0 | absent:0:0:0:0 | absent:1:0:0:0 | absent:1:0:0:1) ;;
	*) printf '%s\n' unknown; return ;;
	esac
	case "$phase" in
	pre_transaction | post_stop)
		if [ "$created:$moved:$removed" = 0:0:0 ]; then printf '%s\n' "$original"; return; fi
		;;
	snapshot_parent | snapshot_copy)
		if [ "$original:$moved" = present:0 ]; then printf '%s\n' present; return; fi
		;;
	pre_data_write | pre_program | rollback_program | rollback_data)
		if [ "$phase:$original:$created:$removed" = rollback_data:absent:1:1 ]; then
			printf '%s\n' absent; return
		fi
		if [ "$moved:$removed" = 0:0 ]; then
			if [ "$original" = present ] || [ "$created" = 1 ]; then
				printf '%s\n' present
			else
				printf '%s\n' absent
			fi
			return
		fi
		;;
	data_created)
		if [ "$original:$created:$removed" = absent:1:0 ]; then printf '%s\n' present; return; fi
		;;
	pre_config | pre_start | pre_finish | pre_cleanup)
		if [ "$moved:$removed" = 0:0 ] && { [ "$original" = present ] || [ "$created" = 1 ]; }; then
			printf '%s\n' present
			return
		fi
		;;
	rollback_data_replace)
		if [ "$original:$is_mp:$moved" = present:0:1 ]; then printf '%s\n' absent; return; fi
		;;
	rollback_data_removed)
		if [ "$original:$created:$removed" = absent:1:1 ]; then printf '%s\n' absent; return; fi
		;;
	rollback_start | rollback_cleanup)
		case "$original:$created:$moved:$removed" in
		present:0:0:0) printf '%s\n' present; return ;;
		absent:0:0:0 | absent:1:0:1) printf '%s\n' absent; return ;;
		esac
		;;
	esac
	printf '%s\n' unknown
}

safe06_phase_action() {
	case "$1:$2:$3:$4" in
	other:pre:*:* | other:active:*:*) printf '%s\n' allow ;;
	installed:pre:match:clear | installed:active:match:clear) printf '%s\n' allow ;;
	installed:pre:*:*) printf '%s\n' stop ;;
	*) printf '%s\n' manual ;;
	esac
}

# No fallback to the input string: both the command and its complete single
# output record must succeed. These are read-only production helpers.
safe06_read_canonical() {
	local raw marker='
WF_SAFE06_END' path
	[ "$#" = 1 ] || return 1
	raw="$(readlink -f "$1" 2>/dev/null && printf '%s' WF_SAFE06_END)" || return 1
	case "$raw" in *"$marker") path="${raw%"$marker"}" ;; *) return 1 ;; esac
	safe06_path_valid "$path" || return 1
	printf '%s\n' "$path"
}

safe06_read_mount() {
	local raw marker='
WF_SAFE06_END' mount
	[ "$#" = 1 ] && safe06_path_valid "$1" || return 1
	raw="$(mount_point "$1" 2>/dev/null && printf '%s' WF_SAFE06_END)" || return 1
	case "$raw" in *"$marker") mount="${raw%"$marker"}" ;; *) return 1 ;; esac
	safe06_path_contains "$1" "$mount" || return 1
	printf '%s\n' "$mount"
}

# Observe only the installed data target, its real parent, and the explicitly
# configured mount if any. Results are transient; the caller must compare
# them to the separately captured baseline. Never change a mount.
safe06_collect_paths() {
	local kind="$1" config="$2" home home_link=plain data link=plain exists parent checked_parent
	local data_mount parent_mount config_mount='' normalized resolved_config is_mp=0
	[ "$STATE" = installed ] && [ "$#" = 2 ] || return 1
	home="$(safe06_read_canonical "$WF_HOME")" && [ "$home" = "$HOME_REAL" ] &&
		[ "$home" != / ] && [ -d "$home" ] && [ ! -L "$home" ] || return 1
	[ ! -L "$WF_HOME" ] || home_link=link
	data="$(safe06_read_canonical "$WF_HOME/data")" && [ "$data" = "$DATA_REAL" ] &&
		[ "$data" != / ] || return 1
	[ ! -L "$WF_HOME/data" ] || link=link
	parent="${data%/*}"
	[ -n "$parent" ] || parent=/
	checked_parent="$(safe06_read_canonical "$parent")" && [ "$checked_parent" = "$parent" ] &&
		[ -d "$parent" ] && [ ! -L "$parent" ] || return 1
	if [ -d "$data" ] && [ ! -L "$data" ]; then
		exists=present
	elif confirmed_absent "$data"; then
		exists=absent
		# Only the ordinary original missing leaf or the explicitly confirmed
		# rollback gap of an originally valid existing link can be absent.
		case "$link" in
		plain) [ "$data" = "$home/data" ] || return 1 ;;
		link)
			[ "$SAFE06_CAPTURED:$SAFE06_BASE_EXISTS:$SAFE06_BASE_LINK:$SAFE06_ROLLBACK_DATA_MOVED" = 1:present:link:1 ] || return 1
			;;
		*) return 1 ;;
		esac
	else
		return 1
	fi
	data_mount="$(safe06_read_mount "$data")" && parent_mount="$(safe06_read_mount "$parent")" || return 1
	[ "$data_mount" != "$data" ] || is_mp=1
	case "$kind" in
	missing | empty) [ -z "$config" ] || return 1 ;;
	nonempty)
		normalized="$config"
		[ "$normalized" = / ] || normalized="${normalized%/}"
		safe06_path_valid "$normalized" && [ -d "$normalized" ] && [ ! -L "$normalized" ] &&
			resolved_config="$(safe06_read_canonical "$normalized")" && [ "$resolved_config" = "$normalized" ] || return 1
		config_mount="$(safe06_read_mount "$normalized")" || return 1
		;;
	*) return 1 ;;
	esac
	[ "$(safe06_mount_path_action "$kind" "$config" "$config_mount" "$data" "$data_mount" "$parent" "$parent_mount" "$exists" confirmed)" = allow ] || return 1
	SAFE06_NOW_HOME="$home" SAFE06_NOW_HOME_LINK="$home_link"
	SAFE06_NOW_DATA="$data" SAFE06_NOW_LINK="$link" SAFE06_NOW_EXISTS="$exists"
	SAFE06_NOW_MOUNT="$data_mount" SAFE06_NOW_MP="$is_mp"
	SAFE06_NOW_PARENT="$parent" SAFE06_NOW_PARENT_MOUNT="$parent_mount" SAFE06_NOW_CFG_MOUNT="$config_mount"
}

# Snapshot and rollback material live under the confirmed *data parent*,
# even when the data directory itself is a different mounted filesystem.
safe06_dir_on_parent_mount() {
	local path="$1" real mount
	safe06_path_valid "$path" && [ -d "$path" ] && [ ! -L "$path" ] || return 1
	real="$(safe06_read_canonical "$path")" && [ "$real" = "$path" ] &&
		mount="$(safe06_read_mount "$path")" && [ "$mount" = "$SAFE06_BASE_PARENT_MOUNT" ]
}

safe06_aux_parent_dir() {
	local path="$1" role="$2" parent name
	safe06_path_valid "$path" || return 1
	parent="${path%/*}"
	[ -n "$parent" ] || parent=/
	[ "$parent" = "$SAFE06_BASE_PARENT" ] || return 1
	name="${path##*/}"
	case "$role:$name" in
	snapshot:.wayfinder-data-snap.?* | bad:.wayfinder-data-bad.?*) ;;
	*) return 1 ;;
	esac
	safe06_dir_on_parent_mount "$path"
}

safe06_check_aux_dirs() {
	local bad_data
	if [ -n "$SNAP_DIR" ]; then
		safe06_aux_parent_dir "$SNAP_DIR" snapshot && [ "$SNAP" = "$SNAP_DIR/data" ] || return 1
		if [ -e "$SNAP" ] || [ -L "$SNAP" ]; then
			safe06_dir_on_parent_mount "$SNAP" || return 1
		else
			[ "$DATA_BACKUP" = copying ] && confirmed_absent "$SNAP" || return 1
		fi
	else
		[ -z "$SNAP" ] && [ "$DATA_BACKUP" != ready ] || return 1
	fi
	if [ -n "$DATA_BAD_DIR" ]; then
		safe06_aux_parent_dir "$DATA_BAD_DIR" bad || return 1
		bad_data="$DATA_BAD_DIR/data"
		if [ -e "$bad_data" ] || [ -L "$bad_data" ]; then
			safe06_dir_on_parent_mount "$bad_data" || return 1
		else
			[ "$SAFE06_ROLLBACK_DATA_MOVED" = 0 ] && confirmed_absent "$bad_data" || return 1
		fi
	else
		[ "$SAFE06_ROLLBACK_DATA_MOVED" = 0 ] || return 1
	fi
	return 0
}

safe06_mark_mount_failure() {
	SAFE06_MOUNT_FAILED=1
	return 1
}

# Sole initial installed enumeration before OLD/TX/stop. Keep only its
# structural index and the exact data_mount classification/value in memory;
# do not write the complete source configuration to diagnostic evidence.
safe06_capture_initial() {
	local capture index kind value='' marker='
WF_M_END'
	[ "$STATE" = installed ] || return 0
	[ "$SAFE06_CAPTURED:$SAFE06_MOUNT_FAILED" = 0:0 ] || { safe06_mark_mount_failure; return 1; }
	[ "$(u_initial_state)" = present ] && u_guard write && u_initial_current_ready ||
		{ safe06_mark_mount_failure; return 1; }
	capture="$(uci -q show wayfinder 2>/dev/null && printf '%s' WF_M_END)" ||
		{ safe06_mark_mount_failure; return 1; }
	u_guard write && u_initial_current_ready || { safe06_mark_mount_failure; return 1; }
	case "$capture" in
	*"$marker") capture="${capture%"$marker"}" ;;
	*) safe06_mark_mount_failure; return 1 ;;
	esac
	index="$(uci_merge_old_scan "$capture")" && kind="$(safe06_config_probe "$capture" "$index" kind)" ||
		{ safe06_mark_mount_failure; return 1; }
	case "$kind" in
	missing | empty) ;;
	nonempty)
		value="$(safe06_config_probe "$capture" "$index" value)" && [ -n "$value" ] ||
			{ safe06_mark_mount_failure; return 1; }
		;;
	*) safe06_mark_mount_failure; return 1 ;;
	esac
	unset capture
	safe06_collect_paths "$kind" "$value" && u_guard write && u_initial_current_ready ||
		{ safe06_mark_mount_failure; return 1; }
	# These are set exactly once. Neither an updated mount state nor a later
	# UCI fingerprint is ever re-published as an initial fact.
	SAFE06_CFG_INDEX="$index" SAFE06_CFG_KIND="$kind" SAFE06_CFG_VALUE="$value"
	SAFE06_CFG_FINGERPRINT="$UCI_INITIAL_FINGERPRINT"
	SAFE06_BASE_HOME="$SAFE06_NOW_HOME" SAFE06_BASE_HOME_LINK="$SAFE06_NOW_HOME_LINK"
	SAFE06_BASE_DATA="$SAFE06_NOW_DATA" SAFE06_BASE_LINK="$SAFE06_NOW_LINK" SAFE06_BASE_EXISTS="$SAFE06_NOW_EXISTS"
	SAFE06_BASE_MOUNT="$SAFE06_NOW_MOUNT" SAFE06_BASE_MP="$SAFE06_NOW_MP"
	SAFE06_BASE_PARENT="$SAFE06_NOW_PARENT" SAFE06_BASE_PARENT_MOUNT="$SAFE06_NOW_PARENT_MOUNT"
	SAFE06_BASE_CFG_MOUNT="$SAFE06_NOW_CFG_MOUNT"
	SAFE06_CAPTURED=1
	return 0
}

# Must be called directly in the current shell, not in a command substitution.
# A failure is sticky even if a later observation happens to match again.
# Path agreement establishes the reference mount relation, not physical
# device identity or an atomic guarantee between observations.
safe06_recheck() {
	local phase="$1" location=pre sticky=clear check=unknown expected action
	[ "$STATE" = installed ] || return 0
	case "$phase" in rollback_*) location=active ;; *) [ "$TX" = 0 ] || location=active ;; esac
	[ "$SAFE06_MOUNT_FAILED" = 0 ] || sticky=failed
	if [ "$#" = 1 ] && [ "$sticky:$SAFE06_CAPTURED" = clear:1 ]; then
		# Until the stored index is consumed, the original configuration
		# and source must still match. After own legal UCI updates the
		# existing mutable fingerprint guards remain authoritative.
		case "$phase" in
		rollback_*) ;;
		*)
			if [ "$SAFE06_CFG_USED" = 0 ]; then
				[ "$SAFE06_CFG_FINGERPRINT" = "$UCI_INITIAL_FINGERPRINT" ] && u_guard write && u_initial_current_ready ||
					{ safe06_mark_mount_failure; return 1; }
			fi
			;;
		esac
		expected="$(safe06_expected_state "$phase" "$SAFE06_BASE_EXISTS" "$DATA_CREATED" "$SAFE06_BASE_MP" "$SAFE06_ROLLBACK_DATA_MOVED" "$SAFE06_ROLLBACK_DATA_REMOVED")"
		case "$expected" in
		present | absent)
			if safe06_collect_paths "$SAFE06_CFG_KIND" "$SAFE06_CFG_VALUE"; then
				check=different
				if [ "$SAFE06_NOW_HOME" = "$SAFE06_BASE_HOME" ] && [ "$SAFE06_NOW_HOME_LINK" = "$SAFE06_BASE_HOME_LINK" ] &&
					[ "$SAFE06_NOW_DATA" = "$SAFE06_BASE_DATA" ] && [ "$SAFE06_NOW_LINK" = "$SAFE06_BASE_LINK" ] &&
					[ "$SAFE06_NOW_EXISTS" = "$expected" ] && [ "$SAFE06_NOW_MOUNT" = "$SAFE06_BASE_MOUNT" ] &&
					[ "$SAFE06_NOW_MP" = "$SAFE06_BASE_MP" ] && [ "$SAFE06_NOW_PARENT" = "$SAFE06_BASE_PARENT" ] &&
					[ "$SAFE06_NOW_PARENT_MOUNT" = "$SAFE06_BASE_PARENT_MOUNT" ] &&
					[ "$SAFE06_NOW_CFG_MOUNT" = "$SAFE06_BASE_CFG_MOUNT" ]; then
					check=match
					# Old mutable transaction variables, when known, must
					# agree with the immutable data/mount baseline.
					case "$DATA_ORIGINAL" in
					unknown) ;;
					*) [ "$DATA_ORIGINAL" = "$SAFE06_BASE_EXISTS" ] || check=different ;;
					esac
					if [ -n "$DATA_MOUNT" ]; then
						[ "$DATA_MOUNT" = "$SAFE06_BASE_MOUNT" ] && [ "$DATA_IS_MP" = "$SAFE06_BASE_MP" ] || check=different
					elif [ "$DATA_BACKUP" = ready ] || { [ "$DATA_CREATED" = 1 ] && [ "$phase" != data_created ]; }; then
						check=unknown
					fi
					safe06_check_aux_dirs || check=unknown
				fi
			fi
			;;
		esac
	fi
	action="$(safe06_phase_action installed "$location" "$check" "$sticky")"
	[ "$action" = allow ] || { safe06_mark_mount_failure; return 1; }
	return 0
}

# 保留用户改过的值,只补新增项;给了 --port 才改端口;全新安装时数据目录不在根文件系统上就写 data_mount
merge_uci() {
	local def="$SRC/files/etc/config/wayfinder" manifest="$HOME_REAL/SHA256SUMS" row expected='' actual capture template defaults index state action o flag key_state v mp fill=''
	local marker='
WF_M_END' nl='
' manifest_text
	# Directly read the verified package template, never query UCI with an
	# alternate config directory (that could still see runtime/staged data).
	# PROG_ITEMS already journal-moved the verified package SHA256SUMS into
	# HOME_REAL; SRC/files still holds the same package's config template.
	[ -f "$def" ] && [ ! -L "$def" ] && [ -f "$manifest" ] && [ ! -L "$manifest" ] || return 1
	capture="$(cat "$manifest" 2>/dev/null && printf '%s' WF_M_END)" || return 1
	case "$capture" in *"$marker") manifest_text="${capture%"$marker"}" ;; *) return 1 ;; esac
	while IFS= read -r row; do
		case "$row" in
		*"  files/etc/config/wayfinder")
			[ -z "$expected" ] || return 1
			expected="${row%"  files/etc/config/wayfinder"}"
			[ "${#expected}" = 64 ] || return 1
			case "$expected" in *[!0123456789abcdef]*) return 1 ;; esac
			;;
		esac
	done <<WF_M_MANIFEST_TEXT
$manifest_text
WF_M_MANIFEST_TEXT
	[ -n "$expected" ] || return 1
	capture="$(cat "$def" 2>/dev/null && printf '%s' WF_M_END)" || return 1
	case "$capture" in *"$marker") template="${capture%"$marker"}" ;; *) return 1 ;; esac
	actual="$(printf '%s\n' "$template" | sha256sum 2>/dev/null)" || return 1
	[ "${actual%% *}" = "$expected" ] || return 1
	defaults="$(uci_merge_template_scan "$template")" || return 1
	# Original missing-file branch is independent of failed/empty UCI reads.
	# The existing guard and backup/creation ownership decide whether it is allowed.
	if [ "$STATE" = installed ] && [ "$UCI_ORIGINAL" != present ]; then
		safe06_mark_mount_failure
		return 1
	fi
	if [ "$UCI_ORIGINAL" = absent ]; then
		begin_uci_write || return 1
		u_begin_file || return 1
		( set -C; : >"$WF_UCI" ) 2>/dev/null || { u_fail; return 1; }
		UCI_CREATED=1
		printf '%s\n' "$template" >"$WF_UCI" && chmod 0644 "$WF_UCI" || { u_fail; return 1; }
		u_finish_file present || return 1
	elif [ "$UCI_ORIGINAL" != present ]; then
		return 1
	fi
	# Installed upgrades use only the complete structure captured before
	# the transaction. Confirm the original source and fingerprint again
	# immediately before using it, without enumerating the package again.
	if [ "$STATE" = installed ]; then
		[ "$SAFE06_CAPTURED:$SAFE06_MOUNT_FAILED:$SAFE06_CFG_USED" = 1:0:0 ] &&
			[ "$UCI_ORIGINAL" = present ] && safe06_recheck pre_config &&
			u_guard write && u_initial_current_ready &&
			[ "$SAFE06_CFG_FINGERPRINT" = "$UCI_INITIAL_FINGERPRINT" ] &&
			[ -n "$SAFE06_CFG_INDEX" ] || { safe06_mark_mount_failure; return 1; }
		index="$SAFE06_CFG_INDEX"
		SAFE06_CFG_USED=1
	else
		# Exactly one successful complete package enumeration before any u_set.
		# Source, pending ownership and expected current-file identity are checked
		# on both sides; command failure or an incomplete parse is not absence.
		u_guard write || return 1
		capture="$(uci -q show wayfinder 2>/dev/null && printf '%s' WF_M_END)" || return 1
		u_guard write || return 1
		case "$capture" in *"$marker") capture="${capture%"$marker"}" ;; *) return 1 ;; esac
		index="$(uci_merge_old_scan "$capture")" || return 1
	fi
	state="${index%%"$nl"*}"
	state="${state#main:}"
	action="$(uci_merge_main_action complete "$state")"
	case "$action" in keep | create) ;; *) return 1 ;; esac
	[ "$UCI_ORIGINAL:$action" != absent:create ] || return 1
	# Plan every default decision before the first write. Old explicit empty
	# values are present; any unknown structural result aborts the plan.
	while IFS= read -r row; do
		o="${row%%:*}"
		flag="${row#*:}"
		key_state="$(uci_merge_known_key "$index" "$o")" || return 1
		case "$(uci_merge_option_action complete "$key_state" "$flag")" in
		keep) ;;
		fill)
			v="$(uci_merge_template_value "$template" "$o")" && [ -n "$v" ] || return 1
			fill="$fill
$o"
			;;
		*) return 1 ;;
		esac
	done <<WF_M_DEFAULT_KEYS
$defaults
WF_M_DEFAULT_KEYS
	# Preserve the original backup/ownership write gate, but only mark an
	# existing configuration touched after all read/plan checks have passed.
	if [ "$action" = create ] || [ -n "$fill" ] || [ -n "$PORT" ]; then
		[ "$UCI_ORIGINAL" != present ] || begin_uci_write || return 1
	fi
	[ "$action" != create ] || u_set wayfinder.main=wayfinder || return 1
	if [ -n "$fill" ]; then
		while IFS= read -r o; do
			v="$(uci_merge_template_value "$template" "$o")" && [ -n "$v" ] || return 1
			u_set "wayfinder.main.$o=$v" || return 1
			say "uci 补上新增项 $o"
		done <<WF_M_FILL_KEYS
${fill#?}
WF_M_FILL_KEYS
	fi
	[ -z "$PORT" ] || u_set "wayfinder.main.port=$PORT" || return 1
	if [ "$1" = 1 ]; then
		mp="$(mount_point "$DATA_REAL")"
		if [ -n "$mp" ] && [ "$mp" != / ]; then
			[ "$UCI_TOUCHED" = 1 ] || begin_uci_write || return 1
			u_set "wayfinder.main.data_mount=$mp" || return 1
			say "数据目录在挂载点 $mp 上，已写入 uci 的 data_mount（开机时先等它挂上再启动面板）"
		fi
	fi
	u_commit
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
	local x e rel
	say "回退未完整确认：保留材料，先人工核实实际程序版本、配置、数据、挂载及服务状态。"
	say "wayfinder 暂存或归属未确认时不自动提交、撤销或覆盖，请由维护端先核实。"
	say "原服务运行状态=$WAS_RUNNING，原开机自启=$WAS_ENABLED（1=是，0=否）；不要自动启动不确定版本。"
	[ -n "$OLD" ] && [ -d "$OLD" ] && say "事务记录与日志（不代表每项备份均已完成）：$OLD"
	journal_manual_reports
	uci_backup_ready && say "已完成、仍存在且与初始摘要核对一致的 UCI 备份：$OLD/uci"
	snapshot_ready && say "已完成且仍存在的数据快照：$SNAP"
	if [ -n "$FOREIGN_BAK" ] && { [ -e "$FOREIGN_BAK" ] || [ -L "$FOREIGN_BAK" ]; }; then
		say "已确认移出的原有目录：$FOREIGN_BAK"
	fi
	say "仅使用确认完整、仍存在且已核实可恢复的备份；未确认的材料不得直接用于替换。"
	say "停止、恢复或重新启动服务均由人工依据原状态及核准的恢复方案决定。"
}

# The outer SHA256SUMS protects the nested archive. Constrain the exact
# ordered USTAR layout before extracting it, then recheck every inner byte
# without interpreting any paths supplied by its manifest.
phone_unpack() (
	local archive="$1" dir="$2" list detail
	set -- arch defaults install.sh onboard.sh owner.css owner.html owner.js service wayfinder-remote
	[ -f "$archive" ] && [ ! -L "$archive" ] || return 1
	list="$(tar -tzf "$archive")" && [ "$list" = "$(printf '%s\n' SHA256SUMS "$@")" ] || return 1
	detail="$(tar -tvzf "$archive")" &&
		printf '%s\n' "$detail" | awk 'substr($0, 1, 1) != "-" || index($0, " -> ") {bad=1} END {exit (bad || NR != 10)}' ||
		return 1
	mkdir -m 0700 "$dir" && tar -xzf "$archive" -C "$dir" && cd "$dir" || return 1
	for file in SHA256SUMS "$@"; do [ -f "$file" ] && [ ! -L "$file" ] || return 1; done
	sha256sum "$@" >.expected && cmp -s .expected SHA256SUMS && rm .expected
)

phone_install() {
	local rc=0 dir="$OLD/phone"
	[ "$PHONE_INSTALL" = 1 ] || return 0
	phone_unpack "$HOME_REAL/share/phone-owner.tar.gz" "$dir" || return 1
	/bin/sh "$dir/install.sh" onboard || rc=$?
	case "$rc" in
	0) return 0 ;;
	11)
		[ ! -e "$dir/transaction" ] && [ ! -L "$dir/transaction" ] || return 1
		PHONE_INSTALL=0
		warn "检测到已有管理配置、专用账号或未确认的服务状态，保持原状，跳过手机接入初始化"
		;;
	*) return 1 ;;
	esac
}

phone_undo() {
	[ "$PHONE_INSTALL" = 1 ] || return 0
	[ -e "$OLD/phone/transaction" ] || [ -L "$OLD/phone/transaction" ] || return 0
	/bin/sh "$OLD/phone/install.sh" undo-onboard
}

# A missing phone.uid is not proof of a standalone installation.
phone_hints() {
	local path
	for path in /etc/wayfinder-remote-product/phone.uid /etc/wayfinder-remote-product/phone.key \
		/etc/wayfinder-remote-product/phone.new /etc/wayfinder-remote-product/setup.pending \
		/usr/libexec/wayfinder-phone; do
		if [ -e "$path" ] || [ -L "$path" ]; then return 0; fi
	done
	[ "$(uci -q get wayfinder_remote_owner.main.phone_setup)" = 1 ]
}

# Never source an unknown script for shutdown. Only the primary init,
# verified against its package manifest, provides the ownership checks.
phone_checked_init() {
	local script="$1" manifest="$2" digest
	/usr/bin/ucode -lfs -e '
		for (let path in ARGV) {
			let s = fs.lstat(path);
			if (!s || s.type != "file" || s.nlink != 1 || s.uid != 0 ||
			    (path == ARGV[0] ? s.mode != 0755 : s.mode != 0644)) exit(1);
		}
	' "$script" "$manifest" || return 1
	digest="$(sha256sum "$script")" || return 1
	awk -v expected="${digest%% *}  files/etc/init.d/wayfinder" '
		$2 == "files/etc/init.d/wayfinder" { seen++; if ($0 != expected) bad = 1 }
		END { exit (seen != 1 || bad) }' "$manifest"
}

phone_control() (
	local operation="$1" panel="$WF_INIT" manifest="$HOME_REAL/SHA256SUMS" link
	phone_hints || return 0
	phone_checked_init "$panel" "$manifest" || return 1
	[ "$operation" != guard ] || return 0
	# During upgrades the old main init may predate the drain check.
	if [ -n "$SRC" ] && [ -f "$SRC/SHA256SUMS" ]; then
		panel="$SRC/files/etc/init.d/wayfinder"
		phone_checked_init "$panel" "$SRC/SHA256SUMS" || return 1
	fi
	. "$panel"
	wf_phone_owned && wf_phone_drain 0 || return 1
	if [ "$operation" = stopped ]; then [ "$2" = 0 ]; return $?; fi
	[ "$operation" = retire ] || return 1
	# Only the two specific boot links created by onboard may be removed.
	# No owner script or unverified replacement is executed here.
	for link in /etc/rc.d/[SK]??wayfinder-remote-owner; do
		[ -e "$link" ] || [ -L "$link" ] || continue
		case "$link" in
		/etc/rc.d/S98wayfinder-remote-owner|/etc/rc.d/K09wayfinder-remote-owner) ;;
		*) return 1 ;;
		esac
		[ -L "$link" ] && [ "$(readlink "$link")" = ../init.d/wayfinder-remote-owner ] || return 1
	done
	rm -f /etc/rc.d/S98wayfinder-remote-owner /etc/rc.d/K09wayfinder-remote-owner || return 1
	wf_phone_idle
)

cleanup_backups() {
	# 只清理本事务独占创建的目录，未完整确认时不调用。
	[ -z "$OLD" ] || rm -rf "$OLD"
	[ -z "$SNAP_DIR" ] || rm -rf "$SNAP_DIR"
	[ -z "$DATA_BAD_DIR" ] || rm -rf "$DATA_BAD_DIR"
}

rollback_tx() {
	local start_plan start_state=na health_state=na autostart_final start_rc
	local ok=1 x e rel port action
	trap '' INT TERM HUP
	[ "$STATE" = installed ] || TX=0
	say "回退到安装前的状态…"
	if [ "$SERVICE_TOUCHED" = 1 ] && ! stop_all; then
		err "进程未确认停止，不能自动替换配置和数据"
		manual_steps
		TX=0
		ROLLBACK_RC=4
		return
	fi
	if { [ "$STATE" = installed ] && [ "${SAFE06_MOUNT_FAILED:-0}" = 1 ]; } || ! safe06_recheck rollback_program; then
		err "SAFE06: ownership unverified; retaining recovery material (rollback_program)"
		manual_steps
		TX=0
		ROLLBACK_RC=4
		return
	fi
	if ! journal_tables_ready; then
		err "程序或系统记录、备份或当前对象未完整确认；不自动处置"
		manual_steps
		TX=0
		ROLLBACK_RC=4
		return
	fi
	if ! phone_undo; then
		err "管理手机组件或专用账号的回退依据未完整确认，保留材料"
		manual_steps
		TX=0
		ROLLBACK_RC=4
		return
	fi
	if ! safe06_recheck rollback_program || ! journal_restore_group prog ||
		! safe06_recheck rollback_program || ! journal_restore_group sys; then
		err "程序或系统回退步骤未完整确认；保留材料"
		manual_steps
		TX=0
		ROLLBACK_RC=4
		return
	fi
	# 新版的 init 改了防火墙登记(如全新安装时登记了 tun 网卡)才撤销;原版本起来后由它自己的 init 重新登记
	action="$(uci_restore_action)"
	case "$action" in
	keep) u_guard opaque || ok=0 ;;
	manual) ok=0 ;;
	restore | remove_created)
		if u_prepare_restore; then
			if [ "$(uci -q get wayfinder.main.firewall_device)" != "$FW_DEV0" ]; then
				if u_begin_opaque; then
					if firewall_unregister; then
						u_end_opaque 0 || ok=0
					else
						u_end_opaque 1 || :
						warn "没能撤销防火墙 lan 区域里登记的 tun 网卡，请人工核实，暂存归属未确认时不得自动清理"
						ok=0
					fi
				else
					ok=0
				fi
			fi
			restore_uci || ok=0
		else
			ok=0
		fi
		;;
	esac
	if ! safe06_recheck rollback_data; then
		err "SAFE06: ownership unverified; retaining recovery material (rollback_data)"
		manual_steps
		TX=0
		ROLLBACK_RC=4
		return
	fi
	restore_data || ok=0
	if { [ "$STATE" = installed ] && [ "${SAFE06_MOUNT_FAILED:-0}" = 1 ]; } || ! safe06_recheck rollback_data; then
		err "SAFE06: ownership unverified; retaining recovery material (rollback_data)"
		manual_steps
		TX=0
		ROLLBACK_RC=4
		return
	fi
	# 只撤销确认本次创建且已清空的目录，不递归删除不明材料。
	[ "$HOME_CREATE_INTENT:$CREATED_HOME" != 1:0 ] || ok=0
	if [ "$ok" = 1 ] && [ "$CREATED_HOME" = 1 ]; then
		if ! safe06_recheck rollback_data; then
			err "SAFE06: ownership unverified; retaining recovery material (rollback_data)"
			manual_steps
			TX=0
			ROLLBACK_RC=4
			return
		fi
		rmdir "$HOME_REAL" || ok=0
	fi
	if [ "$FOREIGN_MOVE_INTENT" = 1 ] && [ -z "$FOREIGN_BAK" ]; then
		ok=0
	fi
	if [ "$ok" = 1 ] && [ -n "$FOREIGN_BAK" ]; then
		if confirmed_absent "$WF_HOME" && { [ -e "$FOREIGN_BAK" ] || [ -L "$FOREIGN_BAK" ]; }; then
			mv "$FOREIGN_BAK" "$WF_HOME" || ok=0
		else
			ok=0
		fi
	fi
	# 依赖的备份或未触及原态不能确认时不自动重启。
	if [ "$ok" = 1 ]; then
		uci_backup_cleanup_ready || ok=0
	fi
	if ! safe06_recheck rollback_start; then
		err "SAFE06: ownership unverified; retaining recovery material (rollback_start)"
		manual_steps
		TX=0
		ROLLBACK_RC=4
		return
	fi
	tx_apply_autostart rollback "$ok" "$AUTOSTART_TOUCHED" "$WAS_ENABLED" || ok=0
	refresh_luci "$ACL_CHANGED"
	start_plan="$(tx_start_plan rollback "$ok" na "$WAS_RUNNING" na "$SERVICE_TOUCHED")"
	if ! safe06_recheck rollback_start; then
		err "SAFE06: ownership unverified; retaining recovery material (rollback_start)"
		manual_steps
		TX=0
		ROLLBACK_RC=4
		return
	fi
	case "$start_plan" in
	start)
		port="$(uci -q get wayfinder.main.port)"
		if ! safe06_recheck rollback_start; then
			err "SAFE06: ownership unverified; retaining recovery material (rollback_start)"
			manual_steps
			TX=0
			ROLLBACK_RC=4
			return
		fi
		if u_begin_opaque; then
			start_rc=0
			"$WF_INIT" start >/dev/null 2>&1 || start_rc=$?
			if u_end_opaque "$start_rc"; then
				start_state=ok
				if wait_health "${port:-2026}" "$HEALTH_WAIT"; then
					health_state=ok
					say "原版本已重新启动，健康检查通过"
				else
					health_state=failed
					err "原版本重新启动后健康检查没有通过"
				fi
			else
				start_state=failed
				err "原版本启动命令或配置归属未确认"
			fi
		else
			start_state=failed
			err "原版本启动前配置归属未确认，未启动"
		fi
		;;
	skip) ;;
	*) ok=0 ;;
	esac
	if [ "$ok" = 1 ] && [ "$start_state" != failed ] && [ "$health_state" != failed ]; then
		u_guard opaque || ok=0
	fi
	autostart_final="$(tx_autostart_finish "$ok" "$WAS_ENABLED" "$AUTOSTART_ACTIONS" "$(tx_autostart_state)")"
	[ "$(tx_service_finish "$ok" "$start_plan" "$start_state" "$health_state" "$autostart_final")" = cleanup ] || ok=0
	if [ "$ok" = 1 ]; then
		uci_backup_cleanup_ready || ok=0
	fi
	if [ "$ok" = 1 ]; then
		if ! safe06_recheck rollback_cleanup; then
			err "SAFE06: ownership unverified; retaining recovery material (rollback_cleanup)"
			manual_steps
			TX=0
			ROLLBACK_RC=4
			return
		fi
		TX=0
		cleanup_backups
		if [ -n "$OLD_VERSION" ]; then
			say "已回退，仍是原来的 $OLD_VERSION"
		else
			say "已回退，系统保持安装前的状态"
		fi
		ROLLBACK_RC=1
	else
		TX=0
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
	if [ "$PHONE_INSTALL" = 1 ]; then
		say "已安装管理手机组件。请在同一家庭网络打开寻路面板，选择「绑定管理手机」"
	fi
	say "查看状态：sh $WF_HOME/install.sh status"
	say "升级：把新版的三个文件放到同一目录，运行 sh $WF_HOME/install.sh upgrade --package <安装包>"
	say "卸载：sh $WF_HOME/install.sh uninstall（保留数据与设置；加 --purge 一并删除）"
}

transact() {
	local auto_target start_plan start_state=na health_state=na autostart_final enabled_signal=unknown start_rc
	local enabled_read_status=failed enabled_value_class=empty
	local fresh=0 x rel port enabled new_sys old_sys=""
	if strict_protected && [ ! -x "$SRC/files/etc/init.d/wayfinder-strict" ]; then
		die 1 "仍有严格代理设备；先显式解除或替换防护，不能装入缺少独立开机阻断的版本"
	fi
	[ "$STATE" = installed ] || fresh=1
	# 升级后是否重启,取决于升级前面板是否真的在运行(进程在),而不只是 procd 里登记过
	if [ -n "$(svc_pid)" ] || [ -n "$(wf_pids)" ]; then
		WAS_RUNNING=1
	fi
	WAS_ENABLED="$(tx_autostart_state)"
	case "$WAS_ENABLED" in 0 | 1) ;; *) die 1 "原开机自启状态无法核实，未开始事务" ;; esac
	u_preflight || die 1 "wayfinder 配置有待提交变更或查询未确认，请先在维护端处理后重试（不会自动清理）"
	u_capture_initial || die 1 "原配置状态及内容摘要无法确认，未开始事务"
	if [ "$STATE:$UCI_INITIAL_STATE:$WAS_RUNNING:$WAS_ENABLED" = absent:absent:0:0 ] &&
		[ -z "$MIGRATE_FROM" ] && confirmed_absent "$WF_INIT" && confirmed_absent "$WF_LINK"; then
		PHONE_INSTALL=1
	fi
	SAFE06_ROLLBACK_DATA_REMOVED=0
	SAFE06_ROLLBACK_DATA_MOVED=0
	safe06_capture_initial || die 1 "SAFE06: installed configuration and mount binding not verified before transaction"
	FW_DEV0="$(uci -q get wayfinder.main.firewall_device)"
	OLD="$(mktemp -d "$PARENT/.wayfinder-old.XXXXXX")" || die 1 "无法独占创建备份目录"
	mkdir "$OLD/sys" || die 1 "无法创建备份目录 $OLD/sys"
	journal_init || die 1 "无法建立可核实的空程序和系统事务清单"
	u_guard opaque && u_initial_current_ready ||
		die 1 "wayfinder 配置暂存、文件或初始状态在事务前已变化或未确认，请先在维护端处理"
	safe06_recheck pre_transaction || die 1 "SAFE06: installed data or mount ownership not verified (pre_transaction)"
	TX=1
	if [ "$fresh" = 0 ] || [ -n "$(wf_pids)" ]; then
		say "停止服务…"
		safe06_recheck pre_transaction || tx_fail "SAFE06: installed data or mount ownership not verified (pre_transaction)"
		SERVICE_TOUCHED=1
		stop_all || tx_fail "面板、内核或托管的手机接入服务未确认停止"
	fi
	safe06_recheck post_stop || tx_fail "SAFE06: installed data or mount ownership not verified (post_stop)"
	if [ "$STATE" != foreign ]; then
		prepare_data_backup || tx_fail "数据原状态或完整快照未确认"
	fi
	u_guard opaque && u_initial_current_ready ||
		tx_fail "wayfinder 配置暂存、文件或初始状态在备份前已变化或未确认"
	backup_uci || tx_fail "备份 /etc/config/wayfinder 失败"
	if [ "$STATE" = foreign ]; then
		x="$WF_HOME.bak.$(date +%Y%m%d%H%M%S)"
		confirmed_absent "$x" || tx_fail "原有目录的备份位置已存在或无法确认"
		FOREIGN_MOVE_INTENT=1
		mv "$WF_HOME" "$x" || tx_fail "无法把 $WF_HOME 挪到 $x"
		FOREIGN_BAK="$x"
		say "已把原有的 $WF_HOME 整体挪到 $FOREIGN_BAK"
		# 外来目录整体保存，移开后只接受已确认缺失的新区。
		prepare_data_backup && [ "$DATA_ORIGINAL" = absent ] || tx_fail "新数据路径原状态未确认"
	fi
	if [ ! -d "$HOME_REAL" ]; then
		confirmed_absent "$HOME_REAL" || tx_fail "安装目录原状态未确认"
		HOME_CREATE_INTENT=1
		mkdir "$HOME_REAL" || tx_fail "无法创建 $HOME_REAL"
		CREATED_HOME=1
	fi
	say "换入程序文件…"
	for x in $PROG_ITEMS; do
		safe06_recheck pre_program || tx_fail "SAFE06: installed data or mount ownership not verified (pre_program)"
		journal_program_replace "$x" || tx_fail "程序原态、备份、换入或记录未完整确认：$x"
	done
	if [ "$DATA_ORIGINAL" = absent ]; then
		begin_data_write || tx_fail "数据原状态未确认"
		safe06_recheck pre_data_write || tx_fail "SAFE06: installed data or mount ownership not verified (pre_data_write)"
		mkdir "$DATA_REAL" || tx_fail "无法创建数据目录 $DATA_REAL"
		DATA_CREATED=1
		safe06_recheck data_created || tx_fail "SAFE06: installed data or mount ownership not verified (data_created)"
		if [ "$STATE" = installed ]; then
			[ "$SAFE06_NOW_EXISTS:$SAFE06_BASE_EXISTS" = present:absent ] &&
				[ "$SAFE06_NOW_DATA" = "$DATA_REAL" ] &&
				[ -n "$SAFE06_NOW_MOUNT" ] && [ "$SAFE06_NOW_MOUNT" = "$SAFE06_BASE_MOUNT" ] &&
				[ "$SAFE06_NOW_MP:$SAFE06_BASE_MP" = 0:0 ] && [ "$SAFE06_NOW_MOUNT" != "$DATA_REAL" ] ||
				{
					safe06_mark_mount_failure || :
					tx_fail "SAFE06: installed data or mount ownership not verified (data_created)"
				}
			DATA_MOUNT="$SAFE06_NOW_MOUNT"
		else
			DATA_MOUNT="$(mount_point "$DATA_REAL")"
			[ -n "$DATA_MOUNT" ] && [ "$DATA_MOUNT" != "$DATA_REAL" ] ||
				tx_fail "无法确认或设置本次新建的数据目录 $DATA_REAL"
		fi
		chmod 0700 "$DATA_REAL" ||
			tx_fail "无法确认或设置本次新建的数据目录 $DATA_REAL"
	fi
	say "安装系统文件…"
	new_sys="$(journal_sys_paths "$HOME_REAL/SHA256SUMS")" || tx_fail "新版系统文件清单未完整确认"
	case "$J_OLD_SUM_ORIGINAL" in
	present) old_sys="$(journal_sys_paths "$OLD/SHA256SUMS")" || tx_fail "原系统文件清单未完整确认" ;;
	absent) old_sys="" ;;
	*) tx_fail "原系统文件清单存在状态未确认" ;;
	esac
	journal_set_sys_expected "$new_sys" "$old_sys" || tx_fail "本轮系统文件集合存在冲突"
	for rel in $new_sys; do
		if [ "$rel" = "$ACL_REL" ] && ! cmp -s "$SRC/files/$rel" "/$rel"; then
			ACL_CHANGED=1
		fi
		safe06_recheck pre_program || tx_fail "SAFE06: installed data or mount ownership not verified (pre_program)"
		install_sys "$rel" || tx_fail "无法写入 /$rel"
	done
	for rel in $old_sys; do
		! in_list "$rel" "$new_sys" || continue
		[ "$rel" != "$ACL_REL" ] || ACL_CHANGED=1
		safe06_recheck pre_program || tx_fail "SAFE06: installed data or mount ownership not verified (pre_program)"
		remove_sys "$rel" || tx_fail "无法删除旧版本的 /$rel"
	done
	safe06_recheck pre_program || tx_fail "SAFE06: installed data or mount ownership not verified (pre_program)"
	journal_install_link || tx_fail "链接原态、备份、写入或记录未完整确认：$WF_LINK"
	safe06_recheck pre_config || tx_fail "SAFE06: installed data or mount ownership not verified (pre_config)"
	merge_uci "$fresh" || tx_fail "写 /etc/config/wayfinder 失败"
	auto_target="$(tx_autostart_target "$fresh" "$WAS_ENABLED")"
	tx_apply_autostart forward 1 1 "$auto_target" ||
		tx_fail "开机自启动作或目标状态未确认"
	phone_install || tx_fail "管理手机组件安装或本地身份初始化失败"
	refresh_luci "$ACL_CHANGED"
	if [ -n "$MIGRATE_FROM" ]; then
		begin_data_write || tx_fail "迁移前数据原状态或完整备份未确认"
		run_migrate
	fi
	port="$(uci -q get wayfinder.main.port)"
	# 一次读取，保留真实返回状态；非零的残留输出也不得作启用或禁用。
	if enabled="$(uci -q get wayfinder.main.enabled 2>/dev/null)"; then
		enabled_read_status=ok
	else
		enabled_read_status=failed
	fi
	case "$enabled" in
	1) enabled_value_class=one ;;
	'') enabled_value_class=empty ;;
	*) enabled_value_class=other ;;
	esac
	enabled_signal="$(tx_enabled_signal "$enabled_read_status" "$enabled_value_class")"
	unset enabled
	start_plan="$(tx_start_plan forward 1 "$fresh" "$WAS_RUNNING" "$enabled_signal" "$SERVICE_TOUCHED")"
	safe06_recheck pre_start || tx_fail "SAFE06: installed data or mount ownership not verified (pre_start)"
	case "$start_plan" in
	skip)
		if [ "$fresh" = 0 ] && [ "$WAS_RUNNING" = 0 ]; then
			say "升级前服务没有运行，升级后保持停止（需要时运行 /etc/init.d/wayfinder start）"
		else
			warn "uci 里 wayfinder.main.enabled 不是 1，不启动服务"
		fi
		;;
	start)
		begin_uci_write && begin_data_write || tx_fail "启服前配置或数据恢复依据未确认"
		safe06_recheck pre_start || tx_fail "SAFE06: installed data or mount ownership not verified (pre_start)"
		u_begin_opaque || tx_fail "启服前配置归属未确认"
		SERVICE_TOUCHED=1
		say "启动服务，等健康检查（最多 $HEALTH_WAIT 秒）…"
		start_rc=0
		"$WF_INIT" start >/dev/null 2>&1 || start_rc=$?
		if u_end_opaque "$start_rc"; then
			start_state=ok
			if wait_health "${port:-2026}" "$HEALTH_WAIT"; then
				health_state=ok
				say "健康检查通过"
			else
				health_state=failed
			fi
		else
			start_state=failed
		fi
		;;
	*) tx_fail "服务原状态或启动计划无法核实" ;;
	esac
	safe06_recheck pre_finish || tx_fail "SAFE06: installed data or mount ownership not verified (pre_finish)"
	if [ "$start_state" != failed ] && [ "$health_state" != failed ]; then
		u_guard opaque || tx_fail "完成前 wayfinder 配置暂存或归属未确认"
	fi
	autostart_final="$(tx_autostart_finish 1 "$auto_target" "$AUTOSTART_ACTIONS" "$(tx_autostart_state)")"
	if [ "$(tx_service_finish 1 "$start_plan" "$start_state" "$health_state" "$autostart_final")" != cleanup ]; then
		[ "$start_state" != failed ] || tx_fail "服务启动命令未确认成功"
		[ "$health_state" != failed ] ||
			tx_fail "$HEALTH_WAIT 秒内健康检查没有通过（http://127.0.0.1:${port:-2026}${HEALTH_PATH}），日志见 logread -e wayfinder"
		tx_fail "完成前开机自启或服务状态未确认"
	fi
	journal_forward_complete || tx_fail "程序或系统最终记录未完整确认"
	if [ "$PHONE_INSTALL" = 1 ]; then
		/bin/sh "$OLD/phone/install.sh" verify-onboard || tx_fail "管理手机组件或专用账号在安装期间发生变化"
	fi
	uci_backup_cleanup_ready || tx_fail "完成前原配置及依赖备份资格未完整确认"
	safe06_recheck pre_cleanup || tx_fail "SAFE06: installed data or mount ownership not verified (pre_cleanup)"
	TX=0
	cleanup_backups
	rm -rf "$STAGE"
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
	[ -f "$SRC/share/phone-owner.tar.gz" ] || die 1 "安装包里缺少管理手机组件"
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
		if phone_hints; then die 1 "主插件缺失，保留的手机接入组件状态无法核实"; fi
		say "没有发现已安装的 Wayfinder"
		exit 0
	fi
	strict_protected && die 1 "仍有严格代理设备；请先显式解除或替换防护，再卸载"
	[ ! -x "$WF_STRICT_INIT" ] || "$WF_STRICT_INIT" disable >/dev/null 2>&1
	say "停止服务并关闭开机自启…"
	stop_all || die 1 "面板、内核或托管的手机接入服务未确认停止，卸载中止"
	phone_control retire || die 1 "管理手机接入服务或开机状态未确认，卸载中止"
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
