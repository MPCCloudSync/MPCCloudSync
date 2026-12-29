// Package fakegraph is an in-memory stand-in for the parts of Microsoft's sign-in service and Graph OneDrive API that
// mpccloudsync uses: the device code flow, items, children, root delta, downloads with ranges, small uploads, upload
// sessions, mkdir, move/rename and delete, with eTags, If-Match and QuickXorHash. Tests use it, and the daemon's
// --demo mode runs against it so the UI can be tried without an account.
package fakegraph

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mpccloudsync.com/cloudsync/internal/qxhash"
)

type node struct {
	id, parent, name string
	folder           bool
	data             []byte
	mtime            time.Time
	etag, ctag       string
	ver              int
	seq              int64 // change sequence when last changed
	deleted          bool
	hash             string
}

type session struct {
	parent, name, existing string
	size                   int64
	buf                    []byte
	got                    int64
	mtime                  time.Time
}

// Server is the fake. Its exported fields may be changed between requests.
type Server struct {
	mu       sync.Mutex
	nodes    map[string]*node
	rootID   string
	seq      int64
	sessions map[string]*session
	received int64 // upload session bytes received
	srv      *httptest.Server

	// Auth: device codes are approved after PendingPolls token polls (0 = at the first).
	PendingPolls  int
	polls         map[string]int
	tokens        map[string]bool // valid access tokens
	refresh       map[string]bool
	ExpiresIn     int
	DriveType     string
	UserName      string
	DocumentsName string // the Documents folder's name (default "Documents"; "Dokumente" in German)
	UserEmail     string
	// Hooks for tests.
	SessionLife time.Duration // how long an upload session lasts after it began, or after its last part (0 = a day)
	FailNext   map[string]int // request path prefix -> status to return once
	Throttle   time.Duration  // pause per 16 KB of file data sent or received (demos: transfers you can watch)
	Requests   []string       // "METHOD path" log
	DeclineAll bool
}

func New() *Server {
	s := &Server{nodes: map[string]*node{}, sessions: map[string]*session{}, polls: map[string]int{},
		tokens: map[string]bool{}, refresh: map[string]bool{}, ExpiresIn: 3600, DriveType: "personal",
		UserName: "Demo User", UserEmail: "demo@example.com", FailNext: map[string]int{}}
	s.rootID = "ROOT"
	s.nodes[s.rootID] = &node{id: s.rootID, folder: true, name: "root", mtime: time.Now(), etag: "\"r1\"", ctag: "\"c1\""}
	return s
}

// Start serves the fake on a local address and returns its base URL (both the authority and Graph live under it).
func (s *Server) Start() string {
	s.srv = httptest.NewServer(s)
	return s.srv.URL
}

func (s *Server) Close() {
	if s.srv != nil {
		s.srv.Close()
	}
}

// URL of a running fake.
func (s *Server) URL() string { return s.srv.URL }

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return strings.ToUpper(hex.EncodeToString(b))
}

func (s *Server) touch(n *node) {
	s.seq++
	n.seq = s.seq
	n.ver++
	n.etag = fmt.Sprintf("\"%s,%d\"", n.id, n.ver)
	if !n.folder {
		h := qxhash.New()
		h.Write(n.data)
		n.hash = qxhash.Base64(h)
		n.ctag = fmt.Sprintf("\"c:%s,%d\"", n.id, n.ver)
	}
}

func (s *Server) childNamed(parent, name string) *node {
	for _, n := range s.nodes {
		if !n.deleted && n.parent == parent && strings.EqualFold(n.name, name) {
			return n
		}
	}
	return nil
}

func (s *Server) byPath(p string) *node {
	cur := s.nodes[s.rootID]
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		if seg == "" {
			continue
		}
		cur = s.childNamed(cur.id, seg)
		if cur == nil {
			return nil
		}
	}
	return cur
}

func (s *Server) mkdirs(p string) *node {
	cur := s.nodes[s.rootID]
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		if seg == "" {
			continue
		}
		next := s.childNamed(cur.id, seg)
		if next == nil {
			next = &node{id: newID(), parent: cur.id, name: seg, folder: true, mtime: time.Now()}
			s.nodes[next.id] = next
			s.touch(next)
		}
		cur = next
	}
	return cur
}

