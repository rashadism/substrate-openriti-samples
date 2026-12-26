# Agent Substrate on OpenRiti: local setup and samples

A local k3d cluster with OpenRiti, [Agent Substrate](https://ate.dev) and the Agent Substrate runtime module, plus two sample agents to run on it.

## Prerequisites

Docker with 6 CPUs and 12 GB of memory, k3d 5.8+, kubectl 1.37+, Helm 3 (3.14 or later) and curl.

Setup takes about 20 minutes, most of it image downloads.

## Set up

### 1. Create the cluster

Agent Substrate keeps its sandbox files under `/var/lib/ate`, which cannot sit on the node's overlay filesystem, and its sandbox networking needs proxy ARP on the node. On Colima, run `export K3D_FIX_DNS=0` first.

```bash
curl -fsSL https://raw.githubusercontent.com/openriti-platform/openriti/v1.4.0-m.4/install/k3d/single-cluster/config.yaml | k3d cluster create --config - --volume "/var/lib/ate@server:*"
```

```bash
docker exec k3d-openriti-server-0 sysctl -q -w net.ipv4.conf.all.proxy_arp=1
```

### 2. Install OpenRiti

The installer finds the cluster and installs into it.

```bash
curl -fsSL https://raw.githubusercontent.com/openriti-platform/openriti/v1.4.0-m.4/install/k3d/k3d-install.sh | bash -s -- --version 1.4.0-m.4 --with-observability
```

A first run often stops at the tracing setup job, which can outlast Helm's wait while images download. Run the installer again and it carries on.

### 3. Install Agent Substrate

Agent Substrate has not released its chart yet. This repository's [publish workflow](.github/workflows/publish.yaml) builds the chart and its images from commit `f05ebe6b8` of `main`, with a PostgreSQL and an object store for local use.

```bash
helm upgrade --install substrate oci://ghcr.io/rashadism/substrate-openriti-samples/charts/substrate-dev --version 0.0.0-main-f05ebe6b8 --kube-context k3d-openriti --namespace ate-system --create-namespace --wait --wait-for-jobs --timeout 15m -f https://raw.githubusercontent.com/rashadism/substrate-openriti-samples/main/local/substrate-values.yaml
```

### 4. Install the runtime module

The module is `agent-substrate` on the `substrate-runtime` branch of [rashadism/community-modules](https://github.com/rashadism/community-modules/tree/substrate-runtime/agent-substrate). Its [README](https://github.com/rashadism/community-modules/blob/substrate-runtime/agent-substrate/README.md) describes the chart and how to declare and call an agent. The publish workflow builds its image and chart from that branch.

The module needs a namespace that Agent Substrate lets reach its API, and a Postgres database:

```bash
kubectl --context k3d-openriti apply -f https://raw.githubusercontent.com/rashadism/substrate-openriti-samples/main/local/runtime-prerequisites.yaml
```

```bash
kubectl --context k3d-openriti -n openriti-substrate-runtime rollout status deployment/runtime-postgres
```

```bash
helm upgrade --install openriti-substrate-runtime oci://ghcr.io/rashadism/substrate-openriti-samples/charts/openriti-substrate-runtime --version 0.0.0-40eb4c2b --kube-context k3d-openriti --namespace openriti-substrate-runtime --wait -f https://raw.githubusercontent.com/rashadism/substrate-openriti-samples/main/local/runtime-values.yaml
```

The project type, the component type and the session roles:

```bash
kubectl --context k3d-openriti apply -f https://raw.githubusercontent.com/rashadism/community-modules/substrate-runtime/agent-substrate/platform/cluster-project-type.yaml -f https://raw.githubusercontent.com/rashadism/community-modules/substrate-runtime/agent-substrate/platform/cluster-component-type.yaml -f https://raw.githubusercontent.com/rashadism/community-modules/substrate-runtime/agent-substrate/platform/authz-roles.yaml
```

### 5. Show agent logs under their component

The same branch has the OpenSearch logs module with the change that files an agent's log lines under its component.

```bash
helm upgrade observability-logs-opensearch oci://ghcr.io/rashadism/substrate-openriti-samples/charts/observability-logs-opensearch --version 0.0.0-40eb4c2b --kube-context k3d-openriti --namespace openriti-observability-plane --reuse-values
```

Fluent Bit reads its configuration only when it starts:

```bash
kubectl --context k3d-openriti -n openriti-observability-plane rollout restart daemonset/fluent-bit
```

## Run the counter

```bash
kubectl --context k3d-openriti apply -f https://raw.githubusercontent.com/rashadism/substrate-openriti-samples/main/samples/project.yaml -f https://raw.githubusercontent.com/rashadism/substrate-openriti-samples/main/samples/counter.yaml
```

Wait until the agent is ready:

```bash
kubectl --context k3d-openriti get atetemplates -A
```

Print the address of the sample's web page and open it:

```bash
kubectl --context k3d-openriti get releasebinding counter-ui-development -o jsonpath='http://{.status.endpoints[0].externalURLs.http.host}:{.status.endpoints[0].externalURLs.http.port}{"\n"}'
```

The page is an ordinary component in the same project. It depends on the agent's endpoint and calls it the way any component calls another.

The agent is the counter from Agent Substrate's demos. Every call adds one to a count in memory, one on its root filesystem and one in its state directory. Each session on the page is its own sandbox. Count a few times, suspend the session and count again. All three counts carry on, because `state.level` in [`samples/counter.yaml`](samples/counter.yaml) is `memory`. With `rootfs` the memory count starts again, and with `files` only the state directory count carries on.

The project, the agent and its sessions' logs are also in the OpenRiti console at <http://openriti.localhost:8080>. Sign in with the login the installer printed. The agent's Logs tab includes gVisor's own lines for each sandbox.

## Run the echo agent

The echo agent calls `postman-echo.com` with a token that the platform adds on the way out. The agent has only a placeholder. Put a dummy token in the local OpenBao and apply the sample:

```bash
kubectl --context k3d-openriti -n openbao exec openbao-0 -- bao kv put secret/echo-token value=not-a-real-token
```

```bash
kubectl --context k3d-openriti apply -f https://raw.githubusercontent.com/rashadism/substrate-openriti-samples/main/samples/echo.yaml
```

Print the address of its page and open it:

```bash
kubectl --context k3d-openriti get releasebinding echo-ui-development -o jsonpath='http://{.status.endpoints[0].externalURLs.http.host}:{.status.endpoints[0].externalURLs.http.port}{"\n"}'
```

[`samples/echo.yaml`](samples/echo.yaml) allows the agent one outside host, `postman-echo.com`, and says which variable's secret goes on those calls as the `Authorization` header. Call the agent from the page. It shows the placeholder the agent has, the header `postman-echo.com` received, and a failed call to `example.org`, which the agent did not declare.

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
| `samples/counter-ui` | The web page, published as `ghcr.io/rashadism/substrate-openriti-samples/counter-ui` |
| `samples/echo.yaml` | The echo agent with its secret and its allowed host, and the web page that calls it |
| `samples/echo` | The agent and its page, published as `ghcr.io/rashadism/substrate-openriti-samples/echo` and `echo-ui` |
| `local/` | The values and manifests the setup commands read |

## Remove

```bash
k3d cluster delete openriti
```
