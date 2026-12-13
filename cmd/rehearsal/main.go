// Command rehearsal runs disaster recovery drills described in YAML.
package main

import (
	"os"

	"github.com/fadewalk/rehearsal/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
