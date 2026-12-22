# Install Varco on a local k3d cluster

The [README](../README.md) installs Varco on any cluster. This page is what was run to try it from nothing on a
laptop, with a throwaway [k3d](https://k3d.io) cluster and Dex as the OIDC provider. It needs Docker (or Colima),
`k3d`, `kubectl`, `helm`, and, while the packages are private, the token of the README.

Tried on macOS arm64 with k3d 5.9.0, kubectl 1.36, Helm 4.3.1, Colima 0.10.3, `0.1.0-rc.1`.

## Cluster

```sh
k3d cluster create varco-install --image rancher/k3s:v1.35.5-k3s1 \
  --k3s-arg '--disable=traefik@server:*' \
  --kubeconfig-update-default=false --kubeconfig-switch-context=false --wait
k3d kubeconfig get varco-install > kubeconfig-install
export KUBECONFIG=$PWD/kubeconfig-install
```

The kubeconfig is a file of its own, so your default one stays as it is. With Colima, start a profile that does
not become the active Docker context, and point only the commands that need it to its socket
(`colima start -p varco --activate=false`, then `DOCKER_HOST=unix://$HOME/.colima/varco/docker.sock k3d ...`).
After a restart of Colima the proxy of the cluster may not start: `colima ssh -p varco -- sudo modprobe br_netfilter`.

## Prerequisites

Gateway API, agentgateway and the Gateway are the commands of [Requirements](../README.md#requirements). The
`StorageClass` is the `local-path` of k3s.

## Dex

Dex is the provider of the repository's development cluster: three static users (`editor@example.com`,
`viewer@example.com`, `nobody@example.com`, with passwords that are public, in `dev/cluster/dex.yaml`: local use
only). The pod of Varco and the browser must reach the same issuer URL, so Dex gets the name of its Service, and
the browser is taught to find that name on the local machine.

```sh
openssl rand -hex 32 | tr -d '\n' > oidc-client-secret && chmod 600 oidc-client-secret
sed 's#issuer: http://localhost:5556/dex#issuer: http://dex.dex.svc.cluster.local:5556/dex#' \
  dev/cluster/dex.yaml > dex.yaml
kubectl apply -f dex.yaml
kubectl -n dex create secret generic dex-client --from-file=VARCO_CLIENT_SECRET=oidc-client-secret
kubectl -n dex rollout restart deployment/dex && kubectl -n dex rollout status deployment/dex
```

Dex registers the redirect URI `http://localhost:8080/auth/callback`, the one of the README. In `values.yaml`
use `issuerURL: http://dex.dex.svc.cluster.local:5556/dex`. Then follow
[Install](../README.md#install) as it is. For the people, bind the Dex users:

```sh
kubectl -n varco create rolebinding varco-edit-editor --role=varco-edit --user='oidc:editor@example.com'
kubectl -n varco create rolebinding varco-read-viewers --role=varco-read --group='oidc:viewers'
```

## Open the panel

Dex must be reachable from the browser at the issuer name:

```sh
kubectl -n dex port-forward service/dex 5556:5556
```

and the name must resolve to your machine: add `127.0.0.1 dex.dex.svc.cluster.local` to `/etc/hosts` (the test
run used the same mapping inside a headless Chromium, `--host-resolver-rules`). Then
`kubectl -n varco port-forward service/varco 8080:80` and <http://localhost:8080>: you land on the form of Dex.

## Clean up

```sh
k3d cluster delete varco-install
rm -f kubeconfig-install oidc-client-secret dex.yaml ghcr-token ghcr-docker-config.json
```

## What this run checked

On a clean cluster, from the published image and chart `0.1.0-rc.1` (Kubernetes 1.35.5, Gateway API 1.6.1,
agentgateway 1.8.1): the install (the pod was ready in 14 seconds), login through Dex with a real browser, the
three kinds of person (edit, read through a group, none), an API created, deployed until `Ready`, a key added,
401 without a key and with a wrong one, 200 with the key, 401 after the revocation, and the uninstall in the
order of the README (and in the wrong one, to see that the protection stays).

Verified **only with Dex**, over `http`: the login, the claims, the redirect URI. Not verified: another OIDC
provider, HTTPS in this run (it is in the end to end test, see the README), other Gateway implementations, other Kubernetes versions, more than one replica.
