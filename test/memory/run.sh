#!/bin/sh
# Run the production Micro gate in uniquely owned disposable containers.
# Never run it on a live router.
set -eu

MODE=micro
REFERENCE=ed76b58023c621007ee2f5b6fab3f6e524b0cc00
GEO_CONTROL=845a0381f729511300d9d24048a171b4d5ed093f
reference=0
geo_matrix=0
if [ "$#" -ne 0 ]; then
    if [ "$#" -eq 1 ] && [ "$1" = --reference ]; then
        reference=1
    elif [ "$#" -eq 1 ] && [ "$1" = --geo-matrix ]; then
        geo_matrix=1
        MODE=geo
    else
        echo "usage: sh test/memory/run.sh [--reference|--geo-matrix]" >&2
        exit 1
    fi
fi

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
mkdir -p "$ROOT/.agents-work/memory-regression"
OUT=$(mktemp -d "$ROOT/.agents-work/memory-regression/run.XXXXXX")
OWNER="$(basename "$OUT" | tr '[:upper:]' '[:lower:]')-$$"
IMAGE=keenproxy-memory-${OWNER}
CONTAINER=keenproxy-memory-${OWNER}
IMAGE_OWNED=0
CONTAINER_OWNED=0
IMAGE_ID=
HOST_UID=$(id -u)
HOST_GID=$(id -g)
HANDOFF_CONTAINER=${CONTAINER}-handoff
HANDOFF_OWNED=0
EVIDENCE_DIRTY=0
EVIDENCE_QUIESCENT=1
# Controller (no memory limit) + router (128 MiB, host PID namespace).
ROUTER_CONTAINER=${CONTAINER}-router
ROUTER_OWNED=0
ROUTER_PID=
ROUTER_MEMORY=134217728
MICRO_MEMORY=134217728

fail() {
    echo "ERROR: $*" >&2
    exit 1
}

# A failed inspect is not proof of absence. Require a successful list API response.
confirm_absent() {
    resource=$1
    shift
    if ! remaining=$(docker "$@" --format '{{.ID}}'); then
        echo "ERROR: cannot verify resource removal; Docker API unavailable: $resource" >&2
        return 1
    fi
    if [ -n "$remaining" ]; then
        echo "ERROR: owned resource remains: $resource" >&2
        return 1
    fi
}

# Walk only the mounted output trees, without following links or changing modes.
# Descriptor-relative operations keep symlinks from redirecting ownership changes.
evidence_handoff_script() {
    cat <<'PY'
import os
import signal
import stat
import sys

def deadline(signum, frame):
    raise TimeoutError("evidence ownership handoff exceeded 60 seconds")

signal.signal(signal.SIGALRM, deadline)
signal.alarm(60)
uid, gid = map(int, sys.argv[1:3])
flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW

def handoff(directory):
    with os.scandir(directory) as entries:
        for entry in entries:
            info = entry.stat(follow_symlinks=False)
            if stat.S_ISDIR(info.st_mode):
                child = os.open(entry.name, flags, dir_fd=directory)
                try:
                    handoff(child)
                finally:
                    os.close(child)
            else:
                if not (stat.S_ISREG(info.st_mode) or stat.S_ISLNK(info.st_mode)):
                    raise RuntimeError("refusing special-file evidence: " + entry.name)
                if info.st_nlink != 1:
                    raise RuntimeError("refusing hard-linked evidence: " + entry.name)
                os.chown(entry.name, uid, gid, dir_fd=directory, follow_symlinks=False)
    os.fchown(directory, uid, gid)

for root in sys.argv[3:]:
    directory = os.open(root, flags)
    try:
        handoff(directory)
    finally:
        os.close(directory)
PY
}

