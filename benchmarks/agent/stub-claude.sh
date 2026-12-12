#!/usr/bin/env bash
# stub-claude.sh: stands in for `claude` in a dry run of the harness. It runs
# no model. It reads the prompt (the argument after -p), answers with the
# task's truth from $STUB_ANSWER, and prints a stream-json transcript in the
# shape parse_stream.py reads: one full Read, one ranged Read, one Write, and a
# result line. With STUB_SLEEP=N it sleeps N seconds first (to test the timeout). A dry run with it must score every task a success.
set -euo pipefail
[[ -z "${STUB_SLEEP:-}" ]] || sleep "$STUB_SLEEP"
cat <<JSON
{"type":"system","subtype":"init","model":"stub","claude_code_version":"0.0.0-stub","session_id":"stub"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/w/a.go"}}],"usage":{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":50,"output_tokens":5}}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"package a\n"}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"/w/b.go","offset":10,"limit":5}},{"type":"tool_use","id":"t3","name":"Write","input":{"file_path":"/w/b.go","content":"x"}}],"usage":{"input_tokens":20,"cache_read_input_tokens":300,"cache_creation_input_tokens":0,"output_tokens":5}}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":[{"type":"text","text":"0123456789"}]},{"type":"tool_result","tool_use_id":"t3","is_error":true,"content":"GraphLume: this session has read /w/b.go only through a Read narrowed to a range"}]}}
{"type":"result","subtype":"success","is_error":false,"num_turns":3,"total_cost_usd":0.0123,"result":"${STUB_ANSWER:-}","usage":{"input_tokens":30,"cache_read_input_tokens":400,"cache_creation_input_tokens":50,"output_tokens":10}}
JSON
