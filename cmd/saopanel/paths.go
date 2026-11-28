package main

// `saopanel paths` prints the layout and, with --check, verifies it.
//
// The document (docs/design/path-model.md) and the binary both answer "where
// does this live"; the command is how an operator gets that answer for the
// machine in front of them instead of the one the document was written on.

import (
	"flag"
	"fmt"

	"saopanel/internal/paths"
)

func runPathsCmd(args []string) error {
	fs := flag.NewFlagSet("saopanel paths", flag.ContinueOnError)
	root := fs.String("root", "", "installation root (default: the layout's own)")
	check := fs.Bool("check", false, "verify ownership and modes; non-zero exit on drift")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *root != "" {
		paths.SetRoot(*root)
	}
	l := paths.Default()

	fmt.Printf("root    %s\n", l.Root())
	switch v, ok, err := l.OnDiskVersion(); {
	case err != nil:
		return err
	case ok:
		fmt.Printf("layout  %d (on disk)\n", v)
	default:
		fmt.Printf("layout  %d (no .layout on disk)\n", paths.LayoutVersion)
	}
	for _, s := range l.Slots() {
		fmt.Printf("%-16s %s\n", s.Name, s.Path)
	}
	if !*check {
		return nil
	}
	drift := l.Drift()
	for _, d := range drift {
		fmt.Printf("drift   %s: %s\n", d.Path, d.Problem)
	}
	if len(drift) > 0 {
		return fmt.Errorf("%d slot(s) do not match the layout", len(drift))
	}
	fmt.Println("paths: ok")
	return nil
}
