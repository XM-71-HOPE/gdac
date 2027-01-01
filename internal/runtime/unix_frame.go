package runtime

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
)

// Both private launch pipes carry one command, then a separate grant byte
// after readiness. A streaming JSON decoder alone can leave a newline on
// the pipe or read ahead into the next frame. Never infer a grant from EOF.
func writeLaunch(w io.Writer, c Command) error {
	payload, err := json.Marshal(c)
	if err != nil {
		return err
	}
	var header [8]byte
	binary.BigEndian.PutUint64(header[:], uint64(len(payload)))
	for _, part := range [][]byte{header[:], payload} {
		if n, err := w.Write(part); err != nil {
			return err
		} else if n != len(part) {
			return io.ErrShortWrite
		}
	}
	return nil
}

func readLaunch(r io.Reader, c *Command) error {
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint64(header[:])
	if size == 0 || size > math.MaxInt64 {
		return errors.New("invalid launch frame size")
	}
	// The declared length limits reads, never an allocation.
	frame := io.LimitedReader{R: r, N: int64(size)}
	dec := json.NewDecoder(&frame)
	var request Command
	if err := dec.Decode(&request); err != nil {
		return err
	}
	if dec.InputOffset() != int64(size) || frame.N != 0 {
		return errors.New("inconsistent launch frame length")
	}
	*c = request
	return nil
}
