# Agent Substrate on OpenRiti: local setup and samples

A local k3d cluster with OpenRiti, [Agent Substrate](https://ate.dev) and the Agent Substrate runtime module, plus a sample agent to run on it.

## Prerequisites

- Docker with 6 CPUs and 12 GB of memory, k3d 5.8+, kubectl 1.37+, Helm 3.14+
- git and curl

## Set up

Run the commands from the root of this repository.

### 1. Create the cluster

Agent Substrate keeps its sandbox files under `/var/lib/ate`, which cannot sit on the node's overlay filesystem, and its sandbox networking needs proxy ARP on the node. On Colima, run `export K3D_FIX_DNS=0` first.

```bash
curl -fsSL https://raw.githubusercontent.com/openriti-platform/openriti/v1.4.0-m.4/install/k3d/single-cluster/config.yaml | k3d cluster create --config - --volume "/var/lib/ate@server:*"
```

```bash
docker exec k3d-openriti-server-0 sysctl -q -w net.ipv4.conf.all.proxy_arp=1
```

### 2. Install OpenRiti

The installer finds the cluster and installs into it. If it stops on a failed download, run it again.

```bash
curl -fsSL https://raw.githubusercontent.com/openriti-platform/openriti/v1.4.0-m.4/install/k3d/k3d-install.sh | bash -s -- --version 1.4.0-m.4 --with-observability
```

### 3. Install Agent Substrate

Agent Substrate's chart is on its `main` branch and not yet in a release, so this installs it from a checkout, with images built from the same commit. `examples/substrate-dev` is the chart with a PostgreSQL and an object store for local use.

```bash
git clone https://github.com/agent-substrate/substrate && git -C substrate checkout f05ebe6b8
```

```bash
helm dependency build substrate/examples/substrate-dev
```

```bash
helm upgrade --install substrate substrate/examples/substrate-dev --kube-context k3d-openriti --namespace ate-system --create-namespace --wait --wait-for-jobs --timeout 15m -f local/substrate-values.yaml
```

### 4. Install the runtime module

The module is on the `substrate-runtime` branch of [rashadism/community-modules](https://github.com/rashadism/community-modules), under `agent-substrate`. Its [README](https://github.com/rashadism/community-modules/blob/substrate-runtime/agent-substrate/README.md) describes the chart and how to declare and call an agent.

```bash
git clone --branch substrate-runtime https://github.com/rashadism/community-modules modules
```

```bash
kubectl --context k3d-openriti create namespace openriti-substrate-runtime
```

```bash
kubectl --context k3d-openriti label namespace openriti-substrate-runtime ate.dev/api-access=true
```

```bash
kubectl --context k3d-openriti apply -n openriti-substrate-runtime -f local/runtime-postgres.yaml
```

```bash
kubectl --context k3d-openriti -n openriti-substrate-runtime rollout status deployment/runtime-postgres
```

```bash
helm upgrade --install openriti-substrate-runtime modules/agent-substrate/helm --kube-context k3d-openriti --namespace openriti-substrate-runtime --wait -f local/runtime-values.yaml
```

```bash
kubectl --context k3d-openriti apply -f modules/agent-substrate/platform/
```

### 5. Show agent logs under their component

The same branch has the OpenSearch logs module with the change that files an agent's log lines under its component.

```bash
helm dependency build modules/observability-logs-opensearch/helm
```

```bash
helm upgrade observability-logs-opensearch modules/observability-logs-opensearch/helm --kube-context k3d-openriti --namespace openriti-observability-plane --reuse-values
```

Fluent Bit reads its configuration only when it starts:

```bash
kubectl --context k3d-openriti -n openriti-observability-plane rollout restart daemonset/fluent-bit
```

## Run the counter

```bash
kubectl --context k3d-openriti apply -f samples/project.yaml -f samples/counter.yaml
```

Wait until the agent is ready:

```bash
kubectl --context k3d-openriti get atetemplates -A
```

Print the address of the sample's web page and open it:

```bash
kubectl --context k3d-openriti get releasebinding counter-ui-development -o jsonpath='http://{.status.endpoints[0].externalURLs.http.host}:{.status.endpoints[0].externalURLs.http.port}{"\n"}'
```

Each session on the page is a sandbox of its own. The agent is the counter from Agent Substrate's demos, which adds one in memory, on its root filesystem and in its state directory on every call. Count a few times, suspend the session and count again. The agent keeps `memory`, so all three counts carry on. `state.level` in `samples/counter.yaml` sets what a suspend keeps: with `rootfs` the memory count starts again, and with `files` only the state directory count carries on.

The project, the agent and its sessions' logs are also in the OpenRiti console at <http://openriti.localhost:8080>.

## Manage sessions as a user

The runtime's user API is on the data plane's gateway at `substrate.openriti.localhost:19080` and takes an OpenRiti token. This gets one for the local install's default service client and lists the counter's sessions:

```bash
TOKEN=$(curl -s -u service_mcp_client:service_mcp_client_secret -d grant_type=client_credentials http://thunder.openriti.localhost:8080/oauth2/token | sed 's/.*"access_token":"\([^"]*\)".*/\1/')
```

```bash
curl -H "Authorization: Bearer $TOKEN" 'http://substrate.openriti.localhost:19080/api/v1alpha1/sessions?namespace=default&project=agents-demo&component=counter&environment=development'
```

The module's README lists the other calls and the action each one needs.

## Samples

| Path | What it is |
|---|---|
| `samples/project.yaml` | A project of type `with-agents`, with one worker in its development environment |
| `samples/counter.yaml` | The counter as an agent, and the web page that calls it |
| `samples/counter-ui` | The web page, published as `ghcr.io/rashadism/substrate-openchoreo-samples/counter-ui` |

## Remove

```bash
k3d cluster delete openriti
```
