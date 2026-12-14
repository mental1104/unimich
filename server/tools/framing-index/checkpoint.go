package main

import (
	"bufio"
	"encoding/gob"
	"errors"
	"io"
)

// gob 先将一个值完整编码到内存。限制每次编码的行数，避免每次保存都为全库摘要另建大缓冲区。
const checkpointMagic = "framing-index-v2\n"
const checkpointChunk = 1024

type checkpointHeader struct {
	Owner, Revision string
	Count           int
}

func writeCheckpoint(w io.Writer, st state) error {
	if _, err := io.WriteString(w, checkpointMagic); err != nil {
		return err
	}
	enc := gob.NewEncoder(w)
	if err := enc.Encode(checkpointHeader{st.Owner, st.Revision, len(st.Rows)}); err != nil {
		return err
	}
	chunk := make([]*asset, 0, checkpointChunk)
	for id, a := range st.Rows {
		if a == nil || a.ID == "" || a.ID != id {
			return errors.New("checkpoint ID mismatch")
		}
		chunk = append(chunk, a)
		if len(chunk) == cap(chunk) {
			if err := enc.Encode(chunk); err != nil {
				return err
			}
			chunk = chunk[:0]
		}
	}
	if len(chunk) > 0 {
		return enc.Encode(chunk)
	}
	return nil
}

func readCheckpoint(r io.Reader, st *state) error {
	src := bufio.NewReader(r)
	magic, _ := src.Peek(len(checkpointMagic))
	if string(magic) != checkpointMagic {
		// 初次更新直接沿用上一版单值 gob，下一次保存才更换格式。
		return gob.NewDecoder(src).Decode(st)
	}
	if _, err := src.Discard(len(checkpointMagic)); err != nil {
		return err
	}
	dec := gob.NewDecoder(src)
	var header checkpointHeader
	if err := dec.Decode(&header); err != nil {
		return err
	}
	if header.Count < 0 {
		return errors.New("invalid checkpoint size")
	}
	rows := make(map[string]*asset, min(header.Count, 1<<20))
	for len(rows) < header.Count {
		var chunk []*asset
		if err := dec.Decode(&chunk); err != nil {
			return err
		}
		if len(chunk) != min(header.Count-len(rows), checkpointChunk) {
			return errors.New("incomplete checkpoint")
		}
		for _, a := range chunk {
			if a == nil || a.ID == "" || rows[a.ID] != nil {
				return errors.New("invalid checkpoint ID")
			}
			rows[a.ID] = a
		}
	}
	if _, err := src.Peek(1); err != io.EOF {
		return errors.New("unexpected trailing checkpoint data")
	}
	*st = state{Owner: header.Owner, Revision: header.Revision, Rows: rows}
	return nil
}
