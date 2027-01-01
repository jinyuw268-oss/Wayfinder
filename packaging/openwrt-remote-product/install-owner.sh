#!/bin/sh
# Also consumed by the primary installer's fresh-install transaction. The
# standalone maintenance operations never turn on management automatically.
set -eu
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
[ "$(id -u)" = 0 ] || exit 1
cd "$(dirname "$0")"
state=/etc/wayfinder-remote-product
dst=/usr/libexec/wayfinder-remote-owner
svc=/etc/init.d/wayfinder-remote-owner
uci_file=/etc/config/wayfinder_remote_owner
lock=/var/lock/wayfinder-remote-owner.lock
fail() { printf '%s\n' "$1" >&2; exit 1; }
connector_account=new
access_account=new
if [ "$#" = 4 ] && [ "$2" = --network-accounts ] && { [ "$1" = install ] || [ "$1" = upgrade ]; }; then
    connector_account="$3"
    access_account="$4"
else
    [ "$#" = 1 ] || fail 'one management operation required'
fi
onboard=0
case "$1" in
    install|upgrade|rollback|uninstall|initialize) ;;
    onboard|verify-onboard|undo-onboard) onboard=1 ;;
    *) fail 'use install, upgrade, rollback, uninstall or initialize';;
esac
# Stock OpenWrt provides ucode fs even when BusyBox has no stat applet.
# Do not follow links, discard special bits or accept hard-linked files.
owner_metadata() {
    /usr/bin/ucode -lfs -e '
        let s = fs.lstat(ARGV[0]);
        if (!s || s.type != ARGV[1] || (s.type == "file" && s.nlink != 1)) exit(1);
        printf("%d:%o", s.uid, s.mode);
    ' "$1" "$2"
}
# OpenWrt keeps an empty private delta after uci commit and revert.
# Reject any data, including changes the UCI parser cannot interpret.
owner_delta_clean() {
    local dir=/tmp/.uci delta=/tmp/.uci/wayfinder_remote_owner
    [ ! -L "$dir" ] && [ ! -L "$delta" ] || return 1
    [ ! -e "$dir" ] || [ "$(owner_metadata "$dir" directory)" = 0:700 ] || return 1
    [ ! -e "$delta" ] || { [ "$(owner_metadata "$delta" file)" = 0:600 ] && [ ! -s "$delta" ]; }
}
[ -x /usr/bin/ucode ] && [ "$(owner_metadata / directory)" != "" ] || fail 'ucode with the fs module required'
mkdir "$lock" || fail 'another owner operation is in progress'
trap 'rmdir "$lock" 2>/dev/null || :' EXIT
for p in "$dst" "$state" "$svc" "$uci_file" "$dst.old" "$dst.failed" "$dst.new" "$svc.new" "$svc.restore" "$state/upgrade.pending" "$state/account.uid" "$state/network.uids" "$state/state"; do
    [ ! -L "$p" ] || fail 'linked owner path'
