// Command editor-bridge stages an explicit Unimich selection for macOS editors.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mental1104/unimich/editor-bridge/affinity"
	"github.com/mental1104/unimich/editor-bridge/resolve"
	"github.com/mental1104/unimich/editor-bridge/selection"
)

func run() error {
	base := flag.String("server", "", "HTTPS server origin, reads API key from stdin")
	dir := flag.String("dir", "", "new selection directory or existing selection to reopen")
	app := flag.String("app", "", "resolve or affinity")
	flag.Parse()
	if *dir == "" || (*app != "resolve" && *app != "affinity") {
		return errors.New("specify -dir and -app resolve|affinity")
	}
	root, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if strings.ContainsAny(root, "\r\n") {
		return errors.New("invalid directory")
	}
	if *base != "" {
		if err = selection.Stage(*base, root, flag.Args(), os.Stdin); err != nil {
			return err
		}
	} else if flag.NArg() != 0 {
		return errors.New("use -server for asset IDs")
	}
	batch, err := selection.Read(root)
	if err != nil {
		return err
	}
	if *app == "affinity" {
		return affinity.Open(batch)
	}
	return resolve.Open(batch)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
