package main

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/zigai/kiv/internal/cli"
)

func main() {
	cobra.EnableCommandSorting = false

	os.Exit(cli.Execute())
}