done
verify_slot() (
    [ "$(owner_metadata "$1" directory)" = 0:755 ] || exit 1
    cd "$1"
    for name in managed wayfinder-remote service owner.html owner.js owner.css; do
        case "$name" in
            managed) mode=600 ;;
            service|wayfinder-remote) mode=755 ;;
            *) mode=644 ;;
        esac
        [ "$(owner_metadata "$name" file)" = "0:$mode" ] || exit 1
    done
    sha256sum wayfinder-remote service owner.html owner.js owner.css | cmp - managed >/dev/null
)
unused_account() {
    local db
    if id "$1" >/dev/null 2>&1; then return 1; fi
    for db in /etc/passwd /etc/shadow /etc/group; do
        [ -f "$db" ] && [ ! -L "$db" ] && [ -r "$db" ] || return 1
        if grep -q "^$1:" "$db"; then return 1; else [ "$?" = 1 ] || return 1; fi
    done
}
account_plan() {
    local uid gid
    if [ "$2" = new ]; then
        unused_account "$1" || fail 'account name already in use; verify dedicated accounts before migration'
        return
    fi
    uid="$(id -u "$1")" && gid="$(id -g "$1")" &&
    [ "$uid" -gt 0 ] && [ "$gid" -gt 0 ] && [ "$2" = "$uid:$gid" ] &&
    [ "$uid" -ne 65534 ] && [ "$gid" -ne 65534 ] && [ "$uid" -le 1073741824 ] && [ "$gid" -le 1073741824 ] &&
    [ "$(id -gn "$1")" = "$1" ] && grep -q "^$1:x:$uid:$gid:[^:]*:/nonexistent:/bin/false$" /etc/passwd &&
    grep -q "^$1:[x!*]:" /etc/shadow && [ "$(grep -c "^$1:" /etc/shadow)" = 1 ] &&
    awk -F: -v name="$1" -v uid="$uid" -v gid="$gid" '
        FILENAME == "/etc/passwd" { if ($1 == name || $3 == uid || $4 == gid) users++; next }
        $1 == name || $3 == gid {
            if ($1 != name || $3 != gid || ($4 != "" && $4 != name)) bad = 1
            groups++; next
        }
        index("," $4 ",", "," name ",") { bad = 1 }
        END { exit (bad || users != 1 || groups != 1) }
    ' /etc/passwd /etc/group || fail 'unrecognized or shared service account or user and group IDs'
}
provision_account() (
    # Use the package manager's system account helpers only on the live
    # device. Keep their shell variables and options local to this subshell.
    set +u
    export IPKG_INSTROOT=''
    . /lib/functions.sh || exit 1
    command -v lock >/dev/null && command -v group_add_next >/dev/null &&
        command -v user_add >/dev/null && [ -x /bin/false ] || exit 1
    account="$1"
    case "$account" in wfremote|wfaccess|wfconnect|wfsetup) ;; *) exit 1;; esac
    unused_account "$account" || exit 1
    gid="$(group_add_next "$account")" || exit 1
    case "$gid" in ''|0*|*[!0-9]*) exit 1;; esac
    user_add "$account" "" "$gid" "Wayfinder dedicated service" /nonexistent /bin/false || exit 1
    [ "$(id -g "$account")" = "$gid" ] && [ "$(id -gn "$account")" = "$account" ] &&
        [ "$(id -u "$account")" -gt 0 ] && grep -q "^$account:x:" /etc/shadow || exit 1
    if [ "$account" = wfremote ]; then id -u wfremote >"$state/account.uid"; fi
)
network_accounts() {
    if [ ! -e "$state/network.uids" ]; then
        if [ "$connector_account" = new ]; then
            provision_account wfconnect || fail 'cannot provision independent connector account'
            connector_account="$(id -u wfconnect):$(id -g wfconnect)"
        fi
        if [ "$access_account" = new ]; then
            provision_account wfaccess || fail 'cannot provision independent Access account'
            access_account="$(id -u wfaccess):$(id -g wfaccess)"
        fi
        ( set -C; printf '%s %s\n' "$connector_account" "$access_account" >"$state/network.uids" )
    fi
    ./wayfinder-remote product-check-accounts || fail 'management accounts must have dedicated, pinned non-root user and group IDs'
}
verify_account() {
    [ "$(owner_metadata "$state/account.uid" file)" = 0:600 ] &&
    [ "$(id -u wfremote)" = "$(cat "$state/account.uid")" ] && [ "$(id -u wfremote)" -gt 0 ] &&
    [ "$(id -gn wfremote)" = wfremote ] && [ "$(id -g wfremote)" -gt 0 ] || fail 'unrecognized service account'
}
check_disabled() {
    [ "$(owner_metadata "$uci_file" file)" = 0:600 ] || fail 'private UCI configuration required'
    owner_delta_clean || fail 'pending UCI configuration'
    changes="$(uci -q changes wayfinder_remote_owner)" || fail 'cannot inspect UCI configuration'
    [ -z "$changes" ] || fail 'uncommitted owner configuration'
    for key in enabled owner_enabled connector_enabled; do
        [ "$(uci -q get "wayfinder_remote_owner.main.$key")" = 0 ] || fail 'freeze, disable all owner switches and stop the owner before maintenance'
    done
    owner_delta_clean || fail 'pending UCI configuration'
    [ ! -S "$state/state/control.sock" ] && [ ! -S /var/run/wayfinder-remote-product/session.sock ] || fail 'owner still active'
}
if [ "$1" = install ] || [ "$1" = upgrade ] || [ "$onboard" = 1 ]; then
    for file in SHA256SUMS wayfinder-remote owner.html owner.css owner.js defaults service install.sh onboard.sh arch; do
        [ -f "$file" ] && [ ! -L "$file" ] || fail 'invalid extension'
    done
    sha256sum -c SHA256SUMS >/dev/null || fail 'bundle mismatch'
    [ "$(cat arch)" = "$(uname -m)" ] || fail 'architecture mismatch'
    if [ "$onboard" = 1 ]; then
        # shellcheck source=packaging/openwrt-remote-product/onboard.sh
        . ./onboard.sh
        case "$1" in
            verify-onboard) phone_verify; exit 0 ;;
            undo-onboard) phone_undo; exit 0 ;;
            onboard) phone_preflight; set -- install ;;
        esac
    fi
    ( . ./service; check_preview ) || fail 'owner installation conflicts with the separate preview service'
    [ ! -e "$dst.new" ] && [ ! -e "$svc.new" ] && [ ! -e "$svc.restore" ] || fail 'staging path busy'
    [ ! -e "$dst.old" ] || fail 'archive previous verified rollback slot first'
    for db in /etc/passwd /etc/group; do
        [ "$(owner_metadata "$db" file)" = 0:644 ] || fail 'dedicated service users require standard root-owned 0644 account databases'
    done
    case "$(owner_metadata /etc/shadow file)" in
        0:600|0:400|0:640) ;;
        *) fail 'private root-owned shadow database required' ;;
    esac
    if [ -e "$state/network.uids" ]; then
        [ "$#" = 1 ] || fail 'cannot replace pinned accounts'
        ./wayfinder-remote product-check-accounts || fail 'recover the originally pinned accounts first'
    else
        # Check both names and explicit migration choices before creating
        # even the first account. Never adopt a matching name by default.
        account_plan wfconnect "$connector_account"
        account_plan wfaccess "$access_account"
    fi
    # The installer uses umask 077 for state, but wfremote needs search
    # permission on the parent of its binary. Never chmod a shared directory.
    [ ! -L /usr/libexec ] || fail 'linked executable directory'
    if [ ! -e /usr/libexec ]; then mkdir -m 0755 /usr/libexec; fi
    [ -d /usr/libexec ] || fail 'invalid executable directory'
    case "$(owner_metadata /usr/libexec directory)" in
        0:7[15][15]) ;;
        *) fail 'root-owned executable directory with safe search permissions required' ;;
    esac
    if [ "$onboard" = 1 ]; then phone_begin; fi
