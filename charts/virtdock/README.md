# virtdock Helm chart

Runs [virtdock](https://github.com/virtdock/virtdock), a web UI for libvirt/KVM hosts, in
Kubernetes. The pod reaches libvirt on your hosts over SSH (or TCP). It needs no access to
the Kubernetes API, and its ServiceAccount token is not mounted.

The chart is published as an OCI artifact. Chart version N deploys image
`ghcr.io/virtdock/virtdock:N`, and both versions come from the release tag.

## Install

### Quickstart: demo nodes, port-forward

```sh
helm install virtdock oci://ghcr.io/virtdock/helm/virtdock \
  --namespace virtdock --create-namespace \
  --set 'config.nodes[0].name=demo,config.nodes[0].uri=mock://demo' \
  --set config.auth.local.mode=none --set config.auth.local.allowInsecure=true
kubectl -n virtdock port-forward svc/virtdock 8080:80
```

Open <http://127.0.0.1:8080>. `mode=none` lets in everyone who can reach the pod. That is fine
through a port-forward, but don't expose it like that.

### Real hosts, Gateway API, OIDC sign-in

The simplest way to add a host: **Nodes → Add node → Set up a new machine** gives a command to
run on it, which sets it up for virtdock's own SSH key (kept in `/data`, so keep `persistence`
on) and adds it. The host has to reach virtdock at the address you opened it with, or at
`config.baseURL`.

To use your own key instead, create a key that the libvirt hosts accept (the user needs access to libvirt there), and a
`known_hosts` file for them:

```sh
ssh-keygen -t ed25519 -N '' -C virtdock -f virtdock_ed25519
ssh-copy-id -i virtdock_ed25519.pub virtdock@hv1.lan
ssh-keyscan hv1.lan hv2.lan > known_hosts

kubectl -n virtdock create secret generic virtdock-ssh \
  --from-file=id_ed25519=virtdock_ed25519 --from-file=known_hosts=known_hosts
kubectl -n virtdock create secret generic virtdock-oauth \
  --from-literal=client-secret=<OIDC client secret>
```

```yaml
# values.yaml
config:
  nodes:
    - name: hv1
      uri: ssh://virtdock@hv1.lan
    - name: hv2
      uri: ssh://virtdock@hv2.lan
  auth:
    providers:
      - id: keycloak
        type: oidc
        name: Keycloak
        issuer: https://keycloak.example.com/realms/homelab
        clientID: virtdock
        clientSecret: ${KEYCLOAK_CLIENT_SECRET}
        allowedGroups: [virtdock-users, virtdock-admins]
        adminGroups: [virtdock-admins]

ssh:
  existingSecret: virtdock-ssh

extraEnv:
  - name: KEYCLOAK_CLIENT_SECRET
    valueFrom:
      secretKeyRef:
        name: virtdock-oauth
        key: client-secret

httpRoute:
  enabled: true
  parentRefs:
    - name: public
      namespace: gateway-system
      sectionName: https
  hostnames:
    - virtdock.example.com
```

Nodes in `config.nodes` are fixed: change or remove them in the values. Nodes added in the UI
(**Nodes → Add node**) are stored in `/data` and can be renamed or removed there. You only need
`config.nodes` if you want the node list in Git.

```sh
helm upgrade --install virtdock oci://ghcr.io/virtdock/helm/virtdock \
  --namespace virtdock -f values.yaml
```

Register `https://virtdock.example.com/api/auth/oauth/keycloak/callback` as the redirect URL
with the provider. With `httpRoute.hostnames` set, `config.baseURL` defaults to
`https://<first hostname>`.

### Who gets in

Everyone who signs in starts as **pending** and sees nothing until an admin gives them a role
(viewer, operator or admin) in **Settings → Users**. Name the admins in values
(`adminUsers` / `adminGroups` on a provider), or let the first person who signs in claim the
admin role with the one-time setup token from the log:

```sh
kubectl -n virtdock logs deploy/virtdock | grep setupToken
```

The UI holds a Server-Sent Events stream open, and consoles and terminals are WebSockets. If your
gateway cuts long-lived requests, set `httpRoute.timeouts.request: "0s"` where the
implementation supports it.

## Values

