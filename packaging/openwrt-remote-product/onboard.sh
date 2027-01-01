#!/bin/sh
# Sourced by install-owner.sh inside an exclusive, root-only directory of
# the primary installer. A successful commit discards this entire journal.
: "${state:?}" "${dst:?}" "${svc:?}" "${uci_file:?}" "${lock:?}"
phone=/usr/libexec/wayfinder-phone
journal=./transaction
start_link=/etc/rc.d/S98wayfinder-remote-owner
stop_link=/etc/rc.d/K09wayfinder-remote-owner

phone_pristine() {
    local p name
    for p in "$state" "$dst" "$dst.old" "$dst.new" "$dst.failed" "$svc" "$svc.new" "$svc.restore" \
        "$uci_file" "$phone" /etc/wayfinder-owner-tunnel /var/run/wayfinder-remote-product \
        /etc/config/wayfinder_remote_* /etc/init.d/wayfinder-remote-* \
        /etc/rc.d/[SK]??wayfinder-remote-owner; do
        [ ! -e "$p" ] && [ ! -L "$p" ] || return 1
    done
    for name in wfremote wfconnect wfaccess wfsetup; do
        unused_account "$name" || return 1
    done
    owner_delta_clean &&
        [ "$(ubus -S call service list '{"name":"wayfinder-remote-owner"}')" = '{}' ]
}

phone_preflight() {
    local p
    [ "$(owner_metadata . directory)" = 0:700 ] && [ ! -e "$journal" ] && [ ! -L "$journal" ] ||
        fail 'fresh private staging directory required'
    for p in /etc /etc/config /etc/init.d /etc/rc.d /usr /usr/libexec; do
        case "$(owner_metadata "$p" directory)" in
            0:7[015][015]) ;;
            *) fail 'unsafe management parent directory' ;;
        esac
    done
    # Status 11 tells the primary installer to leave a previous installation
    # untouched. Once the transaction has begun, every error is fatal.
    phone_pristine || exit 11
}

# A failed step must never turn a competing creation into a rollback
# target. The staged executable directory and init file are renamed on
# their original filesystem, so their identities survive publication.
phone_claim() {
    /usr/bin/ucode -lfs -e '
        let s = fs.lstat(ARGV[0]);
        if (!s || s.uid != 0) exit(1);
        printf("%d:%d %d %s\n", s.dev.major, s.dev.minor, s.inode, ARGV[1]);
    ' "$1" "${1%.new}" >>"$journal/owned"
}

# Record only metadata and digests of newly created paths. Never copy a
# password database, key, token or identity into the installation archive.
phone_snapshot() {
    local kind path more link disk inode
    [ ! -e "$state/owner.json" ] && [ ! -L "$state/owner.json" ] &&
        [ ! -e "$state/setup.pending" ] && [ ! -L "$state/setup.pending" ] &&
        [ ! -e /etc/wayfinder-owner-tunnel ] && [ ! -L /etc/wayfinder-owner-tunnel ] || return 1
    /usr/bin/ucode -lfs -e '
        function walk(path, dev) {
            let s = fs.lstat(path);
            if (!s || s.uid != 0 || (s.mode & 0022)) exit(1);
            let disk = sprintf("%d:%d", s.dev.major, s.dev.minor);
            if (dev && dev != disk) exit(1);
            if (s.type != "directory" && (s.type != "file" || s.nlink != 1)) exit(1);
            printf("%s %s %s %d %d %o\n", s.type, path, disk, s.inode, s.gid, s.mode);
            if (s.type == "directory") {
                let names = fs.lsdir(path);
                if (type(names) != "array") exit(1);
                for (let name in sort(names)) {
                    if (!match(name, /^[a-zA-Z0-9_.-]+$/)) exit(1);
                    walk(path + "/" + name, disk);
                }
            }
        }
        for (let path in ARGV) if (fs.lstat(path)) walk(path);
    ' /etc/passwd /etc/group /etc/shadow "$state" "$dst" "$dst.new" "$svc" "$svc.new" \
        "$uci_file" "$phone" >"$journal/tree" || return 1
    while read -r kind path more; do
        printf '%s %s %s\n' "$kind" "$path" "$more" || return 1
        if [ "$kind" = file ]; then sha256sum "$path" || return 1; fi
    done <"$journal/tree"
    while read -r kind path disk inode more; do
        case "$path" in
            "$state"|"$dst"|"$dst.new"|"$svc"|"$svc.new"|"$uci_file"|"$phone")
                grep -Fqx "$disk $inode ${path%.new}" "$journal/owned" || return 1 ;;
        esac
    done <"$journal/tree"
    for link in "$start_link" "$stop_link"; do
        if [ -L "$link" ]; then
            grep -Fqx "$link" "$journal/links" || return 1
            [ "$(readlink "$link")" = ../init.d/wayfinder-remote-owner ] || return 1
            printf 'link %s\n' "$link" || return 1
        else
            [ ! -e "$link" ] || return 1
        fi
    done
}

phone_exit() {
    local rc="$1"
    trap - EXIT
    if ! phone_snapshot >"$journal/next" || ! mv "$journal/next" "$journal/receipt"; then rc=1; fi
    rmdir "$lock" || rc=1
    exit "$rc"
}

