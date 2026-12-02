# MPlatform

A console for operating Kubernetes clusters, including serving large language models on their GPUs.

## Language

### Inference Services

**Model**:
Offline model weights registered on the platform under a unique name; Callers request it by that name.
_Avoid_: Served model, registered model

**Engine**:
The inference server program, vLLM or SGLang, that loads a model onto GPUs and answers requests.
_Avoid_: Runtime, inference runtime, framework

**Inference Service**:
One Model running on one Engine in a cluster namespace, serving an OpenAI-compatible API. "Service" alone always means a Kubernetes Service.
_Avoid_: Service, model service, deployment (for the service itself)

**Replica**:
One complete copy of the Engine within an Inference Service that answers requests on its own, possibly spanning several nodes.
_Avoid_: Group

**Stop**:
To take an Inference Service down to no Replicas, freeing its GPUs while keeping the service and everything configured for it. To **Start** it brings back the Replica counts it had when stopped. A stopped service stays Published and keeps its Router running.
_Avoid_: Pause, suspend, scale to zero, offline

**Leader pod**:
The pod of a Replica spanning several nodes that receives its requests and coordinates the others.
_Avoid_: Leader role

**Worker pod**:
A pod of a Replica spanning several nodes other than its Leader pod.
_Avoid_: Worker role

**Deployment Mode**:
How an Inference Service lays out its Replicas: Single-node, Multi-node or PD disaggregation.
_Avoid_: Mode (alone), topology

**Multi-node**:
The Deployment Mode in which each Replica spans several nodes and prefill and decode run together. A PD disaggregation service whose Replicas span nodes is not Multi-node.

**PD disaggregation**:
The Deployment Mode that runs prefill and decode in separate Roles, which hand the KV cache from one to the other, behind the llm-d Router.
_Avoid_: PD mode, P/D split

**Role**:
A part of an Inference Service with its own Replica count: Prefill and Decode under PD disaggregation, otherwise a single default Role, plus the Router of a service that runs one.
_Avoid_: Component

**RDMA**:
The fast network between a cluster's GPU nodes. It belongs to the cluster, not to an Inference Service: a service whose Replicas or Roles span nodes uses it where the cluster has it and the plain network elsewhere, and shows which. Nobody chooses it for a service.
_Avoid_: RDMA mode, RDMA setting, network setting (of a service)

**Routing**:
How requests reach an Inference Service's Replicas: its Kubernetes Service spreads them, or the llm-d Router picks one for each request. PD disaggregation is always routed by the llm-d Router, which pairs prefill and decode.
_Avoid_: Load balancing, scheduling

**llm-d Router**:
The Router of an Inference Service routed by llm-d: an endpoint picker and an Envoy proxy in one pod, which send each request to the Replica, or the prefill and decode pair, with the most of its prompt cached and the least load. The Gateway asks the endpoint picker of a Published service itself, without passing the proxy.
_Avoid_: EPP (for the whole Router), inference gateway

**InferencePool**:
The Kubernetes resource listing the serving pods of an Inference Service that its llm-d Router picks from, and that the Gateway routes to once the service is Published.
_Avoid_: Pool (alone)

### Gateway

**Gateway**:
A cluster's single entry point for Callers, which routes each request by its Model name to a published Inference Service.
_Avoid_: Model gateway, ingress

**Publish**:
To make the Gateway route requests for an Inference Service's Model to that Inference Service. A cluster has at most one published Inference Service per Model.
_Avoid_: Published model, expose

**Caller**:
A client of a cluster's Gateway with its own API key and the Models it may request.
_Avoid_: Consumer, client, tenant

**Rate limit**:
The most tokens a Caller may use per minute across all Models.
_Avoid_: Quota, TPM limit

**Quota**:
A Caller's total token budget, which rejects its requests once used up and never refills on its own.
_Avoid_: Rate limit, credit, balance

### Add-ons

**Add-on**:
Third-party software that the platform installs into a cluster for Inference Services to run on: LeaderWorkerSet, Fluid, the GPU Operator, HAMi, the definitions llm-d routes through, and the Higress behind the Gateway.
_Avoid_: Component, platform component

### AI Assistant

**AI Assistant**:
The console's built-in chat agent that diagnoses problems from cluster state and tells the user exactly where in the console to change what, never beyond what that user may see. It only reads: it changes nothing and runs nothing in a cluster. Its language model is chosen by an administrator: an external provider or one of the platform's own published Inference Services.
_Avoid_: AI chat, copilot, agent

**Tool**:
One thing the AI Assistant can do for the user: read something from a cluster, or put a question to the user. A Tool that reads needs the permission the same read needs in the console; some are for administrators only. No Tool changes anything.
_Avoid_: Function, skill, plugin
