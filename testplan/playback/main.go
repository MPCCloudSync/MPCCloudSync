//go:build linux

// playback measures what an MPC notices of other work while a project plays:
//
//	playback -seconds 60 -card FILE      sound, waiting for the processor and waiting for the SD card
//	playback -load FOLDER                how long it takes to read a project's folder from the SD card, not from memory
//
// It changes nothing. FILE is a large file on the SD card that nothing else uses. It's only read.
//
// Sound: MPC keeps a small buffer of finished sound (384 samples, about 9 ms) for the sound hardware. If it runs dry, the
// sound stops for a moment, and MPC starts it again. Linux keeps the time of that start (trigger_time), so a new time
// is a dropout. It also keeps the emptiest that the buffer has been since the last look (avail_max), which shows how close it
// came.
//
// Processor and card: two threads do what MPC's threads do. One sleeps for 2 ms at a time at normal priority and notes
// how late it wakes up. The other reads 64 KB from the card 20 times a second, at the real-time priority of MPC's own
// file thread, and notes how long each read takes.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func main() {
	seconds := flag.Int("seconds", 60, "how long to measure")
	card := flag.String("card", "", "a large file on the SD card to read parts of")
	load := flag.String("load", "", "time reading this folder instead")
	service := flag.String("service", "/sys/fs/cgroup/system.slice/mpccloudsync.service/cpu.stat", "Cloud Sync's processor use")
	flag.Parse()
	if *load != "" {
		readAll(*load)
		return
	}
	debug.SetGCPercent(-1)
	runtime.GOMAXPROCS(8)
	pcm, _ := filepath.Glob("/proc/asound/card*/pcm*p/sub*/status")
	pcm = running(pcm)
	if len(pcm) == 0 {
		fmt.Println("No sound output is running. Is MPC running?")
		os.Exit(2)
	}
	size := bufferSize(pcm[0])

	var stop atomic.Bool
	wake, reads := make(chan []time.Duration, 1), make(chan []time.Duration, 1)
	go wakeups(&stop, wake)
	if *card != "" {
		go cardReads(*card, &stop, reads)
	}
	mpc := owner(pcm[0])
	cpu0, own0, began := ticks(mpc), usage(*service), time.Now()
	sound(pcm[0]) // clears avail_max
	first := sound(pcm[0]).trigger
	last, dropouts, fill := first, 0, make([]float64, 0, *seconds*10)
	for time.Since(began) < time.Duration(*seconds)*time.Second {
		time.Sleep(100 * time.Millisecond)
		s := sound(pcm[0])
		if s.trigger != last {
			dropouts++
			last = s.trigger
			fmt.Printf("  dropout after %.1f s\n", time.Since(began).Seconds())
			continue
		}
		fill = append(fill, 100*float64(size-s.availMax)/float64(size))
	}
	took := time.Since(began).Seconds()
	stop.Store(true)
	sort.Float64s(fill)
	low := 0
	for _, f := range fill {
		if f < 10 {
			low++
		}
	}
	at := func(q float64) float64 {
		if len(fill) == 0 {
			return 0
		}
		return fill[int(q*float64(len(fill)-1))]
	}
	fmt.Printf("sound:     %d dropouts. Least in the buffer: %.0f%% once, %.0f%% in the worst 1%% of the time, %.0f%% usually. Under 10%%: %d times\n",
		dropouts, at(0), at(0.01), at(0.5), low)
	fmt.Printf("processor: %s\n", spread(<-wake))
	if *card != "" {
		fmt.Printf("SD card:   %s\n", spread(<-reads))
	}
	fmt.Printf("use:       MPC %.0f%%, Cloud Sync %.1f%% of one core, in %.0f s\n",
		float64(ticks(mpc)-cpu0)/took, (usage(*service)-own0)*100/took, took)
}

type look struct {
	trigger  string
	availMax int
}

func running(files []string) []string {
	var out []string
	for _, f := range files {
		if b, _ := os.ReadFile(f); strings.Contains(string(b), "RUNNING") {
			out = append(out, f)
		}
	}
	return out
}