phone_begin() {
    phone_pristine || fail 'management state changed while preparing installation'
    mkdir -m 0700 "$journal"
    sha256sum /etc/passwd /etc/group /etc/shadow >"$journal/accounts"
    trap 'phone_exit "$?"' EXIT
    trap 'exit 1' INT HUP TERM
}

phone_publish() {
    local uid gid option
    provision_account wfsetup || fail 'cannot provision independent setup account'
    uid="$(id -u wfsetup)"
    gid="$(id -g wfsetup)"
    account_plan wfsetup "$uid:$gid"
    [ "$uid" -lt 65534 ] && [ "$gid" -lt 65534 ] || fail 'unsupported setup account'
    ( set -C; printf '%s:%s\n' "$uid" "$gid" >"$state/phone.uid" )
    ( set -C; dd if=/dev/urandom bs=32 count=1 >"$state/phone.key" 2>/dev/null )
    ( set -C; printf 'unconfigured\n' >"$state/phone.new" )
    [ "$(owner_metadata "$state/phone.uid" file)" = 0:600 ] &&
        [ "$(owner_metadata "$state/phone.key" file)" = 0:600 ] &&
        [ "$(owner_metadata "$state/phone.new" file)" = 0:600 ] &&
        printf 'unconfigured\n' | cmp -s - "$state/phone.new" &&
        [ "$(wc -c <"$state/phone.key")" -eq 32 ] || fail 'invalid setup credentials'
    mkdir -m 0755 "$phone"
    phone_claim "$phone"
    [ "$(owner_metadata "$phone" directory)" = 0:755 ] || fail 'invalid connector directory'
    "$dst/wayfinder-remote" product-check-accounts
    "$dst/wayfinder-remote" product-init >/dev/null
    owner_delta_clean || fail 'pending owner configuration'
    ( set -C; cat >"$uci_file" <<'EOF'
config service 'main'
    option owner_enabled '1'
    option enabled '1'
    option connector_enabled '1'
    option phone_setup '1'
    option port '24876'
EOF
    )
    phone_claim "$uci_file"
    [ "$(owner_metadata "$uci_file" file)" = 0:600 ] || fail 'private owner configuration required'
    for option in phone_setup enabled owner_enabled connector_enabled; do
        [ "$(uci -q get "wayfinder_remote_owner.main.$option")" = 1 ] || fail 'owner configuration not published'
    done
    owner_delta_clean || fail 'pending owner configuration'
    # No forced replacement of an existing boot link and no service start.
    ln -s ../init.d/wayfinder-remote-owner "$start_link"
    printf '%s\n' "$start_link" >>"$journal/links"
    ln -s ../init.d/wayfinder-remote-owner "$stop_link"
    printf '%s\n' "$stop_link" >>"$journal/links"
    "$svc" enabled || fail 'cannot verify management startup links'
    sync
}

phone_verify() {
    if ! {
        [ "$(owner_metadata "$journal" directory)" = 0:700 ] &&
        [ "$(owner_metadata "$journal/receipt" file)" = 0:600 ] &&
        [ "$(owner_metadata "$journal/accounts" file)" = 0:600 ] &&
        owner_delta_clean && phone_snapshot >"$journal/current" &&
        cmp -s "$journal/receipt" "$journal/current"
    }; then fail 'management state changed during installation'; fi
}

# OpenWrt helpers append one dedicated row per database. Undo only if
# filtering those four names restores all three original digests exactly.
phone_restore_accounts() (
    local tmp db sum passwd_lock=0 group_lock=0
    tmp="$(mktemp -d /etc/.wayfinder-restore.XXXXXX)" || exit 1
    trap '[ "$group_lock" = 0 ] || lock -u /var/lock/group
          [ "$passwd_lock" = 0 ] || lock -u /var/lock/passwd
          rm -f "$tmp/passwd" "$tmp/shadow" "$tmp/group"
          rmdir "$tmp"' EXIT
    lock /var/lock/passwd || exit 1
    passwd_lock=1
    lock /var/lock/group || exit 1
    group_lock=1
    phone_verify
    for db in passwd shadow group; do
        cp -p "/etc/$db" "$tmp/$db" &&
            sed -e '/^wfremote:/d' -e '/^wfsetup:/d' -e '/^wfconnect:/d' -e '/^wfaccess:/d' \
                "/etc/$db" >"$tmp/$db" || exit 1
        sum="$(sha256sum "$tmp/$db")" || exit 1
        grep -Fqx "${sum%% *}  /etc/$db" "$journal/accounts" || exit 1
    done
    for db in passwd shadow group; do
        if ! cmp -s "/etc/$db" "$tmp/$db"; then mv "$tmp/$db" "/etc/$db" || exit 1; fi
    done
    sha256sum -c -s "$journal/accounts" || exit 1
)

phone_undo() {
    phone_verify
    [ "$(ubus -S call service list '{"name":"wayfinder-remote-owner"}')" = '{}' ] ||
        fail 'managed service not stopped'
    phone_restore_accounts || fail 'dedicated accounts could not be safely restored'
    rm -f "$start_link" "$stop_link" "$svc" "$svc.new" "$uci_file"
    rm -rf "$dst" "$dst.new" "$state"
    if [ -d "$phone" ]; then rmdir "$phone"; fi
    rm "$journal/receipt"
}