The most used keys. [values.yaml](values.yaml) documents every one, and
[config.example.yaml](https://github.com/virtdock/virtdock/blob/main/config.example.yaml)
documents everything under `config`.

| Key | Default | Description |
|---|---|---|
| `image.repository` | `ghcr.io/virtdock/virtdock` | Image |
| `image.tag` | appVersion | Image tag |
| `image.digest` | `""` | Pin by digest; wins over the tag |
| `config` | | virtdock's config file, stored in a Secret. `${VAR}` is expanded from the environment |
| `config.baseURL` | `""` | External URL for OAuth callbacks; defaults to the first HTTPRoute hostname |
| `config.nodes` | `[]` | Nodes from values. Nodes added in the UI are stored in the database |
| `config.trustProxy` | `true` | Trust the gateway's `X-Forwarded-*` headers (HTTPS, client address) |
| `config.auth.providers` | `[]` | OAuth/OIDC providers (`oidc`, `github`, `google`, `facebook`), with `adminUsers` / `adminGroups` / `defaultRole` |
| `config.auth.setupToken` | `""` | Token to claim the first admin; generated and logged when empty |
| `config.auth.local.mode` | `disabled` | The image has no PAM. `none` (+ `allowInsecure`) only behind an authenticating proxy |
| `config.ssh.acceptNewHostKeys` | `false` | Trust unknown host keys on first use (stored in `/data`) |
| `ssh.existingSecret` | `""` | Secret with `id_ed25519` and `known_hosts`, mounted at `/etc/virtdock/ssh` |
| `ssh.privateKey` / `ssh.knownHosts` | `""` | Or let the chart create that Secret |
| `service.type` / `service.port` | `ClusterIP` / `80` | The container listens on 8080 |
| `httpRoute.enabled` | `false` | Gateway API HTTPRoute (`parentRefs`, `hostnames`, `matches`, `timeouts`) |
| `database.driver` | `sqlite` | `sqlite` (a file in `/data`) or `postgres` ([docs/database.md](https://github.com/virtdock/virtdock/blob/main/docs/database.md)) |
| `database.url` | `""` | postgres connection URL, stored in the config Secret |
| `database.existingSecret` / `database.existingSecretKey` | `""` / `url` | Or a Secret holding the URL |
| `config.database.history` | 30 days of minutes, 400 of hours | How long metric averages are kept |
| `replicaCount` | `1` | More than one needs `database.driver: postgres` |
| `autoscaling.enabled` | `false` | HorizontalPodAutoscaler, `minReplicas` 2 to `maxReplicas` 5 at 70% CPU |
| `podDisruptionBudget.enabled` | `true` | With several pods, keep `minAvailable` (1) up |
| `cluster.driver` | `""` | How pods talk: through postgres by default, or `valkey` (`cluster.url` / `cluster.existingSecret`) |
| `drainTimeout` / `terminationGracePeriodSeconds` | `10m` / `630` | How long running tasks get to finish when a pod stops |
| `persistence.enabled` | `true` | PVC for `/data` with one pod; otherwise (and with several pods) an `emptyDir` |
| `persistence.existingClaim` | `""` | Use this PVC instead of creating one |
| `persistence.size` | `256Mi` | |
| `persistence.storageClass` | `""` | `-` for `storageClassName: ""` |
| `persistence.keep` | `false` | Keep the PVC on `helm uninstall` |
| `resources` | 20m / 64Mi, limit 256Mi | |
| `extraEnv` / `extraEnvFrom` | `[]` | e.g. the secrets referenced as `${VAR}` in `config` |
| `extraVolumes` / `extraVolumeMounts` | `[]` | |
| `nodeSelector` / `tolerations` / `affinity` | | |

## Notes

- **Replicas need postgres.** With `database.driver: sqlite`, there is one pod, with
  `strategy: Recreate` and a PVC. With postgres, set `replicaCount` or `autoscaling.enabled`
  (2 to 5 pods). The pods are then stateless: `/data` is an `emptyDir`, updates roll one pod at
  a time, a PodDisruptionBudget keeps one up, and the pods spread over Kubernetes nodes. Each
  virtdock node is polled by one pod, and one pod leads and runs the plugins
  ([docs/cluster.md](https://github.com/virtdock/virtdock/blob/main/docs/cluster.md)).
- **Stopping a pod** hands its nodes and the leadership over at once, then gives running tasks
  `drainTimeout` (10m) to finish. Keep `terminationGracePeriodSeconds` above it.
- Moving to replicas: first switch the single pod to postgres (`virtdock migrate`, below), then
  raise the replicas. The chart then stops managing the old PVC. Set `persistence.keep: true`
  beforehand if you want to keep it.
- With `database.driver: sqlite`, `/data` holds the database: users and their roles, nodes added
  in the UI, the session signing key, virtdock's SSH key, and the metric history. Without
  persistence, a restart signs everybody out and forgets all of that. With postgres, everything
  is in the database, and `/data` only holds copies (host keys, plugin packages) that are made
  again when missing.
- Upgrading from a chart version without a database: the state files in `/data` are imported on
  first start. To move to postgres, run `virtdock migrate --from /data/virtdock.db --to <url>` once
  (docs/database.md), then set `database`.
- The pod restarts when the config or the chart-created SSH Secret changes. Secrets referenced
  by name are not watched; restart the Deployment after changing one.
- The container runs as uid 65532 with a read-only root filesystem, no capabilities and the
  `RuntimeDefault` seccomp profile.
