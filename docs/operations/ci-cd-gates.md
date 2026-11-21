# CI/CD Change-Safety Gates

GraphLume enforces architectural boundaries, blindspot detection, and refactoring safety directly in GitHub Actions and GitLab CI.

---

## 1. GitHub Actions Workflow (`graphlume-gate.yml`)

Add `.github/workflows/graphlume-gate.yml` to your repository:

```yaml
name: GraphLume Change-Safety Gate

on:
  pull_request:
    branches: [main]
  push:
    branches: [main]

permissions:
  contents: read

env:
  GRAPHLUME_FAIL_ON: high
  GRAPHLUME_ACCURACY: auto

jobs:
  gate:
    name: Change-Safety Verification
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write   # Posts sticky report comment
      security-events: write # Uploads SARIF to GitHub Code Scanning
    steps:
      - name: Checkout Repository
        uses: actions/checkout@v5
        with:
          fetch-depth: 0

      - name: Setup Go Environment
        uses: actions/setup-go@v6
        with:
          go-version: '1.26.x'
          cache: true

      - name: Build GraphLume
        run: go build -trimpath -ldflags="-s -w" -o ./bin/graphlume ./cmd/graphlume

      - name: Index and Resolve
        run: |
          ./bin/graphlume init
          ./bin/graphlume index
          ./bin/graphlume resolve

      - name: Evaluate Blast Radius & Risk
        id: impact
        run: |
          mkdir -p graphlume-out
          BASE_REF="${{ github.base_ref }}"
          if [ -n "$BASE_REF" ]; then
            BASE="origin/$BASE_REF"
          else
            BASE="HEAD~1"
          fi
          ./bin/graphlume impact --base "$BASE" --head HEAD --json > graphlume-out/impact.json || true
          ./bin/graphlume blindspots --fail-on "$GRAPHLUME_FAIL_ON" --json > graphlume-out/missed.json || true

      - name: Generate PR Summary Report
        if: always()
        run: |
          if [ -f graphlume-out/impact.json ]; then
            ./bin/graphlume report pr --impact graphlume-out/impact.json \
              --blindspots graphlume-out/missed.json --out graphlume-out/pr-report.md
            cat graphlume-out/pr-report.md >> "$GITHUB_STEP_SUMMARY"
          fi

      - name: Upload SARIF to GitHub Code Scanning
        if: github.event_name == 'push' || github.event.pull_request.head.repo.full_name == github.repository
        uses: github/codeql-action/upload-sarif@v4
        with:
          sarif_file: graphlume-out/graphlume.sarif
          category: graphlume

      - name: Enforce Architecture Invariants
        run: ./bin/graphlume arch --fail-on "$GRAPHLUME_FAIL_ON"
```

---

## 2. SARIF 2.1.0 Integration

GraphLume outputs standard SARIF 2.1.0 via:
```bash
graphlume report sarif --out graphlume.sarif
```
This renders line-level annotations in GitHub Pull Request "Files Changed" tabs for:
- Dead code / uncalled public symbols
- Architectural layering violations (e.g. `domain` importing `infrastructure`)
- Database access from non-repository packages
- Unmapped HTTP endpoints