// ---- test helpers: changes "made elsewhere" ----

// Put creates or replaces a file at p (parents created).
func (s *Server) Put(p string, data []byte) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, name := path.Split(strings.Trim(p, "/"))
	parent := s.mkdirs(dir)
	n := s.childNamed(parent.id, name)
	if n == nil {
		n = &node{id: newID(), parent: parent.id, name: name}
		s.nodes[n.id] = n
	}
	n.data = append([]byte(nil), data...)
	n.mtime = time.Now().Truncate(time.Second)
	s.touch(n)
	return n.id
}

// Mkdir creates folders at p.
func (s *Server) Mkdir(p string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mkdirs(p).id
}

// Get returns the content of the file at p.
func (s *Server) Get(p string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.byPath(p)
	if n == nil || n.folder {
		return nil, false
	}
	return append([]byte(nil), n.data...), true
}

// Exists reports whether p exists.
func (s *Server) Exists(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byPath(p) != nil
}

// Remove deletes p (and everything under it).
func (s *Server) Remove(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.byPath(p); n != nil {
		s.deleteTree(n)
	}
}

// Rename moves p to newPath (the new parent must exist).
func (s *Server) Rename(p, newPath string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.byPath(p)
	dir, name := path.Split(strings.Trim(newPath, "/"))
	parent := s.mkdirs(dir)
	if n != nil {
		n.parent = parent.id
		n.name = name
		s.touch(n)
	}
}

