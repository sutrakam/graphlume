# Agentic eval

Measures whether an agent answers repository questions better with GraphLume
than without. Run by the owner with their own agent; CI never calls a model.

    python3 evals/agentic/run.py --agent-cmd "<your agent command>" --agent-name <label>
    python3 evals/agentic/run.py --dry-run     # fake agent, writes nothing real

The agent command reads `{"question","mode"}` (mode is `with` or `without`)
on stdin and prints `{"answer":[...],"input_tokens":N,"context_tokens_after":N,"first_tool":"..."}`.
Keys stay in the agent's own environment and are never recorded.

Results go to `results/<date>.json`: per question and mode, F1 against the
answer key, input tokens, context still occupied after the session, wall time
in ms, and whether the first tool used was GraphLume's. `TestEvalResultsSchema`
checks every results file has only those fields and no key or token material.
