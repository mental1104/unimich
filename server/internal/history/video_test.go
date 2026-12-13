package history

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestMovieHeader(t *testing.T) {
	for _, version := range []byte{0, 1} {
		b := make([]byte, 120)
		binary.BigEndian.PutUint32(b, 120)
		copy(b[4:], "mvhd")
		b[8] = version
		if MovieDate(b) {
			t.Fatal("zero date")
		}
		binary.BigEndian.PutUint32(b[12+int(version)*4:], 3786912000)
		if !MovieDate(b) || MovieDate(b[:80]) {
			t.Fatal("date", version)
		}
		path := filepath.Join(t.TempDir(), "movie.insv")
		data := append([]byte("\x00\x00\x00\x01mdat\x00\x00\x00\x00\x00\x00\x00\x10\x00\x00\x00\x80moov"), b...)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		p, err := MovieHeader(path)
		if err != nil || !MovieDate(p) {
			t.Fatal(err)
		}
		data[15] = 255
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = MovieHeader(path); err == nil {
			t.Fatal("out of bounds")
		}
	}
}
