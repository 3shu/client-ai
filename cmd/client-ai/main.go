// Command client-ai prepares, limits and records Claude Code sessions.
package main

import (
	"os"

	"github.com/3shu/client-ai/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
