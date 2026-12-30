// mpccloudsyncd: the MPC Cloud Sync service. It keeps OneDrive and Google Drive folders in the MPC's browser (downloaded
// when used), keeps working folders backed up or cloud-backed, and draws Cloud Sync's screens into a page folder. It runs
// in its own systemd service, mpccloudsync.service, which the Cloud Sync tile installs (launcher/launch.sh).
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
	"mpccloudsync.com/cloudsync/internal/background"
	"mpccloudsync.com/cloudsync/internal/netclient"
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
	if len(os.Args) > 1 && os.Args[1] == background.Arg {
		background.Main() // the low-priority program that the service starts for uploads, downloads and checksums
		return
	}
	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)
	dir := flag.String("dir", exeDir, "Cloud Sync's folder: config.json, accounts/")
	pageDir := flag.String("page-dir", "/run/mpccloudsync/page", "where the screens are drawn (frame.png) and taps arrive (input.sock)")
	demo := flag.Bool("demo", false, "run against a built-in fake OneDrive (builds with -tags demo only)")
	restore := flag.Bool("restore", false, "stop syncing every folder without downloading or uploading anything, and exit (before an uninstall)")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	log.SetFlags(0)
	log.SetPrefix("mpccloudsync: ")

	opt := app.Options{Dir: *dir, ClientID: clientID, GoogleID: googleID, GoogleSecret: googleSecret, Version: version, NSHelper: filepath.Join(exeDir, "mpccloudsync-nsmount"),
		Connected: netclient.Connected, Releasing: *restore}
	if !*restore {
		opt.Background = &background.Helper{Logf: log.Printf}
	}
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
		sent := a.CheckInUninstalled()
		// the end of an uninstall: Google sign-ins revoked, the sealed sign-ins and history and their key removed
		a.ForgetPrivate()
		<-sent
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
		// The program was deleted some other way than uninstall-cloudsync.sh while it was running: stop syncing the
		// same safe way before anything is left half done, then remove what's left.
		log.Printf("the program was removed: stopping sync without downloading anything")
		close(stop)
		lines, err := a.ReleaseAll()
		for _, l := range lines {
			log.Printf("%s", l)
		}
		if err != nil {
			log.Printf("stopping sync: %v (the folder's files are kept where it says)", err)
			return
		}
		sent := a.CheckInUninstalled()
		a.ForgetPrivate()
		<-sent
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

// removeLeftovers deletes sign-ins, settings and the page folder, as uninstall-cloudsync.sh does.
func removeLeftovers(dir, pageDir string) {
	os.RemoveAll(filepath.Join(dir, "accounts"))
	os.Remove(filepath.Join(dir, "config.json"))
	if tmp, _ := filepath.Glob(filepath.Join(dir, "*.json.tmp")); tmp != nil {
		for _, f := range tmp {
			os.Remove(f)
		}
	}
	os.Remove(dir) // only if nothing else is in it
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
