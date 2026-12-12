#!/usr/bin/env python3
"""Agentic eval runner. Run by the owner, never in CI.

Each question is asked twice, mode "without" and mode "with" GraphLume.
The agent is any command given with --agent-cmd. It reads one JSON object
on stdin ({"question", "mode"}) and prints one JSON object on stdout:
  {"answer": [strings], "input_tokens": int, "context_tokens_after": int,
   "first_tool": string}
Credentials come from the agent command's own environment; this script never
reads, records or forwards them.

  python3 run.py --agent-cmd "my-agent --json"
  python3 run.py --dry-run          # built-in fake agent, no model
"""
import argparse, datetime, json, os, shlex, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
FIELDS = ("question_id", "mode", "f1", "input_tokens", "context_tokens_after",
          "wall_ms", "first_tool_graphlume")


def f1(answer, key):
    a, k = set(answer), set(key)
    hit = len(a & k)
    if not a or not k or hit == 0:
        return 0.0
    p, r = hit / len(a), hit / len(k)
    return round(2 * p * r / (p + r), 4)


def fake_agent(req, questions):
    key = next(q["answer_key"] for q in questions if q["question"] == req["question"])
    with_gl = req["mode"] == "with"
    return {"answer": key if with_gl else key[:0] + ["unknown"],
            "input_tokens": 1000 if with_gl else 5000,
            "context_tokens_after": 800 if with_gl else 4000,
            "first_tool": "graphlume" if with_gl else "grep"}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--agent-cmd")
    ap.add_argument("--agent-name", default="agent")
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--questions", default=os.path.join(HERE, "questions.json"))
    ap.add_argument("--out-dir", default=os.path.join(HERE, "results"))
    ap.add_argument("--date", default=datetime.date.today().isoformat())
    args = ap.parse_args()
    if not args.dry_run and not args.agent_cmd:
        ap.error("--agent-cmd or --dry-run is required")
    with open(args.questions) as fh:
        questions = json.load(fh)
    runs = []
    for q in questions:
        for mode in ("without", "with"):
            req = {"question": q["question"], "mode": mode}
            start = time.monotonic()
            if args.dry_run:
                out = fake_agent(req, questions)
            else:
                p = subprocess.run(shlex.split(args.agent_cmd), input=json.dumps(req),
                                   capture_output=True, text=True)
                if p.returncode != 0:
                    sys.exit("agent failed on %s/%s (exit %d)" % (q["id"], mode, p.returncode))
                out = json.loads(p.stdout)
            wall = int((time.monotonic() - start) * 1000)
            runs.append({"question_id": q["id"], "mode": mode,
                         "f1": f1(out.get("answer", []), q["answer_key"]),
                         "input_tokens": int(out.get("input_tokens", 0)),
                         "context_tokens_after": int(out.get("context_tokens_after", 0)),
                         "wall_ms": wall,
                         "first_tool_graphlume": str(out.get("first_tool", "")).lower().startswith("graphlume")})
    res = {"date": args.date, "agent": "fake" if args.dry_run else args.agent_name,
           "dry_run": args.dry_run, "runs": runs}
    os.makedirs(args.out_dir, exist_ok=True)
    path = os.path.join(args.out_dir, args.date + ".json")
    with open(path, "w") as fh:
        json.dump(res, fh, indent=2)
        fh.write("\n")
    print(path)


if __name__ == "__main__":
    main()