// List returns every live path, sorted (folders end in "/").
func (s *Server) List() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, n := range s.nodes {
		if n.deleted || n.id == s.rootID {
			continue
		}
		p := s.pathOf(n)
		if n.folder {
			p += "/"
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func (s *Server) pathOf(n *node) string {
	var segs []string
	for cur := n; cur != nil && cur.id != s.rootID; cur = s.nodes[cur.parent] {
		segs = append([]string{cur.name}, segs...)
	}
	return "/" + strings.Join(segs, "/")
}

func (s *Server) deleteTree(n *node) {
	for _, c := range s.nodes {
		if c.parent == n.id && !c.deleted {
			s.deleteTree(c)
		}
	}
	n.deleted = true
	s.seq++
	n.seq = s.seq
}

// ---- HTTP ----

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.Requests = append(s.Requests, r.Method+" "+r.URL.Path)
	for pre, status := range s.FailNext {
		if strings.HasPrefix(r.URL.Path, pre) {
			delete(s.FailNext, pre)
			s.mu.Unlock()
			if status == 429 {
				w.Header().Set("Retry-After", "0")
			}
			writeErr(w, status, "injected", "injected failure")
			return
		}
	}
	s.mu.Unlock()
	switch {
	case strings.Contains(r.URL.Path, "/oauth2/v2.0/"):
		s.auth(w, r)
	case strings.HasPrefix(r.URL.Path, "/upload/"):
		s.uploadFragment(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1.0/"):
		if !s.authorized(r) {
			writeErr(w, 401, "InvalidAuthenticationToken", "bad token")
			return
		}
		s.graph(w, r, strings.TrimPrefix(r.URL.Path, "/v1.0"))
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

func (s *Server) auth(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Form.Get("client_id") == "" {
		writeJSON(w, 400, map[string]any{"error": "invalid_request", "error_description": "client_id missing"})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/devicecode") {
		dc := "dc-" + newID()
		s.polls[dc] = 0
		writeJSON(w, 200, map[string]any{"user_code": "MPC" + dc[3:9], "device_code": dc,
			"verification_uri": "https://microsoft.com/devicelogin", "expires_in": 900, "interval": 1,
			"message": "To sign in, use a web browser to open the page https://microsoft.com/devicelogin and enter the code."})
		return
	}
	issue := func() {
		at, rt := "at-"+newID(), "rt-"+newID()
		s.tokens[at] = true
		s.refresh[rt] = true
		writeJSON(w, 200, map[string]any{"access_token": at, "refresh_token": rt, "expires_in": s.ExpiresIn, "token_type": "Bearer"})
	}
	switch r.Form.Get("grant_type") {
	case "urn:ietf:params:oauth:grant-type:device_code":
		dc := r.Form.Get("device_code")
		n, ok := s.polls[dc]
		if !ok {
			writeJSON(w, 400, map[string]any{"error": "expired_token", "error_description": "unknown code"})
			return
		}
		if s.DeclineAll {
			writeJSON(w, 400, map[string]any{"error": "authorization_declined", "error_description": "declined"})
			return
		}
		if n < s.PendingPolls {
			s.polls[dc] = n + 1
			writeJSON(w, 400, map[string]any{"error": "authorization_pending", "error_description": "pending"})
			return
		}
		delete(s.polls, dc)
		issue()
	case "refresh_token":
		rt := r.Form.Get("refresh_token")
		if !s.refresh[rt] {
			writeJSON(w, 400, map[string]any{"error": "invalid_grant", "error_description": "AADSTS70000: refresh token revoked"})
			return
		}
		delete(s.refresh, rt)
		issue()
	default:
		writeJSON(w, 400, map[string]any{"error": "unsupported_grant_type"})
	}
}

// OpenUpload starts an upload session for parentPath/name and leaves it unfinished, like one cut off by a restart.
func (s *Server) OpenUpload(parentPath, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.byPath(parentPath)
	s.sessions[newID()] = &session{parent: p.id, name: name}
}

// Sessions counts the upload sessions still open.
func (s *Server) Sessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// SetThrottle changes Throttle while requests may be running.
func (s *Server) SetThrottle(d time.Duration) {
	s.mu.Lock()
	s.Throttle = d
	s.mu.Unlock()
}

func (s *Server) throttle() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Throttle
}

// Received is the number of bytes sent to upload sessions so far.
func (s *Server) Received() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.received
}

// ExpireUploads ends every unfinished upload session, as OneDrive does when they time out.
func (s *Server) ExpireUploads() {
	s.mu.Lock()
	s.sessions = map[string]*session{}
	s.mu.Unlock()
}

// Approve lets pending device-code sign-ins finish at their next poll.
func (s *Server) Approve() {
	s.mu.Lock()
	s.PendingPolls = 0
	s.mu.Unlock()
}

// Expire makes every access token invalid (as if they timed out), so clients must refresh.
func (s *Server) Expire() {
	s.mu.Lock()
	s.tokens = map[string]bool{}
	s.mu.Unlock()
}

// RevokeAll invalidates every refresh token too, as a password change does: the next refresh gets invalid_grant.
func (s *Server) RevokeAll() {
	s.mu.Lock()
	s.tokens, s.refresh = map[string]bool{}, map[string]bool{}
	s.mu.Unlock()
}

func (s *Server) authorized(r *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
}

func (s *Server) itemJSON(n *node) map[string]any {
	m := map[string]any{"id": n.id, "name": n.name, "eTag": n.etag, "cTag": n.ctag,
		"lastModifiedDateTime": n.mtime.UTC().Format(time.RFC3339),
		"fileSystemInfo":       map[string]any{"lastModifiedDateTime": n.mtime.UTC().Format(time.RFC3339)}}
	if n.id == s.rootID {
		m["root"] = map[string]any{}
		m["folder"] = map[string]any{"childCount": 0}
		return m
	}
	m["parentReference"] = map[string]any{"id": n.parent, "driveId": "DRIVE"}
	if n.deleted {
		m["deleted"] = map[string]any{"state": "deleted"}
		return m
	}
	if n.folder {
		m["folder"] = map[string]any{"childCount": 0}
	} else {
		m["size"] = len(n.data)
		m["file"] = map[string]any{"hashes": map[string]any{"quickXorHash": n.hash}}
	}
	return m
}

func (s *Server) graph(w http.ResponseWriter, r *http.Request, p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case p == "/me":
		writeJSON(w, 200, map[string]any{"id": "U1", "displayName": s.UserName, "mail": s.UserEmail})
	case p == "/me/drive":
		used := int64(0)
		for _, n := range s.nodes {
			if !n.deleted {
				used += int64(len(n.data))
			}
		}
		writeJSON(w, 200, map[string]any{"id": "DRIVE", "driveType": s.DriveType,
			"quota": map[string]any{"used": used, "total": int64(5) << 30}})
	case p == "/me/drive/root/delta":
		s.delta(w, r)
	case p == "/me/drive/root":
		writeJSON(w, 200, s.itemJSON(s.nodes[s.rootID]))
	case p == "/me/drive/special/documents": // made if missing, named in the account's language
		name := s.DocumentsName
		if name == "" {
			name = "Documents"
		}
		writeJSON(w, 200, s.itemJSON(s.mkdirs(name)))
	case strings.HasPrefix(p, "/me/drive/root:/"):
		rest := strings.TrimPrefix(p, "/me/drive/root:/")
		rest = strings.TrimSuffix(rest, ":")
		n := s.byPath(rest)
		if n == nil {
			writeErr(w, 404, "itemNotFound", "not found")
			return
		}
		writeJSON(w, 200, s.itemJSON(n))
	case strings.HasPrefix(p, "/me/drive/items/"):
		s.items(w, r, strings.TrimPrefix(p, "/me/drive/items/"))
	default:
		writeErr(w, 404, "notFound", p)
	}
}

func (s *Server) delta(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	base := "http://" + r.Host + "/v1.0/me/drive/root/delta"
	if q.Get("token") == "latest" {
		writeJSON(w, 200, map[string]any{"value": []any{}, "@odata.deltaLink": base + "?token=" + strconv.FormatInt(s.seq, 10)})
		return
	}
	since := int64(0)
	if t := q.Get("token"); t != "" {
		v, err := strconv.ParseInt(t, 10, 64)
		if err != nil || v > s.seq || t == "gone" {
			writeErr(w, 410, "resyncRequired", "resync")
			return
		}
		since = v
	}
	var changed []*node
	for _, n := range s.nodes {
		if n.seq > since && (since > 0 || !n.deleted) {
			changed = append(changed, n)
		}
	}
	// parents before children, then by sequence
	depth := func(n *node) int {
		d := 0
		for cur := n; cur.id != s.rootID; cur = s.nodes[cur.parent] {
			d++
			if s.nodes[cur.parent] == nil {
				break
			}
		}
		return d
	}
	sort.Slice(changed, func(i, j int) bool {
		di, dj := depth(changed[i]), depth(changed[j])
		if di != dj {
			return di < dj
		}
		return changed[i].seq < changed[j].seq
	})
	var vals []any
	for _, n := range changed {
		vals = append(vals, s.itemJSON(n))
	}
	if vals == nil {
		vals = []any{}
	}
	writeJSON(w, 200, map[string]any{"value": vals, "@odata.deltaLink": base + "?token=" + strconv.FormatInt(s.seq, 10)})
}

func (s *Server) items(w http.ResponseWriter, r *http.Request, rest string) {
	// forms: {id}, {id}/children, {id}/content, {id}/createUploadSession, {parent}:/{name}:/content, {parent}:/{name}:/createUploadSession
	if i := strings.Index(rest, ":/"); i >= 0 {
		parentID := rest[:i]
		tail := rest[i+2:]
		j := strings.LastIndex(tail, ":/")
		if j < 0 {
			writeErr(w, 400, "invalidRequest", "bad path")
			return
		}
		name, _ := url.PathUnescape(tail[:j])
		op := tail[j+2:]
		parent := s.nodes[parentID]
		if parent == nil || parent.deleted || !parent.folder {
			writeErr(w, 404, "itemNotFound", "parent")
			return
		}
		existing := s.childNamed(parentID, name)
		switch {
		case op == "content" && r.Method == "PUT":
			if existing != nil && r.URL.Query().Get("@microsoft.graph.conflictBehavior") == "fail" {
				writeErr(w, 409, "nameAlreadyExists", "exists")
				return
			}
			data, err := io.ReadAll(r.Body)
			if err != nil { // like OneDrive, it doesn't keep half a file
				writeErr(w, 400, "invalidRequest", "incomplete")
				return
			}
			n := existing
			if n == nil {
				n = &node{id: newID(), parent: parentID, name: name}
				s.nodes[n.id] = n
			}
			n.data = data
			n.mtime = time.Now().Truncate(time.Second)
			s.touch(n)
			writeJSON(w, 201, s.itemJSON(n))
		case op == "createUploadSession" && r.Method == "POST":
			s.newSession(w, r, parentID, name, "")
		default:
			writeErr(w, 400, "invalidRequest", op)
		}
		return
	}
	parts := strings.SplitN(rest, "/", 2)
	id := parts[0]
	n := s.nodes[id]
	if n == nil || n.deleted {
		writeErr(w, 404, "itemNotFound", "no item "+id)
		return
	}
	op := ""
	if len(parts) == 2 {
		op = parts[1]
	}
	ifMatch := r.Header.Get("If-Match")
	if ifMatch != "" && ifMatch != n.etag && ifMatch != n.ctag {
		writeErr(w, 412, "preconditionFailed", "etag")
		return
	}
	switch {
	case op == "" && r.Method == "GET":
		writeJSON(w, 200, s.itemJSON(n))
	case op == "children" && r.Method == "GET":
		var kids []*node
		for _, c := range s.nodes {
			if c.parent == id && !c.deleted {
				kids = append(kids, c)
			}
		}
		sort.Slice(kids, func(i, j int) bool { return kids[i].name < kids[j].name })
		// two pages when big, to exercise nextLink
		start := 0
		if t := r.URL.Query().Get("skip"); t != "" {
			start, _ = strconv.Atoi(t)
		}
		end := len(kids)
		next := ""
		if end-start > 50 {
			end = start + 50
			next = fmt.Sprintf("http://%s/v1.0/me/drive/items/%s/children?skip=%d", r.Host, id, end)
		}
		var vals []any
		for _, c := range kids[start:end] {
			vals = append(vals, s.itemJSON(c))
		}
		if vals == nil {
			vals = []any{}
		}
		out := map[string]any{"value": vals}
		if next != "" {
			out["@odata.nextLink"] = next
		}
		writeJSON(w, 200, out)
	case op == "children" && r.Method == "POST":
		var body struct {
			Name string `json:"name"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if s.childNamed(id, body.Name) != nil {
			writeErr(w, 409, "nameAlreadyExists", "exists")
			return
		}
		c := &node{id: newID(), parent: id, name: body.Name, folder: true, mtime: time.Now()}
		s.nodes[c.id] = c
		s.touch(c)
		writeJSON(w, 201, s.itemJSON(c))
	case op == "content" && r.Method == "GET":
		data := n.data
		status := 200
		if rg := r.Header.Get("Range"); strings.HasPrefix(rg, "bytes=") {
			from, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			if from > len(data) {
				from = len(data)
			}
			data = data[from:]
			status = 206
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(status)
		if t := s.Throttle; t > 0 { // s.mu is held here
			s.mu.Unlock()
			for len(data) > 0 {
				n := min(16<<10, len(data))
				w.Write(data[:n])
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				data = data[n:]
				time.Sleep(t)
			}
			s.mu.Lock()
			return
		}
		w.Write(data)
	case op == "content" && r.Method == "PUT":
		data, err := io.ReadAll(r.Body)
		if err != nil {
			writeErr(w, 400, "invalidRequest", "incomplete")
			return
		}
		n.data = data
		n.mtime = time.Now().Truncate(time.Second)
		s.touch(n)
		writeJSON(w, 200, s.itemJSON(n))
	case op == "createUploadSession" && r.Method == "POST":
		s.newSession(w, r, n.parent, n.name, n.id)
	case op == "" && r.Method == "PATCH":
		var body struct {
			Name   string `json:"name"`
			Parent *struct {
				ID string `json:"id"`
			} `json:"parentReference"`
			FS *struct {
				LastModifiedDateTime time.Time `json:"lastModifiedDateTime"`
			} `json:"fileSystemInfo"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		newParent, newName := n.parent, n.name
		if body.Parent != nil && body.Parent.ID != "" {
			newParent = body.Parent.ID
		}
		if body.Name != "" {
			newName = body.Name
		}
		if newParent != n.parent || newName != n.name {
			if p := s.nodes[newParent]; p == nil || p.deleted {
				writeErr(w, 404, "itemNotFound", "parent")
				return
			}
			if c := s.childNamed(newParent, newName); c != nil && c != n {
				writeErr(w, 409, "nameAlreadyExists", "exists")
				return
			}
		}
		n.parent, n.name = newParent, newName
		if body.FS != nil {
			n.mtime = body.FS.LastModifiedDateTime
		} else {
			n.mtime = time.Now() // as OneDrive does, also for a new name only
		}
		s.touch(n)
		writeJSON(w, 200, s.itemJSON(n))
	case op == "" && r.Method == "DELETE":
		s.deleteTree(n)
		w.WriteHeader(204)
	default:
		writeErr(w, 400, "invalidRequest", r.Method+" "+op)
	}
}

func (s *Server) newSession(w http.ResponseWriter, r *http.Request, parent, name, existing string) {
	var body struct {
		Item struct {
			Behavior string `json:"@microsoft.graph.conflictBehavior"`
			FS       *struct {
				LastModifiedDateTime time.Time `json:"lastModifiedDateTime"`
			} `json:"fileSystemInfo"`
		} `json:"item"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	if existing == "" && body.Item.Behavior == "fail" && s.childNamed(parent, name) != nil {
		writeErr(w, 409, "nameAlreadyExists", "exists")
		return
	}
	for _, o := range s.sessions { // like OneDrive, an unfinished upload holds its name until it's cancelled or expires
		if existing == "" && o.existing == "" && o.parent == parent && strings.EqualFold(o.name, name) {
			writeErr(w, 409, "nameAlreadyExists", "A file with the same name is currently being uploaded. Change the filename and try to save again.")
			return
		}
	}
	sid := newID()
	ss := &session{parent: parent, name: name, existing: existing}
	if body.Item.FS != nil {
		ss.mtime = body.Item.FS.LastModifiedDateTime
	}
	s.sessions[sid] = ss
	writeJSON(w, 200, map[string]any{"uploadUrl": "http://" + r.Host + "/upload/" + sid, "expirationDateTime": s.sessionEnd()})
}

func (s *Server) sessionEnd() string {
	life := s.SessionLife
	if life == 0 {
		life = 24 * time.Hour
	}
	return time.Now().Add(life).UTC().Format(time.RFC3339Nano)
}

func (s *Server) uploadFragment(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if t := s.throttle(); t > 0 {
		time.Sleep(t * time.Duration(len(body)/(16<<10)+1))
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	s.mu.Lock()
	defer s.mu.Unlock()
	sid := strings.TrimPrefix(r.URL.Path, "/upload/")
	ss := s.sessions[sid]
	if ss == nil {
		writeErr(w, 404, "itemNotFound", "session")
		return
	}
	if r.Method == "DELETE" {
		delete(s.sessions, sid)
		w.WriteHeader(204)
		return
	}
	if r.Method == "GET" { // where an unfinished upload carries on
		writeJSON(w, 200, map[string]any{"nextExpectedRanges": []string{fmt.Sprintf("%d-", ss.got)},
			"expirationDateTime": s.sessionEnd()})
		return
	}
	if r.Header.Get("Authorization") != "" {
		writeErr(w, 400, "invalidRequest", "upload fragments take no Authorization header")
		return
	}
	var from, to, total int64
	if _, err := fmt.Sscanf(r.Header.Get("Content-Range"), "bytes %d-%d/%d", &from, &to, &total); err != nil {
		writeErr(w, 400, "invalidRange", "content-range")
		return
	}
	if from != ss.got {
		writeErr(w, 416, "invalidRange", "unexpected offset")
		return
	}
	data, _ := io.ReadAll(r.Body)
	if int64(len(data)) != to-from+1 {
		writeErr(w, 400, "invalidRange", "length")
		return
	}
	s.received += int64(len(data))
	ss.buf = append(ss.buf, data...)
	ss.got += int64(len(data))
	ss.size = total
	if ss.got < total {
		writeJSON(w, 202, map[string]any{"nextExpectedRanges": []string{fmt.Sprintf("%d-", ss.got)}, "expirationDateTime": s.sessionEnd()})
		return
	}
	delete(s.sessions, sid)
	var n *node
	if ss.existing != "" {
		n = s.nodes[ss.existing]
	} else if c := s.childNamed(ss.parent, ss.name); c != nil {
		writeErr(w, 409, "nameAlreadyExists", "exists")
		return
	}
	if n == nil {
		n = &node{id: newID(), parent: ss.parent, name: ss.name}
		s.nodes[n.id] = n
	}
	n.data = ss.buf
	n.mtime = time.Now().Truncate(time.Second)
	if !ss.mtime.IsZero() {
		n.mtime = ss.mtime
	}
	s.touch(n)
	writeJSON(w, 201, s.itemJSON(n))
}