# A helper is necessary after an exited/OOMKilled workload: docker exec cannot run.
# It has no source/binary mount and is tracked before creation, including failures.
remove_owned_handoff() {
    if [ "$HANDOFF_OWNED" != 1 ]; then
        return 0
    fi
    if ! handoff_owner=$(docker container inspect --format '{{ index .Config.Labels "keenproxy.memory.owner" }}' "$HANDOFF_CONTAINER" 2>/dev/null); then
        confirm_absent "$HANDOFF_CONTAINER" container ls -a --filter "name=^/$HANDOFF_CONTAINER$" || return 1
    else
        if [ "$handoff_owner" != "$OWNER" ]; then
            echo "ERROR: refusing to remove handoff container owned by another run: $HANDOFF_CONTAINER" >&2
            return 1
        fi
        docker rm -f "$HANDOFF_CONTAINER" >>"$OUT/cleanup.log" 2>&1 || return 1
        confirm_absent "$HANDOFF_CONTAINER" container ls -a --filter "name=^/$HANDOFF_CONTAINER$" || return 1
    fi
    HANDOFF_OWNED=0
}

# Remove every router container created by this run, including the per-run
# containers the protocol loop names. Their saved State is the OOMKilled
# evidence, recorded before removal and checked by the protocol runner.
remove_protocol_containers() {
    protocol_status=0
    if [ "$ROUTER_OWNED" != 1 ]; then
        return 0
    fi
    for name in $(docker container ls -a --filter "name=^${ROUTER_CONTAINER}" --format '{{.Names}}'); do
        if owner=$(docker container inspect --format '{{ index .Config.Labels "keenproxy.memory.owner" }}' "$name" 2>/dev/null); then
            if [ "$owner" != "$OWNER" ]; then
                echo "ERROR: refusing to remove container owned by another run: $name" >&2
                protocol_status=1
                continue
            fi
            docker rm -f "$name" >>"$OUT/cleanup.log" 2>&1 || protocol_status=1
        fi
        if confirm_absent "$name" container ls -a --filter "name=^/$name$"; then
            :
        else
            protocol_status=1
        fi
    done
    ROUTER_OWNED=0
    return "$protocol_status"
}

normalize_evidence() {
    if [ "$EVIDENCE_DIRTY" != 1 ]; then
        return 0
    fi
    if [ "$EVIDENCE_QUIESCENT" != 1 ]; then
        echo "ERROR: refusing evidence handoff without proof the workload exited or was removed" >&2
        return 1
    fi
    if [ "$HANDOFF_OWNED" = 1 ]; then
        echo "ERROR: previous evidence handoff container was not removed" >&2
        return 1
    fi
    if docker container inspect "$HANDOFF_CONTAINER" >/dev/null 2>&1; then
        echo "ERROR: handoff container name collision: $HANDOFF_CONTAINER" >&2
        return 1
    fi
    set --
    for tree in results container-tmp; do
        if [ -L "$OUT/$tree" ]; then
            echo "ERROR: refusing symlink evidence root: $OUT/$tree" >&2
            return 1
        fi
        if [ -d "$OUT/$tree" ]; then
            set -- "$@" --mount "type=bind,src=$OUT/$tree,dst=/evidence/$tree"
        fi
    done
    HANDOFF_OWNED=1
    handoff_status=0
    docker create --name "$HANDOFF_CONTAINER" --label "keenproxy.memory.owner=$OWNER" \
        --network none --read-only --user 0:0 --pids-limit 32 --memory 128m --memory-swap 128m \
        --cap-drop ALL --cap-add CHOWN --cap-add DAC_OVERRIDE \
        --security-opt no-new-privileges --entrypoint python3 \
        "$@" "$IMAGE_ID" -B -c "$(evidence_handoff_script)" "$HOST_UID" "$HOST_GID" \
        /evidence/results /evidence/container-tmp >>"$OUT/cleanup.log" 2>&1 || handoff_status=$?
    if [ "$handoff_status" = 0 ]; then
        docker start -a "$HANDOFF_CONTAINER" >>"$OUT/cleanup.log" 2>&1 || handoff_status=$?
    fi
    if [ "$handoff_status" = 0 ]; then
        docker inspect --format '{{json .State}}' "$HANDOFF_CONTAINER" \
            >"$OUT/handoff.state.json" 2>>"$OUT/cleanup.log" || handoff_status=$?
    fi
    if [ "$handoff_status" = 0 ]; then
        python3 - "$OUT/handoff.state.json" >>"$OUT/cleanup.log" 2>&1 <<'PY' || handoff_status=$?
import json
import sys
from pathlib import Path

state = json.loads(Path(sys.argv[1]).read_text())
if (state.get("Status") != "exited" or state.get("OOMKilled") is not False
        or type(state.get("ExitCode")) is not int or state["ExitCode"] != 0):
    raise SystemExit("evidence handoff did not exit successfully: " + repr(state))
PY
    fi
    if ! remove_owned_handoff; then
        handoff_status=1
    fi
    if [ "$handoff_status" != 0 ]; then
        echo "ERROR: evidence ownership handoff failed; see $OUT/cleanup.log" >&2
        return 1
    fi
    EVIDENCE_DIRTY=0
}

