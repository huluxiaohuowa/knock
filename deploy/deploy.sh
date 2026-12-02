#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

die() { printf '%s\n' "$*" >&2; exit 1; }

registry=swr.cn-east-3.myhuaweicloud.com
image_path=huluxiaohuowa/knock

latest_image() {
    [[ $(uname -s) == Linux ]] || die 'Run this script on the Linux Docker host.'
    local arch version token
    case "$(uname -m)" in
        x86_64) arch=amd64 ;;
        aarch64|arm64) arch=arm64 ;;
        *) die 'Knock images are available for AMD64 and ARM64.' ;;
    esac
    version=${KNOCK_VERSION:-}
    if [[ -z $version ]]; then
        token=$(curl -fsSG --connect-timeout 10 --max-time 25 \
            --data-urlencode service=dockyard --data-urlencode "scope=repository:$image_path:pull" \
            "https://$registry/swr/auth/v2/registry/auth/" |
            python3 -c 'import json, sys; response = json.load(sys.stdin); print(response.get("token") or response["access_token"])') ||
            die 'Cannot request anonymous pull access to the Knock registry.'
        [[ $token =~ ^[A-Za-z0-9._~+/-]+=*$ ]] || die 'Unexpected anonymous registry token.'
        version=$(printf 'header = "Authorization: Bearer %s"\n' "$token" |
            curl -fsS --connect-timeout 10 --max-time 25 --config - "https://$registry/v2/$image_path/tags/list" |
            python3 -c '
import json, re, sys
versions = set()
for tag in json.load(sys.stdin)["tags"]:
    match = re.fullmatch(r"([0-9]+)\.([0-9]+)\.([0-9]+)-(amd64|arm64)", tag)
    if match and match[4] == sys.argv[1]:
        versions.add(tuple(map(int, match.groups()[:3])))
if versions:
    print(".".join(map(str, max(versions))))
' "$arch") || die 'Cannot list public Knock image tags.'
        [[ -n $version ]] || die 'No stable Knock image is available for this architecture.'
    fi
    version=${version#v}
    [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die 'Expected a version such as v0.1.16.'
    printf '%s/%s:%s-%s\n' "$registry" "$image_path" "$version" "$arch"
}

relay_port() {
    awk -F= '/^[[:space:]]*bindPort[[:space:]]*=/ {
        sub(/#.*/, "", $2); gsub(/[[:space:]]/, "", $2); print $2
    }' "config/$1.toml"
}

check_relay_ports() {
    port_a=$(relay_port relay-a)
    port_b=$(relay_port relay-b)
    [[ $port_a =~ ^[1-9][0-9]{0,4}$ && $port_b =~ ^[1-9][0-9]{0,4}$ ]] &&
        (( port_a <= 65535 && port_b <= 65535 && port_a != port_b )) ||
        die 'Configure two distinct FRP listener ports in the relay TOMLs.'
}

relay_status() {
    local token
    token=$(sed -n 's/^KNOCK_OPERATOR_TOKEN=\([A-Za-z0-9._~-]\{32,\}\)$/\1/p' config/knock.env)
    [[ -n $token ]] || die 'Set KNOCK_OPERATOR_TOKEN in config/knock.env.'
    [[ ${KNOCK_CONTROL_URL:-} == https://* ]] || die 'Set KNOCK_CONTROL_URL to the current HTTPS control address.'
    local tls=()
    if [[ -n ${KNOCK_CONTROL_CA:-} ]]; then
        tls=(--cacert "$KNOCK_CONTROL_CA")
    fi
    printf 'header = "Authorization: Bearer %s"\n' "$token" |
        curl -sS --connect-timeout 5 --max-time 10 "${tls[@]}" --config - \
            "${KNOCK_CONTROL_URL%/}/api/v1/sessions/relay-status"
}

save_pin() {
    python3 - "$1" "$image" <<'PY'
import os
from pathlib import Path
import re
import sys
import tempfile

key, image = sys.argv[1:]
env = Path(".env")
lines = env.read_text().splitlines(keepends=True)
setting = re.compile(rf"^[ \t]*(?:export[ \t]+)?{re.escape(key)}[ \t]*=")
with tempfile.NamedTemporaryFile(mode="w", dir=".", prefix=".env.", delete=False) as updated:
    temporary = updated.name
    try:
        updated.writelines(line for line in lines if not setting.match(line))
        if lines and not lines[-1].endswith("\n"):
            updated.write("\n")
        updated.write(f"{key}={image}\n")
        updated.flush()
        os.replace(temporary, env)
    finally:
        Path(temporary).unlink(missing_ok=True)
PY
}

mode=${1:-rolling}
case "$mode" in
    image) [[ $# == 1 ]] || die 'Usage: deploy.sh image'; latest_image; exit ;;
    single|rolling) [[ $# -le 1 ]] || die 'Usage: deploy.sh [single|rolling]' ;;
    upgrade) [[ $# -le 3 ]] || die 'Usage: deploy.sh upgrade [relay-a|relay-b|control|single [--maintenance]]' ;;
    *) die 'Usage: deploy.sh [rolling|single|image|upgrade SERVICE]' ;;
esac

umask 077
[[ -f .env && -f config/knock.env ]] || die 'Prepare .env and config/knock.env as described in the README.'
exec 9>.knock-deploy.lock
flock -n 9 || die 'Another Knock deployment is running in this directory.'
image=$(latest_image)
single=(docker compose -f compose.yml)
rolling=(docker compose -f compose.rolling.yml)

if [[ $mode == upgrade && $# == 1 ]]; then
    source ./upgrade-rolling.sh
    rolling_upgrade
    exit
fi

if [[ $mode != upgrade ]]; then
    export KNOCK_IMAGE=$image
    containers=$("${single[@]}" ps --all --quiet)
    [[ -z $containers ]] || die 'An installation already exists. Use deploy.sh upgrade.'
    services=(knock)
    compose=("${single[@]}")
    if [[ $mode == rolling ]]; then
        compose=("${rolling[@]}")
        services=(control relay-a relay-b)
        check_relay_ports
        mkdir -p state
        if [[ ! -e state/relay-port ]]; then
            printf '%s\n' "$port_a" >state/relay-port
        fi
    fi
    key=KNOCK_IMAGE
else
    service=$2
    services=("$service")
    compose=("${rolling[@]}")
    case "$service" in
        single)
            compose=("${single[@]}")
            services=(knock)
            key=KNOCK_IMAGE ;;
        control) key=KNOCK_CONTROL_IMAGE ;;
        relay-a) key=KNOCK_RELAY_A_IMAGE ;;
        relay-b) key=KNOCK_RELAY_B_IMAGE ;;
        *) die 'Upgrade target must be relay-a, relay-b, control, or single.' ;;
    esac
    case "$service" in
        single|control)
            [[ ${3:-} == --maintenance ]] || die 'Pause new admissions and drain existing sessions, then use --maintenance.' ;;
        *) [[ $# == 2 ]] || die 'Relay upgrades take no third argument.' ;;
    esac
    export "$key=$image"
    containers=$("${compose[@]}" ps --all --quiet "${services[@]}")
    [[ -n $containers || $service == relay-? ]] ||
        die 'No existing Compose service was found. Run this script from its deployment directory.'
fi

printf 'Pulling %s\n' "$image"
"${compose[@]}" pull "${services[@]}"
if [[ $mode == upgrade && $service != single ]]; then
    check_relay_ports
    selector=$(<state/relay-port)
    case "$service" in
        relay-a) target=$port_a ;;
        relay-b) target=$port_b ;;
        control) target=0 ;;
    esac
    status=$(relay_status) || die 'Cannot verify the current control service; no containers were replaced.'
    printf '%s\n' "$status" | python3 -c '
import json, sys
status = json.load(sys.stdin)
target, selector, port_a, port_b = map(int, sys.argv[1:])
if status["selected_port"] != selector or selector not in (port_a, port_b):
    sys.exit("The control API does not match this deployment’s relay selector.")
active = status["active_by_port"]
if (not target and active) or (target and (target == selector or str(target) in active or "0" in active)):
    sys.exit("The target may have live support sessions. Leave it running and try again after they drain.")
' "$target" "$selector" "$port_a" "$port_b"
fi
"${compose[@]}" up -d --no-deps --pull never --wait --wait-timeout 30 "${services[@]}"
save_pin "$key"
printf 'Deployed %s\n' "$image"
