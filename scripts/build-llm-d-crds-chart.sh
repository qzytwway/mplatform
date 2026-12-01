#!/bin/bash

# Builds MPlatform's llm-d definitions chart: charts/addons/llm-d-crds with
# the upstream Gateway API and Inference Extension manifests. See its README.

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
SOURCE_DIR="$ROOT_DIR/charts/addons/llm-d-crds"

GATEWAY_API_VERSION="${GATEWAY_API_VERSION:-v1.5.0}"
INFERENCE_EXTENSION_VERSION="${INFERENCE_EXTENSION_VERSION:-v1.6.2}"
OUT_DIR="${OUT_DIR:-$ROOT_DIR/chart-packages}"

GATEWAY_API_URL="https://github.com/kubernetes-sigs/gateway-api/releases/download/$GATEWAY_API_VERSION/standard-install.yaml"
INFERENCE_EXTENSION_URL="https://github.com/kubernetes-sigs/gateway-api-inference-extension/releases/download/$INFERENCE_EXTENSION_VERSION/v1-manifests.yaml"

fail() {
	echo "❌ $*" >&2
	exit 1
}

# The SHA-256 of the manifest of each version this script was run with.
checksum() {
	case "$1" in
	gateway-api-v1.5.0) echo "510338cf6709f84410efcce5269268f4c7c5067efdc5d04c75aa2fd2f8380c96" ;;
	inference-extension-v1.6.2) echo "f410dfca474608c02903087b47f1ac081706dfb6dfe7f83d00a7cc7e00c4ad0d" ;;
	*) fail "no checksum recorded for $1; add it after checking the manifest" ;;
	esac
}

fetch() {
	local name="$1" url="$2" target="$3" want got
	want="$(checksum "$name")"
	echo "📥 Downloading $name..."
	curl -sSfL -o "$target" "$url"
	got="$(shasum -a 256 "$target" | cut -d' ' -f1)"
	[ "$got" = "$want" ] || fail "$name has SHA-256 $got, want $want"
}

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT
CHART="$WORK_DIR/llm-d-crds"
mkdir -p "$CHART/files"
cp "$SOURCE_DIR/Chart.yaml" "$SOURCE_DIR/values.yaml" "$CHART/"
cp -R "$SOURCE_DIR/templates" "$CHART/"
fetch "gateway-api-$GATEWAY_API_VERSION" "$GATEWAY_API_URL" "$CHART/files/gateway-api.yaml"
fetch "inference-extension-$INFERENCE_EXTENSION_VERSION" "$INFERENCE_EXTENSION_URL" "$CHART/files/inference-extension.yaml"

# The upgrade policy of the Gateway API needs a newer Kubernetes than its
# definitions, so the chart renders it apart.
echo "✂️  Splitting the Gateway API upgrade policy off..."
python3 - "$CHART/files/gateway-api.yaml" "$CHART/files/gateway-api-policy.yaml" <<'PY'
import re, sys

source, policy_path = sys.argv[1:]
documents = [d for d in re.split(r"(?m)^---[ \t]*$", open(source).read()) if d.strip()]
is_policy = lambda d: re.search(r"(?m)^kind: ValidatingAdmissionPolicy(Binding)?$", d)
policy = [d for d in documents if is_policy(d)]
definitions = [d for d in documents if not is_policy(d)]
if not policy or not definitions:
    sys.exit("expected both definitions and an upgrade policy in the Gateway API manifest")
join = lambda docs: "\n---\n".join(d.strip("\n") for d in docs) + "\n"
open(source, "w").write(join(definitions))
open(policy_path, "w").write(join(policy))
PY

echo "🔍 Checking the chart..."
helm lint "$CHART" >/dev/null || fail "helm lint failed"
RENDERED="$(helm template llm-d-crds "$CHART" --namespace llm-d-system --api-versions admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy)"
for crd in httproutes.gateway.networking.k8s.io gateways.gateway.networking.k8s.io inferencepools.inference.networking.k8s.io; do
	grep -q "^  name: $crd$" <<<"$RENDERED" || fail "the chart does not define $crd"
done

grep -q "^kind: ValidatingAdmissionPolicy$" <<<"$RENDERED" || fail "the chart does not render the Gateway API upgrade policy"
OLDER="$(helm template llm-d-crds "$CHART" --namespace llm-d-system)"
grep -q "^kind: ValidatingAdmissionPolicy" <<<"$OLDER" && fail "the chart renders the upgrade policy for a cluster without its API"
ONLY_POOL="$(helm template llm-d-crds "$CHART" --namespace llm-d-system --set gatewayAPI.install=false)"
grep -q "^  name: httproutes.gateway.networking.k8s.io$" <<<"$ONLY_POOL" && fail "gatewayAPI.install=false still defines the Gateway API"
grep -q "^  name: inferencepools.inference.networking.k8s.io$" <<<"$ONLY_POOL" || fail "gatewayAPI.install=false drops the InferencePool"

VERSION="$(awk '/^version:/ { print $2 }' "$CHART/Chart.yaml")"
echo "📦 Packaging llm-d-crds $VERSION..."
helm package "$CHART" --destination "$WORK_DIR" >/dev/null
mkdir -p "$OUT_DIR"
for other in "$OUT_DIR"/llm-d-crds-*.tgz; do
	[ -e "$other" ] || continue
	echo "🗑️  Removing $(basename "$other")"
	rm "$other"
done
mv "$WORK_DIR/llm-d-crds-$VERSION.tgz" "$OUT_DIR/"
echo "✅ Built $OUT_DIR/llm-d-crds-$VERSION.tgz"