fi
if [ "$1" = install ]; then
    [ ! -e "$dst" ] && [ ! -e "$svc" ] || fail 'already installed'
    if [ "$onboard" = 1 ]; then
        mkdir -m 0700 "$state"
        phone_claim "$state"
    elif [ ! -e "$state" ]; then
        mkdir -m 0700 "$state"
    fi
fi
[ "$(owner_metadata "$state" directory)" = 0:700 ] || fail 'private root state required'
if [ -e "$state/upgrade.pending" ] && [ "$1" != rollback ]; then fail 'unfinished update requires local rollback'; fi
if [ "$1" = install ]; then
    if [ -e "$uci_file" ]; then check_disabled; fi
    owner_delta_clean || fail 'pending UCI configuration'
    if ! id wfremote >/dev/null 2>&1; then
        [ ! -e "$state/account.uid" ] || fail 'recover the originally provisioned account first'
        provision_account wfremote || fail 'cannot provision a new dedicated wfremote account through OpenWrt'
    fi
else
    check_disabled
fi
verify_account
if [ "$1" = rollback ]; then
    [ ! -e "$svc.restore" ] || fail 'inspect interrupted service restoration'
    if [ -e "$dst.old" ]; then
        verify_slot "$dst.old" || fail 'rollback image failed verification'
        if [ -e "$dst" ]; then
            [ ! -e "$dst.failed" ] || fail 'preserve prior failed image before rollback'
            verify_slot "$dst" || fail 'unrecognized active extension'
        fi
    else
        [ -f "$state/upgrade.pending" ] || fail 'no rollback image'
        verify_slot "$dst" || fail 'cannot identify interrupted image'
    fi
else
    if [ "$1" != install ]; then
        verify_slot "$dst" && [ -f "$svc" ] && cmp "$dst/service" "$svc" >/dev/null || fail 'unrecognized extension'
    fi
