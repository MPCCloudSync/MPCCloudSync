//go:build demo

package main

// The demo (go run -tags demo ./cmd/mpccloudsyncd --demo): a built-in fake OneDrive and the screens in a browser at
// http://localhost:8791. Release builds leave it out.

import (
	"log"

	"mpccloudsync.com/cloudsync/internal/app"
	"mpccloudsync.com/cloudsync/internal/fakegraph"
	"mpccloudsync.com/cloudsync/internal/ui"
	"mpccloudsync.com/cloudsync/internal/web"
)

func demoSetup(opt *app.Options) error {
	fg := fakegraph.New()
	fg.PendingPolls = 4
	fg.UserName, fg.UserEmail = "Demo User", "demo@outlook.com"
	base := fg.Start()
	demoContent(fg)
	opt.Authority, opt.Graph, opt.ClientID = base, base+"/v1.0", "demo"
	opt.Version = ""    // no update check in the demo
	opt.Connected = nil // its cloud is on this computer
	log.Printf("demo mode: fake OneDrive at %s", base)
	return nil
}

func demoPage(u *ui.UI) {
	ws := &web.Server{UI: u, Port: 8791}
	if err := ws.Set(true); err != nil {
		log.Printf("demo page: %v", err)
	} else {
		log.Printf("demo: open http://localhost:8791")
	}
}

func demoContent(fg *fakegraph.Server) {
	wav := func(n int) []byte { return make([]byte, n) }
	for _, p := range []string{"Kick Deep.wav", "Kick Punch.wav", "Snare Crack.wav", "Hat Closed.wav", "Hat Open.wav", "Clap Wide.wav"} {
		fg.Put("/Samples/Drums/"+p, wav(48000+len(p)*1000))
	}
	for _, p := range []string{"Amen 170.wav", "Think Break.wav", "Pad Wash Cm.wav"} {
		fg.Put("/Samples/Loops/"+p, wav(900000))
	}
	fg.Put("/Samples/Vocals/Hook Take 3.wav", wav(1500000))
	fg.Put("/Kits/Dusty Kit.xpm", []byte("kit"))
	fg.Put("/Kits/Lo-Fi Keys.xpm", []byte("kit"))
	fg.Put("/Documents/Notes.txt", []byte("notes"))
	fg.Mkdir("/Pictures")
}
