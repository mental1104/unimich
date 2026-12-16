package selection

import (
	"io"
	"os"
	"path/filepath"
)

// 每个素材独立保存编辑副本，再次打开时保留用户已有修改。
func (s Selection) EditingCopies() ([]string, error) {
	var paths []string
	for _, src := range s.Photos {
		dir := filepath.Join(s.Root, "Edits", filepath.Base(filepath.Dir(src)))
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		dst := filepath.Join(dir, filepath.Base(src))
		if info, err := os.Lstat(dst); os.IsNotExist(err) {
			if err = copyPhoto(src, dst); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		} else if !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, os.ErrInvalid
		}
		paths = append(paths, dst)
	}
	return paths, nil
}

func copyPhoto(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dst), ".edit-")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(out.Name(), dst)
}
