// mpccloudsyncd: the MPCCloudSync daemon. It keeps OneDrive folders in the MPC's browser (downloaded when used), keeps
// working folders backed up or cloud-backed, and draws the Cloud Sync tile's page in MENU.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/firmware"
	"mpccloudsync.com/cloudsync/internal/ui"
)

// Set at build time (-ldflags "-X main.version=... -X main.clientID=... -X main.googleID=... -X main.googleSecret=...").
var (
	version      = "dev"
	clientID     = ""
	googleID     = ""
	googleSecret = "" // Google issues one to "TVs and Limited Input devices" clients; it isn't confidential on a device
)

func main() {
	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)
	dir := flag.String("dir", exeDir, "the addin's folder: config.json, accounts/")
	pageDir := flag.String("page-dir", "/run/openmpc-page/slots/mpccloudsync", "the MENU tile's page folder (frame.png, input.sock)")
	demo := flag.Bool("demo", false, "run against a built-in fake OneDrive (builds with -tags demo only)")
	restore := flag.Bool("restore", false, "stop syncing every folder without downloading anything, and exit (before an uninstall)")
	checkFW := flag.Bool("check-firmware", false, "say whether this MPC's firmware has the Cloud Sync tile (exit 0) or not (exit 3)")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	log.SetFlags(0)
	log.SetPrefix("mpccloudsync: ")
	if *checkFW {
		ok, label, err := firmware.Check()
		switch {
		case err != nil:
			fmt.Fprintln(os.Stderr, "can't check the firmware:", err)
			os.Exit(3)
		case !ok:
			fmt.Fprintf(os.Stderr, "%s\nFor a bug report, this MPC is %s.\n", firmware.Need, label)
			os.Exit(3)
		}
		fmt.Println("supported:", label)
		return
	}
	if !*demo && !*restore {
		// Only firmware with the Cloud Sync tile in MENU: anywhere else there'd be no way in, so do nothing.
		if ok, label, err := firmware.Check(); err != nil || !ok {
			if err == nil {
				err = fmt.Errorf("%s", label)
			}
			log.Printf("not starting: %s (%v)", firmware.Need, err)
			return
		}
	}

	opt := app.Options{Dir: *dir, ClientID: clientID, GoogleID: googleID, GoogleSecret: googleSecret, Version: version, NSHelper: filepath.Join(exeDir, "mpccloudsync-nsmount")}
	if *demo {
		if err := demoSetup(&opt); err != nil {
			log.Fatal(err)
		}
	}
	a, err := app.New(opt)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if *restore {
		if err := a.Start(ctx); err != nil {
			log.Fatal(err)
		}
		lines, err := a.ReleaseAll()
		for _, l := range lines {
			fmt.Println("  " + l)
		}
		if err != nil {
			log.Fatalf("stopping sync: %v", err)
		}
		return
	}

	if err := a.Start(ctx); err != nil {
		log.Fatal(err)
	}
	u := ui.New(a, version)
	if *demo {
		demoPage(u)
	}

	stop := make(chan struct{})
	if err := os.MkdirAll(*pageDir, 0o755); err != nil {
		log.Printf("page folder: %v", err)
	}
	tileSeen := make(chan struct{}, 1)
	go listenTouches(*pageDir, u, tileSeen)
	go u.Run(*pageDir, stop)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	gone := make(chan struct{})
	if !*demo {
		go watchRemoved(exe, 5*time.Second, gone)
	}
	select {
	case <-sig:
		log.Printf("stopping")
		close(stop)
		a.Stop()
	case <-gone:
		// Uninstalled with the plain uninstall.sh (the Plugin Manager's way), not uninstall-cloudsync.sh: still running,
		// so stop syncing the same safe way before anything is left half done, then remove what the uninstaller left.
		log.Printf("the add-in's files were removed: stopping sync without downloading anything")
		close(stop)
		lines, err := a.ReleaseAll()
		for _, l := range lines {
			log.Printf("%s", l)
		}
		if err != nil {
			log.Printf("stopping sync: %v (the folder's files are kept where it says)", err)
			return
		}
		removeLeftovers(*dir, *pageDir)
	}
}

// watchRemoved closes gone once the program's own file has been missing for two checks in a row. An update replaces
// it with a rename, so it's never missing then; only an uninstall (or someone deleting the folder) removes it.
func watchRemoved(exe string, every time.Duration, gone chan<- struct{}) {
	missing := 0
	for range time.Tick(every) {
		if _, err := os.Stat(exe); os.IsNotExist(err) {
			missing++
		} else {
			missing = 0
		}
		if missing >= 2 {
			close(gone)
			return
		}
	}
}

// removeLeftovers deletes what the plain uninstaller keeps (sign-ins, settings) and the tile's files, as
// uninstall-cloudsync.sh does.
func removeLeftovers(dir, pageDir string) {
	os.RemoveAll(filepath.Join(dir, "accounts"))
	os.Remove(filepath.Join(dir, "config.json"))
	if tmp, _ := filepath.Glob(filepath.Join(dir, "*.json.tmp")); tmp != nil {
		for _, f := range tmp {
			os.Remove(f)
		}
	}
	os.Remove(dir) // only if nothing else is in it
	os.Remove("/data/mpc-addins/modeslot.d/mpccloudsync.slot")
	os.RemoveAll(pageDir)
}

// listenTouches reads the page host's datagrams: "enter", "leave", "size W H", "down X Y", "drag X Y", "up X Y".
func listenTouches(pageDir string, u *ui.UI, seen chan<- struct{}) {
	sock := filepath.Join(pageDir, "input.sock")
	os.Remove(sock)
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		log.Printf("touch socket: %v", err)
		return
	}
	os.Chmod(sock, 0o666)
	buf := make([]byte, 256)
	once := false
	for {
		n, err := conn.Read(buf)
		if err != nil {
			log.Printf("touch socket: %v", err)
			return
		}
		f := strings.Fields(string(buf[:n]))
		if len(f) == 0 {
			continue
		}
		if !once {
			once = true
			select {
			case seen <- struct{}{}:
			default:
			}
		}
		x, y := 0, 0
		if len(f) >= 3 {
			x, _ = strconv.Atoi(f[1])
			y, _ = strconv.Atoi(f[2])
		}
		u.Touch(f[0], x, y)
	}
}
