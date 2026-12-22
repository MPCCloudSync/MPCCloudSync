//go:build linux

package main

import (
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// A note that MPC has started on an outside synth can't be ended by a paused MPC, and would sound for the whole visit.
// So right after the pause, every MIDI output MPC uses gets "pedal up", "all notes off" and "all sound off" on every
// channel. MPC's own end of the note, after it wakes, does no harm. What MPC sent before the pause is ahead in the
// same queue. MIDI clock stops with MPC: nothing can be done about that.

type seqPort struct{ client, port byte }

var (
	seqClient   = regexp.MustCompile(`^Client +(\d+) : ".*" \[Kernel`)
	seqAnyone   = regexp.MustCompile(`^Client +\d+ : `)
	seqPortLine = regexp.MustCompile(`^  Port +(\d+) : `)
)

// outputs reads /proc/asound/seq/clients for the hardware MIDI ports that a program sends to. On an MPC that's MPC.
func outputs(clients string) (out []seqPort) {
	client, port := 0, -1
	for _, l := range strings.Split(clients, "\n") {
		if m := seqClient.FindStringSubmatch(l); m != nil {
			client, _ = strconv.Atoi(m[1])
			port = -1
		} else if seqAnyone.MatchString(l) { // a program
			client, port = 0, -1
		} else if m := seqPortLine.FindStringSubmatch(l); m != nil {
			port, _ = strconv.Atoi(m[1])
		} else if strings.HasPrefix(strings.TrimSpace(l), "Connected From: ") && client > 0 && client < 256 && port >= 0 && port < 256 {
			out = append(out, seqPort{byte(client), byte(port)})
		}
	}
	return out
}

// notesOff is what each output gets, as kernel sequencer events (see notes.go) sent at once.
func notesOff(to seqPort) (events [][]byte) {
	const direct = 253 // SNDRV_SEQ_QUEUE_DIRECT
	for ch := byte(0); ch < 16; ch++ {
		for _, cc := range []uint32{64, 123, 120} {
			e := make([]byte, seqEventSize)
			e[0], e[3], e[14], e[15], e[16] = evController, direct, to.client, to.port, ch
			le.PutUint32(e[20:], cc)
			events = append(events, e)
		}
	}
	return events
}

// silence ends every note on the synths MPC plays, once MPC is paused. A failure only means that they ring on.
func silence() {
	b, err := os.ReadFile("/proc/asound/seq/clients")
	if err != nil {
		return
	}
	outs := outputs(string(b))
	if len(outs) == 0 {
		return
	}
	fd, err := unix.Open("/dev/snd/seq", unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		log.Printf("notes on outside synths may ring on: %v", err)
		return
	}
	defer unix.Close(fd)
	var said []string
	for _, o := range outs {
		name := fmt.Sprintf("%d:%d", o.client, o.port)
		for _, e := range notesOff(o) {
			if _, err := unix.Write(fd, e); err != nil {
				name += fmt.Sprintf(" (%v)", err)
				break
			}
		}
		said = append(said, name)
	}
	log.Printf("ended the notes on MIDI outputs %s", strings.Join(said, ", "))
}
