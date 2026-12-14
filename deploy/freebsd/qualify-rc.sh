#!/bin/sh
# Run as root in a disposable FreeBSD qualification guest. Use the host rc.subr,
# daemon, pkill and pwait with scratch pidfiles and a disposable child only.
set -eu
[ "$(uname -s)" = FreeBSD ] && [ "$(id -u)" = 0 ] || {
    echo "Requires a disposable FreeBSD host and root." >&2
    exit 1
}
src=$(dirname "$0")/freefsm
tmp=$(mktemp -d /tmp/freefsm-rc.XXXXXXXX)
cleanup() {
    # Both fixture children observe this file even if a stop assertion failed.
    touch "$tmp/release"
    for file in "$tmp/service.pid" "$tmp/other.pid"; do
        if [ -f "$file" ]; then
            lockf -kns -t 5 "$file" /usr/bin/true || :
        fi
    done
    rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
chmod 755 "$tmp"
install -d -o nobody -m 700 "$tmp/state"
cat > "$tmp/child" <<'CHILD'
#!/bin/sh
set -eu
base=${2%/*}
trap '[ -f "$base/hold" ] || exit 0' TERM
touch "$base/state/${2##*/}.ready"
while [ ! -f "$base/release" ]; do sleep 1; done
CHILD
chmod 755 "$tmp/child"
sed -e 's/^name="freefsm"$/name="freefsmrcprobe"/' \
    -e 's/^rcvar="freefsm_enable"$/rcvar="freefsmrcprobe_enable"/' \
    -e 's|^: .*freefsm_user:=.*|freefsm_user=nobody|' \
    -e "s|^: .*freefsm_config:=.*|freefsm_config=\"$tmp/service\"|" \
    -e "s|^pidfile=.*|pidfile=\"$tmp/service.pid\"|" \
    -e "s|^command=.*|command=\"$tmp/child\"|" "$src" > "$tmp/rc"
grep -Fxq "pidfile=\"$tmp/service.pid\"" "$tmp/rc"
grep -Fxq "command=\"$tmp/child\"" "$tmp/rc"
grep -Fxq "freefsm_config=\"$tmp/service\"" "$tmp/rc"
rc() { sh "$tmp/rc" "$1"; }
wait_ready() {
    for i in 1 2 3 4 5; do
        [ ! -f "$1" ] || return 0
        sleep 1
    done
    echo "Child not ready: $1" >&2
    return 1
}
must_fail() {
    if "$@"; then
        echo "Unexpected success: $*" >&2
        exit 1
    fi
}

# An unlocked stale file points at an actual unrelated daemon. Neither status
# nor stop may accept it, and rc.subr must still allow a new instance to start.
/usr/sbin/daemon -f -P "$tmp/other.pid" -u nobody "$tmp/child" -config "$tmp/other"
wait_ready "$tmp/state/other.ready"
# Even a locked file is insufficient if the process identity is wrong.
ln "$tmp/other.pid" "$tmp/service.pid"
must_fail rc onestatus
must_fail rc onestop
must_fail rc onerestart
pgrep -L -F "$tmp/other.pid" -x daemon >/dev/null
rm "$tmp/service.pid"
cp "$tmp/other.pid" "$tmp/service.pid"
must_fail rc onestatus
must_fail rc onestop
rc onestart
wait_ready "$tmp/state/service.ready"
rc onestatus
must_fail rc onestart
pgrep -L -F "$tmp/other.pid" -x daemon >/dev/null

# A child ignoring TERM keeps its supervisor alive. A failed restart must
# propagate the stop failure without even attempting to run the start command.
touch "$tmp/hold"
before=$(cat "$tmp/service.pid")
must_fail rc onerestart > "$tmp/restart.log" 2>&1
cat "$tmp/restart.log"
grep -Fq "within 35 seconds" "$tmp/restart.log"
if grep -q '^Starting ' "$tmp/restart.log"; then exit 1; fi
[ "$(cat "$tmp/service.pid")" = "$before" ]
rc onestatus

# daemon already forwarded its one TERM; let the fixture depart cooperatively.
other=$(cat "$tmp/other.pid")
touch "$tmp/release"
pwait -t 5 "$before"
pwait -t 5 "$other"
[ ! -e "$tmp/service.pid" ] && [ ! -e "$tmp/other.pid" ] || exit 1
rm "$tmp/release" "$tmp/hold" "$tmp/state/service.ready"
rc onerestart
wait_ready "$tmp/state/service.ready"
before=$(cat "$tmp/service.pid")
rm "$tmp/state/service.ready"
rc onerestart
wait_ready "$tmp/state/service.ready"
[ "$(cat "$tmp/service.pid")" != "$before" ]
rc onestop
must_fail rc onestatus
echo "FreeBSD rc.subr lifecycle qualification passed."
