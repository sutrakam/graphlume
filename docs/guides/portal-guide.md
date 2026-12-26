# The GraphLume portal: a guide

`graphlume ui` serves a local web portal over your GraphLume index. It is a
reading tool. It shows what the index holds, how sure the index is about each
fact, and what the index cannot see. It never edits your code. The few things it
can change, each started by a button, are listed under
[how it behaves](#how-the-portal-is-designed-to-behave).

The portal asks the index the same questions an agent does, through the same
tools under `/api/v1`, so a page and an agent cannot disagree. What no agent asks
(savings, settings, notes, languages, contract changes and the command list) it
reads from the command of the same name.

Contents

- [Start the portal](#start-the-portal)
- [The layout](#the-layout)
- [How to read an answer](#how-to-read-an-answer)
- [Pages](#pages)
  - [Home](#home)
  - [Architecture](#architecture): Visual Graph, Path Explorer and Stack Trace, Deep Explorer, Estate
  - [Change and risk](#change-and-risk): PR Blast Radius, Refactor Planner, Contracts
  - [Surface inventory](#surface-inventory): HTTP Endpoints, Database Tables, Event Bus and Topics, Config and Infra, Dependencies
  - [Health and quality](#health-and-quality): Blindspots, Index Health and Languages, Hotspots and Churn, Invariants, Policy & CI
  - [Agents](#agents): Savings, Tool Activity, SQL Query, Agents and Setup, Notes
  - [This machine](#this-machine): Indexes, Settings, Commands
  - [The console](#the-console)
  - [Search results](#search-results)
  - [A symbol](#a-symbol), [a file](#a-file), [a route](#a-route),
    [a table](#a-table)
- [How the portal is designed to behave](#how-the-portal-is-designed-to-behave)
- [Troubleshooting](#troubleshooting)

---

## Start the portal

The portal reads an existing index, so build one first:

```sh
graphlume init --index
graphlume ui
```

`init --index` builds the index and resolves calls between files (for Go, with
the compiler's type checker), which is what the Map and every caller list read.

`graphlume ui` attaches the repository to the portal hub, starts the hub in
the background if none is running, prints the repository's address and
returns to your shell. It opens no browser unless you add `--open`.

```text
◆ GRAPHLUME · Portal
  http://127.0.0.1:7777/p/payment-platform/
  ├── Project: payment-platform (attached)
  ├── Hub:     PID 41210 · 127.0.0.1:7777 · started in the background
  ├── Others:  graphlume ui projects · graphlume ui attach <id>
  └── Stop:    graphlume ui stop
```

Open the address in a browser. Everything is served from the binary: there is
no npm, no build step and no CDN, so it works offline.

**Several repositories.** Run `graphlume ui` in another indexed repository,
in any terminal, and it joins the same hub: one process, one port, each
repository at its own `/p/<id>/` address. The selector beside the logo
switches between them. **Indexes** (in the sidebar, or *Manage indexes…* in the selector)
lists every repository GraphLume has registered on this machine, attached or
not, with Add and Remove; adding or removing changes only which indexes the
hub serves, never an index. From a terminal: `graphlume ui projects`,
`graphlume ui attach <id>`, `graphlume ui detach <id>`. The hub opens an index
only while it is being viewed and closes one unused for 15 minutes, so ten
attached repositories cost about what one does.

| Flag | Effect |
|---|---|
| `--port N` | The hub's port. `0` picks a free one. Default `$GRAPHLUME_UI_PORT`, else `7777`. |
| `--host ADDR` | Loopback address to bind: `127.0.0.1`, `::1` or `localhost`. Any other address is refused. |
| `--print-url` | Print this repository's address and exit, without starting anything. |
| `--open` | Open the page in your default browser. |
| `--foreground` | Serve the hub in this terminal; Ctrl-C stops it. |
| `--project PATH` | Global flag. The repository to attach and open. |
| `--json` | Global flag. Print the URL, project and hub as JSON instead of the banner. |

---

## The layout

- **Header.** The GraphLume logo, the project this index describes, the search
  box, **Refresh** (reloads the index state; to update the index itself, run
  `graphlume index` or keep `graphlume watch` running), **Doctor** (shows the
  index state in the console), the index chip (revision, the commit it was built
  from, and "HEAD moved" when the checkout has moved since; without git, or when
  HEAD cannot be read, it does not say either way), keyboard shortcuts (`?`), the
  theme toggle and **Console**.
- **Search and jump.** The search box finds functions, types, files, routes,
  tables and text, and lists the portal's own pages. Press `⌘K` (`Ctrl K`) or `/`
  to jump to it, the arrow keys to choose and Enter to open.
- **Sidebar.** The pages in six groups: Architecture, Change and risk, Surface
  inventory, Health and quality, Agents, and This machine. Two entries hold two
  pages each, with a switch under the heading: Path Explorer (two symbols, or a
  stack trace) and Index Health (this index, or languages and compilers).
- **On a phone.** Below 900 pixels the page comes first: the sections become one
  row above it, and a wide table scrolls inside its own frame.
- **Pages of their own.** Every function, type, file, route and table has a
  page, reached from search or from a link on another page.

| Address | Page |
|---|---|
| `#/` | Home |
| `#/map?v=&at=&sym=&path=&line=` | Visual Graph. `v` is the view; `at` is a directory (ending in `/`) or a file. |
| `#/path?from=&to=&from_path=&to_path=` | Path Explorer |
| `#/explore` | Deep Explorer |
| `#/trace` | Stack Trace. The trace you paste is not in the address. |
| `#/estate?action=&symbol=` | Estate |
| `#/impact?base=&head=` | PR Blast Radius |
| `#/change?base=&symbol=` | Refactor Planner |
| `#/contracts?tab=&base=` | Contracts: changes since a revision, and deprecated code |
| `#/endpoints?q=&method=`, `#/tables?q=`, `#/events` | HTTP Endpoints, Database Tables, Event Bus and Topics |
| `#/config` | Config and Infra |
| `#/deps?tab=` | Dependencies |
| `#/policy?base=` | Policy & CI |
| `#/blindspots`, `#/doctor`, `#/health` | Blindspots, Index Health, Hotspots and Churn |
| `#/languages` | Languages, and which compiler indexers are ready |
| `#/invariants` | Invariants |
| `#/savings?days=` | Savings: tokens kept out of the agents' context, refreshed every 5 seconds, and what holds savings back (hub only) |
| `#/feed`, `#/sql`, `#/agents` | Tool Activity, SQL Query, Agents and Setup |
| `#/notes?tab=&q=&type=` | Notes, lessons and decision records |
| `#/indexes`, `#/settings`, `#/commands` | Indexes, Settings, Commands |
| `#/search?q=&in=` | Search results; `in=all` searches every attached project |
| `#/s/<name>?path=&tab=` | A symbol |
| `#/f/<path>` | A file |
| `#/r/<signature>` | A route |
| `#/t/<name>` | A table |

---

## How to read an answer

Every relationship on every page is marked with how it was established. The
mark tells you what to do with it.

| Mark | Meaning |
|---|---|
| proven | A compiler proved it. Safe to act on without checking. |
| very likely | Bound from the syntax tree and imports. It is rarely wrong. |
| uncertain | One of several candidates. Check it before relying on it. |
| a guess | A name match only. Do not act on it alone. |

Beside each answer there are two boxes.

- **What this answer cannot see.** The gaps the index reported for this answer,
  for example calls into libraries. An empty list still means nothing was
  found, never that nothing exists. Notes beyond the first are folded behind
  "Show N more notes".
- **Ask your agent the same thing.** The exact `graphlume tool call ...`
  command that returns this answer, with a Copy button. Run it in a shell, or
  have an agent call the same tool.

Lists of relationships have an "Everything" and a "Very likely or better"
switch, so you can hide the weaker rows.

A page says "none" only when the whole question was answered:

- **Could not be checked.** The tool failed, or a name fits several definitions
  and the page could not tell which is meant. The reason stands beside it. A
  failed section says so and offers Retry; a count that failed shows `?`.
- **At least N**, or **N+**. The answer was cut short, or only some of the rows
  were checked, so there may be more.
- **—** in place of a figure. Nothing worked it out. It is not a zero.

---

## Pages

### Home

The first page asks "What do you want to know about <project>?", with **Search
the code** and **Plan a change**. Below that: questions that open the Visual
Graph set up to answer them, the state of this index, how to read an answer, and
links that start from a task.

### Architecture

**Visual Graph** draws the index as a picture. Every box and line is a tool
answer, and the **Agent** tab beside it lists those calls as commands an agent
can run for the same answer. The `graph` tool returns at most 200 rows, so each
level is aggregated to what is on screen, and the note under the question says
when something was cut.

| View | Question it answers | Drawn from |
|---|---|---|
| Map | How is the code wired together? Directories, then files, then the functions in one file. | `graph` |
| Pipeline, Radial, Cluster, Sequence | The same relationships, laid out by stage, by distance, by group and in call order | `graph` |
| Impact | What could break if I change this? Rings by distance, each box bordered by the weakest link on its path. | `impact` |
| Matrix | Which parts depend on which? | `graph` |
| Risk | Where does change concentrate? Area is size, colour is the hotspot score. | `hotspots`, `busfactor` |
| Flow | What does an entry point call, layer by layer? | `endpoints`, `graph` |
| Communities | Which files belong together? | `communities` |
| Trace | How does one symbol reach another? | `trace` |

Lines are coloured and dashed by how sure the index is: solid for proven and
very likely, dashed for uncertain, dotted for a guess. The confidence buttons set
the floor for every view, and the depth buttons cap Impact, Flow and unfolding.
On a dense level some boxes can overlap; select a box to read its lines, or
use the lists on the other pages, which are unaffected. The panel on the right
reads the selection: **Evidence**, **Source**, **Rename** (a dry-run plan, its
reach and its tests; it writes nothing) and **Agent**. Press `?` for every
shortcut.

**Path Explorer** asks the `trace` tool how one symbol reaches another: the
shortest routes, hop by hop, each with its file, line and confidence. When a
name matches several definitions, it lists them with their files and lines;
open the page again with `from_path` (or `to_path`) in the address to choose one.

**Stack Trace** is the other half of Path Explorer. Paste a Go panic, a Java or
Kotlin exception, a Python traceback or a Node.js error, and each frame is tied
to the file and function it came from, the likeliest suspect first. The trace
stays in the page: it is not in the address or the browser's history. In a
shell: `graphlume trace-lookup crash.txt`.

**Deep Explorer** lists the routes the code exposes, with the function that
answers each, and the tables it uses, with how many statements read and write
each one. It reads every page of both lists, up to 4,000 rows, and says of how
many when there are more. Every row leads to its own page.

**Estate** reads several repositories together when `estate:` in
`.graphlume.yml` names an estate file: calls from one member into another,
callers of a member's symbol from anywhere, and what depends on it. Without one,
or with a file it cannot read, the page says how to set one up or why the file
was refused.

### Change and risk

**PR Blast Radius** reviews a commit range (default `HEAD~1..HEAD`; enter any
branch or commit): how many symbols it changed, how much code depends on them,
the tests that reach them and the highest risk, followed by the rows with why
each is listed. A range git cannot read (one commit, no git, an unknown branch)
shows "—" and the reason instead of figures. It ends with the `graphlume impact` and `graphlume report pr` commands
that puts the same analysis on a pull request.

**Refactor Planner** has two forms. **Review a branch** reviews everything from a
branch or commit up to the current HEAD. **Plan a change to one thing** lists the
edits in order (verify the baseline, modify the target, update each caller,
verify the tests) and the tests to run first, each with how it reaches the target.

**Contracts** has two tabs. **Changes** compares the exported functions, routes,
messages and tables with a revision you name, and lists each change as breaking,
risky or safe with the code that still depends on it (`graphlume compat`). The
index must hold that revision too; when it does not, the page gives the commands
that index it. **Deprecated** lists the definitions marked deprecated and the
callers left to move.

### Surface inventory

- **HTTP Endpoints.** Every route the index found: method, path, the function
  that answers it and where it is declared.
- **Database Tables.** Every table the code reads or writes, with the number of
  statements that read and write it, and whether it is declared in this
  repository. **Inspect** opens the table's page.
- **Event Bus and Topics.** Every topic on Kafka, RabbitMQ, SQS, SNS, Pub/Sub or
  JMS, with the function, file and line of each producer and consumer.
- **Config and Infra.** The configuration keys the code reads and where each is
  declared, and the services and ports a deployment file declares.
- **Dependencies.** Every package a manifest declares, with how many indexed
  files import it; advisories you supply, checked against them (nothing is
  downloaded); licences read from files on this machine; and the SBOM.

### Health and quality

- **Blindspots.** Where the index cannot see: calls it could not bind, critical
  code no test reaches, routes without a handler, tables nothing uses, config
  read but never set, and files it could not parse, counted by kind, each with
  its file and line, the whole reason and what fixes it.
- **Index Health.** Files, symbols and relationships; the commit the index was
  built from and whether HEAD has moved since, has not, or cannot be known; how
  complete its references are, per language. The symbols figure counts
  definitions. Document headings and a file's top-level code are in the
  `symbols` table too, so a count made with SQL is slightly larger. The environment checks (runtime, SQLite, the graph's invariants)
  need a shell: the page gives the `graphlume doctor --verify-index` command.
- **Languages.** Reached from Index Health. For each language in this project,
  how many references are connected; which compiler indexers are ready, how many
  files each has proven and what would raise that; and what GraphLume can do for
  every language it reads.
- **Hotspots and Churn.** How complete the index is, files that are both large
  and changed often (this needs git history), definitions that look unused, and
  what the index could not see.
- **Invariants.** The architectural rules a person approved, and the ones waiting
  for an answer.
- **Policy & CI.** The rules `.graphlume.yml` declares, checked as CI checks
  them against a base revision: the violations, which components call which and
  the calls a rule forbids, what each rule checks, and the SARIF command for CI.

### Agents

- **Savings.** Tokens kept out of the agents' context, by day and by source, and
  what holds savings back.
- **Tool Activity.** Every tool call the portal's server has answered since it
  started. These are the portal's own questions: an agent asks through a server
  of its own, and its calls are in that server's record. A call you left before
  it was answered counts as cancelled, not failed. The page shows calls, failures, average and slowest time, and answer sizes in
  estimated tokens per tool, plus what the tool schema costs on every request.
- **SQL Query.** A read-only SQL query against the index's tables (symbols,
  edges, files, runs), through the guarded `graph` tool. Columns that share a
  name each keep their own values.
- **Agents and Setup.** Four ways in, each with a Copy button: agents on this
  machine (`graphlume install --rules`), agents that need a URL
  (`graphlume serve --http`), anything that calls HTTP, and a shell
  (`graphlume tool call`). Then what each tool costs in context.
- **Notes.** Three tabs: the notes agents and people wrote about a symbol or a
  file, with whether its code has changed since; the lessons finished tasks
  recorded; and the architecture decision records in the repository. The page
  reads them; `graphlume note` and `graphlume lesson` write them.

### This machine

- **Indexes.** Every repository GraphLume has registered on this machine: attach
  or detach it, and clean its GraphLume files.
- **Settings.** The configuration values in force for this project and which file
  or variable set each one.
- **Commands.** What every `graphlume` command does, from the command's own help.
  The ones only a shell has come first, each with when to use it and a Copy
  button; the others lead to the page that shows the same answer. Running
  processes and logs are here as commands (`graphlume ps`, `graphlume logs`), not
  as pages: a log can hold paths and messages from other projects.

### The console

**Console** opens a drawer at the bottom of the page that answers short commands
through the same tools: `status`, `doctor`, `endpoints`, `tables`, `communities`,
`hotspots`, `deadcode`, `busfactor`, `blindspots`, `symbol <name>`,
`explore <name>`, `callers <name>`, `callees <name>`, `impact <name>`,
`outline <path>`, `context <task>`, `query <SQL>`, `refresh` and `clear`. Type
`help` for the list. Like the rest of the portal, it reads and never writes.

### Search results


The header search box opens `#/search?q=`. It lists matching definitions, files,
routes and tables, names that start with what you typed (`write` finds
`writeJSON`), and files whose text matches. A text match says the words
appear. It is not a relationship. A search the index did not answer says so; it
does not say that nothing was found.

When the hub serves more than one project, **All projects** searches every
attached one and merges the matches, closest first. Below them the page lists
each project asked, how many matches it gave, and why any of them could not
answer.

### A symbol


One page per function, method or type. It opens with a sentence that sums up
the symbol: how many places use it directly, what a change can reach, and the
risk.

When the index cannot vouch for those numbers, the sentence says so in its
wording ("at least 45 places", "Risk is moderate or higher") and one line under
it says why in plain words, for example "Not every use is recorded, so these
are the least the numbers could be." **Why** unfolds the index's own
explanation, and each tab's "What this answer cannot see" box lists every
reason in full.

The tabs, with their counts:

- **Callers.** What calls it. Each row is a call site.
- **Calls.** What it calls, inside this repository.
- **What could break.** Everything a change to it can reach, nearest first.
- **Tests.** The tests that reach it. Run the ones found through a call first.
- **Type hierarchy.** What implements or extends it, and what it extends.



### A file


The first tab shows how the file opens, with the bodies of its functions
removed. Names defined in the file are links to their pages. The other tabs are
Changes with (files usually committed with this one), Looks unused and Routes.
The file page links to "Plan a change to one definition".

### A route


The sentence at the top names the function that answers the route, the tables
it reaches and the tests that reach it. The tabs are What it calls, Tables it
reaches and Tests. Settings the route reads and events it sends are not on this
page. The page asks about the first 40 tables and offers to check them all; until
then it says how many were checked. The page shows `graphlume config` and `graphlume events`, which print
them for the whole repository.

### A table


The tabs are Written by, Read by, Routes that reach it and Declared in. Check
what writes to a table first, then what reads it, before you change a column.
A statement put together while the program runs may be missing from both lists.
Routes that reach it asks 40 different questions of the index first (routes that
share a handler are one question), shows its progress and offers to check them
all.

---

## Keep a view as a file

`graphlume ui export` writes one view as a single HTML page (or, with `--svg`,
an SVG) that opens offline in any browser, without the portal running:

```bash
graphlume ui export --view pipeline --out pipeline.html
graphlume ui export --view radial --at CreateOrder --out create-order.html
graphlume ui export --view map --at services/ --svg --out services.svg
```

The views are `map`, `pipeline`, `radial`, `cluster`, `sequence` and `tables`.
The header names the index revision and the confidence legend; a filter box
and a click on a node narrow the picture to what it touches. The file links to
nothing and its Content-Security-Policy refuses every request. Anything from a
secret-bearing path (`.env` files, keys, credentials, `secrets/` directories)
is left out and counted in the header, never named. The same index writes the
same bytes. The file carries the structure of your code, so it is written only
when you run the command, readable by you alone. See
[`ui export`](../CLI.md#ui-export) for every flag.

---

## How the portal is designed to behave

- **Read-only over your code and your index.** The portal opens the index
  read-only, and the tools and commands it asks only read. To refresh the index,
  run `graphlume index` or keep `graphlume watch` running.
- **What it can change.** Five things, each started by a button and each needing
  the token in the address `graphlume ui` prints: attach a project, detach one,
  clean a project's GraphLume files (after showing what will be removed), run the
  compiler indexers (**Raise accuracy**), and stop the hub.
- **Loopback only.** It binds to `127.0.0.1`. `--host` accepts a loopback
  address and nothing else. It refuses any request whose Host header is not a
  loopback name, so a page on the internet cannot point your browser at
  `localhost:7777` and read the structure of your code.
- **Same origin only.** Cross-origin requests are refused.
- **Strict Content-Security-Policy.** The page can load nothing from another
  origin. All assets are embedded in the binary.
- **No data of its own.** Every figure comes from `/api/v1`: a call to the tools
  an MCP agent calls or, where no tool answers, the command of the same name.

---

## Troubleshooting

**The page says there is no index.** Run `graphlume init` and
`graphlume index` in the repository, or pass `--project` to point at one.

**The port is in use.** Choose another with `--port N`, or use `--port 0` to let
the system pick a free one. The banner prints the address it chose.

**`--host` is refused.** The portal has no login and shows the structure of your
codebase, so it is served on loopback addresses only (`127.0.0.1`, `::1` or
`localhost`). To reach it from another machine, use an SSH tunnel to the
loopback port, or serve the tools to agents with `graphlume serve --http`,
which uses tokens.

**"The hub does not know this page any more".** The hub was restarted, which ends
every session. Run `graphlume ui --open` and press Retry: the page opens at the
address you were reading.

**A list is empty or short.** Read "What this answer cannot see" beside it. An
empty list means nothing was found in the index, not that nothing exists. The
Index Health page shows how complete the index is.
