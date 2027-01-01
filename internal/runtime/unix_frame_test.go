package runtime

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestUnixLaunchFraming(t *testing.T) {
	for _, size := range []int{511, 512, 513, 1536, 4096, 8192, 65536} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			c := Command{ID: "start", Script: "echo G\n#\t", Session: Session{Unix: &jobIdentity{45101, 45120}}}
			raw, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			c.Script += strings.Repeat("x", size-len(raw))
			var buf bytes.Buffer
			if err := writeLaunch(&buf, c); err != nil {
				t.Fatal(err)
			}
			if buf.Len() != size+8 {
				t.Fatalf("incorrect frame size %d", buf.Len())
			}
			// Exercise both short reads and a grant coalesced with the tail.
			frame := append(buf.Bytes(), 'G')
			for _, source := range []io.Reader{bytes.NewReader(frame), iotest.OneByteReader(bytes.NewReader(frame))} {
				var got Command
				if err := readLaunch(source, &got); err != nil {
					t.Fatal(err)
				}
				if got.ID != c.ID || got.Script != c.Script || got.Session.Unix == nil || *got.Session.Unix != *c.Session.Unix {
					t.Fatal("command changed")
				}
				rest, err := io.ReadAll(source)
				if err != nil || string(rest) != "G" {
					t.Fatalf("unexpected grant %q: %v", rest, err)
				}
			}
		})
	}
}

type shortLaunchWriter struct{}

func (shortLaunchWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestUnixRejectBadFrames(t *testing.T) {
	if err := writeLaunch(shortLaunchWriter{}, Command{}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
	encode := func(n uint64, s string) []byte { return append(binary.BigEndian.AppendUint64(nil, n), s...) }
	for _, bad := range [][]byte{nil, []byte("G"), encode(0, "G"), encode(^uint64(0), "{}"), encode(1, "{}"), encode(3, "{}G"), encode(5, "{}"), encode(2, "{{"), []byte("{\"ID\":\"legacy\"}\nG")} {
		var c Command
		if err := readLaunch(bytes.NewReader(bad), &c); err == nil {
			t.Fatalf("accepted malformed launch frame %q", bad)
		}
	}
}
