set -eu
version=0.6.10
marker="$HOME/.local/share/crisol/lumo"
if [ "$(cat "$marker" 2>/dev/null || true)" = "$version" ]; then exit 0; fi
case "$(uname -m)" in
  aarch64) sum=aa122b0b75180e68f39d624b440e87f2009a49e67c3c064a412fa5c02cc1eac1 ;;
  x86_64) sum=cd028831e78d2b9b7989f31078fe43cd9a105c22c0589266bccf1afccc02ba45 ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/lumo.tgz" "https://lumo.protondownload.com/code/$version/lumo-$(uname -m)-unknown-linux-musl.tar.gz"
echo "$sum  $tmp/lumo.tgz" | sha256sum -c - >/dev/null
tar -xzf "$tmp/lumo.tgz" -C "$tmp"
mkdir -p "$HOME/.local/bin" "$(dirname "$marker")"
install -m 755 "$tmp/lumo" "$HOME/.local/bin/lumo"
echo "$version" > "$marker"