# Register cleanup before creating any Docker resource.
# Host evidence is kept. An owned container and image are always removed;
# a failed /tmp copy is reported and does not keep the container alive.
remove_owned_container() {
    EVIDENCE_QUIESCENT=0
    if ! owner=$(docker container inspect --format '{{ index .Config.Labels "keenproxy.memory.owner" }}' "$CONTAINER" 2>/dev/null); then
        if confirm_absent "$CONTAINER" container ls -a --filter "name=^/$CONTAINER$"; then
            CONTAINER_OWNED=0
            EVIDENCE_QUIESCENT=1
        else
            cleanup_status=1
        fi
        return 0
    fi
    if [ "$owner" != "$OWNER" ]; then
        echo "ERROR: refusing to remove container owned by another run: $CONTAINER" >&2
        cleanup_status=1
        return 0
    fi
    docker stop --time 20 "$CONTAINER" >>"$OUT/cleanup.log" 2>&1 || cleanup_status=1
    EVIDENCE_DIRTY=1
    mkdir -p "$OUT/container-tmp" || cleanup_status=1
    if ! docker cp "$CONTAINER:/tmp/." "$OUT/container-tmp" >>"$OUT/cleanup.log" 2>&1; then
        echo "ERROR: artifact rescue failed for $CONTAINER; in-container /tmp was not copied. Host evidence remains at $OUT. Removing the owned container." >&2
        echo "artifact rescue failed; removing owned container without /tmp copy" >>"$OUT/cleanup.log" || true
        cleanup_status=1
    fi
    docker rm -f "$CONTAINER" >>"$OUT/cleanup.log" 2>&1 || cleanup_status=1
    if confirm_absent "$CONTAINER" container ls -a --filter "name=^/$CONTAINER$"; then
        CONTAINER_OWNED=0
        EVIDENCE_QUIESCENT=1
    else
        cleanup_status=1
    fi
}

remove_owned_image() {
    if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
        confirm_absent "$IMAGE" image ls --filter "reference=$IMAGE:latest" || cleanup_status=1
        return 0
    fi
    owner=$(docker image inspect --format '{{ index .Config.Labels "keenproxy.memory.owner" }}' "$IMAGE" 2>/dev/null) || owner=
    id=$(docker image inspect --format '{{.Id}}' "$IMAGE" 2>/dev/null) || id=
    if [ "$owner" != "$OWNER" ]; then
        echo "ERROR: refusing to remove image without our owner label: $IMAGE" >&2
        cleanup_status=1
        return 0
    fi
    if [ -n "$IMAGE_ID" ] && [ "$id" != "$IMAGE_ID" ]; then
        echo "ERROR: refusing to remove retagged image: $IMAGE" >&2
        cleanup_status=1
        return 0
    fi
    docker image rm "$IMAGE" >>"$OUT/cleanup.log" 2>&1 || cleanup_status=1
    confirm_absent "$IMAGE" image ls --filter "reference=$IMAGE:latest" || cleanup_status=1
}

