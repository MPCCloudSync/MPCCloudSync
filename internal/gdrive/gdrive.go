// Package gdrive implements cloud.Provider on the Google Drive API v3.
//
// MPC Cloud Sync signs in to Google with the device flow, which only allows the drive.file scope: the app sees the files
// and folders it created itself, and nothing else in the user's Drive. That is enough for MPC folders (backed up and
// cloud-backed), which live under MPCCloudSync/<device>/ in the user's Drive.
//
// With drive.file, My Drive itself can't be read: GET files/root (or its real ID) answers "File not found", though
// listing its children and creating files in it work, and files list its real ID as their parent. So RootItem asks
// Google nothing and calls My Drive "root", the name Drive accepts anywhere a file ID goes.
//
// Drive differs from OneDrive in ways the sync engine doesn't see: names aren't unique in a folder (Mkdir, Upload and
// Move check first and report cloud.ErrConflict, like OneDrive's conflictBehavior=fail), there are no If-Match
// preconditions (what the file has now is compared first), and deletes go to the trash.
//
// Drive raises a file's version number on its own a few seconds after an upload, so the number can't tell whether
// someone changed the file. A file's ETag here is its content's fingerprint instead.
package gdrive

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/netclient"
)

// TokenSource is what the client needs from msauth.Source.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
	Invalidate()
}

const folderMime = "application/vnd.google-apps.folder"

// Client talks to one signed-in user's Drive.
type Client struct {
	Base   string // default https://www.googleapis.com (…/drive/v3 and …/upload/drive/v3)
	Tokens TokenSource
	HTTP   *http.Client
	Bulk   *http.Client

	SmallUpload int64 // largest file sent in one multipart request (default 5 MiB)
	// Uploads keeps unfinished resumable uploads so they carry on after a restart instead of starting over.
	Uploads *cloud.Uploads
	Link    *cloud.Link // if set, is told whether requests are answered
	Chunk   int64       // resumable upload chunk (a multiple of 256 KiB; default 8 MiB)
	Retries int
	Sleep   func(ctx context.Context, d time.Duration) error
}

func New(tokens TokenSource) *Client { return &Client{Tokens: tokens} }

func (c *Client) Kind() string { return "gdrive" }

// HashFile is Drive's content hash: MD5, in hex.
func (c *Client) HashFile(r io.Reader) (string, error) { return MD5(r) }

func MD5(r io.Reader) (string, error) {
	h := md5.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// BadName reports names Drive refuses. Drive takes almost anything; empty names and "." / ".." make no sense.
func (c *Client) BadName(name string) bool {
	return name == "" || name == "." || name == ".." || strings.ContainsRune(name, 0)
}

// NameProblem says why Google Drive refuses a name, or "".
func (c *Client) NameProblem(name string) string {
	if c.BadName(name) {
		return "it has no usable name"
	}
	return ""
}

func (c *Client) base() string {
	if c.Base != "" {
		return strings.TrimRight(c.Base, "/")
	}
	return "https://www.googleapis.com"
}

func (c *Client) api() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return netclient.API(60 * time.Second)
}

func (c *Client) bulk() *http.Client {
	if c.Bulk != nil {
		return c.Bulk
	}
	return netclient.Bulk()
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ---- wire format ----

const fileFields = "id,name,mimeType,size,md5Checksum,version,modifiedTime,parents,trashed"

type file struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	MimeType     string    `json:"mimeType"`
	Size         string    `json:"size"` // int64 as a string
	MD5          string    `json:"md5Checksum"`
	Version      string    `json:"version"`
	ModifiedTime time.Time `json:"modifiedTime"`
	Parents      []string  `json:"parents"`
	Trashed      bool      `json:"trashed"`
}

func (f file) item() cloud.Item {
	it := cloud.Item{ID: f.ID, Name: f.Name, Folder: f.MimeType == folderMime, ModTime: f.ModifiedTime,
		ETag: f.Version, CTag: f.MD5, Hash: f.MD5, Deleted: f.Trashed}
	it.Size, _ = strconv.ParseInt(f.Size, 10, 64)
	if len(f.Parents) > 0 {
		it.ParentID = f.Parents[0]
	}
	if it.Folder {
		it.Hash, it.CTag = "", ""
	} else if f.MD5 != "" {
		it.ETag = md5Tag + f.MD5
	}
	return it
}

