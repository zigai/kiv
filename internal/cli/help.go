package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/sys/unix"
)

const (
	defaultHelpWidth = 100
	minDescWidth     = 20
	flagColumnGap    = 2
)

var rootFlagGroups = []flagGroup{
	{
		title: "Viewer",
		names: []string{
			"watch", "output", "borderless", "resize-popup", "native", "compare", "bg", "protocol",
		},
	},
	{
		title: "Gallery",
		names: []string{"recursive", "sort", "reverse", flagIndex, "no-gallery"},
	},
	{
		title: "Config",
		names: []string{flagConfig, flagNoConfig, flagInitConfig, flagListKeys},
	},
	{
		title: "Actions",
		names: []string{flagFitSize, flagThumb, flagCompletion, "version", "help"},
	},
}

type metavarValue struct {
	pflag.Value

	name string
}

type flagGroup struct {
	title string
	names []string
}

type flagRow struct {
	label string
	desc  string
}

func (m metavarValue) Type() string { return m.name }

func setMetavar(flags *pflag.FlagSet, name string, metavar string) {
	flag := flags.Lookup(name)
	if flag == nil {
		panic("unknown flag --" + name)
	}

	flag.Value = metavarValue{Value: flag.Value, name: metavar}
}

func renderRootUsage(cmd *cobra.Command) error {
	out := cmd.OutOrStdout()

	if _, err := fmt.Fprintf(out, "Usage:\n  %s\n", cmd.UseLine()); err != nil {
		return fmt.Errorf("write usage header: %w", err)
	}

	sections, maxLabel := collectFlagRows(cmd)
	gutter := maxLabel + flagColumnGap
	descWidth := max(minDescWidth, helpWidth()-gutter)

	return writeFlagSections(out, sections, gutter, descWidth)
}

// collectFlagRows resolves every grouped flag to its help row and reports the
// width of the widest label.
func collectFlagRows(cmd *cobra.Command) ([][]flagRow, int) {
	sections := make([][]flagRow, len(rootFlagGroups))
	maxLabel := 0

	for i, group := range rootFlagGroups {
		rows := make([]flagRow, 0, len(group.names))

		for _, name := range group.names {
			flag, ok := lookupFlag(cmd, name)
			if !ok || flag.Hidden {
				continue
			}

			label := formatFlagLabel(flag)
			maxLabel = max(maxLabel, len(label))
			rows = append(rows, flagRow{label: label, desc: formatFlagDesc(flag)})
		}

		sections[i] = rows
	}

	return sections, maxLabel
}

func lookupFlag(cmd *cobra.Command, name string) (*pflag.Flag, bool) {
	if flag := cmd.Flags().Lookup(name); flag != nil {
		return flag, true
	}

	flag := cmd.PersistentFlags().Lookup(name)

	return flag, flag != nil
}

func writeFlagSections(out io.Writer, sections [][]flagRow, gutter int, descWidth int) error {
	for i, group := range rootFlagGroups {
		if len(sections[i]) == 0 {
			continue
		}

		if _, err := fmt.Fprintf(out, "\n%s:\n", group.title); err != nil {
			return fmt.Errorf("write %s header: %w", group.title, err)
		}

		for _, row := range sections[i] {
			if err := writeFlagRow(out, row, gutter, descWidth); err != nil {
				return err
			}
		}
	}

	return nil
}

func formatFlagLabel(flag *pflag.Flag) string {
	var b strings.Builder

	if flag.Shorthand != "" {
		fmt.Fprintf(&b, "  -%s, --%s", flag.Shorthand, flag.Name)
	} else {
		fmt.Fprintf(&b, "      --%s", flag.Name)
	}

	if varName, _ := pflag.UnquoteUsage(flag); varName != "" {
		b.WriteByte(' ')
		b.WriteString(varName)
	}

	return b.String()
}

func formatFlagDesc(flag *pflag.Flag) string {
	_, desc := pflag.UnquoteUsage(flag)

	if flag.DefValue != "" && flag.DefValue != "false" && flag.DefValue != "0" {
		desc += fmt.Sprintf(" (default: %s)", flag.DefValue)
	}

	return desc
}

func writeFlagRow(out io.Writer, row flagRow, gutter int, descWidth int) error {
	lines := wrapWords(row.desc, descWidth)
	padding := strings.Repeat(" ", gutter-len(row.label))

	if _, err := fmt.Fprintf(out, "%s%s%s\n", row.label, padding, lines[0]); err != nil {
		return fmt.Errorf("write flag row: %w", err)
	}

	indent := strings.Repeat(" ", gutter)
	for _, line := range lines[1:] {
		if _, err := fmt.Fprintf(out, "%s%s\n", indent, line); err != nil {
			return fmt.Errorf("write wrapped flag row: %w", err)
		}
	}

	return nil
}

func wrapWords(text string, width int) []string {
	if len(text) <= width {
		return []string{text}
	}

	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}

	var (
		lines []string
		cur   = words[0]
	)

	for _, word := range words[1:] {
		if len(cur)+1+len(word) <= width {
			cur += " " + word
		} else {
			lines = append(lines, cur)
			cur = word
		}
	}

	return append(lines, cur)
}

func helpWidth() int {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws.Col <= 1 {
		return defaultHelpWidth
	}

	return int(ws.Col) - 1
}
