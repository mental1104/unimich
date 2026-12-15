package storage

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"path/filepath"
)

func (s *FramingIndex) reportPath(owner string) string {
	return filepath.Join(s.root, fmt.Sprintf("gear-v1-%x.json", sha256.Sum256([]byte(owner))))
}
func (s *FramingIndex) ReadReport(owner string) (ports.GearReport, error) {
	var r ports.GearReport
	if !filepath.IsAbs(s.root) {
		return r, errors.New("invalid report directory")
	}
	raw, err := os.ReadFile(s.reportPath(owner))
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if json.Unmarshal(raw, &r) != nil {
		return ports.GearReport{}, nil
	}
	return r, nil
}
func (s *FramingIndex) PublishReport(owner string, r ports.GearReport) error {
	if !filepath.IsAbs(s.root) {
		return errors.New("invalid report directory")
	}
	if len(r.Reports) == 0 {
		err := os.Remove(s.reportPath(owner))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	tmp, err := os.CreateTemp(s.root, ".gear-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(r)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), s.reportPath(owner))
}
