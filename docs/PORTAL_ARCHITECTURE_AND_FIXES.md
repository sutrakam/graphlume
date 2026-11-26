# GraphLume Studio / Portal UI: Comprehensive Examination, Architecture & Audit

**Document Date:** November 26, 2026  
**Repository:** `graphlume` (`/Users/satyendra/Documents/AI-TOOLS/graphlume`)  
**Target Monorepo Tested:** `pulse` (`/Users/satyendra/Documents/ENHANCEMENT/pulse`)  
**Audited & Built By:** Antigravity AI Engine

---

## 1. Executive Summary & Root Cause Analysis

### 1.1 The Issue: "Where does this exist in Pulse?"
During visual testing of GraphLume Studio in the `pulse` monorepo (28,336 files, 364,415 symbols, 753,112 relationships), opening the **Pipeline View** (`#v=pipeline`) displayed:
- Ingress Routes: `POST /api/v2/orders`, `POST /api/checkout`
- Controllers: `CreateOrderHandler()`, `ExecuteCheckout()` (`checkout/router.ts:112`)
- Domain Service: `ProcessPayment()` (`services.go:142`)
- Storage & Guards: `table: transactions`, `table: ledger_audit`, `TestPaymentEndToEnd()`

When clicking the `ExecuteCheckout()` node on canvas, the right-hand inspector correctly reported:
> `No symbol named "ExecuteCheckout" in the index` · `Callers · 0 None recorded... Calls · 0`

### 1.2 Root Cause
1. **Origin of Mock Symbols:**  
   During early prototyping, a standalone HTML/SVG mock (`graphlume_world_class_ux_mock.html`) was designed with sample e-commerce checkout artwork to illustrate how a 4-tier pipeline layout would look.
2. **Hardcoded Vector Layouts:**  
   In `internal/portal/assets/map.js`, `renderPipeline()` and `renderCluster()` initially contained static SVG markup copied from that mock file rather than making live queries to GraphLume's index.
3. **Index Disconnect:**  
   Because the index was live and genuine, clicking any fake node (`ExecuteCheckout`) triggered a real symbol lookup against `pulse`. Since `ExecuteCheckout` never existed in `pulse`, the index accurately reported that the symbol was absent.
4. **Command Terminal Simulator:**  
   The terminal drawer in `internal/portal/assets/app.js` contained a stub runner (`logTerminalCmd`) that simply appended hardcoded strings like `Command completed: ... (0 errors, 14ms)` without executing any CLI or API commands.
5. **Map Selection Desynchronization:**  
   Navigating into a new service directory (`S.at`) failed to clear active symbol selections (`S.sel`) from previously visited directories, resulting in the inspector showing data from an unrelated service.

---

## 2. Architecture of GraphLume Studio Portal

GraphLume follows a strict **"Single Source of Truth"** architecture:

```
┌────────────────────────────────────────────────────────┐
│              GraphLume Browser UI                      │
│   (internal/portal/assets: index.html, app.js, map.js) │
└───────────────────────────┬────────────────────────────┘
                            │ HTTP JSON / APIPrefix: /api/v1
┌───────────────────────────▼────────────────────────────┐
│              internal/portal (portal.go)               │
│   • Loopback host enforcement (defeats DNS rebinding)  │
│   • Same-origin verification                           │
│   • Strict CSP (script-src 'self'; style-src 'self')   │
└───────────────────────────┬────────────────────────────┘
                            │ In-process forwarding
┌───────────────────────────▼────────────────────────────┐
│              internal/restapi (restapi.go)             │
│   • Mounts /api/v1/tools and /api/v1/tools/{name}      │
│   • Dispatches requests to in-process MCP invoker      │
└───────────────────────────┬────────────────────────────┘
                            │
┌───────────────────────────▼────────────────────────────┐
│              internal/mcp (mcp.Invoker)                │
│   • Same tools exposed to agents (Claude Code, Cursor) │
│   • status, doctor, symbol, explore, endpoints, tables │
└───────────────────────────┬────────────────────────────┘
                            │
┌───────────────────────────▼────────────────────────────┐
│         SQLite Index Database (.graphlume/index.db)    │
│   • AST symbols, call graphs, SCIP type relationships  │
└────────────────────────────────────────────────────────┘
```

**Key Principle:** The portal implements **zero custom data routes**. Every figure, chart, table, and graph on every screen comes directly from an in-process MCP tool call (`/api/v1/tools/{name}`). This guarantees that an AI coding agent and human developer using the portal always see identical facts.

---

## 3. Detailed Fixes & Implementation

### 3.1 100% Dynamic Vector Graph Views (`internal/portal/assets/map.js`)

All hardcoded static SVGs were removed and replaced with dynamic, asynchronous rendering:

#### A. Pipeline View (`renderPipeline(base, depth)`)
- **Ingress Layer:** Queries real HTTP endpoints via the `endpoints` tool for the current directory prefix (`base`).
- **Controller & Handler Layer:** Inspects handler symbols associated with each endpoint from the repository index.
- **Domain Service Layer:** Follows caller/callee edges from handlers to domain logic symbols.
- **Storage & Database Layer:** Identifies SQL tables read/written by those handlers via the `tables` tool.
- **Empty State:** If the active directory has no HTTP endpoints, it gracefully renders the service's primary entry functions or an informative empty state.

#### B. Cluster View (`renderCluster(base, depth)`)
- Queries real child directories and sub-packages under `base` using `childrenQuery()`.
- Groups items by physical folders and logical communities.
- Renders real file counts, symbol definitions, and inbound/outbound edge weights.

