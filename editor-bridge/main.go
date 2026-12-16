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
	browse := flag.Bool("browse", false, "browse thumbnails before handing off selected assets")
	browser := flag.Bool("browser", false, "use legacy browser UI with -browse")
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
	if *browse && (*base == "" || flag.NArg() != 0) {
		return errors.New("browse needs -server and no asset IDs")
	}
	if *base != "" {
		client, err := selection.Connect(*base, os.Stdin)
		if err != nil {
			return err
		}
		if *browse {
			return servePicker(client, root, *app, *browser)
		}
		if *app == "resolve" {
			mount, e := client.ResolveRoot()
			if e != nil {
				return e
			}
			err = client.Link(root, flag.Args(), mount)
		} else {
			err = client.Stage(root, flag.Args())
		}
		if err != nil {
			return err
		}
	} else if flag.NArg() != 0 {
		return errors.New("use -server for asset IDs")
	}
	return handoff(root, *app)
}

func handoff(root, app string) error {
	batch, err := selection.Read(root)
	if err != nil {
		return err
	}
	if app == "affinity" {
		batch.Photos, err = batch.EditingCopies()
		if err != nil {
			return err
		}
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
