// coswitch switches what one terminal points at: AWS profile, Kubernetes context and namespace,
// language versions, variables and secrets.
package main

import (
	"os"

	"github.com/loosilo/contextswitch/internal/cli"
)

func main() { os.Exit(cli.Main(os.Args[1:])) }
