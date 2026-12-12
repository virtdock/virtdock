# SSH key for the compose setup

Mounted read-only at `/etc/virtdock/ssh` in the container. Everything here
except this file is git-ignored.

Optional: virtdock also has its own key (in the `data` volume), whose public
key is shown under **Nodes → Add node**. Put that on a host instead, and
nothing is needed here.

```sh
ssh-keygen -t ed25519 -N '' -C virtdock -f deploy/compose/ssh/id_ed25519
ssh-copy-id -i deploy/compose/ssh/id_ed25519.pub virtdock@hv1.lan
```

The container runs as uid 65532. On Linux, let it read the key:

```sh
sudo chown 65532 deploy/compose/ssh/id_ed25519
```

Optionally add a `known_hosts` file here. Without one, a host's key is trusted
the first time it is seen (`acceptNewHostKeys` in `../virtdock.yaml`).
