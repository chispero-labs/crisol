# crisol

[![CI](https://github.com/chispero-labs/crisol/actions/workflows/ci.yml/badge.svg)](https://github.com/chispero-labs/crisol/actions/workflows/ci.yml)

Run AI coding agents in isolated sandboxes, from the terminal or your IDE.

A *crisol* is a crucible: it safely holds something very hot. Each agent and
project folder gets its own [Docker Sandboxes](https://docs.docker.com/sandboxes/)
microVM, which sees that folder and nothing else on your computer.

> Early development. Not released yet.

## Install

Needs macOS 14+ on Apple silicon, or Linux with KVM.

```sh
brew trust docker/tap && brew install docker/tap/sbx
sbx login
brew trust chispero-labs/tap && brew install chispero-labs/tap/crisol   # after the first release
crisol doctor
```

From source: `go install ./cmd/crisol`

## Use

```sh
crisol claude                 # current folder
crisol opencode ~/code/app
crisol claude . -- --continue # arguments after -- go to the agent
crisol ls
crisol stop claude ~/code/app
```

Built in: `claude`, `copilot`, `kiro`, `opencode`. Log in to each agent once per
project, inside its sandbox. Logins last until the sandbox is removed.

## Editors (ACP)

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
image, and `crisol claude <folder>` to log in. Without `--project`, crisol uses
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

[agents.claude]
# HOST:TARGET, read-only unless it ends in :rw. Applied at creation.
mounts = ["~/agent-shared:/shared"]

# Any other ACP agent
[agents.my-agent]
sandbox = "shell"                # sbx agent name or kit
install = "command -v my-agent || npm install -g my-agent"
command = ["my-agent"]           # terminal
acp = ["my-agent", "acp"]        # editor
```

## What is not protected

- The project folder is writable. Review changes to Git hooks, build scripts and
  IDE settings before you run them on your computer.
- Agents can reach whatever your `sbx policy` allows, and send project contents
  there.
- Agents may start with permission prompts off. The sandbox is the boundary.

## Release

1. Create the public repository `chispero-labs/homebrew-tap`.
2. Add the secret `HOMEBREW_TAP_TOKEN` to this repository: a fine-grained token
   with *Contents: write* on the tap only.
3. Push a tag: `git tag v0.1.0 && git push origin v0.1.0`

## License

[Apache License 2.0](LICENSE)
