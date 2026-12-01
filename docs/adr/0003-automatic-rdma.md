# The cluster's RDMA is used automatically, not chosen per Inference Service

The service form used to ask how the pods of a multi-node or PD service reach RDMA: through a device plugin (its resource name, a count, an optional Multus network) or through the node network, plus the KV transfer backend of PD and the InfiniBand devices Mooncake uses. The project owner's view is that RDMA is infrastructure of the cluster: a service that spans nodes has to span them whether the cluster has RDMA or not, runs faster where it has, and nobody deploying a model should have to know the name of a device plugin's resource. So the form no longer asks. A new service that spans nodes gets RDMA where the cluster has it and the plain network elsewhere, and the form, the preview and the detail page only say which.

## Decisions

- **A cluster has RDMA when every GPU node has an `rdma/` resource to give; a service then gets one device of it.** A pod that asks for a resource only fits the nodes that serve it. Using RDMA as soon as some node has it would keep services off the other GPU nodes and leave their pods Pending, where the premise is "slower, never broken". With several such resources the first by name that every GPU node serves is taken.
- **Nothing is configured, neither per service nor per cluster.** A cluster setting an administrator fills in once was the alternative, and can express what detection cannot (below). It was not built because the owner wanted no setting at all. It is the place to go when a cluster needs more than detection gives.
- **The KV transfer backend follows the network and is not chosen either**: for SGLang, Mooncake over RDMA where the service has RDMA and Mooncake over TCP elsewhere; for vLLM, NIXL. Mooncake detects its InfiniBand devices itself.
- **An edit keeps the network a service was created with.** The form sends no network settings back, and taking them from the cluster again on every edit would drop what detection cannot give from services created before this change: a Multus network, the host mode, named InfiniBand devices, a chosen backend. A service moves to another network by being recreated. The edit form therefore does not show the cluster's network line; the detail page shows the service's own.
- **The API still honours a request that states its RDMA**, the host mode included, with the rules of ADR 0001 and 0002 (no host mode for PD). Detection only fills what a request leaves out. The e2e suite and services recorded before this change rely on it. The form is the only client that stopped stating it.

## What detection does not cover

- An RDMA device plugin that serves its devices under another domain than `rdma/` is not seen, and the cluster is treated as having none: slower, not broken.
- A cluster whose pods need a Multus network to reach the RDMA fabric gets the device and not the network. If its resource is under `rdma/`, services are given RDMA that may not carry traffic. This case can break, and is the first reason to add the cluster setting.
- A cluster where only some GPU nodes have RDMA never uses it.
- Every pod of a service that spans nodes takes one RDMA device and the `IPC_LOCK` capability. When the devices run out, pods stay Pending; they do not fall back to the plain network.

## What was verified, and what was not

Unit and handler tests cover the detection rule, create and preview with and without RDMA, an edit keeping a recorded network, and the form sending no network settings. The platform knows that pods were given an RDMA device, not that traffic uses it, and the interface says only that.

Not verified: a real InfiniBand or RoCE cluster, the form in a browser, and the model serving e2e suite, whose kind cluster advertises `rdma/hca` on every node and so now gives every multi-node and PD case a device. Whether a namespace that enforces the baseline Pod Security level admits `IPC_LOCK` was not checked.
