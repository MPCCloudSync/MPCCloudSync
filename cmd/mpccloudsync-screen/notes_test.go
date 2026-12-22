//go:build linux

package main

import (
	"bytes"
	"testing"
)

func midiEvent(typ, port, channel, note, velocity byte) []byte {
	e := make([]byte, seqEventSize)
	e[0], e[12], e[13], e[14], e[15] = typ, 20, port, 129, 1+port
	e[16], e[17], e[18] = channel, note, velocity
	return e
}

func pedal(cc, value uint32) []byte {
	e := midiEvent(evController, 0, 0, 0, 0)
	le.PutUint32(e[20:], cc)
	le.PutUint32(e[24:], value)
	return e
}

// Notes played during a pause are dropped whole; only the end of what was held before it gets through.
func TestStillNeeded(t *testing.T) {
	join := func(e ...[]byte) []byte { return bytes.Join(e, nil) }
	sysex := midiEvent(130, 0, 0, 0, 0)
	sysex[1] = seqVariable
	le.PutUint32(sysex[16:], 30)
	for name, c := range map[string]struct {
		in, want []byte
		dropped  int
	}{
		"nothing":                   {nil, nil, 0},
		"notes":                     {join(midiEvent(evNoteOn, 0, 0, 60, 90), midiEvent(evNoteOff, 0, 0, 60, 0), midiEvent(evNoteOn, 0, 0, 64, 90), midiEvent(evNoteOn, 0, 0, 64, 0)), nil, 4},
		"a key held since before":   {join(midiEvent(evNoteOn, 0, 0, 60, 90), midiEvent(evNoteOff, 0, 0, 48, 0), midiEvent(evNoteOff, 0, 0, 60, 0)), midiEvent(evNoteOff, 0, 0, 48, 0), 2},
		"let go, then played again": {join(midiEvent(evNoteOff, 0, 0, 60, 0), midiEvent(evNoteOn, 0, 0, 60, 90), midiEvent(evNoteOff, 0, 0, 60, 0)), midiEvent(evNoteOff, 0, 0, 60, 0), 2},
		"the same note on another channel and keyboard": {join(midiEvent(evNoteOn, 0, 0, 60, 90), midiEvent(evNoteOff, 0, 1, 60, 0), midiEvent(evNoteOff, 1, 0, 60, 0)), join(midiEvent(evNoteOff, 0, 1, 60, 0), midiEvent(evNoteOff, 1, 0, 60, 0)), 1},
		"a pedal let go":       {join(pedal(64, 0)), pedal(64, 0), 0},
		"a pedal down at last": {join(pedal(64, 0), pedal(64, 127)), nil, 1},
		"a knob":               {join(pedal(7, 10), pedal(7, 20)), nil, 2},
		"sysex, then a note":   {join(sysex, make([]byte, 2*seqEventSize), midiEvent(evNoteOff, 0, 0, 50, 0)), midiEvent(evNoteOff, 0, 0, 50, 0), 1},
		"cut short":            {midiEvent(evNoteOn, 0, 0, 60, 90)[:20], nil, 0},
	} {
		keep, dropped := stillNeeded(c.in)
		if !bytes.Equal(keep, c.want) || dropped != c.dropped {
			t.Errorf("%s: kept %d, dropped %d; want %d and %d", name, len(keep)/seqEventSize, dropped, len(c.want)/seqEventSize, c.dropped)
		}
	}
}
