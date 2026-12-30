#!/usr/bin/env bash
# For CI: makes the browser tests of lvt or docs use this core and a local
# client. Each page then loads this client, because core names its address in
# place of the released one. This changes the checkouts and starts a server,
# so it runs only in CI, where nobody keeps them.
#
#   scripts/use-client.sh <client, built> <lvt or docs> [<lvt, for docs>]
#   (cd <lvt or docs> && go test ./loadedclient)   looks in Chrome at what a page loads
set -euo pipefail
[ -n "${CI:-}" ] || { echo "use-client.sh changes its checkouts, so it runs only with CI=true"; exit 1; }

core=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
client=$(cd "$1" && pwd)
app=$(cd "$2" && pwd)
lvt=$(cd "${3:-$2}" && pwd)
bundle=$client/dist/livetemplate-client.browser.js
[ -s "$bundle" ] || { echo "FAILED: no $bundle, build the client first"; exit 1; }

# Chrome runs in Docker, and reaches this computer at the gateway of the bridge.
host=$(docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}')
address=$(mktemp)
nohup python3 -I - "$host" "$client" "$address" > "$address.log" 2>&1 <<'P' &
import functools, http.server, sys
host, folder, address = sys.argv[1:]
class Files(http.server.SimpleHTTPRequestHandler):
    def end_headers(self):  # as the CDN does
        self.send_header("Access-Control-Allow-Origin", "*")
        super().end_headers()
server = http.server.ThreadingHTTPServer((host, 0), functools.partial(Files, directory=folder))
with open(address, "w") as f:
    f.write(f"http://{host}:{server.server_port}")
server.serve_forever()
P
for _ in $(seq 50); do [ -s "$address" ] && break; sleep 0.1; done
base=$(cat "$address")
[ -n "$base" ] || { cat "$address.log"; echo "FAILED: the server of the client did not start"; exit 1; }

sed -i "s|^const clientCDNBase = .*|const clientCDNBase = \"$base\"|" "$core/client_assets.go"
grep -qF "\"$base\"" "$core/client_assets.go" || { echo "FAILED: client_assets.go has no clientCDNBase"; exit 1; }
# A generated app allows only the CDN in its Content-Security-Policy.
[ ! -d "$lvt/internal/kits" ] ||
  grep -rlZ 'https://cdn.jsdelivr.net;' "$lvt/internal/kits" | xargs -0r sed -i "s|https://cdn.jsdelivr.net;|https://cdn.jsdelivr.net $base;|"

mkdir -p "$app/loadedclient"
cp "$core/scripts/testdata/loaded_client_test.go" "$app/loadedclient/"
cd "$app"
go mod edit -replace="github.com/livetemplate/livetemplate=$core"
[ "$lvt" = "$app" ] || go mod edit -replace="github.com/livetemplate/lvt=$lvt"
go mod tidy

sha=$(sha256sum "$bundle" | cut -d' ' -f1)
echo "the client under test: $sha  $bundle  at $base"
# LVT_LOCAL_CLIENT_JS is for lvt/testing and most examples of docs, LVT_LOCAL_CLIENT for upload-modes.
tee -a "${GITHUB_ENV:-/dev/null}" <<V
CLIENT_UNDER_TEST_SHA256=$sha
LVT_LOCAL_CLIENT_JS=$bundle
LVT_LOCAL_CLIENT=$bundle
LVT_UPLOAD_MODES_E2E=1
LIVETEMPLATE_LOCAL_PATH=$core
V
