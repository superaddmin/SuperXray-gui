#!/bin/sh
# Run inside the blackbox-exporter container with --network none.
set -eu
test_dir=$(mktemp -d)
cd "$test_dir"
printf '%s\n' '{"data":{"status":"ready","database":"ready","xray":"running","subscription":"listening"}}' >ready
printf '%s\n' '{"data":{"status":"ready","database":"ready","xray":"stopped_by_admin","subscription":"disabled"}}' >intentional
printf '%s\n' '{"data":{"status":"degraded","database":"timeout","xray":"running","subscription":"listening"}}' >degraded
printf '%s\n' '<html>Login</html>' >login

/bin/blackbox_exporter --config.file=/checks/blackbox.yml --web.listen-address=127.0.0.1:9115 >/dev/null 2>&1 &
exporter_pid=$!
httpd -f -p 127.0.0.1:9010 -h "$test_dir" &
server_pid=$!
trap 'kill "$exporter_pid" "$server_pid" 2>/dev/null || true' EXIT

wait_for_http() {
  attempt=0
  until wget -q -O /dev/null "$1" 2>/dev/null; do
    attempt=$((attempt + 1))
    [ "$attempt" -lt 20 ] || exit 1
    sleep 0.1
  done
}
wait_for_http http://127.0.0.1:9115/-/healthy
wait_for_http http://127.0.0.1:9010/ready
probe() {
  output=$(wget -q -O - "http://127.0.0.1:9115/probe?module=superxray_dependencies&target=http://127.0.0.1:9010/$1")
  observed=$(printf '%s\n' "$output" | awk '$1 == "probe_success" {print $2}')
  if [ "$observed" != "$2" ]; then
    echo "Unexpected probe_success for $1: got $observed, expected $2" >&2
    exit 1
  fi
}
probe ready 1
probe intentional 1
probe degraded 0
probe login 0
probe unknown-path 0
if httpd -f -p 127.0.0.1:9010 -h "$test_dir" 2>/dev/null; then
  echo 'Expected the test port to be occupied.' >&2
  exit 1
fi
probe ready 1
kill "$server_pid"
wait "$server_pid" || true
probe ready 0
httpd -f -p 127.0.0.1:9010 -h "$test_dir" &
server_pid=$!
wait_for_http http://127.0.0.1:9010/ready
probe ready 1
echo "Passed the readiness, failure, service stop and recovery probe checks."
