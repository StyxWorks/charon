#!/usr/bin/env bash
set -euo pipefail

# Brief: Checks the visitor address rule against the real proxy image.
# Every row of backend/internal/security/testdata/client_address_vectors.json that has no
# "connection" field is sent through Charon as a test client would send it. For each row:
# - the echo app receives X-Real-IP, and Charon's access log records client_ip; both equal
#   the expected address (compared by value, not text)
# - the access-list host allows only 10.77.1.10, so it admits a row only when the expected
#   address is 10.77.1.10
# - the admin-list host refuses the other addresses inside 10.77.0.0/16 and admits the rest
# Enforcement is proven first: control requests that must be refused. Without them a proxy
# that ignores access lists would pass every row.
#
# Nothing is published to the host. All traffic runs on a private Docker network.
# Only containers, networks and volumes named with NAME_PREFIX are created and removed.

PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$PROJECT_ROOT"

VECTORS="${PROJECT_ROOT}/backend/internal/security/testdata/client_address_vectors.json"

# ============================================================================
# Configuration
# ============================================================================
NAME_PREFIX="${CLIENT_ADDRESS_TEST_PREFIX:-charon-client-address-}"
CHARON_NAME="${NAME_PREFIX}charon"
ECHO_NAME="${NAME_PREFIX}echo"
CLIENT_NAME="${NAME_PREFIX}client"
NETWORK_NAME="${NAME_PREFIX}net"

IMAGE="${CHARON_IMAGE:-charon:local}"
ECHO_IMAGE="${ECHO_IMAGE:-mccutchen/go-httpbin}"
CLIENT_IMAGE="${CLIENT_IMAGE:-curlimages/curl:8.11.1}"

ECHO_HOST="echo.client-address.test"
ALLOW_HOST="allow.client-address.test"
ADMIN_HOST="admin.client-address.test"

ALLOW_LIST_ADDRESS="10.77.1.10"
ADMIN_LIST_ADDRESS="10.77.1.10"
ADMIN_BLOCKED_RANGE="10.77.0.0/16"

# First-run setup code: passed to the container and sent with the setup request.
export CHARON_SETUP_TOKEN="${CHARON_SETUP_TOKEN:-$(openssl rand -hex 32)}"

CHARON_JAR="/tmp/client-address-charon-cookies"

# ============================================================================
# Colors and counters
# ============================================================================
RED='\033[0;31m'
GREEN='\033[0;32m'
BLUE='\033[0;34m'
NC='\033[0m'

log_info() { echo -e "${GREEN}[INFO]${NC} $1"; }
log_error() { echo -e "${RED}[ERROR]${NC} $1"; }
log_test() { echo -e "${BLUE}[TEST]${NC} $1"; }

ROWS_CHECKED=0
ROWS_FAILED=0
CONTROLS_PASSED=0
SETUP_FAILED=0

# ============================================================================
# Address helpers
# ============================================================================

