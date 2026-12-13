# Optional buffered log pipeline

Private development/test overlay; choose this OR ../observability, not both.
Same application and JSON log format; no application Kafka producer or go-stash
library. Filebeat ships to the dedicated platform-logs Kafka topic, and upstream
go-stash v1.2.0 consumes and indexes awesome-logs-* in the existing ES 9.1.0.
The existing Kibana index pattern and seven-day lifecycle apply. The base
Filebeat-to-ES overlay is unchanged.

Build the independent executable image using deploy/go-stash/Dockerfile; publish
it to an approved registry and replace the go-stash image reference before
deployment. The candidate GHCR tag is not published by this change. Render
with kubectl kustomize deploy/kubernetes-overlays/observability-buffered.
Provide the base overlay's secrets and independent application image, a
StorageClass, and sufficient CPU/memory/disk. Kafka is single-node plaintext
with a PVC and bounded topic retention; ES is unauthenticated. Neither is
production-ready. Use a private trusted namespace/network, no real sensitive
data; for production use separately reviewed TLS/authentication, HA, retention,
capacity and network policies. Do not expose broker or ES publicly.

go-stash's writer logs bulk failures and does not establish end-to-end durable
acknowledgement; this is not an exactly-once or lossless pipeline. Kafka
retention and Filebeat's finite local log/state volumes also bound outage
tolerance. A log backend outage must not block application startup.
The CI smoke test uses actual Filebeat, Kafka, go-stash and ES with synthetic
logs; it verifies content, serviceName, trace and span. No business code
changes or cluster deployment. ES 9 interoperability is pending real CI.

Filebeat uses a 64-byte file fingerprint rather than the default 1024-byte threshold so short log files can be collected. Files shorter than 64 bytes still wait; files sharing identical initial bytes can collide. Changing fingerprint parameters on existing installations can cause re-ingestion; plan the registry/offset migration and possible duplicate logs before rolling out. No business-code changes.
