package cloud

import (
	"io"
	"testing"
)

// emptied is a file that's empty at first, and written again after that.
type emptied struct{ reads int }

func (e *emptied) ReadAt(b []byte, off int64) (int, error) {
	if e.reads++; e.reads == 1 {
		return 0, io.EOF
	}
	return copy(b, "text"), nil
}

// A part that ended early stays ended, or a request that's missing its body would look complete (Read). It can be sent again.
func TestPartEnds(t *testing.T) {
	p := NewPart(&emptied{}, 0, 4)
	for range 2 {
		if b, err := io.ReadAll(p); len(b) != 0 || err != nil {
			t.Errorf("%q, %v", b, err)
		}
	}
	if _, err := p.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(p); string(b) != "text" || err != nil {
		t.Errorf("again: %q, %v", b, err)
	}
}