cleanup() {
    result=$?
    trap - EXIT HUP INT TERM
    cleanup_status=0
    if [ "$CONTAINER_OWNED" = 1 ]; then
        remove_owned_container
    fi
    remove_protocol_containers || cleanup_status=1
    remove_owned_handoff || cleanup_status=1
    normalize_evidence || cleanup_status=1
    if [ "$IMAGE_OWNED" = 1 ]; then
        remove_owned_image
    fi
    if [ "$result" = 0 ] && [ "$cleanup_status" != 0 ]; then
        result=$cleanup_status
    fi
    printf '%s\n' "$result" >"$OUT/exit-code"
    printf 'Memory gate evidence: %s\n' "$OUT"
    exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' HUP TERM

build() {
    source=$1
    tags=$2
    output=$3
    (cd "$source" && CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" GOTOOLCHAIN="$TOOLCHAIN" \
        go build -buildvcs=false -trimpath -tags "$tags" -ldflags '-s -w -buildid=' \
        -o "$output" ./cmd/keenproxy)
}

claim_container() {
    if docker container inspect "$CONTAINER" >/dev/null 2>&1; then
        fail "container name collision: $CONTAINER"
    fi
    CONTAINER_OWNED=1
    EVIDENCE_QUIESCENT=0
}

# Saved success from docker start is insufficient: recheck immediately before handoff.
# Cleanup instead requires positive removal proof, even if stop or rm failed.
confirm_workload_exited() {
    EVIDENCE_QUIESCENT=0
    if ! workload_state=$(docker container inspect --format '{{.State.Status}} {{.State.Running}}' "$CONTAINER"); then
        echo "ERROR: cannot confirm workload quiescence: $CONTAINER" >&2
        return 1
    fi
    if [ "$workload_state" != 'exited false' ]; then
        echo "ERROR: refusing evidence handoff for unconfirmed exited workload: $workload_state" >&2
        return 1
    fi
    EVIDENCE_QUIESCENT=1
}

release_container() {
    if ! owner=$(docker container inspect --format '{{ index .Config.Labels "keenproxy.memory.owner" }}' "$CONTAINER" 2>/dev/null); then
        echo "ERROR: cannot confirm owner before removal: $CONTAINER" >&2
        exit 1
    fi
    if [ "$owner" != "$OWNER" ]; then
        echo "ERROR: refusing to remove container owned by another run: $CONTAINER" >&2
        exit 1
    fi
    confirm_workload_exited || fail "cannot release container without workload quiescence proof"
    normalize_evidence || fail "cannot release container before evidence ownership handoff"
    docker rm "$CONTAINER" >>"$OUT/cleanup.log" 2>&1 || fail "container removal failed: $CONTAINER"
    confirm_absent "$CONTAINER" container ls -a --filter "name=^/$CONTAINER$" || exit 1
    CONTAINER_OWNED=0
}

# Saved State is the finish proof. A zero docker start status is not success.
prove_container_finished() {
    proof=$1
    label=$2
    cli_status=$3
    mkdir -p "$(dirname "$proof")"
    if ! docker inspect --format '{{json .State}}' "$CONTAINER" >"$proof"; then
        echo "ERROR: cannot read container state for $label: $CONTAINER" >&2
        exit 1
    fi
    parsed=$(python3 - "$proof" <<'PY'
import json
import sys
from pathlib import Path
try:
    state = json.loads(Path(sys.argv[1]).read_text())
except json.JSONDecodeError:
    raise SystemExit(2)
exit_code = state.get("ExitCode")
oom = state.get("OOMKilled")
status = state.get("Status")
if not isinstance(exit_code, int) or isinstance(exit_code, bool) or not isinstance(oom, bool) or not isinstance(status, str):
    raise SystemExit(3)
print("%s %s %s" % (exit_code, "true" if oom else "false", status))
PY
    ) || {
        echo "ERROR: container state proof is unusable for $label: $proof" >&2
        exit 1
    }
    exit_code=${parsed%% *}
    rest=${parsed#* }
    oom=${rest%% *}
    run_status=${rest#* }
    if [ "$oom" = true ]; then
        echo "ERROR: $label was OOMKilled (docker start status $cli_status); see $proof" >&2
        exit 1
    fi
    if [ "$run_status" != exited ]; then
        echo "ERROR: $label did not finish (Status=$run_status, docker start status $cli_status); see $proof" >&2
        exit 1
    fi
    if [ "$exit_code" != 0 ]; then
        echo "ERROR: $label ExitCode=$exit_code (docker start status $cli_status); see $proof" >&2
        exit 1
    fi
    if [ "$cli_status" != 0 ]; then
        echo "ERROR: $label docker start returned $cli_status while State.ExitCode=0; see $proof" >&2
        exit 1
    fi
}

# Start one router container for a single protocol run. The entrypoint waits
# for the controller to publish the fixture handshake, then nsenters into the
# holder network namespace and execs the measured daemon. Only the daemon is
# charged to the 128 MiB router cgroup; --pid=host makes its host PID visible
# so the controller can sample it directly.
start_router() {
    router=$1
    daemon=$2
    run_case=
    [ "$MODE" = geo ] && run_case=${router#${ROUTER_CONTAINER}-}
    docker create --name "$router" --label "keenproxy.memory.owner=$OWNER" \
        --network none --privileged --pid=host -e "RUN_CASE=$run_case" \
        --memory "$ROUTER_MEMORY" --memory-swap "$ROUTER_MEMORY" \
        --cpus 2 --cpuset-cpus 0-1 \
        -v "$OUT/bin:/binaries:ro" -v "$OUT/fixture:/fixture:ro" \
        -v "$OUT/results/$MODE:/results" \
        --entrypoint sh "$IMAGE" -c '
            set -eu
            handshake=/results/$RUN_CASE/handshake
            request=$handshake/request.json
            # Wait for the controller to publish the fixture handshake.
            i=0
            while [ ! -f "$request" ]; do
                i=$((i + 1))
                if [ "$i" -gt 150 ]; then
                    echo "router entrypoint: no handshake request after 30 s" >&2
                    exit 1
                fi
                sleep 0.2
            done
            holder_pid=$(python3 -c "import json,sys; from pathlib import Path; print(json.loads(Path(sys.argv[1]).read_text())[\"holder_pid\"])" "$request")
            config=$handshake/config.yaml
            [ -f "$config" ] || { echo "router entrypoint: missing config $config" >&2; exit 1; }
            mkdir -p "$handshake/rulesets"
            exec nsenter --net=/proc/"$holder_pid"/ns/net \
                "/binaries/$1" -config "$config" \
                -rule-sets "$handshake/rulesets" -watch 1s \
                -iptables /usr/sbin/iptables -iptables-restore /usr/sbin/iptables-restore \
                >"$handshake/daemon.log" 2>&1
        ' sh "$daemon" >"$OUT/router-create.log" 2>&1
    docker start "$router" >>"$OUT/router-start.log" 2>&1
    ROUTER_PID=$(docker inspect --format '{{.State.Pid}}' "$router")
    ROUTER_ID=$(docker inspect --format '{{.Id}}' "$router")
    limits=$(docker inspect --format '{{.HostConfig.Memory}} {{.HostConfig.MemorySwap}} {{.HostConfig.NanoCpus}} {{.HostConfig.CpusetCpus}}' "$router")
    [ "$limits" = "$ROUTER_MEMORY $ROUTER_MEMORY 2000000000 0-1" ] || fail "unexpected router limits: $limits"
}

run_micro() {
    EVIDENCE_DIRTY=1
    case_name=${1:-micro}
    geo_mode=${2:-off}
    geo_size=${3:-small}
    if [ "$geo_matrix" = 1 ]; then
        result_dir="$OUT/results/$MODE/$case_name"
    else
        result_dir="$OUT/results/micro"
        case_name=micro
    fi
    mkdir -p "$OUT/container-tmp" "$result_dir"
    if [ "$geo_matrix" = 1 ] && { [ "$geo_mode" = ip ] || [ "$geo_mode" = both ]; }; then
        mkdir -p "$result_dir/geo-inputs"
        if ! (cd "$ROOT" && GOTOOLCHAIN="$TOOLCHAIN" go run ./test/memory/testdata/geoip "$result_dir/geo-inputs" >"$result_dir/geoip-generate.log" 2>&1); then
            fail "cannot generate pinned synthetic GeoIP inputs for $case_name"
        fi
        if ! (cd "$result_dir/geo-inputs" && sha256sum -c "$ROOT/test/memory/testdata/geoip/SHA256SUMS" >"$result_dir/geoip-checksum.log" 2>&1); then
            fail "synthetic GeoIP input checksum mismatch for $case_name"
        fi
        python3 - "$result_dir/geo-inputs" "$OUT/manifest.txt" "$case_name" <<'PY'
import hashlib
import sys
from pathlib import Path
directory, manifest, case = Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3]
with manifest.open("a") as out:
    for path in sorted(directory.iterdir()):
        if path.is_file():
            out.write(f"geo_input_{case}_{path.name}_bytes={path.stat().st_size}" + chr(10))
            out.write(f"geo_input_{case}_{path.name}_sha256={hashlib.sha256(path.read_bytes()).hexdigest()}" + chr(10))
PY
    fi
    daemon=micro
    matrix_flag=
    cgroup_flag=
    if [ "$geo_matrix" = 1 ]; then
        case "$case_name" in
            control-*) daemon=control ;;
            candidate-*) daemon=candidate ;;
            *) fail "invalid Geo matrix case: $case_name" ;;
        esac
        matrix_flag=--geo-matrix
        cgroup_flag=--cgroupns=host
    fi
    status=0
    router=${ROUTER_CONTAINER}-${case_name}
    ROUTER_OWNED=1
    start_router "$router" "$daemon"
    # The controller runs the full micro gate: 8 TCP + UDP streams, 10 Apply
    # cycles, drain, and per-sample RSS/VmHWM against the 64 MiB daemon limit.
    output_path="/results/$case_name/micro.json"
    handshake_path="/results/$case_name/handshake"
    if [ "$MODE" != geo ]; then
        output_path=/results/micro.json
        handshake_path=/results/handshake
    fi
    geo_inputs_env=
    if [ "$geo_matrix" = 1 ] && { [ "$geo_mode" = ip ] || [ "$geo_mode" = both ]; }; then
        geo_inputs_env="-e KP_GEO_FIXTURE_INPUTS=/results/$case_name/geo-inputs"
    fi
    docker run --rm --label "keenproxy.memory.owner=$OWNER" \
        --network none --privileged \
        --cpus 2 --cpuset-cpus 0-1 \
        --pid=host $cgroup_flag $geo_inputs_env \
        -v "$OUT/bin:/binaries:ro" -v "$OUT/fixture:/fixture:ro" \
        -v "$OUT/results/$MODE:/results" \
        --entrypoint python3 "$IMAGE" \
        -B /fixture/micro.py \
        --binary "/binaries/$daemon" --server /binaries/sbserver \
        --router-pid "$ROUTER_PID" --router-id "$ROUTER_ID" \
        --output "$output_path" \
        --handshake "$handshake_path" \
        --geo-mode "$geo_mode" --geo-size "$geo_size" \
        $matrix_flag \
        >"$result_dir/micro.log" 2>&1 || status=$?
    if [ "$status" != 0 ]; then
        echo "ERROR: micro gate failed (status $status); see $result_dir" >&2
        docker stop --time 20 "$router" >>"$OUT/cleanup.log" 2>&1 || true
        docker inspect --format '{{json .State}}' "$router" \
            >"$result_dir/router-state.json" 2>>"$OUT/cleanup.log" || true
        docker rm -f "$router" >>"$OUT/cleanup.log" 2>&1 || true
        ROUTER_OWNED=0
        exit 1
    fi
    docker stop --time 20 "$router" >>"$OUT/cleanup.log" 2>&1 || status=$?
    docker inspect --format '{{json .State}}' "$router" \
        >"$result_dir/router-state.json" 2>>"$OUT/cleanup.log" || status=$?
    python3 - "$result_dir/router-state.json" <<'PY' || status=1
import json
import sys
from pathlib import Path
state = json.loads(Path(sys.argv[1]).read_text())
if state.get("OOMKilled") is not False:
    raise SystemExit("router container was OOMKilled: " + repr(state))
PY
    if [ "$status" != 0 ]; then
        echo "ERROR: router container state invalid for $case_name; see $result_dir" >&2
        docker rm -f "$router" >>"$OUT/cleanup.log" 2>&1 || true
        ROUTER_OWNED=0
        exit 1
    fi
    docker rm -f "$router" >>"$OUT/cleanup.log" 2>&1 || status=$?
    ROUTER_OWNED=0
    remove_protocol_containers || status=$?
    if [ "$status" != 0 ]; then
        echo "ERROR: micro gate failed; see $OUT" >&2
        exit 1
    fi
    printf '%s gate evidence: %s\n' "$case_name" "$OUT"
}

for tool in docker go git python3 make tar sha256sum; do
    command -v "$tool" >/dev/null || fail "required tool unavailable: $tool"
done
if [ "$geo_matrix" = 1 ]; then
    git -C "$ROOT" diff --quiet HEAD -- || fail "Geo comparison requires a committed candidate"
    [ -z "$(git -C "$ROOT" ls-files --others --exclude-standard)" ] || fail "Geo comparison requires no untracked source"
fi
ARCH=$(docker info --format '{{.Architecture}}')
case "$ARCH" in
    aarch64|arm64) GOARCH=arm64 ;;
    x86_64|amd64) GOARCH=amd64 ;;
    *) fail "unsupported Docker architecture: $ARCH" ;;
