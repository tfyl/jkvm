package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/tfyl/jkvm/internal/hid"
	"github.com/tfyl/jkvm/internal/kvm"
)

// layoutHelp is the --layout flag's help for type and key.
const layoutHelp = "keyboard layout, e.g. en-US, de-DE or uk; see jkvm layouts (default: the device's setting; env JKVM_LAYOUT)"

func (a *app) layoutsCmd() *cobra.Command {
	var builtinOnly bool
	cmd := &cobra.Command{
		Use:   "layouts [--builtin]",
		Short: "List the keyboard layouts type and key can use (JSON)",
		Long: `layouts lists the keyboard layouts type and key can use, with the names --layout accepts
for each, and marks the one set on the device ("current").

jkvm types with the firmware's own layout tables. "source" says where they came from:
"device" when the firmware serves them, else "built-in", the copy built into jkvm from the
firmware release in "firmware", with "reason" saying why the device's weren't used.
--builtin lists the built-in tables without connecting.`,
		Example: "  jkvm layouts\n  jkvm layouts --builtin",
		Args:    cobra.NoArgs,
		RunE: a.run(func(ctx context.Context, cmd *cobra.Command, _ []string) error {
			if builtinOnly {
				s, err := hid.BuiltinLayouts()
				if err != nil {
					return err
				}
				return writeJSON(cmd.OutOrStdout(), layoutsReport(s, ""))
			}
			return a.withDevice(ctx, false, func(d kvm.Device) error {
				s, err := hid.LoadLayouts(ctx, d)
				if err != nil {
					return err
				}
				current, err := hid.DeviceLayout(ctx, d)
				if err != nil {
					return err
				}
				return writeJSON(cmd.OutOrStdout(), layoutsReport(s, current))
			})
		}),
	}
	cmd.Flags().BoolVar(&builtinOnly, "builtin", false, "list the layouts built into jkvm, without connecting")
	return cmd
}

type layoutEntry struct {
	Layout  string   `json:"layout"`
	Aliases []string `json:"aliases,omitempty"`
	Current bool     `json:"current,omitempty"`
}

type layoutsOutput struct {
	Source   string        `json:"source"`
	Firmware string        `json:"firmware,omitempty"`
	Commit   string        `json:"commit,omitempty"`
	Reason   string        `json:"reason,omitempty"`
	Current  string        `json:"current,omitempty"`
	Layouts  []layoutEntry `json:"layouts"`
}

// layoutsReport describes the set s; current is the device's layout setting
// ("" when not connected).
func layoutsReport(s *hid.Layouts, current string) layoutsOutput {
	out := layoutsOutput{Source: s.Source, Firmware: s.Firmware, Commit: s.Commit, Reason: s.Reason, Current: current}
	currentCode := ""
	if current != "" {
		currentCode, _ = s.Lookup(current)
	}
	for _, code := range s.Codes() {
		out.Layouts = append(out.Layouts, layoutEntry{Layout: code, Aliases: s.Aliases(code), Current: code == currentCode})
	}
	return out
}
