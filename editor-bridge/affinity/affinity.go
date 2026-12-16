package affinity

import (
	"errors"
	"os/exec"

	"github.com/mental1104/unimich/editor-bridge/selection"
)

func command(batch selection.Selection) (*exec.Cmd, error) {
	if len(batch.Photos) == 0 {
		return nil, errors.New("no photos in selection")
	}
	return exec.Command("open", append([]string{"-a", "Affinity"}, batch.Photos...)...), nil
}

func Open(batch selection.Selection) error {
	cmd, err := command(batch)
	if err != nil {
		return err
	}
	return cmd.Run()
}