esac
make --no-print-directory -s -C "$ROOT" memory-build-settings >"$OUT/build-settings.txt"
{
    IFS= read -r CANDIDATE_TAGS || fail "candidate build tags are missing"
    IFS= read -r TOOLCHAIN || fail "candidate Go version is missing"
    if IFS= read -r extra || [ -n "${extra:-}" ]; then
        fail "unexpected memory build settings output"
    fi
} <"$OUT/build-settings.txt"
[ -n "$CANDIDATE_TAGS" ] || fail "candidate build tags are empty"
case "$TOOLCHAIN" in
    go[0-9]*) ;;
    *) fail "invalid candidate Go version: $TOOLCHAIN" ;;
esac
mkdir -p "$OUT/bin" "$OUT/results/$MODE"
NCPU=$(docker info --format '{{.NCPU}}')
case "$NCPU" in
    ''|*[!0-9]*) fail "Docker engine CPU count is not a number: ${NCPU:-empty}" ;;
esac
if [ "$NCPU" -lt 2 ]; then
    fail "micro gate requires a Docker engine with at least 2 CPUs, got $NCPU; refusing to weaken affinity or quota"
fi
cp -R "$ROOT/test/memory" "$OUT/fixture"
[ -f "$OUT/fixture/micro.py" ] || fail "immutable fixture is missing micro.py"

