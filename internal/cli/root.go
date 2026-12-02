package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/tui"
)

const shortCommitLen = 7

var (
	version = "dev"
	commit  = "none"
	dirty   = ""
)

func Execute() {
	err := newRootCommand().Execute()
	if err != nil {
		os.Exit(1)
	}
}

func newRootCommand() *cobra.Command {
	var (
		showVersion bool
		noGallery   bool
		compare     bool
		native      bool
	)

	rootCommand := &cobra.Command{
		Use:   "kiv [flags] <image-or-dir>...",
		Short: "Interactive terminal image viewer for the Kitty graphics protocol",
		CompletionOptions: cobra.CompletionOptions{
			HiddenDefaultCmd: true,
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if showVersion {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n", versionText())
				if err != nil {
					return fmt.Errorf("print version: %w", err)
				}

				return nil
			}

			if len(args) == 0 {
				if err := cmd.Help(); err != nil {
					return fmt.Errorf("show help: %w", err)
				}

				return nil
			}

			paths, initialIdx, err := media.Discover(args, !noGallery)
			if err != nil {
				return err
			}

			cellW, cellH := kitty.DetectCellPixels(int(os.Stdout.Fd()))
			passthrough := kitty.ShouldPassthrough()

			model := tui.NewModel(tui.Options{
				Paths:        paths,
				InitialIndex: initialIdx,
				StartNative:  native,
				StartCompare: compare,
				Passthrough:  passthrough,
				CellW:        cellW,
				CellH:        cellH,
			})

			program := tea.NewProgram(model)
			if _, err := program.Run(); err != nil && !errors.Is(err, tea.ErrProgramKilled) {
				return fmt.Errorf("run viewer: %w", err)
			}

			return nil
		},
	}

	rootCommand.Flags().BoolVarP(&showVersion, "version", "v", false, "Print version")
	rootCommand.Flags().BoolVarP(&noGallery, "no-gallery", "G", false, "Do not discover sibling images in directory")
	rootCommand.Flags().BoolVarP(&compare, "compare", "c", false, "Start with before/after compare armed")
	rootCommand.Flags().BoolVarP(&native, "native", "1", false, "Start at 1:1 native pixel zoom")

	return rootCommand
}

func versionText() string {
	v, c, modified := version, commit, dirty

	if info, ok := debug.ReadBuildInfo(); ok {
		if v == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}

		for _, setting := range info.Settings {
			switch {
			case setting.Key == "vcs.revision" && c == "none":
				c = setting.Value[:min(shortCommitLen, len(setting.Value))]
			case setting.Key == "vcs.modified" && modified == "":
				modified = setting.Value
			}
		}
	}

	if modified == "true" {
		c += ", dirty"
	}

	return fmt.Sprintf("kiv %s (%s)", v, c)
}