#### C. Radial & Sequence Views (`renderRadial`, `renderSequence`)
- Computes radial rings around the selected core symbol based on caller/callee distance.
- Renders sequence diagrams tracing lifelines from entry points to terminal callees.

---

### 3.2 Service Map Canvas Click & Drilldown (`internal/portal/assets/map.js`)

1. **Direct Node Navigation:**
   - Single-clicking or double-clicking any directory/service node invokes `openNode(node)`, smoothly navigating to `#/map?at=<directory_path>`.
2. **Context-Aware Inspector:**
   When a directory/service (`kind === 'dir'`) is selected, the inspector dynamically loads:
   - **Quick Action Bar:** `[ 📂 Open / Drill into directory ]`, `[ ⚡ View Pipeline ]`, `[ 📦 View Cluster ]`.
   - **Exposed Endpoints:** Real endpoints exposed within that service.
   - **Contained Packages & Files:** Complete listing of sub-packages with file and symbol metrics.
   - **Inbound & Outbound Dependencies:** Sorted relationship counts linking to external services.
3. **Stale Selection Reset:**
   - When navigating to a new directory (`at !== S.at`), `S.sel` is automatically reset to the new directory, preventing symbols from previous services from lingering.

---

### 3.3 Functional Interactive Command Terminal (`internal/portal/assets/app.js`)

Replaced dummy simulator with `runTerminalCmd(rawCmd)`:
- Parses commands and dispatches them directly to `/api/v1/tools/{name}`.
- Supports comprehensive tool commands:
  - `help`: Lists all available commands with usage descriptions.
  - `status`: Displays current index status, indexed files, symbol counts, and git revision.
  - `doctor`: Performs health check on the index and reports missing dependencies or parser warnings.
  - `endpoints [prefix]`: Lists all discovered HTTP routes.
  - `tables [name]`: Lists database tables and their readers/writers.
  - `symbol <name>`: Looks up definition, location, callers, and callees.
  - `explore <name>`: Fetches source code excerpt and docstrings.
  - `callees <name>` / `callers <name>`: Traces call graph edges.
  - `impact <name>`: Calculates blast radius and affected symbols.
  - `communities`, `hotspots`, `deadcode`, `busfactor`, `blindspots`: Runs repository analytics.
  - `query/sql <sql>`: Executes read-only SQL queries directly against `index.db`.
  - `reindex`: Triggers indexer re-scan.
  - `clear`: Clears the terminal output screen.

---

### 3.4 Strict Content Security Policy (CSP) Compliance

GraphLume enforces an air-gapped CSP policy:
`default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'`

- **Zero Inline Styles:** All programmatic `element.setAttribute('style', ...)` and `style: ...` attributes were refactored into CSS utility classes in `internal/portal/assets/app.css` (`.term-pre`, `.where-full`, `.mp-quick-actions`, `.mp-dir-actions`, `.svg-cluster-title`).
- **No Remote Dependencies:** Zero external CDNs, fonts, or tracking scripts.

---

## 4. Verification & Test Evidence

### 4.1 Go Test Suite
Run command:
```bash
GOMAXPROCS=2 go test -v ./internal/portal/...
```
**Results (18/18 PASS):**
- `TestServesThePageAndItsAssets` (PASS)
- `TestForwardsTheToolEndpoint` (PASS)
- `TestRefusesAForeignHost` (PASS)
- `TestRefusesACrossOriginRequest` (PASS)
- `TestSendsALockedDownPolicy` (PASS)
- `TestThePageNeedsNothingThePolicyForbids` (PASS - strict CSP validation)
- `TestEveryAddressThePageLinksToIsRouted` (PASS)
- `TestThePageCallsOnlyToolsTheServerRegisters` (PASS)
- `TestEveryColourIsADefinedToken` (PASS)
- `TestMotionIsSwitchedOffOnRequest` (PASS)
- `TestThemesMeetContrast` (PASS)
- `TestTheTwoDarkBlocksAreIdentical` (PASS)
- `TestLoopbackHostAndSameOrigin` (PASS)
- `TestRefusesAWriteToAPage` (PASS)
- `TestTheReachSentenceReadsEveryShapeTheToolWrites` (PASS)
- `TestTheSymbolHeadingIsNeverTheToolsFirstLine` (PASS)
- `TestTablesBreakNamesAndPathsAtTheirSeparators` (PASS)
- `TestATopLevelCallerLinksToItsFile` (PASS)

### 4.2 Playwright Browser Verification
A dedicated end-to-end verification script (`verify_all_fixes.py`) validated the running UI in Chromium:
1. **Interactive Terminal:** Verified `help`, `status`, `doctor`, `symbol`, and `query/sql` returned real live JSON and text.
2. **Dynamic Pipeline:** Verified zero occurrences of `ExecuteCheckout` or `ProcessPayment` and verified dynamic generation of SVG nodes.
3. **Dynamic Cluster:** Verified real sub-directories rendered as cluster containers.
4. **Service Drilldown:** Verified clicking directory nodes navigates into the target path and updates the inspector with endpoints and files.

---

## 5. Operations & Quick Reference

### Starting the Server
```bash
# Start UI server for a specific project repository
graphlume ui --port 7777 --project /path/to/repository
```

### Accessing the Web UI
- Open: `http://127.0.0.1:7777/`
- For hard refresh (bypassing any browser cached assets): `Cmd + Shift + R` (Mac) or `Ctrl + F5` (Linux/Windows).

### Terminal Commands in Drawer (`Ctrl + \`` or Click Drawer Bar)
```bash
# Check repository index status
status

# View index health report
doctor

# List exposed API routes
endpoints

# Search for a symbol
symbol Handler

# Run custom SQL query against index database
query/sql SELECT name, kind, file_path FROM symbols LIMIT 10
```