BUILD_ROOT=$ROOT
REVISION=$(git -C "$ROOT" rev-parse HEAD)
MICRO_TAGS="$CANDIDATE_TAGS,ui"
if [ "$reference" = 1 ] || [ "$geo_matrix" = 1 ]; then
    checkpoint=$REFERENCE
    if [ "$geo_matrix" = 1 ]; then
        checkpoint=$GEO_CONTROL
    fi
    BUILD_ROOT="$OUT/reference-source"
    mkdir "$BUILD_ROOT"
    git -C "$ROOT" archive --output="$OUT/reference.tar" "$checkpoint"
    tar -xf "$OUT/reference.tar" -C "$BUILD_ROOT"
    rm "$OUT/reference.tar"
    web_target=web
    if [ "$reference" = 1 ]; then
        web_target=web-micro
        MICRO_TAGS=keenproxy_lite,keenproxy_micro,with_utls,ui
    fi
    GOTOOLCHAIN="$TOOLCHAIN" make -C "$BUILD_ROOT" "$web_target" >"$OUT/reference-web.log" 2>&1
    REVISION=$checkpoint
fi

{
    printf 'mode=%s\nreference=%s\nmeasured=%s\n' "$MODE" "$REFERENCE" "$REVISION"
    printf 'toolchain=%s\nGOOS=linux\nGOARCH=%s\n' "$TOOLCHAIN" "$GOARCH"
    printf 'micro_tags=%s\nui_assets=dist-micro\n' "$MICRO_TAGS"
    printf 'engine_ncpu=%s\nrouter_memory_bytes=%s\nrouter_memory_swap_bytes=%s\n' "$NCPU" "$MICRO_MEMORY" "$MICRO_MEMORY"
    printf 'router_cpus=2\nrouter_pid_host=true\ndaemon_env_overrides=off\n'
    printf 'gate=tcp+udp\napply_count=10\nrss_limit_bytes=67108864\n'
} >"$OUT/manifest.txt"
if [ "$geo_matrix" = 1 ]; then
    build "$BUILD_ROOT" "$MICRO_TAGS" "$OUT/bin/control" >"$OUT/control-build.log" 2>&1
    build "$ROOT" "$CANDIDATE_TAGS,ui" "$OUT/bin/candidate" >"$OUT/candidate-build.log" 2>&1
    binary_names="control candidate sbserver"
    candidate_revision=$(git -C "$ROOT" rev-parse HEAD)
    printf 'geo_control_revision=%s\ngeo_candidate_revision=%s\n' "$GEO_CONTROL" "$candidate_revision" >>"$OUT/manifest.txt"
