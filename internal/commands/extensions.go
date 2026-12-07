package commands

import "github.com/spf13/cobra"

// extensions are hand-written additions to the generated commands. The files
// that make them are copied in from the generator's extras, and each registers
// its own in an init function.
var extensions []func(root *cobra.Command)

// Extend applies the extensions, once the generated commands are in place.
func Extend(root *cobra.Command) {
	for _, extend := range extensions {
		extend(root)
	}
}
