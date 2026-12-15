// Command orc is the Open Runtime for Creatives.
package main

import (
	"os"

	"github.com/layerai/orc/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
