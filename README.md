# crisol

[![CI](https://github.com/chispero-labs/crisol/actions/workflows/ci.yml/badge.svg)](https://github.com/chispero-labs/crisol/actions/workflows/ci.yml)

Run AI coding agents in isolated sandboxes, from the terminal or your IDE.

A *crisol* is a crucible: it safely holds something very hot. Each agent and
project folder gets its own [Docker Sandboxes](https://docs.docker.com/sandboxes/)
microVM, which sees that folder and nothing else on your computer.

> Early development. See the [latest release](https://github.com/chispero-labs/crisol/releases/latest) for what has been tested.

## Install

Needs macOS 14+ on Apple silicon, or Linux with KVM.

```sh
brew trust docker/tap && brew install docker/tap/sbx
sbx login
brew trust chispero-labs/tap && brew install chispero-labs/tap/crisol
crisol doctor
```

To update, run `crisol update` or `brew update && brew upgrade crisol`; both do the same.

From source: `go install ./cmd/crisol`

## Use

```sh
crisol claude                 # current folder
crisol opencode ~/code/app
crisol claude . -- --continue # arguments after -- go to the agent
crisol ls
crisol stop claude ~/code/app
crisol rm claude ~/code/app   # delete the sandbox; also: a name from crisol ls, or --stopped
```

`crisol rm` asks first. It deletes what is kept only inside the sandbox, such as
conversations and some logins, never your project folder.

Built in: `claude`, `copilot`, `kiro`, `lumo` ([Lumo Code](https://proton.me/lumo/code)),
`mistral` ([Mistral Vibe](https://mistral.ai/products/vibe)) and `opencode`.

## Sign in

```sh
crisol login claude
```

| Agent | Login | Where it is kept |
|---|---|---|
| Claude | once for all projects | on your computer; sandboxes only see a placeholder |
| Copilot | for all projects or one, using your `gh` login | on your computer; sandboxes only see a placeholder |
| Mistral | for all projects, with your subscription: sign in once with the browser | on your computer, as an API key for your plan; sandboxes only see a placeholder |
| Kiro, Lumo, Mistral | for all projects, with an API key | on your computer; sandboxes only see a placeholder |
| Kiro, Lumo, Mistral, OpenCode | once per project | in that project's sandbox, until it is removed; `sbx secret ls` does not show it |

`crisol login` asks which one you want where there is a choice. An agent can use a
login kept on your computer without being able to read it. A login for all
projects from Claude or Copilot is available to every sandbox, whichever agent it
runs. Copilot's is sent only to Copilot's servers, not to GitHub itself, so it does
not let the agent push to your repositories. An API key is given only to agents that
use its provider.

Kiro keys need a paid plan. Lumo keys need a plan with the Lumo API and last up to
a year, and sessions that use one are not saved to your Proton account.

### Several API keys

Keep as many keys per provider as you like, and choose one for each agent:

```sh
crisol key add mistral work       # asks for the key
crisol key add mistral personal
crisol key ls
crisol key rm mistral personal
```

```toml
# ~/.config/crisol/config.toml
[providers]
mistral = "work"                  # for every agent that uses Mistral

[agents.opencode.providers]
mistral = "personal"              # only for OpenCode
openai = "subscription"           # no key: the agent's own sign-in
```

A change applies the next time you open the agent. Without a choice, crisol uses the
key named `default`, which is what `crisol login` and `crisol key add mistral`
store, or your only key. With several and no choice it asks you to choose.

The providers are `anthropic`, `google`, `groq`, `kiro`, `lumo`, `mistral`, `openai`,
`openrouter` and `xai`. OpenCode gets a key for each of them that you have, except
Kiro's and Lumo's. Your own agents get those named in their `providers`.

Mistral has two kinds of key. `crisol login mistral` can create one for your plan and
stores it as `plan`; run it again if the key stops working. Keys from *API keys* in its
console use the API allowance, then pay-as-you-go.
To use your plan in every project, add the first one, for example as `plan`.

`crisol usage` shows the quotas of your Claude subscription, and the plan, quotas and
spending of your Kiro, Mistral and OpenRouter keys, as far as the provider reports
them. It asks from small sandboxes of its own, because only `sbx` can read the
logins; the first time is slow. The other providers do not report usage to a normal
key.

Kiro and OpenCode prefer a sign-in made inside the sandbox over a key. Sign out
there, or use `crisol rm`, to use the key.

## Your editor's own Claude

```sh
crisol ide install      # shows the changes and asks first
crisol ide              # what is set up
crisol ide uninstall    # before you remove crisol
```

After you reopen the editor, starting Claude there runs it in the project's
sandbox. Nothing replaces your real `claude`, and terminals outside the editor's
agent sessions keep using it.

| Editor | What it covers | How |
|---|---|---|
| IntelliJ IDEA with Air | Claude in the *Terminal* view | a `claude` wrapper that comes first on your `PATH`, in `~/.zshrc` or `~/.bash_profile` |
| VS Code, Cursor | the Claude Code extension's panel | the extension's `claudeCode.claudeProcessWrapper` setting |

Cursor's own agent and VS Code's Copilot are not covered.

- The first start in a project is slow. Prepare it with `crisol setup claude <folder>`.
- Claude uses auto mode, unless you set another `mode` (see *Configure*) or the
  editor chooses one.
- IntelliJ still shows when Claude is working or needs you. The sandbox can only
  report that; it cannot run commands through it. The `air-ide` command and the
  IDE's plugin for Claude are left out.
- Conversations started before the install stay on your computer. IntelliJ can
  continue them without a sandbox after you confirm; VS Code and Cursor refuse.
- If the sandbox cannot start you get an error, never Claude without a sandbox.

## Other editors and agents (ACP)

`crisol acp <agent>` serves a sandboxed agent over the
[Agent Client Protocol](https://agentclientprotocol.com). For JetBrains IDEs, add
it to `~/.jetbrains/acp.json`:

```json
{
  "agent_servers": {
    "Claude (crisol)": {
      "command": "/opt/homebrew/bin/crisol",
      "args": ["acp", "claude", "--project", "/Users/you/code/app"]
    }
  }
}
```

Run `crisol setup claude <folder>` first, because the first start downloads an
image, and `crisol login claude` to sign in. Without `--project`, crisol uses
the folder the editor starts it in.

ACP lets agents ask the editor to act on your computer, so crisol:

- blocks terminal and file requests; the agent uses its sandbox instead, so it
  sees saved files, not unsaved editor changes
- removes login commands that the agent asks the editor to run
- rejects sessions outside the project folder
- removes the editor's MCP servers from sessions

## Configure

`~/.config/crisol/config.toml`. Project folders cannot contain crisol settings,
because the agent could edit them.

```toml
cpus = 4
memory = "8g"
# Parts of ~/.claude that Claude's sandboxes can read. This is the default;
# [] shares nothing. Folders apply to sandboxes created afterwards.
share_claude = ["skills", "commands", "agents", "plugins", "settings"]

# Your Git name, email, common preferences and global ignore file, refreshed at
# every start. Never credentials, signing keys, hooks or aliases. On by default.
share_git = true

# Logins for every agent's sandboxes: an sbx service and a command, run on your
# computer, that prints the token. Off by default.
[secrets]
github = "gh auth token"

[agents.kiro.secrets]
github = ""                      # not for this agent

[agents.claude]
# When Claude asks for permission: "auto" (it checks actions itself), "ask" or
# "skip". This is the default.
mode = "auto"
# HOST:TARGET, read-only unless it ends in :rw. Applied at creation.
mounts = ["~/agent-shared:/shared"]

# Any other ACP agent
[agents.my-agent]
sandbox = "shell"                # sbx agent name or workload kit
kits = ["docker.io/sbx/playwright:latest"]  # mixin kits, applied at creation
install = "command -v my-agent || npm install -g my-agent"
command = ["my-agent"]           # terminal
network = ["api.my-agent.example:443"]  # extra hosts, for this agent only
login = ["my-agent", "login"]    # crisol login my-agent
acp = ["my-agent", "acp"]        # editor
```

`mode` applies the next time you open Claude, in the terminal and in editors. A mode
that you pick in the editor, or pass after `--`, comes first. Auto mode depends on
your Claude plan and model; if you do not have it, set `mode` to `ask` or `skip`.

`share_claude` is read-only and never includes conversations, history or login
files. From `settings` it takes only the model, effort, language, output style,
theme and enabled plugins, not hooks or environment variables.

Crisol links `secrets` when it opens a sandbox, including existing ones, unless
that login is already there. The command runs again whenever the login is used, so
expired tokens are replaced. The agent never sees the token but can act with it:
`gh auth token` usually allows pushing to all your repositories. To limit that,
use a command that prints a fine-grained token. With a `github` login, Git in the
sandbox also uses it for `git@github.com:` addresses. Removing a line does not unlink
sandboxes that have it; use `sbx secret rm github --sandbox <name>`.
`sbx secret set --help` lists the services.

## What is not protected

- Agents can read the skills, commands, agents and plugins you share with
  `share_claude`, so keep secrets out of them.
- The project folder is writable. Review changes to Git hooks, build scripts and
  IDE settings before you run them on your computer.
- Agents can reach whatever your `sbx policy` allows, and send project contents
  there.
- Agents may start with permission prompts off. The sandbox is the boundary.

## Troubleshooting

`mount policy denied` usually means that sbx lost its Docker session, for example
after your computer slept. Crisol refreshes it and retries. If that fails, run
`sbx login`.

`has no ACP adapter` means that crisol 0.1.0 created the sandbox. Remove it with
`crisol rm claude <folder>`, and crisol makes a new one. Your project
files stay, but Claude's conversations in that sandbox are deleted.

## Release

Push a tag, such as `git tag v0.2.0 && git push origin v0.2.0`. The workflow
publishes the release and updates `chispero-labs/homebrew-tap`, using the secret
`HOMEBREW_TAP_TOKEN`: a fine-grained token with *Contents: write* on the tap only.

## License

[Apache License 2.0](LICENSE)
