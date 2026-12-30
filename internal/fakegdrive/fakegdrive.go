// Package fakegdrive is an in-memory stand-in for Google's device sign-in and the parts of the Drive API v3 that
// MPC Cloud Sync uses, for tests and the demo.
package fakegdrive

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const folderMime = "application/vnd.google-apps.folder"

type node struct {
	id, name, mime string
	parent         string
	data           []byte
	version        int64
	modified       time.Time
	trashed        bool
	unseen         bool // someone else added it, so the app can't see it
}

type session struct {
	update string // file id, or "" for a new file
	meta   map[string]any
	size   int64
	buf    []byte
}

// Server is the fake. Its exported fields may be set before Start.
type Server struct {
	srv *httptest.Server

	mu       sync.Mutex
	nodes    map[string]*node
	seq      int64            // change counter
	changed  map[string]int64 // file id -> seq of its latest change
	nextID   int
	tokens   map[string]bool
	refresh  map[string]bool
	devices  map[string]int // device code -> polls left before approval
	sessions map[string]*session
	gen      int
	uploads  int // upload requests started
	received int64

	PendingPolls int // polls answered "authorization_pending" before a device code is approved (default 0)
	Declined     bool
	NoDrive      bool   // the person left the Google Drive box unticked: tokens work, Drive calls get 403
	LastScope    string // the scope the last device code asked for
	NoScope      bool   // token replies leave "scope" out
	noDriveTok   map[string]bool
	Email, Name  string
	Requests     []string // "METHOD path" of every API call, for assertions
}

func New() *Server {
	s := &Server{nodes: map[string]*node{}, changed: map[string]int64{}, tokens: map[string]bool{}, refresh: map[string]bool{},
		devices: map[string]int{}, sessions: map[string]*session{}, noDriveTok: map[string]bool{}, Email: "musician@gmail.com", Name: "Test Musician"}
	s.nodes["root-id"] = &node{id: "root-id", name: "My Drive", mime: folderMime, version: 1, modified: time.Now()}
	return s
}

func (s *Server) Start() {
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
}

func (s *Server) Close() { s.srv.Close() }

// URL is the base for both the sign-in endpoints (URL()+"/device/code", URL()+"/token") and the API.
func (s *Server) URL() string { return s.srv.URL }

// Expire invalidates every access token (the next API call gets 401 and refreshes).
func (s *Server) Expire() {
	s.mu.Lock()
	s.tokens = map[string]bool{}
	s.mu.Unlock()
}

// RevokeAll invalidates every refresh token too (the user removed the app's access).
func (s *Server) RevokeAll() {
	s.mu.Lock()
	s.tokens, s.refresh = map[string]bool{}, map[string]bool{}
	s.mu.Unlock()
}

// ---- test helpers (paths are "/A/B" from My Drive) ----