fi
if [ "$1" = initialize ]; then
    ( . "$dst/service"; check_preview ) || fail 'owner initialization conflicts with the separate preview service'
    [ ! -e "$state/state" ] || fail 'existing identity or incomplete state'
    "$dst/wayfinder-remote" product-init
    printf 'ingressUid %s\n' "$(id -u wfremote)"
    exit 0
fi
if [ "$1" != install ] && [ -e "$svc" ]; then
    [ "$(owner_metadata "$svc" file)" = 0:755 ] || fail 'unsafe owner service'
    if ! cmp "$dst/service" "$svc" >/dev/null 2>&1; then
        [ "$1" = rollback ] && verify_slot "$dst.old" && cmp "$dst.old/service" "$svc" >/dev/null || fail 'service mismatch'
    fi
    # A clean shutdown normally leaves no record. Asking procd to stop an
    # absent service would report "Not found" even on successful maintenance.
    owner_record() {
        ubus -S call service list '{"name":"wayfinder-remote-owner"}'
    }
    record="$(owner_record)" || fail 'cannot inspect owner service'
    if [ "$record" != '{}' ]; then
        "$svc" stop
        [ "$(owner_record)" = '{}' ] || fail 'owner service still registered'
    fi
    "$svc" disable
fi
if [ "$1" = uninstall ]; then
    rm -f "$svc"
    for name in wayfinder-remote owner.html owner.js owner.css managed service; do rm -f "$dst/$name"; done
    rmdir "$dst"
    echo 'Removed ingress. Preserved identity, account, UCI, rollback files and local protection. Retire Tunnel, DNS and credentials separately.'
    exit 0
fi
if [ "$1" = rollback ]; then
    : >"$state/upgrade.pending"
    sync
    if [ -e "$dst.old" ]; then
        if [ -e "$dst" ]; then mv "$dst" "$dst.failed"; fi
        mv "$dst.old" "$dst"
    fi
    cp "$dst/service" "$svc.restore"
    chmod 0755 "$svc.restore"
    cmp "$dst/service" "$svc.restore"
    mv "$svc.restore" "$svc"
    verify_slot "$dst" && cmp "$dst/service" "$svc" || fail 'restoration failed'
    sync
    rm "$state/upgrade.pending"
    echo 'Restored disabled. Archive any interrupted staging files separately.'
    exit 0
fi
network_accounts
mkdir -m 0755 "$dst.new"
if [ "$onboard" = 1 ]; then phone_claim "$dst.new"; fi
for file in wayfinder-remote service owner.html owner.js owner.css; do
    cp "$file" "$dst.new/$file"
    cmp "$file" "$dst.new/$file"
done
chmod 0755 "$dst.new/wayfinder-remote" "$dst.new/service"
chmod 0644 "$dst.new/owner.html" "$dst.new/owner.css" "$dst.new/owner.js"
(cd "$dst.new" && sha256sum wayfinder-remote service owner.html owner.js owner.css >managed)
verify_slot "$dst.new" || fail 'staged image failed verification'
if [ "$onboard" = 1 ]; then
    ( set -C; cat "$dst.new/service" >"$svc.new" )
    phone_claim "$svc.new"
else
    cp "$dst.new/service" "$svc.new"
fi
chmod 0755 "$svc.new"
cmp "$dst.new/service" "$svc.new"
if [ "$onboard" = 0 ]; then
    if [ ! -e "$uci_file" ]; then cp defaults "$uci_file"; chmod 0600 "$uci_file"; fi
    check_disabled
fi
: >"$state/upgrade.pending"
sync
if [ "$1" = upgrade ]; then mv "$dst" "$dst.old"; fi
if [ "$onboard" = 1 ]; then
    [ ! -e "$dst" ] && [ ! -L "$dst" ] && [ ! -e "$svc" ] && [ ! -L "$svc" ] ||
        fail 'management paths changed during installation'
fi
mv "$dst.new" "$dst"
mv "$svc.new" "$svc"
verify_slot "$dst" && cmp "$dst/service" "$svc" || fail 'installed image failed verification'
sync
rm "$state/upgrade.pending"
if [ "$onboard" = 1 ]; then
    phone_publish
    exit 0
fi
echo 'Installed disabled. Verify owner settings and the local identity before enabling.'
