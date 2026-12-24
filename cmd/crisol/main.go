// Command crisol runs AI coding agents in isolated sandboxes.
package main

import (
	"os"

	"github.com/chispero-labs/crisol/internal/cli"
)

// Set at build time by GoReleaser.
var version = "dev"

func main() {
	os.Exit(cli.Run(os.Args[1:], version))
}