else
    binary_names="micro sbserver"
    build "$BUILD_ROOT" "$MICRO_TAGS" "$OUT/bin/micro" >"$OUT/micro-build.log" 2>&1
fi
(cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" GOTOOLCHAIN="$TOOLCHAIN" \
    go build -buildvcs=false -trimpath -tags "$CANDIDATE_TAGS" \
    -o "$OUT/bin/sbserver" ./test/netns/sbserver) >"$OUT/server-build.log" 2>&1
for binary in $binary_names; do
    go version -m "$OUT/bin/$binary" >"$OUT/$binary-build-info.txt"
done
python3 - "$OUT" $binary_names <<'PY'
import hashlib
import sys
from pathlib import Path
root = Path(sys.argv[1])
with (root / 'manifest.txt').open('a') as manifest:
    for binary in sys.argv[2:]:
        digest = hashlib.sha256((root / 'bin' / binary).read_bytes()).hexdigest()
        manifest.write(f'{binary}_sha256={digest}\n')
        manifest.write(f'{binary}_bytes={(root / "bin" / binary).stat().st_size}\n')
    for path in sorted((root / 'fixture').iterdir()):
        if path.is_file():
            manifest.write(f'fixture_{path.name}_sha256={hashlib.sha256(path.read_bytes()).hexdigest()}\n')
PY

if docker image inspect "$IMAGE" >/dev/null 2>&1; then
    fail "image tag collision: $IMAGE"
fi
IMAGE_OWNED=1
docker build --label "keenproxy.memory.owner=$OWNER" -t "$IMAGE" "$OUT/fixture" >"$OUT/image-build.log" 2>&1
IMAGE_ID=$(docker image inspect --format '{{.Id}}' "$IMAGE") || fail "built image is not inspectable: $IMAGE"
image_owner=$(docker image inspect --format '{{ index .Config.Labels "keenproxy.memory.owner" }}' "$IMAGE") || fail "built image label is not inspectable: $IMAGE"
if [ "$image_owner" != "$OWNER" ]; then
    fail "built image owner label mismatch: $IMAGE"
fi
printf '%s\nimage_owner=%s\n' "$IMAGE_ID" "$image_owner" >>"$OUT/manifest.txt"

if [ "$geo_matrix" = 1 ]; then
    for round in 1 2 3; do
        run_micro "control-off-small-$round" off small
    done
    for mode in off site ip both; do
        for size in small max; do
            [ "$mode" = off ] && [ "$size" = max ] && continue
            for round in 1 2 3; do
                run_micro "candidate-$mode-$size-$round" "$mode" "$size"
            done
        done
    done
    python3 -B "$OUT/fixture/geo_summary.py" "$OUT/results/geo" "$OUT/results/geo-summary.json"
else
    run_micro
fi
