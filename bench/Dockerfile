# graphlume-bench: the deterministic and agent tracks in one pinned image.
#
#   docker build -f bench/Dockerfile -t graphlume-bench .
#   docker run --rm -v "$PWD/out:/out" graphlume-bench bench/run-deterministic.sh /usr/local/bin/graphlume /out/det
#   docker run --rm -e ANTHROPIC_API_KEY -v "$PWD/out:/out" graphlume-bench bench/run-agent.sh /out/agent
#   docker run --rm -e CLAUDE_CODE_OAUTH_TOKEN -v "$PWD/out:/out" graphlume-bench bench/run-agent.sh /out/agent
#     (subscription instead of an API key: token from `claude setup-token`, no per-call charge)
#
# Every input is pinned: the base image by digest (golang:1.26-bookworm, read
# 2026-12-02), Claude Code by version, the corpora by commit sha.
FROM golang:1.26-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff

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
