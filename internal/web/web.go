// Package web serves the phone page: the same screen as the MENU tile, as a live picture you can tap, on the MPC's
// network address. It is the way in when the tile can't be shown (a firmware the tile shim doesn't know yet).
package web

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"mpccloudsync.com/cloudsync/internal/ui"
)

type Server struct {
	UI   *ui.UI
	Port int

	mu  sync.Mutex
	srv *http.Server
}

// Set starts or stops serving.
func (s *Server) Set(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !on {
		if s.srv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			s.srv.Shutdown(ctx)
			cancel()
			s.srv = nil
		}
		return nil
	}
	if s.srv != nil {
		return nil
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(s.Port))
	if err != nil {
		return err
	}
	s.srv = &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	go s.srv.Serve(ln)
	return nil
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(page))
	})
	mux.HandleFunc("GET /frame", func(w http.ResponseWriter, r *http.Request) {
		v, _ := strconv.ParseInt(r.URL.Query().Get("v"), 10, 64)
		frame, ver := s.UI.Frame()
		if ver <= v || frame == nil {
			frame, ver = s.UI.WaitFrame(v, 20*time.Second)
		}
		if frame == nil {
			frame = s.UI.Render()
			_, ver = s.UI.Frame()
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Version", strconv.FormatInt(ver, 10))
		w.Write(frame)
	})
	mux.HandleFunc("POST /touch", func(w http.ResponseWriter, r *http.Request) {
		// a custom header: a page on another site can't send it without a preflight we never allow
		if r.Header.Get("X-MPCCloudSync") != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		q := r.URL.Query()
		x, _ := strconv.Atoi(q.Get("x"))
		y, _ := strconv.Atoi(q.Get("y"))
		switch k := q.Get("k"); k {
		case "down", "drag", "up":
			s.UI.Touch(k, x, y)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

const page = `<!doctype html>
<html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>Cloud Sync</title>
<style>
html,body{margin:0;height:100%;background:#121214;color:#eee;font:16px system-ui,sans-serif}
#wrap{display:flex;align-items:center;justify-content:center;height:100%}
img{max-width:100vw;max-height:100vh;touch-action:none;user-select:none;-webkit-user-select:none;display:block}
#note{position:fixed;bottom:8px;left:0;right:0;text-align:center;color:#888;font-size:13px}
@media (orientation:portrait){#note::after{content:" Turn your phone sideways for a bigger view."}}
</style></head>
<body><div id="wrap"><img id="f" alt="Cloud Sync" draggable="false"></div><div id="note">Cloud Sync: this is the MPC's Cloud Sync screen. Tap it like the MPC's own screen.</div>
<script>
const img=document.getElementById('f');let v=0,down=false,last=0;
async function loop(){for(;;){try{const r=await fetch('/frame?v='+v,{cache:'no-store'});
 if(!r.ok)throw 0;v=+r.headers.get('X-Version')||v;const b=await r.blob();const u=URL.createObjectURL(b);
 const old=img.src;img.src=u;if(old)setTimeout(()=>URL.revokeObjectURL(old),2000);}
 catch(e){await new Promise(r=>setTimeout(r,2000));}}}
function pt(e){const r=img.getBoundingClientRect();return[Math.round((e.clientX-r.left)*img.naturalWidth/r.width),Math.round((e.clientY-r.top)*img.naturalHeight/r.height)];}
let q=Promise.resolve();
function send(k,e){const[x,y]=pt(e);q=q.then(()=>fetch('/touch?k='+k+'&x='+x+'&y='+y,{method:'POST',headers:{'X-MPCCloudSync':'1'}})).catch(()=>{});}
img.addEventListener('pointerdown',e=>{down=true;img.setPointerCapture(e.pointerId);send('down',e);});
img.addEventListener('pointermove',e=>{if(!down)return;const t=Date.now();if(t-last<50)return;last=t;send('drag',e);});
img.addEventListener('pointerup',e=>{if(!down)return;down=false;send('up',e);});
img.addEventListener('pointercancel',e=>{if(!down)return;down=false;send('up',e);});
loop();
</script></body></html>`