# normalize_ip prints a canonical text form of an address, so two spellings of one address compare equal.
# IPv4 is printed dotted and IPv6 as eight hextets without leading zeros. A zone suffix and brackets are removed
# first. An IPv4-mapped address stays IPv6, so it does not equal the plain IPv4 address the proxy must report.
normalize_ip() {
    local addr="${1%%%*}"
    addr="${addr,,}"
    addr="${addr#[}"
    addr="${addr%]}"
    if [[ "$addr" != *:* ]]; then
        echo "$addr"
        return 0
    fi

    local a b c d
    if [[ "$addr" == *.* ]]; then
        IFS=. read -r a b c d <<<"${addr##*:}"
        addr="${addr%:*}:$(printf '%x:%x' $((a * 256 + b)) $((c * 256 + d)))"
    fi

    local groups=()
    if [[ "$addr" == *::* ]]; then
        local head="${addr%%::*}" rest="${addr#*::}"
        local left=() right=()
        if [[ -n "$head" ]]; then IFS=: read -ra left <<<"$head"; fi
        if [[ -n "$rest" ]]; then IFS=: read -ra right <<<"$rest"; fi
        local missing=$((8 - ${#left[@]} - ${#right[@]}))
        groups=("${left[@]}")
        local i
        for ((i = 0; i < missing; i++)); do groups+=(0); done
        groups+=("${right[@]}")
    else
        IFS=: read -ra groups <<<"$addr"
    fi

    local hex=() g
    for g in "${groups[@]}"; do hex+=($((16#$g))); done

    local out="" i
    for ((i = 0; i < ${#hex[@]}; i++)); do
        if ((i > 0)); then out+=":"; fi
        out+=$(printf '%x' "${hex[i]}")
    done
    echo "$out"
}

# in_blocked_range succeeds when a normalized dotted IPv4 address lies in ADMIN_BLOCKED_RANGE (10.77.0.0/16).
in_blocked_range() {
    [[ "$1" =~ ^10\.77\.[0-9]+\.[0-9]+$ ]]
}

# ============================================================================
# Docker helpers (only the containers named with NAME_PREFIX are touched)
# ============================================================================

# client_curl runs curl inside the test client container, which sits on the private network.
client_curl() {
    docker exec "${CLIENT_NAME}" curl -sS "$@"
}

# api METHOD PATH [JSON]: sets API_STATUS and API_BODY. The session cookie is kept inside the client container.
api() {
    local method="$1" path="$2" body="${3:-}"
    local out
    if [[ -n "$body" ]]; then
        out=$(client_curl -b "${CHARON_JAR}" -c "${CHARON_JAR}" -X "$method" \
            -H "Content-Type: application/json" -d "$body" \
            -w $'\n%{http_code}' "http://${CHARON_NAME}:8080${path}" 2>/dev/null) || out=$'\n000'
    else
        out=$(client_curl -b "${CHARON_JAR}" -c "${CHARON_JAR}" -X "$method" \
            -w $'\n%{http_code}' "http://${CHARON_NAME}:8080${path}" 2>/dev/null) || out=$'\n000'
    fi
    API_STATUS=$(tail -n1 <<<"$out")
    API_BODY=$(sed '$d' <<<"$out")
}

# fetch_proxy HOST PATH [HEADER...]: sends one request to Charon's proxy listener with the given Host header.
# Sets PROXY_STATUS and PROXY_BODY.
fetch_proxy() {
    local host="$1" path="$2"
    shift 2
    local out
    out=$(client_curl -o - -w $'\n%{http_code}' -H "Host: ${host}" "$@" \
        "http://${CHARON_NAME}:80${path}" 2>/dev/null) || out=$'\n000'
    PROXY_STATUS=$(tail -n1 <<<"$out")
    PROXY_BODY=$(sed '$d' <<<"$out")
}

# status_proxy HOST PATH [HEADER...]: sends one request and prints only the HTTP status.
status_proxy() {
    local host="$1" path="$2"
    shift 2
    client_curl -o /dev/null -w '%{http_code}' -H "Host: ${host}" "$@" "http://${CHARON_NAME}:80${path}" 2>/dev/null || echo "000"
}

# logged_client_ip TAG HOST prints the client_ip Charon logged for the request whose URI ends with TAG.
# Access log lines can arrive a moment after the response, so the lookup retries briefly.
logged_client_ip() {
    local tag="$1" host="$2" line i
    for i in $(seq 1 20); do
        line=$(docker exec "${CHARON_NAME}" sh -c 'tail -n 400 /var/log/caddy/access.log 2>/dev/null' |
            jq -c --arg tag "$tag" --arg host "$host" \
                'select((.request.uri // "") | endswith($tag)) | select((.request.host // "") == $host)' 2>/dev/null |
            tail -n1)
        if [[ -n "$line" ]]; then
            jq -r '.request.client_ip // empty' <<<"$line"
            return 0
        fi
        sleep 0.25
    done
    return 1
}

# cleanup removes only the containers and network this script created, identified by NAME_PREFIX.
# shellcheck disable=SC2317 # Run by the EXIT trap below.
cleanup() {
    log_info "Cleaning up test resources..."
    docker rm -f -v "${CHARON_NAME}" "${ECHO_NAME}" "${CLIENT_NAME}" >/dev/null 2>&1 || true
    docker network rm "${NETWORK_NAME}" >/dev/null 2>&1 || true
    log_info "Cleanup complete"
}
trap cleanup EXIT

# ============================================================================
# Preconditions
# ============================================================================
echo "=============================================="
echo "=== Client Address Integration Test Starting ==="
echo "=============================================="
echo ""

for tool in docker jq openssl; do
    if ! command -v "$tool" >/dev/null 2>&1; then
        log_error "$tool is not available; aborting"
        exit 1
    fi
done

if [[ ! -f "$VECTORS" ]]; then
    log_error "vector file not found: $VECTORS"
    exit 1
fi

# ============================================================================
# Step 1: Build image if needed
# ============================================================================
if ! docker image inspect "${IMAGE}" >/dev/null 2>&1; then
    log_info "Building ${IMAGE} image..."
    docker build -t "${IMAGE}" .
else
    log_info "Using existing ${IMAGE} image"
fi

# ============================================================================
# Step 2: Start containers on a private network (no published ports)
# ============================================================================
log_info "Stopping any existing test containers..."
docker rm -f -v "${CHARON_NAME}" "${ECHO_NAME}" "${CLIENT_NAME}" >/dev/null 2>&1 || true
docker network rm "${NETWORK_NAME}" >/dev/null 2>&1 || true

docker pull "${ECHO_IMAGE}" >/dev/null 2>&1 || true
docker pull "${CLIENT_IMAGE}" >/dev/null 2>&1 || true

log_info "Creating network ${NETWORK_NAME}..."
docker network create "${NETWORK_NAME}" >/dev/null

log_info "Starting echo app (${ECHO_NAME})..."
docker run -d --name "${ECHO_NAME}" --network "${NETWORK_NAME}" -e PORT=80 "${ECHO_IMAGE}" >/dev/null

log_info "Starting test client (${CLIENT_NAME})..."
docker run -d --name "${CLIENT_NAME}" --network "${NETWORK_NAME}" --entrypoint sleep "${CLIENT_IMAGE}" infinity >/dev/null

log_info "Starting Charon (${CHARON_NAME})..."
docker run -d --name "${CHARON_NAME}" --network "${NETWORK_NAME}" \
    -e CHARON_ENV=development \
    -e CHARON_DEBUG=1 \
    -e CHARON_HTTP_PORT=8080 \
    -e CHARON_DB_PATH=/app/data/charon.db \
    -e CHARON_FRONTEND_DIR=/app/frontend/dist \
    -e CHARON_CADDY_CONFIG_DIR=/app/data/caddy \
    -e CHARON_CADDY_BINARY=caddy \
    -e CERBERUS_SECURITY_ACL_MODE=enabled \
    -e CHARON_SETUP_TOKEN \
    "${IMAGE}" >/dev/null

log_info "Waiting for Charon API..."
for i in {1..30}; do
    if [[ "$(client_curl -o /dev/null -w '%{http_code}' "http://${CHARON_NAME}:8080/api/v1/health" 2>/dev/null || true)" == "200" ]]; then
        log_info "Charon API is ready"
        break
    fi
    if [[ "$i" -eq 30 ]]; then
        log_error "Charon API failed to start"
        exit 1
    fi
    sleep 1
done

log_info "Waiting for echo app..."
for i in {1..45}; do
    if [[ "$(client_curl -o /dev/null -w '%{http_code}' "http://${ECHO_NAME}:80/get" 2>/dev/null || true)" == "200" ]]; then
        log_info "Echo app is ready"
        break
    fi
    if [[ "$i" -eq 45 ]]; then
        log_error "Echo app failed to start"
        exit 1
    fi
    sleep 1
done

CLIENT_IP=$(docker inspect -f "{{with index .NetworkSettings.Networks \"${NETWORK_NAME}\"}}{{.IPAddress}}{{end}}" "${CLIENT_NAME}")
if [[ -z "$CLIENT_IP" ]]; then
    log_error "Could not read the test client address"
    exit 1
fi
log_info "Test client address: ${CLIENT_IP}"

# ============================================================================
# Step 3: Set up the admin user and authenticate
# ============================================================================
TEST_EMAIL="client-address-test@example.local"
TEST_PASSWORD="password123"

log_info "Setting up admin user and logging in..."
api POST /api/v1/setup "$(jq -nc --arg e "$TEST_EMAIL" --arg p "$TEST_PASSWORD" --arg s "$CHARON_SETUP_TOKEN" \
    '{email:$e,password:$p,name:"Client Address Tester",setup_code:$s}')"

api POST /api/v1/auth/login "$(jq -nc --arg e "$TEST_EMAIL" --arg p "$TEST_PASSWORD" '{email:$e,password:$p}')"
if [[ "$API_STATUS" != "200" ]]; then
    log_error "Login failed (HTTP ${API_STATUS}): ${API_BODY}"
    exit 1
fi
log_info "Authentication complete"

# ============================================================================
# Step 4: Enable the features that enforce access lists
# Access lists are judged only when both settings are "true" and the environment sets the ACL mode.
# ============================================================================
set_setting() {
    api POST /api/v1/settings "$(jq -nc --arg k "$1" --arg v "$2" '{key:$k,value:$v}')"
    if [[ "$API_STATUS" != "200" ]]; then
        log_error "Setting $1 was refused (HTTP ${API_STATUS}): ${API_BODY}"
        exit 1
    fi
}

log_info "Enabling Cerberus and access list enforcement..."
set_setting "feature.cerberus.enabled" "true"
set_setting "security.acl.enabled" "true"

# ============================================================================
# Step 5: Save the trust list: the vector file's ranges plus this test client's own address.
# The client's address is added at run time, so the test does not depend on Docker's subnet.
# ============================================================================
log_info "Saving the trust list (vector ranges plus ${CLIENT_IP}/32)..."
TRUST_BODY=$(jq -c --arg self "${CLIENT_IP}/32" '{proxies: (.trusted + [$self])}' "$VECTORS")
api PUT /api/v1/security/trusted-proxies "$TRUST_BODY"
if [[ "$API_STATUS" != "200" ]]; then
    log_error "Trust list was refused (HTTP ${API_STATUS}): ${API_BODY}"
    exit 1
fi

# ============================================================================
# Step 6: Admin allow-list. Addresses here are never refused by a deny rule.
# ============================================================================
log_info "Setting the admin allow-list to ${ADMIN_LIST_ADDRESS}/32..."
api POST /api/v1/security/config "$(jq -nc --arg w "${ADMIN_LIST_ADDRESS}/32" '{name:"default",admin_whitelist:$w}')"
if [[ "$API_STATUS" != "200" ]]; then
    log_error "Security config was refused (HTTP ${API_STATUS}): ${API_BODY}"
    exit 1
fi

# ============================================================================
# Step 7: Access lists and the hosts that use them
# ============================================================================
CREATED_ID=""

# create_access_list NAME TYPE CIDR: sets CREATED_ID to the new list's uuid. The API does not expose the numeric id;
# the proxy host payload accepts the uuid.
create_access_list() {
    api POST /api/v1/access-lists "$(jq -nc --arg n "$1" --arg t "$2" --arg c "$3" \
        '{name:$n,type:$t,ip_rules:([{cidr:$c}]|tojson),enabled:true}')"
    if [[ "$API_STATUS" != "201" && "$API_STATUS" != "200" ]]; then
        log_error "Access list $1 was refused (HTTP ${API_STATUS}): ${API_BODY}"
        exit 1
    fi
    CREATED_ID=$(jq -r '.uuid' <<<"$API_BODY")
}

# create_proxy_host NAME DOMAIN ACCESS_LIST_UUID_OR_EMPTY: forwards the domain to the echo app.
create_proxy_host() {
    api POST /api/v1/proxy-hosts "$(jq -nc --arg n "$1" --arg d "$2" --arg f "$ECHO_NAME" --arg a "${3:-}" \
        '{name:$n,domain_names:$d,forward_scheme:"http",forward_host:$f,forward_port:80,enabled:true,access_list_id:(if $a == "" then null else $a end)}')"
    if [[ "$API_STATUS" != "201" ]]; then
        log_error "Proxy host $2 was refused (HTTP ${API_STATUS}): ${API_BODY}"
        exit 1
    fi
}

log_info "Creating access lists..."
create_access_list "client-address-allow" "whitelist" "${ALLOW_LIST_ADDRESS}/32"
ALLOW_LIST_ID="$CREATED_ID"
create_access_list "client-address-admin-block" "blacklist" "${ADMIN_BLOCKED_RANGE}"
ADMIN_LIST_ID="$CREATED_ID"

log_info "Creating proxy hosts (echo, access-list, admin-list)..."
create_proxy_host "client-address-echo" "$ECHO_HOST" ""
create_proxy_host "client-address-allow" "$ALLOW_HOST" "$ALLOW_LIST_ID"
create_proxy_host "client-address-admin" "$ADMIN_HOST" "$ADMIN_LIST_ID"

# ============================================================================
# Step 8: Prove enforcement before any row counts. Control requests must be refused by the rule
# the row checks depend on. The loop waits for Caddy to apply the new configuration.
# ============================================================================
echo ""
log_test "Controls: access lists must refuse requests the rules do not admit"

CONTROL_ALLOW_OK=false
CONTROL_ADMIN_OK=false
for i in $(seq 1 30); do
    fetch_proxy "$ALLOW_HOST" "/headers?control=allow"
    ALLOW_CONTROL_STATUS="$PROXY_STATUS"
    ALLOW_CONTROL_BODY="$PROXY_BODY"
    fetch_proxy "$ADMIN_HOST" "/headers?control=admin" -H "X-Forwarded-For: 10.77.1.50"
    ADMIN_CONTROL_STATUS="$PROXY_STATUS"
    ADMIN_CONTROL_BODY="$PROXY_BODY"

    if [[ "$ALLOW_CONTROL_STATUS" == "403" ]] && grep -q "Access denied" <<<"$ALLOW_CONTROL_BODY"; then
        CONTROL_ALLOW_OK=true
    fi
    if [[ "$ADMIN_CONTROL_STATUS" == "403" ]] && grep -q "Access denied" <<<"$ADMIN_CONTROL_BODY"; then
        CONTROL_ADMIN_OK=true
    fi
    if [[ "$CONTROL_ALLOW_OK" == true && "$CONTROL_ADMIN_OK" == true ]]; then
        break
    fi
    sleep 1
done

if [[ "$CONTROL_ALLOW_OK" == true ]]; then
    log_info "  ✓ Access-list control refused (HTTP 403, peer address not admitted)"
    CONTROLS_PASSED=$((CONTROLS_PASSED + 1))
else
    log_error "  ✗ Access-list control was not refused (HTTP ${ALLOW_CONTROL_STATUS}): enforcement is not proven"
    SETUP_FAILED=1
fi
if [[ "$CONTROL_ADMIN_OK" == true ]]; then
    log_info "  ✓ Admin-list control refused (HTTP 403, address inside the blocked range)"
    CONTROLS_PASSED=$((CONTROLS_PASSED + 1))
else
    log_error "  ✗ Admin-list control was not refused (HTTP ${ADMIN_CONTROL_STATUS}): the block did not apply to the forwarded address, so enforcement is not proven"
    SETUP_FAILED=1
fi

# A failed control is recorded and fails the run, but the rows still run so the report shows every difference.

# ============================================================================
# Step 9: One request per vector row, judged on three hosts
# ============================================================================
echo ""
log_test "Checking every vector row without a connection field"

ROW_COUNT=$(jq '[.vectors[] | select(has("connection") | not)] | length' "$VECTORS")
log_info "  ${ROW_COUNT} rows"

while IFS= read -r entry; do
    idx=$(jq -r '.key' <<<"$entry")
    name=$(jq -r '.value.name' <<<"$entry")
    expect=$(jq -r '.value.expect' <<<"$entry")
    mapfile -t forwarded < <(jq -r '.value.forwarded_for[]?' <<<"$entry")

    # One -H per header line, so several lines reach the proxy as separate headers.
    hdr=()
    for line in "${forwarded[@]}"; do
        hdr+=(-H "X-Forwarded-For: ${line}")
    done

    if [[ "$expect" == "peer" ]]; then
        want="$CLIENT_IP"
    else
        want="$expect"
    fi
    want_norm=$(normalize_ip "$want")
    tag="vector=${idx}"
    problems=()

    # Echo host: X-Real-IP and the logged client_ip must both equal the expected address.
    fetch_proxy "$ECHO_HOST" "/headers?${tag}" "${hdr[@]}"
    if [[ "$PROXY_STATUS" != "200" ]]; then
        problems+=("echo HTTP ${PROXY_STATUS}")
    fi
    xri=$(jq -r '(.headers // {}) | to_entries[] | select(.key | ascii_downcase == "x-real-ip") | .value[0] // empty' \
        <<<"$PROXY_BODY" 2>/dev/null || true)
    if [[ -z "$xri" ]]; then
        problems+=("X-Real-IP missing")
    elif [[ "$(normalize_ip "$xri")" != "$want_norm" ]]; then
        problems+=("X-Real-IP ${xri}")
    fi
    logged=$(logged_client_ip "$tag" "$ECHO_HOST" || true)
    if [[ -z "$logged" ]]; then
        problems+=("log entry missing")
    elif [[ "$(normalize_ip "$logged")" != "$want_norm" ]]; then
        problems+=("logged client_ip ${logged}")
    fi

    # Access-list host: admits only 10.77.1.10.
    if [[ "$want_norm" == "$ALLOW_LIST_ADDRESS" ]]; then
        allow_expect=200
    else
        allow_expect=403
    fi
    allow_code=$(status_proxy "$ALLOW_HOST" "/headers?${tag}" "${hdr[@]}")
    if [[ "$allow_code" != "$allow_expect" ]]; then
        problems+=("allow-list HTTP ${allow_code} (expected ${allow_expect})")
    fi

    # Admin-list host: refuses addresses inside 10.77.0.0/16 other than the admin-listed one.
    if in_blocked_range "$want_norm" && [[ "$want_norm" != "$ADMIN_LIST_ADDRESS" ]]; then
        admin_expect=403
    else
        admin_expect=200
    fi
    admin_code=$(status_proxy "$ADMIN_HOST" "/headers?${tag}" "${hdr[@]}")
    if [[ "$admin_code" != "$admin_expect" ]]; then
        problems+=("admin-list HTTP ${admin_code} (expected ${admin_expect})")
    fi

    ROWS_CHECKED=$((ROWS_CHECKED + 1))
    if [[ "${#problems[@]}" -eq 0 ]]; then
        echo -e "  ${GREEN}✓${NC} [${idx}] ${name} -> ${want}"
    else
        ROWS_FAILED=$((ROWS_FAILED + 1))
        echo -e "  ${RED}✗${NC} [${idx}] ${name} -> expected ${want}: $(IFS='; '; echo "${problems[*]}")"
    fi
done < <(jq -c '.vectors | to_entries[] | select(.value | has("connection") | not)' "$VECTORS")

if [[ "$ROW_COUNT" -eq 0 || "$ROWS_CHECKED" -ne "$ROW_COUNT" ]]; then
    log_error "Checked ${ROWS_CHECKED} of ${ROW_COUNT} rows; every row must be checked, and there must be at least one"
    SETUP_FAILED=1
fi

# ============================================================================
# Results
# ============================================================================
echo ""
echo "=============================================="
echo "=== Client Address Integration Test Results ==="
echo "=============================================="
echo ""
echo -e "  ${GREEN}Controls refused:${NC}  ${CONTROLS_PASSED}/2"
echo -e "  ${GREEN}Rows passed:${NC}       $((ROWS_CHECKED - ROWS_FAILED))/${ROW_COUNT}"
echo -e "  ${RED}Rows failed:${NC}       ${ROWS_FAILED}"
echo ""

if [[ "$ROWS_FAILED" -ne 0 || "$SETUP_FAILED" -ne 0 ]]; then
    echo "=== Charon log (last 60 lines) ==="
    docker logs "${CHARON_NAME}" 2>&1 | tail -60 || true
    echo "=============================================="
    echo "=== CLIENT ADDRESS TESTS FAILED ==="
    echo "=============================================="
    exit 1
fi

echo "=============================================="
echo "=== ALL CLIENT ADDRESS INTEGRATION TESTS PASSED ==="
echo "=============================================="
exit 0
