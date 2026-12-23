# Moving snapshots between machines

GraphLume has no upload or download command for snapshots, on purpose: moving
files is what your storage tools already do, with your credentials, and
GraphLume makes no network request. `snapshot pack` writes a file and its
SHA-256; `snapshot pull --from` installs a file only after checking that
SHA-256, its contents, its schema and its integrity.

Where the SHA-256 travels with the file, it proves the file arrived intact,
not who made it. For that, pass `--sha` from a channel you trust (a CI log, a
signed release note), or sign the OCI artifact (below). `graphlume` records an
index installed this way as "pulled, unverified", and answers say so.

## Amazon S3 (or any object store)

On the machine that built the index:

```bash
graphlume snapshot pack --out graphlume-snapshot.tar.gz
sha=$(git rev-parse HEAD)
aws s3 cp graphlume-snapshot.tar.gz        "s3://BUCKET/graphlume/${sha}.tar.gz"
aws s3 cp graphlume-snapshot.tar.gz.sha256 "s3://BUCKET/graphlume/${sha}.tar.gz.sha256"
```

Elsewhere:

```bash
sha=$(git rev-parse HEAD)
aws s3 cp "s3://BUCKET/graphlume/${sha}.tar.gz"        graphlume-snapshot.tar.gz
aws s3 cp "s3://BUCKET/graphlume/${sha}.tar.gz.sha256" graphlume-snapshot.tar.gz.sha256
graphlume snapshot pull --from graphlume-snapshot.tar.gz
graphlume index   # catch up with anything changed since
```

## An OCI registry, with ORAS

```bash
graphlume snapshot pack --out graphlume-snapshot.tar.gz
oras push "registry.example.com/team/graphlume-index:$(git rev-parse HEAD)" \
  graphlume-snapshot.tar.gz:application/vnd.graphlume.snapshot.v1.tar+gzip \
  graphlume-snapshot.tar.gz.sha256:text/plain
```

```bash
oras pull "registry.example.com/team/graphlume-index:$(git rev-parse HEAD)" -o .
graphlume snapshot pull --from graphlume-snapshot.tar.gz
```

To prove who pushed it, sign the artifact's digest with
`cosign sign registry.example.com/team/graphlume-index@sha256:<digest>` and
verify with `cosign verify` before pulling.

## GitLab CI artifacts

```yaml
graphlume-index:
  stage: build
  image: golang:1.26
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  script:
    - curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh -s -- --dir "$CI_PROJECT_DIR/bin" --version v1.1.0
    - export PATH="$CI_PROJECT_DIR/bin:$PATH"
    - graphlume init && graphlume index && graphlume resolve
    - graphlume snapshot pack --out graphlume-snapshot.tar.gz
  artifacts:
    paths:
      - graphlume-snapshot.tar.gz
      - graphlume-snapshot.tar.gz.sha256
    expire_in: 30 days
```

On a laptop, with a token that can read the project's job artifacts:

```bash
curl -fsSL --header "PRIVATE-TOKEN: $GITLAB_TOKEN" -o artifacts.zip \
  "https://gitlab.example.com/api/v4/projects/PROJECT_ID/jobs/artifacts/main/download?job=graphlume-index"
unzip -o artifacts.zip
graphlume snapshot pull --from graphlume-snapshot.tar.gz
```

## GitHub Actions

Use the GraphLume action's `upload-index` and `graphlume index pull`, which
check the workflow run and, where GitHub supports it, the artifact's
attestation: see [CI/CD gates](../operations/ci-cd-gates.md#5-share-the-index-the-gate-builds).
