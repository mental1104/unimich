// Command editor-bridge stages an explicit Unimich selection for desktop editors.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mental1104/unimich/editor-bridge/affinity"
	"github.com/mental1104/unimich/editor-bridge/resolve"
	"github.com/mental1104/unimich/editor-bridge/selection"
)

func run() error {
	if len(os.Args) >= 2 && (os.Args[1] == "-environment" || os.Args[1] == "-repair-environment") {
		return environment(os.Args[1] == "-repair-environment", os.Args[2:])
	}
	if runtime.GOOS == "darwin" && len(os.Args) == 2 && os.Args[1] == "-provision-nas" {
		return runNASHelper("provision")
	}
	if len(os.Args) >= 2 && os.Args[1] == "-resolve-mount" {
		return mountResolve(os.Args[2:])
	}
	browse := flag.Bool("browse", false, "browse thumbnails before handing off selected assets")
	browser := flag.Bool("browser", false, "use legacy browser UI with -browse")
	base := flag.String("server", "", "HTTPS server origin, reads API key from stdin")
	dir := flag.String("dir", "", "new selection directory or existing selection to reopen")
	app := flag.String("app", "", "resolve, affinity or Windows lightroom")
	flag.Parse()
	if runtime.GOOS == "windows" && (!*browse || *browser) {
		return errors.New("use Windows picker")
	}
	if *dir == "" || (*app != "resolve" && *app != "affinity" && !(runtime.GOOS == "windows" && *app == "lightroom")) {
		return errors.New("specify -dir and a supported -app")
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
			if runtime.GOOS == "darwin" && *app == "resolve" && os.Getenv("UNIMICH_NAS_RECOVERY") == "provision" {
				return client.ProvisionNAS()
			}
			if runtime.GOOS == "darwin" && *app == "resolve" && os.Getenv("UNIMICH_NAS_RECOVERY") == "1" {

				_, err := client.ResolveRoot()
				return err
			}
			// 恢复 NAS 挂载，允许重启后直接打开已有 Resolve 工程。发送时再次核验。
			if *app == "resolve" && (*browser || runtime.GOOS != "darwin") {
				go client.ResolveRoot()
			}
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
	if len(os.Args) == 3 && os.Args[1] == "-sync-resolve" {
		if err := selection.SyncAliases(os.Args[2], ""); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