func field(b []byte, name string) string {
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == name {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func sound(file string) look {
	b, _ := os.ReadFile(file)
	n, _ := strconv.Atoi(field(b, "avail_max"))
	return look{field(b, "trigger_time"), n}
}

func bufferSize(status string) int {
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(status), "hw_params"))
	n, _ := strconv.Atoi(field(b, "buffer_size"))
	return max(n, 1)
}

func wakeups(stop *atomic.Bool, out chan<- []time.Duration) {
	runtime.LockOSThread()
	const nap = 2 * time.Millisecond
	late := make([]time.Duration, 0, 1<<20)
	ts := unix.NsecToTimespec(int64(nap))
	for !stop.Load() && len(late) < cap(late) {
		t := time.Now()
		unix.Nanosleep(&ts, nil)
		late = append(late, time.Since(t)-nap)
	}
	out <- late
}

func cardReads(file string, stop *atomic.Bool, out chan<- []time.Duration) {
	runtime.LockOSThread()
	param := struct{ priority int32 }{1}
	if _, _, e := unix.Syscall(unix.SYS_SCHED_SETSCHEDULER, 0, 1 /* SCHED_FIFO */, uintptr(unsafe.Pointer(&param))); e != 0 {
		fmt.Println("  the card is read at normal priority:", e)
	}
	const n = 64 << 10
	took := make([]time.Duration, 0, 1<<16)
	fd, err := unix.Open(file, unix.O_RDONLY|unix.O_DIRECT, 0)
	var st unix.Stat_t
	if err == nil {
		err = unix.Fstat(fd, &st)
	}
	buf, merr := unix.Mmap(-1, 0, n, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_ANON|unix.MAP_PRIVATE)
	if err != nil || merr != nil || st.Size < 2*n {
		fmt.Println("  the card's file can't be read:", err, merr)
		out <- took
		return
	}
	for !stop.Load() && len(took) < cap(took) {
		off := rand.Int63n(st.Size/n-1) * n
		t := time.Now()
		if _, err := unix.Pread(fd, buf, off); err != nil {
			fmt.Println("  the card's file can't be read:", err)
			break
		}
		took = append(took, time.Since(t))
		time.Sleep(50 * time.Millisecond)
	}
	out <- took
}

func spread(d []time.Duration) string {
	if len(d) == 0 {
		return "nothing measured"
	}
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	ms := func(q float64) float64 { return float64(d[int(q*float64(len(d)-1))]) / 1e6 }
	return fmt.Sprintf("%.2f ms usually, %.2f ms in the slowest 1%%, %.1f ms in the slowest 0.1%%, %.1f ms at most (%d times)", ms(0.5), ms(0.99), ms(0.999), ms(1), len(d))
}

// owner is the program that plays: MPC.
func owner(status string) string {
	b, _ := os.ReadFile(status)
	return field(b, "owner_pid")
}

// ticks is a program's processor time in 1/100 s.
func ticks(pid string) int {
	b, _ := os.ReadFile("/proc/" + pid + "/stat")
	f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	if len(f) < 13 {
		return 0
	}
	u, _ := strconv.Atoi(f[11])
	s, _ := strconv.Atoi(f[12])
	return u + s
}

// usage is a service's processor time in seconds, with every program it started.
func usage(file string) float64 {
	b, _ := os.ReadFile(file)
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "usage_usec "); ok {
			n, _ := strconv.ParseFloat(v, 64)
			return n / 1e6
		}
	}
	return 0
}

func readAll(dir string) {
	var files []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files = append(files, p)
		}
		return nil
	})
	buf := make([]byte, 256<<10)
	var total int64
	each := func(read bool) {
		for _, p := range files {
			f, err := os.Open(p)
			if err != nil {
				continue
			}
			for read {
				n, err := f.Read(buf)
				total += int64(n)
				if err != nil {
					break
				}
			}
			unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED) // out of memory again, so the next read is from the card
			f.Close()
		}
	}
	each(false)
	t := time.Now()
	each(true)
	s := time.Since(t).Seconds()
	fmt.Printf("loading:   %d files, %d MB in %.1f s (%.1f MB/s)\n", len(files), total>>20, s, float64(total>>20)/s)
}
