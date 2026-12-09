# Shared helpers for the demo and scenario scripts. Source, don't run.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# Shared Docker VM lock: lock_hold / lock_ensure / lock_for_run (CLAUDE.md).
source "$ROOT/scripts/docker-lock.sh"
DEMO_DIR="${DEMO_DIR:-$ROOT/.demo/opentelemetry-demo}"
DEMO_VERSION="${DEMO_VERSION:-3.1.0}"
# flagd-ui through the demo's frontend proxy; realstack serves it on :14001.
FLAGD_UI_URL="${FLAGD_UI_URL:-http://localhost:8080/feature}"
PAGERLANE_URL="${PAGERLANE_URL:-http://localhost:8088}"

need() { command -v "$1" >/dev/null 2>&1 || { echo "error: $1 is required" >&2; exit 1; }; }

demo_compose() {
  # DEMO_VERSION picks the image tags; the demo's own .env says "latest",
  # which pulls whatever upstream built last.
  ( cd "$DEMO_DIR" && \
    DEMO_VERSION="$DEMO_VERSION" \
    PAGERLANE_ROOT="$ROOT" \
    OTEL_COLLECTOR_CONFIG_EXTRAS="$ROOT/deploy/demo/otelcol-config-extras.yml" \
    docker compose \
      -f compose.yaml -f compose.full.yaml -f compose.observability.yaml \
      -f "$ROOT/deploy/demo/compose.pagerlane.yaml" "$@" )
}

# Like flagd-ui's dashboard, a flag whose targeting is one
# [condition, matched, unmatched] rule is changed through the matched branch
# (demo 3.1.0 productCatalogFailure: ["product_id == OLJCESPC7Z", "off",
# "off"], where defaultVariant has no effect); other flags through
# defaultVariant. FLAG_PY holds that logic for both helpers.
FLAG_PY='
def branch(f):
    b = (f.get("targeting") or {}).get("if")
    return b if isinstance(b, list) and len(b) == 3 and isinstance(b[1], str) else None
def current(f):
    b = branch(f)
    return b[1] if b else f.get("defaultVariant")
def setv(f, v):
    b = branch(f)
    if b: b[1] = v
    else: f["defaultVariant"] = v
'

# set_flag KEY VARIANT: read every flag from flagd-ui, change one flag's
# variant, write them all back (flagd-ui's write API replaces the document).
set_flag() {
  need curl; need python3
  local key="$1" variant="$2" doc payload
  doc="$(curl -fsS "$FLAGD_UI_URL/api/read")"
  payload="$(python3 -c "$FLAG_PY"'
import json, sys
key, variant, doc = sys.argv[1], sys.argv[2], json.loads(sys.argv[3])
flags = doc["flags"]
if key not in flags:
    sys.exit(f"unknown flag {key}; flags: {sorted(flags)}")
if variant not in flags[key]["variants"]:
    known = sorted(flags[key]["variants"])
    sys.exit(f"flag {key} has no variant {variant}; variants: {known}")
setv(flags[key], variant)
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
  payload="$(python3 -c "$FLAG_PY"'
import json, sys
doc = json.loads(sys.argv[1])
changed = []
for k, f in doc["flags"].items():
    if "off" in f.get("variants", {}) and (current(f) != "off" or f.get("defaultVariant") != "off"):
        setv(f, "off"); f["defaultVariant"] = "off"; changed.append(k)
print(json.dumps({"data": {"flags": doc["flags"]}}))
print("turned off: " + (", ".join(changed) or "nothing (all already off)"), file=sys.stderr)
' "$doc")"
  curl -fsS -X POST -H 'Content-Type: application/json' --data-binary "$payload" "$FLAGD_UI_URL/api/write" >/dev/null
}
