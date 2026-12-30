package cli

import (
	"github.com/chispero-labs/crisol/internal/config"
)

// modeScript makes a permission mode the default in the sandbox's own Claude
// settings, which editors use over ACP. "" puts back what was there before
// crisol first changed it.
func modeScript(mode string) string {
	return "m=" + quote(mode) + `
f="$HOME/.claude/settings.json"; k="$HOME/.claude/crisol-mode.json"
if [ -n "$m" ] || [ -e "$k" ]; then
  mkdir -p "$HOME/.claude"
  [ -s "$f" ] || echo '{}' >"$f"
  [ -e "$k" ] || jq '{mode: .permissions.defaultMode}' "$f" >"$k" || rm -f "$k"
  t=$(mktemp "$f.XXXXXX")
  if jq --arg m "$m" --slurpfile old "$k" '(if $m == "" then $old[0].mode else $m end) as $v |
    if $v == null then del(.permissions.defaultMode) else .permissions.defaultMode = $v end' "$f" >"$t"
  then mv "$t" "$f"; if [ -z "$m" ]; then rm -f "$k"; fi
  else rm -f "$t"; echo "crisol: could not set Claude's permission mode for ACP" >&2; fi
fi
`
}

// terminalCommand returns what to run in the terminal, or nil for the
// sandbox's own command. That one skips permission prompts whatever other
// flags or settings say, so another mode has to start Claude directly.
func terminalCommand(ag config.Agent) []string {
	if m := ag.PermissionMode(); m != "" && m != "bypassPermissions" {
		return []string{"claude", "--permission-mode", m}
	}
	return ag.Command
}
