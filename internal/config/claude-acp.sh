set -eu
version=0.119.2
dir="$HOME/.local/share/claude-agent-acp"
if [ "$(cat "$dir/.version" 2>/dev/null || true)" = "$version" ]; then exit 0; fi
case "$(uname -m)" in
  aarch64) arch=arm64; sum=aabd21e155e23adcc9ee79eb832ea5da3f7a5abf163638472b762c7c2a47cf64 ;;
  x86_64) arch=x64; sum=ab2a823c1f5d6c724b2fdea075ee8c7998f4a0507357d574c94f01cd71d36979 ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/adapter.tgz" "https://github.com/agentclientprotocol/claude-agent-acp/releases/download/v$version/claude-agent-acp-linux-$arch.tar.gz"
echo "$sum  $tmp/adapter.tgz" | sha256sum -c - >/dev/null
rm -rf "$dir"
mkdir -p "$dir"
# The archive ships a matching claude binary that must sit beside the adapter.
tar -xzf "$tmp/adapter.tgz" -C "$dir"
echo "$version" > "$dir/.version"
