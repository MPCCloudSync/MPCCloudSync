//go:build linux

package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Notes played on a MIDI keyboard while MPC is paused wait for it in the kernel, and MPC would get them all at once when
// it wakes, and record them. So they're taken out of the queue just before. The queue belongs to MPC's own open
// /dev/snd/seq, which is borrowed for that (pidfd_getfd). Pads come another way, and MPC doesn't record those.

const (
	seqEventSize = 28 // struct snd_seq_event: type, flags, tag, queue u8; time 8 bytes; source and dest 2 each; data 12
	evNoteOn     = 6
	evNoteOff    = 7
	evController = 10
	seqVariable  = 0x04 // flags: more data follows (sysex)
)

// stillNeeded is what MPC has to hear of what was played while it was paused: the end of a note, or of a pedal, that
// began before. Everything else is dropped. Without this, a key held while Cloud Sync opened would sound for ever.
func stillNeeded(events []byte) (keep []byte, dropped int) {
	type key struct{ client, port, port2, channel, note byte }
	on := map[key]bool{}
	pedals := map[key][]byte{}
	var order []key
	for len(events) >= seqEventSize {
		e := events[:seqEventSize]
		events = events[seqEventSize:]
		if e[1]&0x0c == seqVariable {
			n := int(le.Uint32(e[16:])&0x3fffffff) + seqEventSize - 1
			n -= n % seqEventSize
			events = events[min(n, len(events)):]
			dropped++
			continue
		}
		k := key{e[12], e[13], e[15], e[16], e[17]}
		switch {
		case e[0] == evNoteOn && e[18] > 0:
			on[k] = true
		case e[0] == evNoteOff || e[0] == evNoteOn:
			if !on[k] {
				keep = append(keep, e...)
				continue
			}
			delete(on, k)
		case e[0] == evController && le.Uint32(e[20:]) >= 64 && le.Uint32(e[20:]) <= 67:
			k.note = byte(le.Uint32(e[20:]))
			if pedals[k] == nil {
				order = append(order, k)
			}
			pedals[k] = e
			if int32(le.Uint32(e[24:])) < 64 {
				continue // counted below, if it's the last word on this pedal
			}
		}
		dropped++
	}
	for _, k := range order {
		if e := pedals[k]; int32(le.Uint32(e[24:])) < 64 {
			keep = append(keep, e...)
		}
	}
	return keep, dropped
}

// dropNotes empties the paused MPC's MIDI queues. A failure only means that the notes arrive.
func dropNotes(cgroup string) {
	b, _ := os.ReadFile(filepath.Join(cgroup, "cgroup.procs"))
	for _, p := range strings.Fields(string(b)) {
		pid, err := strconv.Atoi(p)
		if err != nil {
			continue
		}
		fds, _ := filepath.Glob("/proc/" + p + "/fd/*")
		for _, f := range fds {
			if to, _ := os.Readlink(f); to != "/dev/snd/seq" {
				continue
			}
			n, _ := strconv.Atoi(filepath.Base(f))
			if err := dropFrom(pid, n); err != nil {
				log.Printf("notes played while MPC was paused: %v", err)
			}
		}
	}
}

func dropFrom(pid, theirs int) error {
	pfd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return fmt.Errorf("pidfd_open: %w", err)
	}
	defer unix.Close(pfd)
	fd, err := unix.PidfdGetfd(pfd, theirs, 0)
	if err != nil {
		return fmt.Errorf("pidfd_getfd: %w", err)
	}
	defer unix.Close(fd)
	var all []byte
	buf := make([]byte, seqEventSize*256)
	for i := 0; i < 64; i++ {
		// only when something waits: a read of an empty queue could block
		p := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		if n, err := unix.Poll(p, 0); err != nil || n == 0 || p[0].Revents&unix.POLLIN == 0 {
			break
		}
		n, err := unix.Read(fd, buf)
		if err == unix.ENOSPC { // more came than fits: the kernel has emptied the queue
			log.Printf("more MIDI came while MPC was paused than it could hold")
			continue
		}
		if err != nil || n <= 0 {
			break
		}
		all = append(all, buf[:n]...)
	}
	if len(all) == 0 {
		return nil
	}
	keep, dropped := stillNeeded(all)
	log.Printf("dropped %d MIDI messages played while MPC was paused, kept %d releases", dropped, len(keep)/seqEventSize)
	for ; len(keep) >= seqEventSize; keep = keep[seqEventSize:] {
		if _, err := unix.Write(fd, keep[:seqEventSize]); err != nil {
			return fmt.Errorf("passing on a release: %w", err)
		}
	}
	return nil
}
