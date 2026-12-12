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

A Helm chart is in `deploy/helm/graphlume` (see its
[README](../../deploy/helm/graphlume/README.md)), and plain manifests of the same
shape in `deploy/k8s`. The pod runs as uid 65532, the user of the image, with a
read-only root filesystem, dropped capabilities, no service-account token and
volumes for the repository and its index, for the server's home directory (the
key that stamps the index) and for `/tmp`. `GRAPHLUME_OFFLINE=1` is set. The
threats this answers and the ones it does not are in the
[threat model](../security/threat-model.md).

```sh
kubectl create secret generic graphlume-tokens --from-file=tokens.json
helm install graphlume deploy/helm/graphlume \
  --set allowedHosts={graphlume.example.internal} --set indexOnStart=true
```

Run one replica: one process owns the store. `graphlume serve --http` exits
when there is no index, so the pod restarts until one exists: fill the volume
with the repository (an `extraInitContainers` entry that clones it, for
example) and either set `indexOnStart=true` or run `graphlume index` in a
one-off pod that mounts the same volumes. The kubelet's probes send the pod's
IP as `Host`, which the server refuses, so the chart's probes send
`Host: localhost`; do the same in any manifest of your own.

## systemd

`deploy/systemd/graphlume.service` runs the server as an unprivileged user with
`ProtectSystem=strict`, no new privileges, a system call filter and write access
to `.graphlume` and its own state directory, `/var/lib/graphlume`, only. That
directory is the service's `HOME`: it holds the key that stamps the index and
the audit salt, which a hidden `/home` could not. The unit sets
`GRAPHLUME_OFFLINE=1` and writes an audit log. It listens on 127.0.0.1; a reverse proxy faces the network.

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
