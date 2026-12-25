set -eu
version=3.2.9
marker="$HOME/.local/share/crisol/mistral"
if [ "$(cat "$marker" 2>/dev/null || true)" = "$version" ]; then exit 0; fi
uv tool install --quiet "mistral-vibe==$version"
mkdir -p "$(dirname "$marker")"
echo "$version" > "$marker"
