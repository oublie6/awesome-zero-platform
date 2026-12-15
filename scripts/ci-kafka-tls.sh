#!/usr/bin/env bash
set -euo pipefail
# Disposable fixture only; no existing cluster or production credentials.
root="$(cd "$(dirname "$0")/.." && pwd)"
dir="$root/deploy/integration-external/kafka-tls"
umask 077
mkdir -p "$dir"
openssl req -x509 -newkey rsa:2048 -nodes -days 2 \
  -subj "/CN=pc-kafka-ci" -addext "subjectAltName=IP:127.0.0.1" \
  -keyout "$dir/broker.key" -out "$dir/ca.pem"
openssl pkcs12 -export -in "$dir/ca.pem" -inkey "$dir/broker.key" \
  -name kafka -out "$dir/broker.p12" -passout pass:pc-ci-keystore
printf '%s' pc-ci-keystore > "$dir/keystore-password"
cat > "$dir/jaas.conf" <<'EOF'
KafkaServer {
  org.apache.kafka.common.security.plain.PlainLoginModule required
  username="pc" password="pc-ci-only-password" user_pc="pc-ci-only-password";
};
EOF
rm -f "$dir/broker.key"
# Image runs as its own non-root UID; files contain only disposable CI data.
chmod 755 "$dir"
chmod 644 "$dir/ca.pem" "$dir/broker.p12" "$dir/keystore-password" "$dir/jaas.conf"
