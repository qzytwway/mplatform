# llm-d definitions chart

MPlatform installs what llm-d routing needs a cluster to define from the
`llm-d-crds` chart in the local chart directory, so that it installs offline
like the other add-ons. This directory holds the chart without the upstream
manifests it wraps; `make llm-d-crds-chart` builds it:

1. Downloads the Gateway API standard channel manifest and the Gateway API
   Inference Extension manifest, which defines InferencePool, and checks each
   against the SHA-256 recorded in the script.
2. Adds them to the chart as files, which its one template renders as they
   are.
3. Checks the rendered chart, and packages it into `chart-packages/`,
   removing the other `llm-d-crds` packages there.

The definitions are templates of the release, not Helm `crds/`, so that
upgrading the chart upgrades them and uninstalling it removes them. The
platform refuses to uninstall while any InferencePool, Gateway or HTTPRoute
exists, and to install over definitions something else installed.

| Variable | Default | Effect |
|---|---|---|
| `GATEWAY_API_VERSION` | `v1.5.0` | Gateway API release, the one Higress runs the Inference Extension conformance tests with |
| `INFERENCE_EXTENSION_VERSION` | `v1.6.2` | Inference Extension release, the one llm-d v1.0.0 installs |
| `OUT_DIR` | `chart-packages` | Where the package is written |

Changing a version needs its checksum in the script and the chart version in
`Chart.yaml`, which `testedLLMDVersion` in `pkg/modelserving` names.
