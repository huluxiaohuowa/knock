# Sourced by deploy.sh with its deployment lock held.

report_upgrade() {
    [[ -n ${KNOCK_UPGRADE_STATUS_DIR:-} ]] || return 0
    local current
    current=$(service_image control)
    python3 - "$KNOCK_UPGRADE_STATUS_DIR" "$1" "${image##*:}" "$current" <<'PY'
import json
import os
from pathlib import Path
import sys
import tempfile

directory, phase, tag, control_image = sys.argv[1:]
destination = Path(directory) / "upgrade-status.json"
with tempfile.NamedTemporaryFile(mode="w", dir=directory, delete=False) as status:
    temporary = Path(status.name)
    try:
        json.dump({"phase": phase, "target_version": tag.rsplit("-", 1)[0],
                   "control_image": control_image}, status)
        status.flush()
        os.chmod(temporary, 0o644)
        temporary.replace(destination)
    finally:
        temporary.unlink(missing_ok=True)
PY
}

select_relay() {
    local temporary
    temporary=$(mktemp state/.relay-port.XXXXXX)
    chmod --reference=state/relay-port "$temporary"
    printf '%s\n' "$1" >"$temporary"
    mv -f "$temporary" state/relay-port
}

service_image() {
    local id
    id=$("${rolling[@]}" ps --all --quiet "$1")
    if [[ -n $id ]]; then
        docker inspect --format '{{.Config.Image}}' "$id"
    fi
}

roll_status() {
    local reply
    reply=$(relay_status) || die 'Cannot read the running control service.'
    printf '%s\n' "$reply" | python3 -c '
import json, sys
status = json.load(sys.stdin)
port = int(sys.argv[1])
if status["selected_port"] != port:
    sys.exit("The control API does not match this deployment.")
counts = status["active_by_port"]
print(sum(counts.values()), counts.get(sys.argv[2], 0) + counts.get("0", 0))
' "$(<state/relay-port)" "$1"
}

relay_ready() {
    python3 - "$1" "${KNOCK_RELAY_CHECK_HOST:-127.0.0.1}" <<'PY'
import socket
import sys
import time

port, host = sys.argv[1:]
for _ in range(30):
    try:
        with socket.create_connection((host, int(port)), timeout=1):
            break
    except OSError:
        time.sleep(0.5)
else:
    sys.exit("The staged FRP listener did not become ready.")
PY
}

roll_relay() {
    local service=$1 port=$2 key=$3
    env "$key=$image" "${rolling[@]}" up -d --no-deps --pull never --wait --wait-timeout 30 "$service"
    relay_ready "$port"
    save_pin "$key"
}

# The old control's relay-status handler takes the same mutex as approvals
# that assign a relay. The specific error proves it has observed the gate.
pause_approvals() {
    local response
    select_relay 0
    response=$(relay_status) || return 1
    printf '%s\n' "$response" | python3 -c '
import json, sys
sys.exit(json.load(sys.stdin).get("error") != "relay_selection_unavailable")
'
}

snapshot_busy() {
    local control_id
    control_id=$("${rolling[@]}" ps --quiet control)
    [[ -n $control_id ]] || die 'Cannot read the session snapshot without the running control.'
    docker cp "$control_id:/var/lib/knock/sessions.json" - | tar -xO | python3 -c '
from datetime import datetime, timezone
import json
import sys

sessions = json.load(sys.stdin)
now = datetime.now(timezone.utc)
for session in sessions.values():
    if session["state"] not in ("approved", "ready", "reconnecting"):
        continue
    deadline = datetime.fromisoformat(session["expires_at"].replace("Z", "+00:00"))
    if deadline > now:
        print("yes")
        break
else:
    print("no")
'
}

