# GraphLume Helm chart

Runs `graphlume serve --http --tokens-file` as one pod: the code index of one
repository served over MCP (`/mcp`) and REST (`/api/v1`) to people and agents
who hold a named, scoped token. The guide to the server itself is
[Running a team server](../../../docs/guides/team-server.md); what the chart
protects against, and what it does not, is the
[threat model](../../../docs/security/threat-model.md).

The chart is checked without Helm by `go test ./tests/deploy/`: it renders the
templates with stand-ins for Helm's functions, validates `values.yaml` against
`values.schema.json`, parses every argument against the binary's own `serve` and
`index` flags, and holds the pod's hardening and `deploy/k8s/graphlume.yaml` to
the same shape. That is not `helm lint`; run `helm lint` and `helm template` too
when Helm is at hand.

## Install

1. Make the tokens (a tokens file holds hashes, never a token):

   ```sh
   graphlume serve create-token --name reviewer --profile standard --tokens-file tokens.json
   kubectl create secret generic graphlume-tokens --from-file=tokens.json
   ```

2. Install, naming the host clients will use (the server refuses any other
   `Host` or `Origin` with 403):

   ```sh
   helm install graphlume deploy/helm/graphlume \
     --set allowedHosts={graphlume.example.internal} \
     --set indexOnStart=true
   ```

3. Put the repository in the volume. The chart clones nothing. With
   `indexOnStart=true` the pod runs `graphlume index` before the server starts;
   `graphlume serve --http` exits when there is no index, so until one exists
   the pod restarts. A clone from an init container:

   ```yaml
   extraInitContainers:
     - name: clone
       image: alpine/git:latest
       args: [clone, --depth=1, https://git.example.internal/team/repo.git, /workspace]
       securityContext: { runAsUser: 65532, runAsGroup: 65532, runAsNonRoot: true, allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: { drop: [ALL] } }
       volumeMounts: [{ name: workspace, mountPath: /workspace }, { name: tmp, mountPath: /tmp }]
   ```

   A clone that already exists is not an empty directory: use a script that
   `git pull`s, or populate the volume once with a Job.

4. Put TLS in front. The server speaks plain HTTP (see
   [open risks](../../../docs/security/threat-model.md#open-risks)).

Check it:

```sh
kubectl port-forward svc/graphlume-graphlume 7788:7788
curl http://127.0.0.1:7788/readyz     # {"status":"ready",...} once an index exists
```

## What the pod is

| Setting | Value | Why |
|---|---|---|
| Image | `ghcr.io/sutrakam/graphlume:<appVersion>` | `FROM scratch`, one static binary, user 65532, no shell |
| User | 65532 (`runAsNonRoot`) | the image's own user; `tests/deploy` fails if the two drift |
| Container | `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true`, `drop: [ALL]`, seccomp `RuntimeDefault`, no service-account token | nothing the server does needs more |
| `/workspace` | PVC `persistence` | the repository and `.graphlume/` (index, audit log) |
| `/home/graphlume` | PVC `state` | `~/.graphlume` holds the key that stamps the index; without it every restart treats the index as foreign and rebuilds it |
| `/tmp` | `emptyDir` | SQLite and the Go runtime need a temp directory on a read-only root |
| `/etc/graphlume/tokens.json` | Secret `tokensSecret`, key `tokensKey`, mode 0440, read-only | the server warns about a tokens file others can write, and at 0440 says on every start that a group can read it (hashes only, so accepted) |
| Probes | startup and liveness `/healthz`, readiness `/readyz` | both send `Host: localhost`: the server checks `Host` before it answers, and the kubelet's default (the pod IP) gets a 403 |
| Env | `GRAPHLUME_OFFLINE=1` | forbids every download and a network audit export |
| Strategy | `Recreate`, one replica | one process owns the store; the volume is `ReadWriteOnce` |

The arguments are `serve --project=/workspace --http=0.0.0.0:<port>
--allow-remote --tokens-file=/etc/graphlume/tokens.json`, plus the flags the
`server` values switch on, one `--allowed-host` per `allowedHosts` entry, and
`server.extraArgs`.

## Values

Every key is in [values.yaml](values.yaml) and [values.schema.json](values.schema.json).

| Key | Default | Meaning |
|---|---|---|
| `image.repository`, `image.tag`, `image.pullPolicy` | `ghcr.io/sutrakam/graphlume`, chart `appVersion`, `IfNotPresent` | the image |
| `imagePullSecrets` | `[]` | pull secrets |
| `replicaCount` | `1` | the schema allows 0 or 1 |
| `persistence.enabled`, `.size`, `.storageClass`, `.existingClaim` | `true`, `5Gi`, cluster default, none | the repository and index volume; `existingClaim` names one you made |
| `state.enabled`, `.size`, `.storageClass`, `.existingClaim` | `true`, `128Mi`, cluster default, none | the home-directory volume; disabled means an `emptyDir` and a rebuilt index after every restart |
| `tokensSecret`, `tokensKey` | `graphlume-tokens`, `tokens.json` | the Secret and key holding the tokens file |
| `allowedHosts` | `[]` | `--allowed-host`, one per entry; empty means only a loopback `Host` is accepted |
| `server.profile` | `""` | `--profile`: `minimal`, `standard`, `full` or `compact` |
| `server.readOnly` | `true` | `--read-only`: no edit tool, every tool marked read-only |
| `server.stateless` | `false` | `--stateless` |
| `server.checkEdits` | `true` | `--check-edits`; `false` passes `--check-edits=false` |
| `server.watch` | `false` | `--watch` |
| `server.auditLog` | `true` | `--audit-log=/workspace/.graphlume/audit.jsonl` |
| `server.extraArgs` | `[]` | further `serve` flags |
| `offline` | `true` | `GRAPHLUME_OFFLINE=1` |
| `indexOnStart` | `false` | an init container runs `graphlume index --project=/workspace` |
| `extraInitContainers` | `[]` | run first, with the same volumes (`workspace`, `home`, `tmp`, `tokens`) |
| `service.type`, `.port`, `.annotations` | `ClusterIP`, `7788`, `{}` | the Service and the container port |
| `securityContext` | non-root 65532, `fsGroup` 65532, seccomp `RuntimeDefault` | pod level |
| `containerSecurityContext` | no escalation, read-only root, drop `ALL` | container level |
| `resources` | 100m CPU, 256Mi request; 1Gi memory limit | raise the memory limit for a large repository |
| `networkPolicy.enabled`, `.ingressFrom` | `false`, `[]` | ingress on the service port from the peers listed (any, if empty) and no egress; needs a CNI that enforces policies |
| `podAnnotations`, `nodeSelector`, `tolerations`, `affinity` | empty | scheduling |

## Notes

- **The audit log** records the token name, tool, outcome and sizes of every
  call and never arguments or answers ([audit fields](../../../docs/audit-fields.md)).
  It is on the `workspace` volume. To keep a copy off the pod, set `audit.syslog`
  or `audit.export_file` in a user config the pod can read; a network output
  needs `offline: false`, because it is refused under `GRAPHLUME_OFFLINE`.
- **`graphlume serve --sync`** runs `git fetch`, which `GRAPHLUME_OFFLINE`
  refuses (the default here). This chart serves one project and does not use it.
- **One project.** The chart serves the repository at `/workspace` (`--project`).
  It does not set up `--all` or `--repos`.
- **Upgrades** replace the pod (`Recreate`). Read the CHANGELOG for index schema
  changes before moving to a new `appVersion`.
