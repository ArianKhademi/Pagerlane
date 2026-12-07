# Shared helpers for the demo and scenario scripts. Source, don't run.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEMO_DIR="${DEMO_DIR:-$ROOT/.demo/opentelemetry-demo}"
DEMO_VERSION="${DEMO_VERSION:-3.1.0}"
# flagd-ui through the demo's frontend proxy; realstack serves it on :14001.
FLAGD_UI_URL="${FLAGD_UI_URL:-http://localhost:8080/feature}"
PAGERLANE_URL="${PAGERLANE_URL:-http://localhost:8088}"

need() { command -v "$1" >/dev/null 2>&1 || { echo "error: $1 is required" >&2; exit 1; }; }

demo_compose() {
  ( cd "$DEMO_DIR" && \
    PAGERLANE_ROOT="$ROOT" \
    OTEL_COLLECTOR_CONFIG_EXTRAS="$ROOT/deploy/demo/otelcol-config-extras.yml" \
    docker compose \
      -f compose.yaml -f compose.full.yaml -f compose.observability.yaml \
      -f "$ROOT/deploy/demo/compose.pagerlane.yaml" "$@" )
}

# set_flag KEY VARIANT: read every flag from flagd-ui, change one default
# variant, write them all back (flagd-ui's write API replaces the document).
set_flag() {
  need curl; need python3
  local key="$1" variant="$2" doc payload
  doc="$(curl -fsS "$FLAGD_UI_URL/api/read")"
  payload="$(python3 -c '
import json, sys
key, variant, doc = sys.argv[1], sys.argv[2], json.loads(sys.argv[3])
flags = doc["flags"]
if key not in flags:
    sys.exit(f"unknown flag {key}; flags: {sorted(flags)}")
if variant not in flags[key]["variants"]:
    known = sorted(flags[key]["variants"])
    sys.exit(f"flag {key} has no variant {variant}; variants: {known}")
flags[key]["defaultVariant"] = variant
print(json.dumps({"data": {"flags": flags}}))
' "$key" "$variant" "$doc")"
  curl -fsS -X POST -H 'Content-Type: application/json' --data-binary "$payload" "$FLAGD_UI_URL/api/write" >/dev/null
  echo "flag $key -> $variant"
}

# all_flags_off: set every flag that has an "off" variant to it.
all_flags_off() {
  need curl; need python3
  local doc payload
  doc="$(curl -fsS "$FLAGD_UI_URL/api/read")"
  payload="$(python3 -c '
import json, sys
doc = json.loads(sys.argv[1])
changed = []
for k, f in doc["flags"].items():
    if "off" in f.get("variants", {}) and f.get("defaultVariant") != "off":
        f["defaultVariant"] = "off"; changed.append(k)
print(json.dumps({"data": {"flags": doc["flags"]}}))
print("turned off: " + (", ".join(changed) or "nothing (all already off)"), file=sys.stderr)
' "$doc")"
  curl -fsS -X POST -H 'Content-Type: application/json' --data-binary "$payload" "$FLAGD_UI_URL/api/write" >/dev/null
}
