#!/bin/sh
# One runtime parser: the application. --review only fingerprints operator-
# reviewed inputs; it does not convert systemd syntax or certify equivalence.
set -eu
root=${1:?supply destination root (use / for the live host)}
service_user=${2:-freefsm}
service_group=${3:-freefsm}
action=${4:-install}
source_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
fail() { echo "$1" >&2; exit 1; }
digest() {
    if command -v sha256sum >/dev/null 2>&1; then sha256sum | cut -d' ' -f1
    elif command -v sha256 >/dev/null 2>&1; then sha256 -q
    elif command -v shasum >/dev/null 2>&1; then shasum -a 256 | cut -d' ' -f1
    else fail 'A SHA256 tool is required for Linux configuration review'
    fi
}
# Linux activation uses GNU stat; keep DESTDIR packaging checks usable on BSD.
file_stat() {
    if [ "$(uname -s)" = FreeBSD ]; then
        case "$1" in uid) format=%u ;; mode) format=%Lp ;; links) format=%l ;; esac
        stat -f "$format" "$2"
    else
        case "$1" in uid) format=%u ;; mode) format=%a ;; links) format=%h ;; esac
        stat -c "$format" "$2"
    fi
}
case "$action" in install|--check|--review) ;; *) fail 'Unknown Linux installer action' ;; esac
case "$root" in /*) ;; *) fail 'Linux installation root must be absolute' ;; esac
root=${root%/}
config="$root/etc/freefsm.conf"
unit="$root/etc/systemd/system/freefsm.service"
operator_uid=$(id -u)
# DESTDIR is packaging, not activation. Unprivileged staging cannot assign root
# ownership; package activation must run the live installer as root.
if [ -z "$root" ] && [ "$operator_uid" != 0 ]; then
    fail 'Live Linux installation requires root'
fi
service_uid=$(id -u "$service_user") || fail 'Selected service user does not exist'
service_gid=$(getent group "$service_group" | cut -d: -f3)
[ -n "$service_gid" ] || fail 'Selected service group does not exist'
case "$service_user:$service_group" in *[!a-zA-Z0-9_.:-]*) fail 'Unsupported service identity spelling' ;; esac
case " $(id -G "$service_user") " in
    *" $service_gid "*) ;;
    *) fail 'Selected service user must belong to the selected config-reading group' ;;
esac
if [ -z "$root" ] && { [ "$service_uid" = 0 ] || [ "$service_gid" = 0 ]; }; then
    fail 'The live service must use an unprivileged user and group'
fi

# Never follow operator-input symlinks, hard links or writable parent directories.
# Limit staging checks to DESTDIR: its caller owns the surrounding build tree.
safe_path() {
    p=$1
    while :; do
        [ ! -L "$p" ] || fail 'Unsafe Linux installation path: symlinks are not supported'
        if [ -e "$p" ]; then
            [ "$(file_stat uid "$p")" = "$operator_uid" ] ||
                fail 'Linux installation inputs must be owned by the installing operator (root on a live host)'
            mode=$(file_stat mode "$p")
            [ $((0$mode & 0022)) -eq 0 ] ||
                fail 'Linux installation inputs and parents must not be group/other writable'
        fi
        [ "$p" != "${root:-/}" ] || break
        [ "$p" != / ] || break
        p=$(dirname "$p")
    done
}
safe_file() {
    safe_path "$1"
    if [ -e "$1" ]; then
        [ -f "$1" ] && [ "$(file_stat links "$1")" = 1 ] ||
            fail 'Linux installation inputs must be regular, single-link files'
    fi
}
safe_file "$config"
safe_file "$unit"
safe_file "$root/usr/local/bin/freefsm"
for dir in "$root/var/lib/freefsm" "$root/var/lib/freefsm/uploads" "$root/var/lib/freefsm/state" "$root/var/log/freefsm"; do
    # Runtime directories are legitimately service-owned; reject symlinks without
    # treating their ownership as configuration ownership.
    p=$dir
    while [ "$p" != "$root/var" ]; do
        [ ! -L "$p" ] || fail 'Unsafe runtime directory symlink'
        p=$(dirname "$p")
    done
done
safe_path "$root/var"

render_unit() {
    sed -e "s/^User=freefsm$/User=$service_user/" \
        -e "s/^Group=freefsm$/Group=$service_group/" "$source_dir/freefsm.service"
}

# Include alternate units and all applicable drop-in levels, even those that
# look unrelated. Do not implement a second systemd parser or guess precedence.
# Review requires inspecting the effective unit on the destination host as well.
overrides() {
    # Keep this in systemd search precedence order. The managed /etc unit must
    # be authoritative: a hash acknowledges review, not a competing entrypoint.
    # Reject every unit before it, even an identical copy which could diverge
    # on the next upgrade. Lower-priority units remain shadowed and inventoried.
    managed_reached=false
    for base in etc/systemd/system.control run/systemd/system.control run/systemd/transient \
        run/systemd/generator.early etc/systemd/system etc/systemd/system.attached \
        run/systemd/system run/systemd/system.attached run/systemd/generator \
        usr/local/lib/systemd/system usr/lib/systemd/system lib/systemd/system run/systemd/generator.late; do
        if [ "$base" = etc/systemd/system ]; then managed_reached=true; fi
        # Standard merged-/usr alias is already covered by usr/lib. Do not
        # traverse a staging symlink into the host's /usr tree.
        if [ "$base" = lib/systemd/system ] && [ -L "$root/lib" ]; then
            case "$(readlink "$root/lib")" in usr/lib|/usr/lib) continue ;; esac
            fail 'Unrecognized systemd library directory symlink; review destination layout'
        fi
        for dir in "$root/$base/service.d" "$root/$base/freefsm.service.d"; do
            [ ! -L "$dir" ] || fail 'Review and replace symlinked systemd drop-in directories before installation'
            if [ -d "$dir" ]; then
                for file in "$dir"/*.conf; do
                    [ -e "$file" ] || [ -L "$file" ] || continue
                    safe_file "$file"
                    # These directives bypass the managed parser or selected
                    # identity. Even a review fingerprint cannot bless a second
                    # file parser. Remove/reconcile them before taking a review.
                    if grep -Eq '^[[:space:]]*(EnvironmentFile|ExecStart|User|Group)[[:space:]]*(=|\\$)' "$file"; then
                        fail 'Reconcile systemd drop-ins before migration: EnvironmentFile, ExecStart, User and Group overrides are incompatible with this managed installation. See deploy/linux-config-migration.md.'
                    fi
                    printf '%s\n' "$file"
                done
            fi
        done
        file="$root/$base/freefsm.service"
        if [ "$file" != "$unit" ] && { [ -e "$file" ] || [ -L "$file" ]; }; then
            safe_file "$file"
            if [ "$managed_reached" = false ]; then
                fail 'A higher-priority systemd unit shadows the managed /etc unit. Reconcile its source and remove the competing unit before installation; a review fingerprint cannot authorize it. See deploy/linux-config-migration.md.'
            fi
            printf '%s\n' "$file"
        fi
    done
}
# Capture in a checked substitution: never hide a failed safety check in a pipe.
override_paths=$(overrides)
fingerprint() {
    {
        printf 'freefsm-dotenv-migration-v1\nuser=%s\ngroup=%s\n' "$service_user" "$service_group"
        for file in "$config" "$unit" "$root/usr/local/bin/freefsm"; do
            printf '%s\n' "$file"
            if [ -f "$file" ]; then digest < "$file"; else printf 'absent\n'; fi
        done
        printf '%s\n' "$override_paths" | while IFS= read -r file; do
            [ -n "$file" ] || continue
            printf '%s\n' "$file"
            digest < "$file"
        done
        render_unit | digest
    } | digest
}
review_needed=false
if [ -e "$config" ] || [ -e "$unit" ] || [ -e "$root/usr/local/bin/freefsm" ] || [ -n "$override_paths" ]; then
    # Exact managed unit + no override is a known dotenv installation. All other
    # cases need explicit review, including a preexisting file on a "fresh" host.
    if [ ! -f "$config" ] || [ ! -f "$unit" ] || [ -n "$override_paths" ] ||
        ! render_unit | cmp -s - "$unit"; then
        review_needed=true
    fi
fi
if [ "$action" = --review ]; then
    fingerprint
    exit 0
fi
if [ "$review_needed" = true ]; then
    reviewed=${LINUX_CONFIG_REVIEW:-}
    [ -n "$reviewed" ] && [ "$reviewed" = "$(fingerprint)" ] ||
        fail 'Linux config/service migration requires review. Stop the service; follow deploy/linux-config-migration.md, then supply the exact LINUX_CONFIG_REVIEW fingerprint. No settings have been converted.'
fi
[ "$action" != --check ] || exit 0

install -d "$root/etc/systemd/system"
if [ ! -e "$config" ]; then
    install -o "$operator_uid" -g "$service_group" -m 640 "$source_dir/freefsm.conf.sample" "$config"
else
    chown "$operator_uid:$service_group" "$config"
    chmod 640 "$config"
fi
render_unit > "$unit"
chmod 644 "$unit"
install -d -o "$service_user" -g "$service_group" -m 750 "$root/var/lib/freefsm" "$root/var/log/freefsm" "$root/var/lib/freefsm/uploads"
install -d -o "$service_user" -g "$service_group" -m 700 "$root/var/lib/freefsm/state"
