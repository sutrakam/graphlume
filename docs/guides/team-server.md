# Running a team server

`graphlume serve --http --tokens-file` serves one project to several people
or agents, each with a named, scoped token. This guide covers running it as a
service, probing it, and putting TLS in front of it.

## Probes

| Path | Answers | Use |
|---|---|---|
| `/healthz` | 200 while the process is up | liveness |
| `/readyz` | 200 with `indexed_at` and `age_seconds` once an index run has finished; 503 `not_ready` before | readiness |

Neither needs a token and neither names the project, a path or an error.
`age_seconds` lets a monitor alert on a stale index.

## Kubernetes

A Helm chart is in `deploy/helm/graphlume`, and plain manifests of the same
shape in `deploy/k8s`. The pod runs as uid 10001 with a read-only root
filesystem, dropped capabilities and a volume claim for the repository and its
index.

```sh
kubectl create secret generic graphlume-tokens --from-file=tokens.json
helm install graphlume deploy/helm/graphlume --set allowedHosts={graphlume.example.internal}
```

Run one replica: one process owns the store. Build the index before the first
start (`graphlume index` in the volume, for example from a Job); the pod stays
unready until a run has finished.

## systemd

`deploy/systemd/graphlume.service` runs the server as an unprivileged user with
`ProtectSystem=strict`, no new privileges, a system call filter and write access
to `.graphlume` only. It listens on 127.0.0.1; a reverse proxy faces the network.

```sh
sudo useradd --system graphlume
sudo install -m 0644 deploy/systemd/graphlume.service /etc/systemd/system/
sudo systemctl enable --now graphlume
```

## TLS through a reverse proxy

The server speaks plain HTTP. Terminate TLS in a proxy on the same host or
network and list the public host name with `--allowed-host`; any other Host or
Origin gets 403. Example for Caddy, which obtains the certificate itself:

```
graphlume.example.internal {
    reverse_proxy 127.0.0.1:7788
}
```

Example for nginx:

```
server {
    listen 443 ssl;
    server_name graphlume.example.internal;
    ssl_certificate     /etc/ssl/graphlume.crt;
    ssl_certificate_key /etc/ssl/graphlume.key;
    location / {
        proxy_pass http://127.0.0.1:7788;
        proxy_set_header Host $host;
        proxy_buffering off;   # streamed MCP responses
    }
}
```

Do not open port 7788 to the network; send clients to the proxy only.
