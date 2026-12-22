//go:build linux

package main

import (
	"slices"
	"testing"
)

// Only hardware ports that MPC sends to get "notes off": not a keyboard that's only listened to, not the pads' own
// ports, and not another program's.
func TestOutputs(t *testing.T) {
	const clients = `Client info
  cur  clients : 6

Client   0 : "System" [Kernel Legacy]
  Port   0 : "Timer" (Rwe-) [In/Out]
  Port   1 : "Announce" (R-e-) [In]
Client  16 : "MPC One MIDI" [Kernel Legacy]
  Port   0 : "MPC Studio Live Public" (RWeX) [In/Out]
  Port   1 : "MPC Studio Live Private" (RWeX) [In/Out]
  Port   2 : "MPC Studio Live MIDI Port" (RWeX) [In/Out]
    Connecting To: 129:0
    Connected From: 129:3
Client  20 : "MPK mini 3" [Kernel Legacy]
  Port   0 : "MPK mini 3 MIDI 1" (RWeX) [In/Out]
    Connecting To: 129:1
    Connected From: 129:4, 130:0
Client  24 : "Keys" [Kernel Legacy]
  Port   0 : "Keys MIDI 1" (R-e-) [In]
    Connecting To: 129:2
Client 128 : "JUCE" [User Legacy]
  Port   0 : "Virtual MIDI Output 1" (-We-) [Out]
    Connected From: 129:7
Client 129 : "MPC 3" [User Legacy]
  Port   0 : "MPC One MIDI MPC Studio Live MIDI Port" (-we-) [Out]
    Connected From: 16:2
  Output pool :
    Pool size          : 500
`
	if got, want := outputs(clients), []seqPort{{16, 2}, {20, 0}}; !slices.Equal(got, want) {
		t.Fatalf("outputs %v, want %v", got, want)
	}
	if got := outputs(""); got != nil {
		t.Fatalf("outputs of nothing: %v", got)
	}
}

func TestNotesOff(t *testing.T) {
	seen := map[[2]uint32]bool{}
	for _, e := range notesOff(seqPort{16, 2}) {
		if len(e) != seqEventSize || e[0] != evController || e[14] != 16 || e[15] != 2 || le.Uint32(e[24:]) != 0 {
			t.Fatalf("event % x", e)
		}
		seen[[2]uint32{uint32(e[16]), le.Uint32(e[20:])}] = true
	}
	for ch := uint32(0); ch < 16; ch++ {
		for _, cc := range []uint32{64, 120, 123} {
			if !seen[[2]uint32{ch, cc}] {
				t.Errorf("channel %d doesn't get controller %d", ch+1, cc)
			}
		}
	}
	if len(seen) != 48 {
		t.Errorf("%d different messages, want 48", len(seen))
	}
}
