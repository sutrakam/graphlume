# graphlume-bench: the deterministic and agent tracks in one pinned image.
#
#   docker build -f bench/Dockerfile -t graphlume-bench .
#   docker run --rm -v "$PWD/out:/out" graphlume-bench bench/run-deterministic.sh /usr/local/bin/graphlume /out/det
#   docker run --rm -e ANTHROPIC_API_KEY -v "$PWD/out:/out" graphlume-bench bench/run-agent.sh /out/agent
#
# Every input is pinned: the base image by digest (golang:1.26-bookworm, read
# 2026-12-02), Claude Code by version, the corpora by commit sha.
FROM golang:1.26-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52

RUN apt-get update \
 && apt-get install -y --no-install-recommends python3 git ca-certificates nodejs npm \
 && rm -rf /var/lib/apt/lists/* \
 && npm install -g @anthropic-ai/claude-code@2.1.334

WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /usr/local/bin/graphlume ./cmd/graphlume \
 && go build -o /dev/null ./scripts/bench/mcp-latency ./scripts/bench/calibrate

ENTRYPOINT []
CMD ["sed", "-n", "1,200p", "bench/README.md"]