func (s *Server) lookup(p string) *node {
	cur := s.nodes["root-id"]
	for _, part := range strings.Split(strings.Trim(p, "/"), "/") {
		if part == "" {
			continue
		}
		var next *node
		for _, n := range s.nodes {
			if n.parent == cur.id && n.name == part && !n.trashed {
				next = n
				break
			}
		}
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

// Get returns a file's content.
func (s *Server) Get(p string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.lookup(p)
	if n == nil || n.mime == folderMime {
		return nil, false
	}
	return append([]byte(nil), n.data...), true
}

// Exists reports whether a file or folder is at p (not in the trash).
func (s *Server) Exists(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookup(p) != nil
}

// Put writes a file at p, as if from another device (folders are made as needed).
func (s *Server) Put(p string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, name := p[:strings.LastIndexByte(p, '/')], p[strings.LastIndexByte(p, '/')+1:]
	parent := s.mkdirs(dir)
	if n := s.lookup(p); n != nil {
		n.data, n.modified = append([]byte(nil), data...), time.Now()
		s.touch(n)
		return
	}
	n := &node{id: s.newID(), name: name, mime: "application/octet-stream", parent: parent.id, data: append([]byte(nil), data...), modified: time.Now()}
	s.nodes[n.id] = n
	s.touch(n)
}

// Trash moves p to the trash, as if from another device.
func (s *Server) Trash(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.lookup(p); n != nil {
		n.trashed = true
		s.touch(n)
	}
}

// PutUnseen is Put for a file that the app can't see, because it didn't add it.
func (s *Server) PutUnseen(p string, data []byte) {
	s.Put(p, data)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lookup(p).unseen = true
}

// List names a folder's children (sorted).
func (s *Server) List(p string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.lookup(p)
	var out []string
	for _, n := range s.nodes {
		if d != nil && n.parent == d.id && !n.trashed {
			out = append(out, n.name)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) mkdirs(p string) *node {
	cur := s.nodes["root-id"]
	for _, part := range strings.Split(strings.Trim(p, "/"), "/") {
		if part == "" {
			continue
		}
		var next *node
		for _, n := range s.nodes {
			if n.parent == cur.id && n.name == part && !n.trashed {
				next = n
			}
		}
		if next == nil {
			next = &node{id: s.newID(), name: part, mime: folderMime, parent: cur.id, modified: time.Now()}
			s.nodes[next.id] = next
			s.touch(next)
		}
		cur = next
	}
	return cur
}

func (s *Server) newID() string {
	s.nextID++
	return fmt.Sprintf("f%05d", s.nextID)
}

func (s *Server) touch(n *node) {
	n.version++
	s.seq++
	s.changed[n.id] = s.seq
}

// ---- wire ----

func (n *node) json() map[string]any {
	m := map[string]any{"id": n.id, "name": n.name, "mimeType": n.mime, "version": strconv.FormatInt(n.version, 10),
		"modifiedTime": n.modified.UTC().Format(time.RFC3339Nano), "trashed": n.trashed}
	if n.parent != "" {
		m["parents"] = []string{n.parent}
	}
	if n.mime != folderMime {
		sum := md5.Sum(n.data)
		m["md5Checksum"] = hex.EncodeToString(sum[:])
		m["size"] = strconv.Itoa(len(n.data))
	}
	return m
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func apiErr(w http.ResponseWriter, code int, reason, msg string) {
	writeJSON(w, code, map[string]any{"error": map[string]any{"code": code, "message": msg, "errors": []map[string]any{{"reason": reason}}}})
}

func oauthErr(w http.ResponseWriter, code int, e string) {
	writeJSON(w, code, map[string]any{"error": e, "error_description": e})
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/device/code":
		s.deviceCode(w, r)
		return
	case r.URL.Path == "/token":
		s.token(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/upload/session/"):
		s.sessionPut(w, r)
		return
	}
	s.mu.Lock()
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	ok, noDrive := s.tokens[tok], s.noDriveTok[tok]
	s.Requests = append(s.Requests, r.Method+" "+r.URL.Path)
	s.mu.Unlock()
	if !ok {
		apiErr(w, 401, "authError", "Invalid Credentials")
		return
	}
	if noDrive {
		apiErr(w, 403, "insufficientPermissions", "Request had insufficient authentication scopes.")
		return
	}
	p := r.URL.Path
	switch {
	case p == "/drive/v3/about":
		s.mu.Lock()
		used := 0
		for _, n := range s.nodes {
			used += len(n.data)
		}
		s.mu.Unlock()
		writeJSON(w, 200, map[string]any{"user": map[string]any{"displayName": s.Name, "emailAddress": s.Email, "permissionId": "perm-1"},
			"storageQuota": map[string]any{"limit": "16106127360", "usage": strconv.Itoa(used)}})
	case p == "/drive/v3/changes/startPageToken":
		s.mu.Lock()
		tok := strconv.FormatInt(s.seq+1, 10)
		s.mu.Unlock()
		writeJSON(w, 200, map[string]any{"startPageToken": tok})
	case p == "/drive/v3/changes":
		s.changes(w, r)
	case p == "/drive/v3/files" && r.Method == "GET":
		s.list(w, r)
	case p == "/drive/v3/files" && r.Method == "POST":
		s.create(w, r)
	case strings.HasPrefix(p, "/drive/v3/files/"):
		s.file(w, r, strings.TrimPrefix(p, "/drive/v3/files/"))
	case strings.HasPrefix(p, "/upload/drive/v3/files"):
		s.upload(w, r, strings.TrimPrefix(strings.TrimPrefix(p, "/upload/drive/v3/files"), "/"))
	default:
		apiErr(w, 404, "notFound", "no route "+p)
	}
}

// ---- sign-in ----

func (s *Server) deviceCode(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	if r.Form.Get("client_id") == "" || !strings.Contains(r.Form.Get("scope"), "drive.file") {
		oauthErr(w, 400, "invalid_request")
		return
	}
	s.mu.Lock()
	s.LastScope = r.Form.Get("scope")
	s.gen++
	dc := fmt.Sprintf("dev-%d", s.gen)
	s.devices[dc] = s.PendingPolls
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"device_code": dc, "user_code": "KNM-CYD-MQW", "verification_url": "https://www.google.com/device",
		"expires_in": 1800, "interval": 1})
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	if r.Form.Get("client_secret") == "" {
		oauthErr(w, 401, "invalid_client")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.Form.Get("grant_type") {
	case "urn:ietf:params:oauth:grant-type:device_code":
		left, ok := s.devices[r.Form.Get("device_code")]
		switch {
		case !ok:
			oauthErr(w, 400, "invalid_grant")
			return
		case s.Declined:
			oauthErr(w, 403, "access_denied")
			return
		case left > 0:
			s.devices[r.Form.Get("device_code")] = left - 1
			oauthErr(w, 428, "authorization_pending")
			return
		}
		delete(s.devices, r.Form.Get("device_code"))
		s.gen++
		at, rt := fmt.Sprintf("gtok-%d", s.gen), fmt.Sprintf("grt-%d", s.gen)
		s.tokens[at], s.refresh[rt] = true, true
		granted := s.LastScope
		if s.NoDrive {
			s.noDriveTok[at], s.noDriveTok[rt] = true, true
			granted = strings.TrimSpace(strings.ReplaceAll(granted, "https://www.googleapis.com/auth/drive.file", ""))
		}
		reply := map[string]any{"access_token": at, "refresh_token": rt, "expires_in": 3599, "token_type": "Bearer", "scope": granted}
		if s.NoScope {
			delete(reply, "scope")
		}
		writeJSON(w, 200, reply)
	case "refresh_token":
		if !s.refresh[r.Form.Get("refresh_token")] {
			oauthErr(w, 400, "invalid_grant")
			return
		}
		s.gen++
		at := fmt.Sprintf("gtok-%d", s.gen)
		s.tokens[at] = true
		s.noDriveTok[at] = s.noDriveTok[r.Form.Get("refresh_token")]
		// Google keeps the refresh token: no new one in the reply
		writeJSON(w, 200, map[string]any{"access_token": at, "expires_in": 3599, "token_type": "Bearer"})
	default:
		oauthErr(w, 400, "unsupported_grant_type")
	}
}

// ---- files ----

var (
	reParent = regexp.MustCompile(`'((?:[^'\\]|\\.)*)' in parents`)
	reName   = regexp.MustCompile(`name\s*=\s*'((?:[^'\\]|\\.)*)'`)
)

func unq(s string) string { return strings.NewReplacer(`\'`, `'`, `\\`, `\`).Replace(s) }

// resolve finds a file by the ID a request names ("root" is My Drive).
func (s *Server) resolve(id string) *node {
	if id == "root" {
		return s.nodes["root-id"]
	}
	return s.nodes[id]
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	m := reParent.FindStringSubmatch(q)
	if m == nil {
		apiErr(w, 400, "invalid", "only 'x' in parents queries are supported")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	parent := s.resolve(unq(m[1]))
	if parent == nil {
		apiErr(w, 404, "notFound", "File not found: "+unq(m[1])+".")
		return
	}
	name, byName := "", false
	if nm := reName.FindStringSubmatch(q); nm != nil {
		name, byName = unq(nm[1]), true
	}
	var files []map[string]any
	var ids []string
	for id, n := range s.nodes {
		if n.parent == parent.id && !(strings.Contains(q, "trashed=false") && n.trashed) && (!byName || n.name == name) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	// two per page, to exercise paging
	start := 0
	if pt := r.URL.Query().Get("pageToken"); pt != "" {
		start, _ = strconv.Atoi(pt)
	}
	end := min(start+2, len(ids))
	for _, id := range ids[start:end] {
		files = append(files, s.nodes[id].json())
	}
	out := map[string]any{"files": files}
	if end < len(ids) {
		out["nextPageToken"] = strconv.Itoa(end)
	}
	writeJSON(w, 200, out)
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var meta map[string]any
	json.NewDecoder(r.Body).Decode(&meta)
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.newNode(meta, nil)
	if err != "" {
		apiErr(w, 404, "notFound", err)
		return
	}
	writeJSON(w, 200, n.json())
}

func (s *Server) newNode(meta map[string]any, data []byte) (*node, string) {
	parent := "root-id"
	if ps, ok := meta["parents"].([]any); ok && len(ps) > 0 {
		p := s.resolve(ps[0].(string))
		if p == nil || p.mime != folderMime {
			return nil, "parent not found"
		}
		parent = p.id
	}
	name, _ := meta["name"].(string)
	mt, _ := meta["mimeType"].(string)
	if mt == "" {
		mt = "application/octet-stream"
	}
	n := &node{id: s.newID(), name: name, mime: mt, parent: parent, data: data, modified: time.Now()}
	if t, ok := meta["modifiedTime"].(string); ok {
		if tt, err := time.Parse(time.RFC3339Nano, t); err == nil {
			n.modified = tt
		}
	}
	s.nodes[n.id] = n
	s.touch(n)
	return n, ""
}

func (s *Server) file(w http.ResponseWriter, r *http.Request, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.resolve(id)
	if n != nil && n.id == "root-id" { // as with drive.file: My Drive can be listed and filled, never read or changed
		n, id = nil, "root-id."
	}
	if n == nil {
		apiErr(w, 404, "notFound", "File not found: "+id)
		return
	}
	switch r.Method {
	case "GET":
		if r.URL.Query().Get("alt") != "media" {
			writeJSON(w, 200, n.json())
			return
		}
		data := n.data
		if rg := r.Header.Get("Range"); strings.HasPrefix(rg, "bytes=") {
			from, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			if from > len(data) {
				from = len(data)
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(data)-1, len(data)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(data[from:])
			return
		}
		w.Write(data)
	case "PATCH":
		var meta map[string]any
		json.NewDecoder(r.Body).Decode(&meta)
		q := r.URL.Query()
		if add := q.Get("addParents"); add != "" {
			p := s.resolve(add)
			if p == nil {
				apiErr(w, 404, "notFound", "parent not found")
				return
			}
			if rp := s.resolve(q.Get("removeParents")); rp == nil || rp.id != n.parent {
				apiErr(w, 400, "invalid", "removeParents must be the current parent")
				return
			}
			n.parent = p.id
		}
		if nm, ok := meta["name"].(string); ok {
			n.name = nm
		}
		if t, ok := meta["trashed"].(bool); ok {
			for _, k := range s.nodes {
				if t && k.parent == n.id && k.unseen && !k.trashed {
					apiErr(w, 403, "appNotAuthorizedToChild", "The user has not granted the app write access to the child file")
					return
				}
			}
			n.trashed = t
		}
		n.modified = time.Now()
		if t, err := time.Parse(time.RFC3339Nano, fmt.Sprint(meta["modifiedTime"])); err == nil {
			n.modified = t
		}
		s.touch(n)
		writeJSON(w, 200, n.json())
	default:
		apiErr(w, 405, "invalid", "method")
	}
}

// Uploads counts the upload requests the server has had.
func (s *Server) Uploads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.uploads
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request, id string) {
	s.mu.Lock()
	s.uploads++
	s.mu.Unlock()
	switch r.URL.Query().Get("uploadType") {
	case "multipart":
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			apiErr(w, 400, "invalid", "content type")
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		part, err := mr.NextPart()
		if err != nil {
			apiErr(w, 400, "invalid", "no metadata part")
			return
		}
		var meta map[string]any
		json.NewDecoder(part).Decode(&meta)
		part, err = mr.NextPart()
		if err != nil {
			apiErr(w, 400, "invalid", "no media part")
			return
		}
		data, err := io.ReadAll(part)
		if err != nil { // like Google Drive, it doesn't keep half a file
			apiErr(w, 400, "invalid", "incomplete")
			return
		}
		s.finish(w, id, meta, data)
	case "resumable":
		var meta map[string]any
		json.NewDecoder(r.Body).Decode(&meta)
		size, _ := strconv.ParseInt(r.Header.Get("X-Upload-Content-Length"), 10, 64)
		s.mu.Lock()
		s.gen++
		sid := fmt.Sprintf("s%d", s.gen)
		s.sessions[sid] = &session{update: id, meta: meta, size: size}
		s.mu.Unlock()
		w.Header().Set("Location", s.srv.URL+"/upload/session/"+sid)
		w.WriteHeader(200)
	default:
		apiErr(w, 400, "invalid", "uploadType")
	}
}

func (s *Server) finish(w http.ResponseWriter, id string, meta map[string]any, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" {
		n, err := s.newNode(meta, data)
		if err != "" {
			apiErr(w, 404, "notFound", err)
			return
		}
		writeJSON(w, 200, n.json())
		s.touch(n) // as Drive does: the version goes up again on its own soon after an upload
		return
	}
	n := s.resolve(id)
	if n == nil {
		apiErr(w, 404, "notFound", "File not found: "+id)
		return
	}
	n.data = data
	n.modified = time.Now()
	if t, ok := meta["modifiedTime"].(string); ok {
		if tt, err := time.Parse(time.RFC3339Nano, t); err == nil {
			n.modified = tt
		}
	}
	s.touch(n)
	writeJSON(w, 200, n.json())
	s.touch(n)
}

func (s *Server) sessionPut(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimPrefix(r.URL.Path, "/upload/session/")
	s.mu.Lock()
	ss := s.sessions[sid]
	if ss != nil && r.Method == "DELETE" { // Drive answers a cancelled upload with 499
		delete(s.sessions, sid)
		s.mu.Unlock()
		w.WriteHeader(499)
		return
	}
	s.mu.Unlock()
	if ss == nil {
		apiErr(w, 404, "notFound", "no such upload")
		return
	}
	cr := r.Header.Get("Content-Range")
	if strings.HasPrefix(cr, "bytes */") && cr != "bytes */0" { // how much do you have?
		s.mu.Lock()
		have := len(ss.buf)
		s.mu.Unlock()
		if have > 0 {
			w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", have-1))
		}
		w.WriteHeader(308)
		return
	}
	var from, to, total int64
	if _, err := fmt.Sscanf(cr, "bytes %d-%d/%d", &from, &to, &total); err != nil && cr != "bytes */0" {
		apiErr(w, 400, "invalid", "Content-Range")
		return
	}
	data, err := io.ReadAll(r.Body)
	if cr != "bytes */0" && (err != nil || int64(len(data)) != to-from+1) {
		apiErr(w, 400, "invalid", "incomplete chunk")
		return
	}
	s.mu.Lock()
	if from != int64(len(ss.buf)) {
		s.mu.Unlock()
		apiErr(w, 400, "invalid", "chunk out of order")
		return
	}
	s.received += int64(len(data))
	ss.buf = append(ss.buf, data...)
	done := int64(len(ss.buf)) >= ss.size
	have := len(ss.buf)
	if done {
		delete(s.sessions, sid)
	}
	s.mu.Unlock()
	if !done {
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", have-1))
		w.WriteHeader(308)
		return
	}
	s.finish(w, ss.update, ss.meta, ss.buf)
}

// Received is the number of bytes sent to resumable uploads so far.
func (s *Server) Received() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.received
}

// Sessions counts the resumable uploads still open.
func (s *Server) Sessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

func (s *Server) changes(w http.ResponseWriter, r *http.Request) {
	from, err := strconv.ParseInt(r.URL.Query().Get("pageToken"), 10, 64)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || from < 1 || from > s.seq+1 {
		apiErr(w, 400, "invalid", "Invalid Value")
		return
	}
	type ch struct {
		seq int64
		id  string
	}
	var list []ch
	for id, sq := range s.changed {
		if sq >= from {
			list = append(list, ch{sq, id})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].seq < list[j].seq })
	var out []map[string]any
	for _, c := range list {
		n := s.nodes[c.id]
		if n == nil {
			out = append(out, map[string]any{"fileId": c.id, "removed": true})
			continue
		}
		out = append(out, map[string]any{"fileId": c.id, "removed": false, "file": n.json()})
	}
	writeJSON(w, 200, map[string]any{"changes": out, "newStartPageToken": strconv.FormatInt(s.seq+1, 10)})
}
