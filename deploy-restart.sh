#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_DIR="${APP_DIR:-${SCRIPT_DIR}}"
cd "${APP_DIR}"

BACKEND_BIN="${BACKEND_BIN:-${APP_DIR}/bin/e2ee-chat-backend}"
BACKEND_LOG="${BACKEND_LOG:-${APP_DIR}/backend.log}"
CADDY_BIN="${CADDY_BIN:-/usr/bin/caddy}"
CADDY_CONFIG="${CADDY_CONFIG:-${APP_DIR}/frontend/Caddyfile}"
CADDY_LOG="${CADDY_LOG:-${APP_DIR}/caddy.log}"
CHAT_SITE_HOST_DEFAULT="localhost"
CHAT_SITE_PORT_DEFAULT="8443"
BACKEND_HEALTH_URL="${BACKEND_HEALTH_URL:-http://127.0.0.1:8081/healthz}"
FRONTEND_PROXY_MODE_DEFAULT="local"

kill_pid_list() {
    local signal="$1"
    local pids="$2"
    local pid

    while IFS= read -r pid; do
        if [[ "${pid}" =~ ^[0-9]+$ ]]; then
            kill "-${signal}" "${pid}" 2>/dev/null || true
        fi
    done <<< "${pids}"
}

wait_pids_gone() {
    local pattern="$1"
    local wait_label="$2"
    local loops=0
    local pids

    while true; do
        pids=$(pgrep -f "${pattern}" || true)
        if [ -z "${pids}" ]; then
            return 0
        fi

        if [ "${loops}" -ge 20 ]; then
            echo "${wait_label} still running after wait: ${pids}"
            return 1
        fi

        sleep 0.2
        loops=$((loops + 1))
    done
}

require_pid_alive() {
    local pid="$1"
    local proc_label="$2"
    local log_path="$3"

    sleep 0.2
    if ! kill -0 "${pid}" >/dev/null 2>&1; then
        echo "${proc_label} exited unexpectedly (pid ${pid})"
        if [ -f "${log_path}" ]; then
            echo "Last ${proc_label} log lines:"
            tail -n 60 "${log_path}" || true
        fi
        return 1
    fi

    return 0
}

load_env() {
    if [ ! -f ./.env ]; then
        return
    fi

    local line key value
    while IFS= read -r line || [ -n "${line}" ]; do
        line="${line%$'\r'}"
        case "${line}" in
            ""|\#*)
                continue
                ;;
        esac
        if [[ "${line}" != *=* ]]; then
            continue
        fi
        key="${line%%=*}"
        value="${line#*=}"
        key="${key#"${key%%[![:space:]]*}"}"
        key="${key%"${key##*[![:space:]]}"}"
        if [[ ! "${key}" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]]; then
            continue
        fi
        if [[ "${value}" == \"*\" && "${value}" == *\" && ${#value} -ge 2 ]]; then
            value="${value:1:${#value}-2}"
        elif [[ "${value}" == \'*\' && "${value}" == *\' && ${#value} -ge 2 ]]; then
            value="${value:1:${#value}-2}"
        fi
        export "${key}=${value}"
    done < ./.env
}

stop_backend() {
    local pattern="^${BACKEND_BIN}$"
    local existing_backend_pids remaining_backend_pids
    existing_backend_pids=$(pgrep -f "${pattern}" || true)
    if [ -n "${existing_backend_pids}" ]; then
        echo "Stopping backend: ${existing_backend_pids}"
        kill_pid_list TERM "${existing_backend_pids}"
        wait_pids_gone "${pattern}" "Backend" || true
    fi

    remaining_backend_pids=$(pgrep -f "${pattern}" || true)
    if [ -n "${remaining_backend_pids}" ]; then
        echo "Force stopping backend: ${remaining_backend_pids}"
        kill_pid_list KILL "${remaining_backend_pids}"
        wait_pids_gone "${pattern}" "Backend" || true
    fi
}

stop_frontend_proxy() {
    if [ "${frontend_proxy_mode}" = "systemd" ]; then
        return
    fi

    local pattern="${CADDY_BIN} run --config ${CADDY_CONFIG} --adapter caddyfile"
    local existing_caddy_pids remaining_caddy_pids
    existing_caddy_pids=$(pgrep -f "${pattern}" || true)
    if [ -n "${existing_caddy_pids}" ]; then
        echo "Stopping frontend proxy: ${existing_caddy_pids}"
        kill_pid_list TERM "${existing_caddy_pids}"
        wait_pids_gone "${pattern}" "Frontend proxy" || true
    fi

    remaining_caddy_pids=$(pgrep -f "${pattern}" || true)
    if [ -n "${remaining_caddy_pids}" ]; then
        echo "Force stopping frontend proxy: ${remaining_caddy_pids}"
        kill_pid_list KILL "${remaining_caddy_pids}"
        wait_pids_gone "${pattern}" "Frontend proxy" || true
    fi
}

start_backend() {
    nohup "${BACKEND_BIN}" > "${BACKEND_LOG}" 2>&1 &
    local backend_pid=$!
    echo "Started backend PID: ${backend_pid}"
    require_pid_alive "${backend_pid}" "Backend" "${BACKEND_LOG}"
}

validate_frontend_proxy_config() {
    "${CADDY_BIN}" validate --config "${CADDY_CONFIG}" --adapter caddyfile >/dev/null
}

start_frontend_proxy() {
    if [ "${frontend_proxy_mode}" = "systemd" ]; then
        sudo systemctl reload caddy
        echo "Reloaded system Caddy service"
        return
    fi

    validate_frontend_proxy_config
    nohup "${CADDY_BIN}" run --config "${CADDY_CONFIG}" --adapter caddyfile > "${CADDY_LOG}" 2>&1 &
    local caddy_pid=$!
    echo "Started frontend proxy PID: ${caddy_pid}"
    require_pid_alive "${caddy_pid}" "Frontend proxy" "${CADDY_LOG}"
}

wait_backend_health() {
    for _ in {1..20}; do
        if curl -fsS "${BACKEND_HEALTH_URL}" >/dev/null 2>&1; then
            echo "Backend health check passed"
            return 0
        fi
        sleep 0.5
    done

    echo "Backend health check failed"
    return 1
}

wait_frontend_health() {
    local chat_site_host="${CHAT_SITE_HOST:-${CHAT_SITE_HOST_DEFAULT}}"
    local chat_site_port="${CHAT_SITE_PORT:-${CHAT_SITE_PORT_DEFAULT}}"
    for _ in {1..20}; do
        if curl -kfsS --resolve "${chat_site_host}:${chat_site_port}:127.0.0.1" "https://${chat_site_host}:${chat_site_port}/" >/dev/null 2>&1; then
            echo "Frontend HTTPS health check passed"
            return 0
        fi
        sleep 0.5
    done

    echo "Frontend HTTPS health check failed"
    return 1
}

load_env
export CHAT_FRONTEND_DIST="${CHAT_FRONTEND_DIST:-${APP_DIR}/frontend/dist}"
frontend_proxy_mode="${FRONTEND_PROXY_MODE:-${FRONTEND_PROXY_MODE_DEFAULT}}"
stop_backend
stop_frontend_proxy
start_backend
wait_backend_health
start_frontend_proxy
wait_frontend_health