rolling_upgrade() {
    local selected alternate selected_port alternate_port selected_key alternate_key
    local counts total busy prior_control pause_marker=state/.relay-port-before-upgrade
    check_relay_ports
    [[ -s state/sessions.json ]] || die 'A shared session snapshot is required for a rolling upgrade.'
    prior_control=$(service_image control)
    [[ -n $prior_control ]] || die 'Cannot find the running control in this Compose project. Check COMPOSE_PROJECT_NAME.'
    if [[ -e $pause_marker ]]; then
        selected_port=$(<"$pause_marker")
        [[ $selected_port == "$port_a" || $selected_port == "$port_b" ]] ||
            die 'The saved relay selector needs operator recovery.'
        if [[ $(<state/relay-port) == 0 ]]; then select_relay "$selected_port"; fi
        "${rolling[@]}" start control
        rm -f "$pause_marker"
    fi
    selected_port=$(<state/relay-port)
    case "$selected_port" in
        "$port_a") selected=relay-a; selected_key=KNOCK_RELAY_A_IMAGE
                   alternate=relay-b; alternate_key=KNOCK_RELAY_B_IMAGE; alternate_port=$port_b ;;
        "$port_b") selected=relay-b; selected_key=KNOCK_RELAY_B_IMAGE
                   alternate=relay-a; alternate_key=KNOCK_RELAY_A_IMAGE; alternate_port=$port_a ;;
        *) die 'The deployment has no valid selected relay.' ;;
    esac
    [[ -n $(service_image "$selected") ]] || die 'The selected relay is not in this Compose project.'
    roll_status "$alternate_port" >/dev/null
    report_upgrade staging
    trap 'if (( $? != 0 )); then report_upgrade failed || true; fi' EXIT
    docker pull "$image"

    if [[ $(service_image "$selected") != "$image" ]]; then
        printf 'Waiting for %s to have no sessions before staging it.\n' "$alternate"
        while :; do
            counts=$(roll_status "$alternate_port")
            read -r total busy <<<"$counts"
            [[ $busy == 0 ]] && break
            sleep 3
        done
        if [[ $(service_image "$alternate") != "$image" ]]; then
            roll_relay "$alternate" "$alternate_port" "$alternate_key"
        else
            relay_ready "$alternate_port"
        fi
        select_relay "$alternate_port"
        roll_status "$selected_port" >/dev/null
        printf 'New approvals use %s. Existing sessions remain on %s.\n' "$alternate" "$selected"
        alternate=$selected
        alternate_port=$selected_port
        alternate_key=$selected_key
    fi

    if [[ $(service_image "$alternate") != "$image" ]]; then
        report_upgrade waiting_relay
        printf 'Waiting for %s to drain before replacing it.\n' "$alternate"
        while :; do
            counts=$(roll_status "$alternate_port")
            read -r total busy <<<"$counts"
            [[ $busy == 0 ]] && break
            sleep 3
        done
        roll_relay "$alternate" "$alternate_port" "$alternate_key"
    fi

    if [[ $prior_control != "$image" ]]; then
        report_upgrade waiting_control
        printf 'Waiting for all support sessions to finish before updating control.\n'
        selected_port=$(<state/relay-port)
        recover_control() {
            if [[ -e $pause_marker ]]; then
                select_relay "$selected_port"
                env "KNOCK_CONTROL_IMAGE=$prior_control" "${rolling[@]}" up -d --no-deps --pull never control
                rm -f "$pause_marker"
            fi
        }
        trap 'result=$?; recover_control; if (( result != 0 )); then report_upgrade failed || true; fi' EXIT
        trap 'exit 130' INT
        trap 'exit 143' TERM
        while :; do
            counts=$(roll_status 0)
            read -r total busy <<<"$counts"
            if [[ $total == 0 ]]; then
                printf '%s\n' "$selected_port" >"$pause_marker"
                pause_approvals || die 'Could not close the approval gate.'
                busy=$(snapshot_busy)
                if [[ $busy == no ]]; then break; fi
                select_relay "$selected_port"
                rm -f "$pause_marker"
            fi
            sleep 3
        done
        report_upgrade updating_control
        "${rolling[@]}" stop control
        select_relay "$selected_port"
        env "KNOCK_CONTROL_IMAGE=$image" "${rolling[@]}" up -d --no-deps --pull never --wait --wait-timeout 30 control
        roll_status 0 >/dev/null
        save_pin KNOCK_CONTROL_IMAGE
        rm -f "$pause_marker"
    fi
    report_upgrade complete
    trap - EXIT INT TERM
    printf 'Both support relays and the control service now run %s.\n' "$image"
}