const md5Tag = "md5:"

// is reports whether f is still what ifMatch says. Lists saved by 1.4.4 and earlier have the version number.
func (f file) is(ifMatch string) bool {
	return ifMatch == "" || ifMatch == f.item().ETag || ifMatch == f.Version
}

type apiError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
		Status string `json:"status"`
	} `json:"error"`
}

// ---- requests ----

type request struct {
	method  string
	url     string // absolute, or relative to the API base
	body    any
	raw     io.ReadSeeker
	rawLen  int64
	headers map[string]string
	bulk    bool
	auth    bool
}

func backoff(attempt int) time.Duration {
	d := time.Second << uint(attempt)
	if d > 60*time.Second {
		d = 60 * time.Second
	}
	return d
}

func readError(resp *http.Response) *cloud.HTTPError {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var ae apiError
	_ = json.Unmarshal(b, &ae)
	msg, code := ae.Error.Message, ""
	if len(ae.Error.Errors) > 0 {
		code = ae.Error.Errors[0].Reason
	}
	if msg == "" {
		msg = strings.TrimSpace(string(b))
		if len(msg) > 200 {
			msg = msg[:200]
		}
	}
	return &cloud.HTTPError{Status: resp.StatusCode, Code: code, Msg: msg}
}

// do sends a request, retrying throttling and server errors and refreshing the token once on 401. The caller closes
// the body of a 2xx (or 308) response; anything else comes back as an error.
func (c *Client) do(ctx context.Context, r request) (*http.Response, error) {
	retries := c.Retries
	if retries == 0 {
		retries = 5
	}
	u := r.url
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = c.base() + u
	}
	refreshed := false
	began := time.Now()
	for attempt := 0; ; attempt++ {
		var body io.Reader
		var n int64 = -1
		if r.body != nil {
			b, err := json.Marshal(r.body)
			if err != nil {
				return nil, err
			}
			body, n = bytes.NewReader(b), int64(len(b))
		} else if r.raw != nil {
			if _, err := r.raw.Seek(0, io.SeekStart); err != nil {
				return nil, err
			}
			body, n = r.raw, r.rawLen
		}
		req, err := http.NewRequestWithContext(ctx, r.method, u, body)
		if err != nil {
			return nil, err
		}
		if n >= 0 {
			req.ContentLength = n
		}
		if r.body != nil {
			req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		}
		for k, v := range r.headers {
			req.Header.Set(k, v)
		}
		if r.auth {
			tok, err := c.Tokens.Token(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				var ne net.Error
				if errors.As(err, &ne) {
					c.Link.Failed()
					return nil, fmt.Errorf("%w: %v", cloud.ErrOffline, err)
				}
				return nil, fmt.Errorf("%w: %v", cloud.ErrAuth, err)
			}
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		cl := c.api()
		if r.bulk {
			cl = c.bulk()
		}
		resp, err := netclient.Do(cl, req, c.Link.AnswerWithin(ctx))
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			c.Link.Failed()
			if attempt < retries && c.Link.Retry(ctx, began) {
				if e := c.sleep(ctx, backoff(attempt)); e != nil {
					return nil, e
				}
				continue
			}
			return nil, fmt.Errorf("%w: %v", cloud.ErrOffline, err)
		}
		c.Link.Answered()
		if resp.StatusCode < 300 || resp.StatusCode == 308 {
			return resp, nil
		}
		herr := readError(resp)
		resp.Body.Close()
		rateLimited := resp.StatusCode == http.StatusForbidden && (herr.Code == "rateLimitExceeded" || herr.Code == "userRateLimitExceeded")
		if rateLimited {
			herr.Status = http.StatusTooManyRequests // what it means: later, not never
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized && r.auth && !refreshed:
			c.Tokens.Invalidate()
			refreshed = true
			continue
		case resp.StatusCode == http.StatusUnauthorized:
			return nil, fmt.Errorf("%w: %v", cloud.ErrAuth, herr)
		case resp.StatusCode == http.StatusNotFound:
			return nil, fmt.Errorf("%w: %v", cloud.ErrNotFound, herr)
		case cloud.Temporary(herr) && attempt < retries:
			wait := backoff(attempt)
			if ra := resp.Header.Get("Retry-After"); ra != "" {
				if s, err := strconv.Atoi(ra); err == nil && s >= 0 && s < 3600 {
					wait = time.Duration(s) * time.Second
				}
			}
			if e := c.sleep(ctx, wait); e != nil {
				return nil, e
			}
			continue
		}
		return nil, herr
	}
}

