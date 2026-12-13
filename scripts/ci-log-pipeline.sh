#!/usr/bin/env bash
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
export PC_LOG_FIXTURE_DIR
PC_LOG_FIXTURE_DIR=$(mktemp -d)
chmod 755 "$PC_LOG_FIXTURE_DIR"
compose=(docker compose -p platform-core-log-ci -f deploy/integration-logs/compose.yml)
cleanup() {
  status=$?
  if [[ $status -ne 0 ]]; then
    "${compose[@]}" logs --tail=100 filebeat go-stash || true
    "${compose[@]}" exec -T log-kafka /opt/kafka/bin/kafka-consumer-groups.sh --bootstrap-server log-kafka:9092 --describe --group platform-log-stash || true
    curl --max-time 5 -fsS "http://127.0.0.1:19200/_cat/indices/awesome-logs-*?v" || true
  fi
  "${compose[@]}" down -v --remove-orphans || true
  rm -rf "$PC_LOG_FIXTURE_DIR"
  exit "$status"
}
trap cleanup EXIT
# Elasticsearch 9 requires the host mmap count on Linux.
sudo sysctl -w vm.max_map_count=1048576
"${compose[@]}" up -d --wait --wait-timeout 360 elasticsearch log-kafka
"${compose[@]}" exec -T log-kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 --create --if-not-exists --topic platform-logs --partitions 1 --replication-factor 1
"${compose[@]}" up -d --build go-stash filebeat
marker="platform-core-log-ci-$(date +%s)-$$"
printf '{"level":"info","content":"%s","trace":"pc-ci-trace","span":"pc-ci-span"}\n' "$marker" > "$PC_LOG_FIXTURE_DIR/access.log"
# Reproduce the real small-file failure; do not pad the fixture to 1 KiB.
bytes=$(wc -c < "$PC_LOG_FIXTURE_DIR/access.log")
if (( bytes < 64 || bytes >= 1024 )); then
  echo "Small-file fixture must be at least 64 and less than 1024 bytes" >&2
  exit 1
fi
for attempt in $(seq 1 60); do
  if curl --max-time 5 -fsS 'http://127.0.0.1:19200/awesome-logs-*/_search?size=100' > "$PC_LOG_FIXTURE_DIR/result.json" 2>/dev/null && \
    python3 - "$marker" "$PC_LOG_FIXTURE_DIR/result.json" <<'PY'
import json
import sys
with open(sys.argv[2], encoding="utf-8") as f:
    hits = json.load(f)["hits"]["hits"]
sys.exit(0 if any(
    h["_source"].get("content") == sys.argv[1]
    and h["_source"].get("trace") == "pc-ci-trace"
    and h["_source"].get("span") == "pc-ci-span"
    and h["_source"].get("serviceName") == "app-api"
    for h in hits
) else 1)
PY
  then
    echo "Filebeat -> Kafka -> go-stash -> Elasticsearch: verified"
    exit 0
  fi
  sleep 5
done
echo "Synthetic log did not reach Elasticsearch with required trace fields" >&2
exit 1