func (c *Client) getJSON(ctx context.Context, u string, out any) error {
	resp, err := c.do(ctx, request{method: "GET", url: u, auth: true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) sendJSON(ctx context.Context, method, u string, body, out any) error {
	resp, err := c.do(ctx, request{method: method, url: u, body: body, auth: true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// ---- cloud.Provider ----

func (c *Client) Info(ctx context.Context) (cloud.AccountInfo, error) {
	var a struct {
		User struct {
			DisplayName  string `json:"displayName"`
			EmailAddress string `json:"emailAddress"`
			PermissionID string `json:"permissionId"`
		} `json:"user"`
		StorageQuota struct {
			Limit string `json:"limit"`
			Usage string `json:"usage"`
		} `json:"storageQuota"`
	}
	if err := c.getJSON(ctx, "/drive/v3/about?fields=user(displayName,emailAddress,permissionId),storageQuota(limit,usage)", &a); err != nil {
		return cloud.AccountInfo{}, err
	}
	info := cloud.AccountInfo{UserID: a.User.PermissionID, DisplayName: a.User.DisplayName, Email: a.User.EmailAddress, DriveType: "google"}
	info.Used, _ = strconv.ParseInt(a.StorageQuota.Usage, 10, 64)
	info.Total, _ = strconv.ParseInt(a.StorageQuota.Limit, 10, 64) // absent for unlimited plans: 0 = unknown
	return info, nil
}

// RootItem is My Drive, as "root": drive.file can't read it (see the package comment).
func (c *Client) RootItem(ctx context.Context) (cloud.Item, error) {
	return cloud.Item{ID: "root", Name: "My Drive", Folder: true, Root: true}, nil
}

func (c *Client) Item(ctx context.Context, id string) (cloud.Item, error) {
	if id == "root" {
		return c.RootItem(ctx)
	}
	f, err := c.file(ctx, id)
	if err != nil {
		return cloud.Item{}, err
	}
	return f.item(), nil
}

func (c *Client) file(ctx context.Context, id string) (file, error) {
	var f file
	if err := c.getJSON(ctx, "/drive/v3/files/"+url.PathEscape(id)+"?fields="+fileFields, &f); err != nil {
		return file{}, err
	}
	if f.Trashed {
		return file{}, fmt.Errorf("%w: in the trash", cloud.ErrNotFound)
	}
	return f, nil
}

// quote makes a string literal for a Drive query.
func quote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func (c *Client) list(ctx context.Context, q string) ([]cloud.Item, error) {
	var out []cloud.Item
	page := ""
	for {
		v := url.Values{"q": {q}, "fields": {"nextPageToken,files(" + fileFields + ")"}, "pageSize": {"1000"}, "spaces": {"drive"}}
		if page != "" {
			v.Set("pageToken", page)
		}
		var r struct {
			Next  string `json:"nextPageToken"`
			Files []file `json:"files"`
		}
		if err := c.getJSON(ctx, "/drive/v3/files?"+v.Encode(), &r); err != nil {
			return nil, err
		}
		for _, f := range r.Files {
			out = append(out, f.item())
		}
		if r.Next == "" {
			return out, nil
		}
		page = r.Next
	}
}

func (c *Client) Children(ctx context.Context, id string) ([]cloud.Item, error) {
	return c.list(ctx, quote(id)+" in parents and trashed=false")
}

// child finds a folder's child by name ("" ID if there's none).
func (c *Client) child(ctx context.Context, parentID, name string) (cloud.Item, error) {
	items, err := c.list(ctx, quote(parentID)+" in parents and name="+quote(name)+" and trashed=false")
	if err != nil || len(items) == 0 {
		return cloud.Item{}, err
	}
	return items[0], nil
}

func (c *Client) ItemByPath(ctx context.Context, p string) (cloud.Item, error) {
	cur, err := c.RootItem(ctx)
	if err != nil {
		return cloud.Item{}, err
	}
	for _, part := range strings.Split(strings.Trim(p, "/"), "/") {
		if part == "" {
			continue
		}
		next, err := c.child(ctx, cur.ID, part)
		if err != nil {
			return cloud.Item{}, err
		}
		if next.ID == "" {
			return cloud.Item{}, fmt.Errorf("%w: %s", cloud.ErrNotFound, p)
		}
		cur = next
	}
	return cur, nil
}

func (c *Client) LatestCursor(ctx context.Context) (string, error) {
	var r struct {
		Token string `json:"startPageToken"`
	}
	if err := c.getJSON(ctx, "/drive/v3/changes/startPageToken", &r); err != nil {
		return "", err
	}
	return r.Token, nil
}

func (c *Client) Delta(ctx context.Context, cursor string) (cloud.Changes, error) {
	if cursor == "" {
		tok, err := c.LatestCursor(ctx)
		return cloud.Changes{Next: tok}, err
	}
	var ch cloud.Changes
	page := cursor
	for {
		v := url.Values{"pageToken": {page}, "pageSize": {"1000"}, "spaces": {"drive"}, "includeRemoved": {"true"},
			"fields": {"nextPageToken,newStartPageToken,changes(fileId,removed,file(" + fileFields + "))"}}
		var r struct {
			Next     string `json:"nextPageToken"`
			NewStart string `json:"newStartPageToken"`
			Changes  []struct {
				FileID  string `json:"fileId"`
				Removed bool   `json:"removed"`
				File    *file  `json:"file"`
			} `json:"changes"`
		}
		err := c.getJSON(ctx, "/drive/v3/changes?"+v.Encode(), &r)
		var he *cloud.HTTPError
		if errors.Is(err, cloud.ErrNotFound) || (errors.As(err, &he) && he.Status == http.StatusBadRequest) {
			return cloud.Changes{Reset: true}, nil // the page token is no longer valid: list again
		}
		if err != nil {
			return cloud.Changes{}, err
		}
		for _, x := range r.Changes {
			if x.Removed || x.File == nil {
				ch.Items = append(ch.Items, cloud.Item{ID: x.FileID, Deleted: true})
				continue
			}
			ch.Items = append(ch.Items, x.File.item())
		}
		if r.NewStart != "" {
			ch.Next = r.NewStart
			return ch, nil
		}
		if r.Next == "" {
			return cloud.Changes{}, errors.New("changes: page with neither next nor new start token")
		}
		page = r.Next
	}
}

func (c *Client) Download(ctx context.Context, id string, offset int64, w io.Writer) error {
	h := map[string]string{}
	if offset > 0 {
		h["Range"] = fmt.Sprintf("bytes=%d-", offset)
	}
	resp, err := c.do(ctx, request{method: "GET", url: "/drive/v3/files/" + url.PathEscape(id) + "?alt=media", headers: h, auth: true, bulk: true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := io.Reader(resp.Body)
	if offset > 0 && resp.StatusCode == http.StatusOK { // the range was ignored
		if _, err := io.CopyN(io.Discard, body, offset); err != nil {
			return fmt.Errorf("%w: %v", cloud.ErrOffline, err)
		}
	}
	if _, err := io.Copy(w, body); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: download cut off: %v", cloud.ErrOffline, err)
	}
	return nil
}

// checkVersion stands in for If-Match: Drive v3 has no preconditions, so what the file has now is compared first.
func (c *Client) checkVersion(ctx context.Context, id, ifMatch string) error {
	if ifMatch == "" {
		return nil
	}
	f, err := c.file(ctx, id)
	if err != nil {
		return err
	}
	if !f.is(ifMatch) {
		return fmt.Errorf("%w: it has %s, expected %s", cloud.ErrPrecondition, f.item().ETag, ifMatch)
	}
	return nil
}

func (c *Client) Upload(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, modTime time.Time, existingID, ifMatch string, progress func(int64)) (cloud.Item, error) {
	if c.BadName(name) {
		return cloud.Item{}, cloud.ErrBadName
	}
	meta := map[string]any{}
	if !modTime.IsZero() {
		meta["modifiedTime"] = modTime.UTC().Format(time.RFC3339Nano)
	}
	var u, method string
	if existingID != "" {
		if err := c.checkVersion(ctx, existingID, ifMatch); err != nil {
			return cloud.Item{}, err
		}
		method, u = "PATCH", "/upload/drive/v3/files/"+url.PathEscape(existingID)
	} else {
		if ex, err := c.child(ctx, parentID, name); err != nil {
			return cloud.Item{}, err
		} else if ex.ID != "" {
			return cloud.Item{}, fmt.Errorf("%w: %s", cloud.ErrConflict, name)
		}
		meta["name"], meta["parents"] = name, []string{parentID}
		method, u = "POST", "/upload/drive/v3/files"
	}
	small := c.SmallUpload
	if small == 0 {
		small = 5 << 20
	}
	var f file
	var err error
	if size <= small {
		f, err = c.uploadMultipart(ctx, method, u, meta, r, size)
		if err == nil && progress != nil {
			progress(size)
		}
	} else {
		var mtime int64
		if !modTime.IsZero() {
			mtime = modTime.UnixNano()
		}
		saved := cloud.SavedUpload{Size: size, MTime: mtime, IfMatch: ifMatch}
		f, err = c.uploadResumable(ctx, cloud.UploadKey(parentID, name, existingID), saved, method, u, meta, r, size, progress)
	}
	if err != nil {
		return cloud.Item{}, err
	}
	it := f.item()
	if it.ParentID == "" {
		it.ParentID = parentID
	}
	return it, nil
}

func (c *Client) uploadMultipart(ctx context.Context, method, u string, meta map[string]any, r io.ReaderAt, size int64) (file, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mh := textproto.MIMEHeader{}
	mh.Set("Content-Type", "application/json; charset=UTF-8")
	pw, _ := mw.CreatePart(mh)
	json.NewEncoder(pw).Encode(meta)
	fh := textproto.MIMEHeader{}
	fh.Set("Content-Type", "application/octet-stream")
	pw, _ = mw.CreatePart(fh)
	if _, err := io.Copy(pw, io.NewSectionReader(r, 0, size)); err != nil {
		return file{}, err
	}
	mw.Close()
	body := bytes.NewReader(buf.Bytes())
	resp, err := c.do(ctx, request{method: method, url: u + "?uploadType=multipart&fields=" + fileFields, raw: body, rawLen: int64(buf.Len()),
		headers: map[string]string{"Content-Type": "multipart/related; boundary=" + mw.Boundary()}, auth: true, bulk: true})
	if err != nil {
		return file{}, err
	}
	defer resp.Body.Close()
	var f file
	return f, json.NewDecoder(resp.Body).Decode(&f)
}

func (c *Client) uploadResumable(ctx context.Context, key string, want cloud.SavedUpload, method, u string, meta map[string]any, r io.ReaderAt, size int64, progress func(int64)) (file, error) {
	var session string
	var off int64
	// Carry on with an upload that was cut off, if it's for the same version of the file. One for another version is
	// cancelled. The upload is only forgotten once Drive has answered: while it can't be reached, the upload may still
	// be there.
	if c.Uploads != nil {
		if s, ok := c.Uploads.Get(key); ok {
			if s.Size == want.Size && s.MTime == want.MTime && s.IfMatch == want.IfMatch {
				o, f, done, err := c.uploadStatus(ctx, s.URL, size)
				if done {
					c.Uploads.Del(key)
					if progress != nil {
						progress(size)
					}
					return f, nil
				}
				if err == nil {
					session, off = s.URL, o
				} else if ctx.Err() != nil || cloud.Temporary(err) {
					return file{}, err
				}
			}
			if session == "" {
				if err := c.cancelUpload(s.URL); err != nil {
					return file{}, err
				}
				c.Uploads.Del(key)
			}
		}
	}
	if session == "" {
		resp, err := c.do(ctx, request{method: method, url: u + "?uploadType=resumable&fields=" + fileFields, body: meta,
			headers: map[string]string{"X-Upload-Content-Type": "application/octet-stream", "X-Upload-Content-Length": strconv.FormatInt(size, 10)}, auth: true})
		if err != nil {
			return file{}, err
		}
		session = resp.Header.Get("Location")
		resp.Body.Close()
		if session == "" {
			return file{}, errors.New("upload: no session address")
		}
		if c.Uploads != nil {
			want.URL = session
			want.Expires = time.Now().Add(6 * 24 * time.Hour) // Drive keeps a resumable upload for about a week
			c.Uploads.Put(key, want)
		}
	} else if progress != nil {
		progress(off)
	}
	// stopped keeps the upload to carry on next time when it stopped part way (Cloud Sync stopping, the connection
	// dropping, Drive busy), and forgets it when Drive refused it. When the file is gone, it's cancelled.
	stopped := func(err error) {
		if context.Cause(ctx) == cloud.ErrUnwanted {
			if c.cancelUpload(session) == nil && c.Uploads != nil {
				c.Uploads.Del(key)
			}
			return
		}
		var he *cloud.HTTPError
		if c.Uploads != nil && !(ctx.Err() != nil || !errors.As(err, &he) || he.Status >= 500 || he.Status == 408 || he.Status == 429) {
			c.Uploads.Del(key)
		}
	}
	chunk := c.Chunk
	if chunk == 0 {
		chunk = 8 << 20
	}
	realign := 0
	for {
		end := min(off+chunk, size)
		part := cloud.NewPart(r, off, end-off)
		cr := fmt.Sprintf("bytes %d-%d/%d", off, end-1, size)
		if size == 0 {
			cr = "bytes */0"
		}
		resp, err := c.do(ctx, request{method: "PUT", url: session, raw: part, rawLen: end - off, headers: map[string]string{"Content-Range": cr}, bulk: true})
		if err != nil {
			// Drive can keep a chunk it got in full just as the connection dropped; ask where to carry on.
			var he *cloud.HTTPError
			if errors.As(err, &he) && he.Status == http.StatusBadRequest && realign < 3 && ctx.Err() == nil {
				o, f, done, serr := c.uploadStatus(ctx, session, size)
				if done {
					if c.Uploads != nil {
						c.Uploads.Del(key)
					}
					if progress != nil {
						progress(size)
					}
					return f, nil
				}
				if serr == nil {
					realign++
					off = o
					continue
				}
				if cloud.Temporary(serr) {
					err = serr
				}
			}
			stopped(err)
			return file{}, err
		}
		if resp.StatusCode == 308 { // more, please: the server says how much it has
			resp.Body.Close()
			off = rangeEnd(resp.Header.Get("Range"))
			if progress != nil {
				progress(off)
			}
			continue
		}
		defer resp.Body.Close()
		if c.Uploads != nil {
			c.Uploads.Del(key)
		}
		var f file
		if err := json.NewDecoder(resp.Body).Decode(&f); err != nil {
			return file{}, err
		}
		if progress != nil {
			progress(size)
		}
		return f, nil
	}
}

// rangeEnd is where an upload carries on, from Drive's Range header ("bytes=0-N"); no header means nothing yet.
func rangeEnd(rg string) int64 {
	if i := strings.LastIndexByte(rg, '-'); rg != "" && i >= 0 {
		if n, err := strconv.ParseInt(rg[i+1:], 10, 64); err == nil {
			return n + 1
		}
	}
	return 0
}

// uploadStatus asks Drive how much of a resumable upload it has. done is true, with the file, when it has all of it.
// A temporary error (see cloud.Temporary) says nothing about the upload: Drive couldn't be reached, or was busy. With any
// other error, the upload is gone.
func (c *Client) uploadStatus(ctx context.Context, session string, size int64) (off int64, f file, done bool, err error) {
	resp, err := c.do(ctx, request{method: "PUT", url: session, headers: map[string]string{"Content-Range": fmt.Sprintf("bytes */%d", size)}})
	if err != nil {
		return 0, file{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 308 {
		if off = rangeEnd(resp.Header.Get("Range")); off > size {
			return 0, file{}, false, cloud.ErrNotFound
		}
		return off, file{}, false, nil
	}
	if err := json.NewDecoder(resp.Body).Decode(&f); err != nil {
		return 0, file{}, false, fmt.Errorf("%w: %v", cloud.ErrOffline, err) // the answer was cut off
	}
	if f.ID == "" {
		return 0, file{}, false, cloud.ErrNotFound
	}
	return size, f, true, nil
}

// cancelUpload ends a resumable upload Cloud Sync won't finish. It fails only if Drive can't be reached or is busy, so
// the upload may still be there.
func (c *Client) cancelUpload(session string) error {
	cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, "DELETE", session, nil)
	if err != nil {
		return nil // not an address: nothing to cancel
	}
	resp, err := c.bulk().Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", cloud.ErrOffline, err)
	}
	resp.Body.Close()
	if herr := (&cloud.HTTPError{Status: resp.StatusCode, Msg: "cancelling an upload"}); cloud.Temporary(herr) {
		return herr // Drive says 499 when the upload is cancelled
	}
	return nil
}

func (c *Client) Mkdir(ctx context.Context, parentID, name string) (cloud.Item, error) {
	if c.BadName(name) {
		return cloud.Item{}, cloud.ErrBadName
	}
	if ex, err := c.child(ctx, parentID, name); err != nil {
		return cloud.Item{}, err
	} else if ex.ID != "" {
		return cloud.Item{}, fmt.Errorf("%w: %s", cloud.ErrConflict, name)
	}
	var f file
	if err := c.sendJSON(ctx, "POST", "/drive/v3/files?fields="+fileFields,
		map[string]any{"name": name, "mimeType": folderMime, "parents": []string{parentID}}, &f); err != nil {
		return cloud.Item{}, err
	}
	it := f.item()
	if it.ParentID == "" {
		it.ParentID = parentID
	}
	return it, nil
}

func (c *Client) Move(ctx context.Context, id, newParentID, newName, ifMatch string) (cloud.Item, error) {
	if newName != "" && c.BadName(newName) {
		return cloud.Item{}, cloud.ErrBadName
	}
	cf, err := c.file(ctx, id)
	if err != nil {
		return cloud.Item{}, err
	}
	cur := cf.item()
	if !cf.is(ifMatch) {
		return cloud.Item{}, fmt.Errorf("%w: it has %s, expected %s", cloud.ErrPrecondition, cur.ETag, ifMatch)
	}
	dest, name := cur.ParentID, cur.Name
	if newParentID != "" {
		dest = newParentID
	}
	if newName != "" {
		name = newName
	}
	if ex, err := c.child(ctx, dest, name); err != nil {
		return cloud.Item{}, err
	} else if ex.ID != "" && ex.ID != id {
		return cloud.Item{}, fmt.Errorf("%w: %s", cloud.ErrConflict, name)
	}
	v := url.Values{"fields": {fileFields}}
	if newParentID != "" && newParentID != cur.ParentID {
		v.Set("addParents", newParentID)
		v.Set("removeParents", cur.ParentID)
	}
	body := map[string]any{}
	if newName != "" {
		body["name"] = newName
	}
	if !cur.Folder && !cur.ModTime.IsZero() { // a new name isn't a new version: keep its date
		body["modifiedTime"] = cur.ModTime.UTC().Format(time.RFC3339Nano)
	}
	var f file
	if err := c.sendJSON(ctx, "PATCH", "/drive/v3/files/"+url.PathEscape(id)+"?"+v.Encode(), body, &f); err != nil {
		return cloud.Item{}, err
	}
	return f.item(), nil
}

// Delete moves the item to the Drive trash, where the user can still restore it.
func (c *Client) Delete(ctx context.Context, id, ifMatch string) error {
	if err := c.checkVersion(ctx, id, ifMatch); err != nil {
		return err
	}
	err := c.sendJSON(ctx, "PATCH", "/drive/v3/files/"+url.PathEscape(id)+"?fields=id", map[string]any{"trashed": true}, nil)
	// A folder with something in it that Cloud Sync didn't add. It can't see what that is, and Google doesn't let it delete it.
	if he := (*cloud.HTTPError)(nil); errors.As(err, &he) && he.Code == "appNotAuthorizedToChild" {
		return fmt.Errorf("%w: something else is in the folder", cloud.ErrPrecondition)
	}
	return err
}

var _ cloud.Provider = (*Client)(nil)
