// Package onedrive implements cloud.Provider on Microsoft Graph (OneDrive personal and OneDrive for work or school).
package onedrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/netclient"
	"mpccloudsync.com/cloudsync/internal/qxhash"
)

// TokenSource is what the client needs from msauth.Source.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
	Invalidate()
}

// Client talks to one signed-in user's drive.
type Client struct {
	Graph  string // default https://graph.microsoft.com/v1.0
	Tokens TokenSource
	HTTP   *http.Client // API calls
	Bulk   *http.Client // downloads and upload fragments (no overall timeout)

	// SmallUpload is the largest file sent in one PUT (Graph allows 4 MB); bigger ones use an upload session.
	SmallUpload int64
	// Chunk is the upload session fragment size (a multiple of 320 KiB).
	Chunk int64
	// Uploads keeps unfinished upload sessions so they carry on after a restart. Without it, an upload that doesn't
	// finish is cancelled.
	Uploads *cloud.Uploads
	// Link, if set, is told whether requests are answered.
	Link *cloud.Link
	// Retries for throttling and server errors.
	Retries int
	Sleep   func(ctx context.Context, d time.Duration) error
}

func New(tokens TokenSource) *Client {
	return &Client{Tokens: tokens}
}

func (c *Client) graph() string {
	if c.Graph != "" {
		return strings.TrimRight(c.Graph, "/")
	}
	return "https://graph.microsoft.com/v1.0"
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

func (c *Client) Kind() string { return "onedrive" }

// HashFile is OneDrive's QuickXorHash, base64.
func (c *Client) HashFile(r io.Reader) (string, error) {
	h := qxhash.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return qxhash.Base64(h), nil
}

func (c *Client) BadName(name string) bool { return invalidName(name) }

const selectFields = "id,name,size,eTag,cTag,lastModifiedDateTime,fileSystemInfo,parentReference,folder,file,deleted,root"

// ---- wire format ----

type driveItem struct {
	ID                   string    `json:"id"`
	Name                 string    `json:"name"`
	Size                 int64     `json:"size"`
	ETag                 string    `json:"eTag"`
	CTag                 string    `json:"cTag"`
	LastModifiedDateTime time.Time `json:"lastModifiedDateTime"`
	FileSystemInfo       *struct {
		LastModifiedDateTime time.Time `json:"lastModifiedDateTime"`
	} `json:"fileSystemInfo"`
	ParentReference *struct {
		ID      string `json:"id"`
		DriveID string `json:"driveId"`
		Path    string `json:"path"`
	} `json:"parentReference"`
	Folder *struct {
		ChildCount int `json:"childCount"`
	} `json:"folder"`
	File *struct {
		Hashes struct {
			QuickXorHash string `json:"quickXorHash"`
		} `json:"hashes"`
	} `json:"file"`
	Deleted *struct{} `json:"deleted"`
	Root    *struct{} `json:"root"`
}

func (d driveItem) item() cloud.Item {
	it := cloud.Item{ID: d.ID, Name: d.Name, Size: d.Size, ETag: d.ETag, CTag: d.CTag,
		ModTime: d.LastModifiedDateTime, Folder: d.Folder != nil || d.Root != nil, Deleted: d.Deleted != nil, Root: d.Root != nil}
	if d.FileSystemInfo != nil && !d.FileSystemInfo.LastModifiedDateTime.IsZero() {
		it.ModTime = d.FileSystemInfo.LastModifiedDateTime
	}
	if d.ParentReference != nil {
		it.ParentID = d.ParentReference.ID
	}
	if d.File != nil {
		it.Hash = d.File.Hashes.QuickXorHash
	}
	return it
}

type apiError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// ---- requests ----

type request struct {
	method  string
	url     string // absolute, or relative to the Graph base
	body    any    // JSON
	raw     io.Reader
	rawLen  int64
	headers map[string]string
	auth    bool
	bulk    bool
}

// do sends a request with retries on throttling, server errors and one token refresh on 401. The caller closes the
// body of a 2xx response; any other status is returned as an error.
func (c *Client) do(ctx context.Context, r request) (*http.Response, error) {
	retries := c.Retries
	if retries == 0 {
		retries = 5
	}
	u := r.url
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = c.graph() + u
	}
	refreshed := false
	began := time.Now()
	for attempt := 0; ; attempt++ {
		var body io.Reader
		var bodyBytes []byte
		if r.body != nil {
			b, err := json.Marshal(r.body)
			if err != nil {
				return nil, err
			}
			bodyBytes = b
			body = bytes.NewReader(b)
		} else if r.raw != nil {
			if attempt > 0 {
				if s, ok := r.raw.(io.Seeker); ok {
					if _, err := s.Seek(0, io.SeekStart); err != nil {
						return nil, err
					}
				} else {
					return nil, errors.New("cannot retry a streamed body")
				}
			}
			body = r.raw
		}
		req, err := http.NewRequestWithContext(ctx, r.method, u, body)
		if err != nil {
			return nil, err
		}
		if bodyBytes != nil {
			req.Header.Set("Content-Type", "application/json")
			req.ContentLength = int64(len(bodyBytes))
		} else if r.raw != nil {
			req.ContentLength = r.rawLen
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
		if resp.StatusCode < 300 || resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusNotModified {
			return resp, nil
		}
		herr := readError(resp)
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusUnauthorized && r.auth && !refreshed:
			c.Tokens.Invalidate()
			refreshed = true
			continue
		case resp.StatusCode == http.StatusUnauthorized:
			return nil, fmt.Errorf("%w: %v", cloud.ErrAuth, herr)
		case resp.StatusCode == http.StatusNotFound:
			return nil, fmt.Errorf("%w: %v", cloud.ErrNotFound, herr)
		case resp.StatusCode == http.StatusConflict:
			return nil, fmt.Errorf("%w: %v", cloud.ErrConflict, herr)
		case resp.StatusCode == http.StatusPreconditionFailed:
			return nil, fmt.Errorf("%w: %v", cloud.ErrPrecondition, herr)
		case resp.StatusCode == http.StatusBadRequest && (herr.Code == "invalidRequest" || herr.Code == "nameContainsInvalidCharacters") && strings.Contains(strings.ToLower(herr.Msg), "name"):
			return nil, fmt.Errorf("%w: %v", cloud.ErrBadName, herr)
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
	msg := ae.Error.Message
	if msg == "" {
		msg = strings.TrimSpace(string(b))
		if len(msg) > 200 {
			msg = msg[:200]
		}
	}
	return &cloud.HTTPError{Status: resp.StatusCode, Code: ae.Error.Code, Msg: msg}
}

func (c *Client) getJSON(ctx context.Context, u string, out any) error {
	resp, err := c.do(ctx, request{method: "GET", url: u, auth: true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) sendJSON(ctx context.Context, method, u string, body any, headers map[string]string, out any) error {
	resp, err := c.do(ctx, request{method: method, url: u, body: body, headers: headers, auth: true})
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
	var me struct {
		ID                string `json:"id"`
		DisplayName       string `json:"displayName"`
		Mail              string `json:"mail"`
		UserPrincipalName string `json:"userPrincipalName"`
	}
	if err := c.getJSON(ctx, "/me?$select=id,displayName,mail,userPrincipalName", &me); err != nil {
		return cloud.AccountInfo{}, err
	}
	var d struct {
		ID        string `json:"id"`
		DriveType string `json:"driveType"`
		Quota     struct {
			Used  int64 `json:"used"`
			Total int64 `json:"total"`
		} `json:"quota"`
		Owner struct {
			User struct {
				Email       string `json:"email"`
				DisplayName string `json:"displayName"`
			} `json:"user"`
		} `json:"owner"`
	}
	if err := c.getJSON(ctx, "/me/drive?$select=id,driveType,quota,owner", &d); err != nil {
		return cloud.AccountInfo{}, err
	}
	email := me.Mail
	if email == "" {
		email = me.UserPrincipalName
	}
	if email == "" {
		email = d.Owner.User.Email
	}
	name := me.DisplayName
	if name == "" {
		name = d.Owner.User.DisplayName
	}
	return cloud.AccountInfo{UserID: me.ID, DisplayName: name, Email: email, DriveID: d.ID, DriveType: d.DriveType,
		Used: d.Quota.Used, Total: d.Quota.Total}, nil
}

func (c *Client) RootItem(ctx context.Context) (cloud.Item, error) {
	var d driveItem
	if err := c.getJSON(ctx, "/me/drive/root?$select="+selectFields, &d); err != nil {
		return cloud.Item{}, err
	}
	return d.item(), nil
}

func (c *Client) Item(ctx context.Context, id string) (cloud.Item, error) {
	var d driveItem
	if err := c.getJSON(ctx, "/me/drive/items/"+url.PathEscape(id)+"?$select="+selectFields, &d); err != nil {
		return cloud.Item{}, err
	}
	return d.item(), nil
}

// EscapePath escapes each segment of a drive path for the /root:/path: form.
func EscapePath(p string) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// DocumentsName is the name of the account's Documents folder (it depends on the account's language), made if missing.
// It is the folder Windows shows as Documents when OneDrive backs it up, so files put there are easy to find.
func (c *Client) DocumentsName(ctx context.Context) (string, error) {
	var d driveItem
	if err := c.getJSON(ctx, "/me/drive/special/documents?$select=id,name,root", &d); err != nil {
		return "", err
	}
	if d.Name == "" || d.Root != nil { // a work OneDrive may answer with the drive itself
		return "", errors.New("no Documents folder")
	}
	return d.Name, nil
}

func (c *Client) ItemByPath(ctx context.Context, p string) (cloud.Item, error) {
	if strings.Trim(p, "/") == "" {
		return c.RootItem(ctx)
	}
	var d driveItem
	if err := c.getJSON(ctx, "/me/drive/root:/"+EscapePath(p)+":?$select="+selectFields, &d); err != nil {
		return cloud.Item{}, err
	}
	return d.item(), nil
}

func (c *Client) Children(ctx context.Context, id string) ([]cloud.Item, error) {
	var out []cloud.Item
	u := "/me/drive/items/" + url.PathEscape(id) + "/children?$top=999&$select=" + selectFields
	for u != "" {
		var page struct {
			Value []driveItem `json:"value"`
			Next  string      `json:"@odata.nextLink"`
		}
		if err := c.getJSON(ctx, u, &page); err != nil {
			return nil, err
		}
		for _, d := range page.Value {
			it := d.item()
			if it.ParentID == "" {
				it.ParentID = id
			}
			out = append(out, it)
		}
		u = page.Next
	}
	return out, nil
}

func (c *Client) LatestCursor(ctx context.Context) (string, error) {
	u := "/me/drive/root/delta?token=latest"
	for {
		var page struct {
			Next  string `json:"@odata.nextLink"`
			Delta string `json:"@odata.deltaLink"`
		}
		if err := c.getJSON(ctx, u, &page); err != nil {
			return "", err
		}
		if page.Delta != "" {
			return page.Delta, nil
		}
		if page.Next == "" {
			return "", errors.New("delta: no cursor in reply")
		}
		u = page.Next
	}
}

func (c *Client) Delta(ctx context.Context, cursor string) (cloud.Changes, error) {
	u := cursor
	if u == "" {
		u = "/me/drive/root/delta?$select=" + selectFields
	}
	var ch cloud.Changes
	for {
		var page struct {
			Value []driveItem `json:"value"`
			Next  string      `json:"@odata.nextLink"`
			Delta string      `json:"@odata.deltaLink"`
		}
		err := c.getJSON(ctx, u, &page)
		var he *cloud.HTTPError
		if errors.As(err, &he) && he.Status == http.StatusGone {
			return cloud.Changes{Reset: true}, nil
		}
		if err != nil {
			return cloud.Changes{}, err
		}
		for _, d := range page.Value {
			ch.Items = append(ch.Items, d.item())
		}
		if page.Delta != "" {
			ch.Next = page.Delta
			return ch, nil
		}
		if page.Next == "" {
			return cloud.Changes{}, errors.New("delta: page with neither next nor delta link")
		}
		u = page.Next
	}
}

func (c *Client) Download(ctx context.Context, id string, offset int64, w io.Writer) error {
	h := map[string]string{}
	if offset > 0 {
		h["Range"] = fmt.Sprintf("bytes=%d-", offset)
	}
	resp, err := c.do(ctx, request{method: "GET", url: "/me/drive/items/" + url.PathEscape(id) + "/content", headers: h, auth: true, bulk: true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := io.Reader(resp.Body)
	if offset > 0 && resp.StatusCode == http.StatusOK { // the server ignored the range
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

// invalidName reports names OneDrive refuses (both personal and business rules).
func invalidName(name string) bool { return nameProblem(name) != "" }

// nameProblem says why OneDrive refuses a name (the same names Windows can't have), or "".
func nameProblem(name string) string {
	switch {
	case name == "" || name == "." || name == "..":
		return "it has no name"
	case strings.TrimSpace(name) != name:
		return "it starts or ends with a space"
	case strings.HasSuffix(name, "."):
		return "it ends with a period"
	}
	if i := strings.IndexAny(name, "\"*:<>?/\\|"); i >= 0 {
		return "it contains \"" + string(name[i]) + "\""
	}
	base := strings.ToUpper(name)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return base + " is a name Windows reserves"
	}
	switch {
	case strings.HasPrefix(name, "~$"):
		return "names that start with ~$ are reserved for Office temporary files"
	case strings.EqualFold(name, "desktop.ini"), strings.EqualFold(name, ".lock"):
		return name + " is reserved for OneDrive"
	}
	return ""
}

// NameProblem says why OneDrive refuses a name, or "".
func (c *Client) NameProblem(name string) string { return nameProblem(name) }

// InvalidName is exported for the sync engine, which skips such files with a note instead of failing on them.
func InvalidName(name string) bool { return invalidName(name) }

func fsInfo(t time.Time) map[string]any {
	return map[string]any{"lastModifiedDateTime": t.UTC().Format(time.RFC3339)}
}

func (c *Client) Upload(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, modTime time.Time, existingID, ifMatch string, progress func(int64)) (cloud.Item, error) {
	if invalidName(name) {
		return cloud.Item{}, cloud.ErrBadName
	}
	small := c.SmallUpload
	if small == 0 {
		small = 4 << 20
	}
	if size <= small {
		return c.uploadSmall(ctx, parentID, name, r, size, modTime, existingID, ifMatch, progress)
	}
	return c.uploadSession(ctx, parentID, name, r, size, modTime, existingID, ifMatch, progress)
}

func (c *Client) uploadSmall(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, modTime time.Time, existingID, ifMatch string, progress func(int64)) (cloud.Item, error) {
	var u string
	h := map[string]string{"Content-Type": "application/octet-stream"}
	if existingID != "" {
		u = "/me/drive/items/" + url.PathEscape(existingID) + "/content"
		if ifMatch != "" {
			h["If-Match"] = ifMatch
		}
	} else {
		u = "/me/drive/items/" + url.PathEscape(parentID) + ":/" + url.PathEscape(name) + ":/content?@microsoft.graph.conflictBehavior=fail"
	}
	resp, err := c.do(ctx, request{method: "PUT", url: u, raw: io.NewSectionReader(r, 0, size), rawLen: size, headers: h, auth: true, bulk: true})
	if err != nil {
		return cloud.Item{}, err
	}
	var d driveItem
	err = json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if err != nil {
		return cloud.Item{}, err
	}
	if progress != nil {
		progress(size)
	}
	// Keep the file's own modification time (a PUT stamps the upload time).
	if !modTime.IsZero() {
		var d2 driveItem
		if err := c.sendJSON(ctx, "PATCH", "/me/drive/items/"+url.PathEscape(d.ID), map[string]any{"fileSystemInfo": fsInfo(modTime)}, nil, &d2); err == nil {
			d = d2
		}
	}
	it := d.item()
	if it.ParentID == "" {
		it.ParentID = parentID
	}
	return it, nil
}

func (c *Client) uploadSession(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, modTime time.Time, existingID, ifMatch string, progress func(int64)) (cloud.Item, error) {
	key := cloud.UploadKey(parentID, name, existingID)
	var mtime int64
	if !modTime.IsZero() {
		mtime = modTime.UnixNano()
	}
	var sessURL string
	var off int64
	// Carry on with an upload that was cut off, if it's for the same version of the file. An unfinished upload of
	// another version is cancelled first, because it holds the name. The upload is only forgotten once OneDrive has
	// answered: while it can't be reached, the upload may still be there.
	if c.Uploads != nil {
		if s, ok := c.Uploads.Get(key); ok {
			if s.Size == size && s.MTime == mtime && s.IfMatch == ifMatch {
				o, err := c.resumeAt(ctx, s.URL, size)
				if err == nil {
					sessURL, off = s.URL, o
				} else if ctx.Err() != nil || cloud.Temporary(err) {
					return cloud.Item{}, err
				}
			}
			if sessURL == "" {
				if err := c.cancelUpload(s.URL); err != nil {
					return cloud.Item{}, err
				}
				c.Uploads.Del(key)
			}
		}
	}
	if sessURL == "" {
		behavior := "fail"
		h := map[string]string{}
		var u string
		if existingID != "" {
			behavior = "replace"
			u = "/me/drive/items/" + url.PathEscape(existingID) + "/createUploadSession"
			if ifMatch != "" {
				h["If-Match"] = ifMatch
			}
		} else {
			u = "/me/drive/items/" + url.PathEscape(parentID) + ":/" + url.PathEscape(name) + ":/createUploadSession"
		}
		item := map[string]any{"@microsoft.graph.conflictBehavior": behavior}
		if !modTime.IsZero() {
			item["fileSystemInfo"] = fsInfo(modTime)
		}
		var sess struct {
			UploadURL string    `json:"uploadUrl"`
			Expires   time.Time `json:"expirationDateTime"`
		}
		if err := c.sendJSON(ctx, "POST", u, map[string]any{"item": item}, h, &sess); err != nil {
			return cloud.Item{}, err
		}
		if sess.UploadURL == "" {
			return cloud.Item{}, errors.New("upload session without an address")
		}
		sessURL = sess.UploadURL
		if c.Uploads != nil {
			c.Uploads.Put(key, cloud.SavedUpload{URL: sessURL, Size: size, MTime: mtime, IfMatch: ifMatch, Expires: sess.Expires})
		}
	} else if progress != nil {
		progress(off)
	}
	chunk := c.Chunk
	if chunk == 0 {
		chunk = 32 * 320 << 10 // 10 MiB
	}
	// done ends the session for good. When the upload stops part way (Cloud Sync stopping, the connection dropping,
	// OneDrive busy), a kept session is left open to carry on next time. Without a place to keep it, when the file is
	// gone, or when OneDrive refused the upload itself, it's cancelled: an unfinished session holds the file's name
	// until it expires. If OneDrive can't be told, the session is kept, and cancelled before the name is used again.
	done := func(cancel bool) {
		if cancel && c.cancelUpload(sessURL) != nil {
			return
		}
		if c.Uploads != nil {
			c.Uploads.Del(key)
		}
	}
	stopped := func(err error) {
		var he *cloud.HTTPError
		resumable := c.Uploads != nil && context.Cause(ctx) != cloud.ErrUnwanted && (ctx.Err() != nil || !errors.As(err, &he) || he.Status >= 500 || he.Status == 408 || he.Status == 429)
		if !resumable {
			done(true)
		}
	}
	realign := 0
	for off < size {
		n := chunk
		if size-off < n {
			n = size - off
		}
		resp, err := c.do(ctx, request{method: "PUT", url: sessURL, raw: io.NewSectionReader(r, off, n), rawLen: n, bulk: true,
			headers: map[string]string{"Content-Range": fmt.Sprintf("bytes %d-%d/%d", off, off+n-1, size)}})
		if err != nil {
			// OneDrive can keep a fragment it got in full just as the connection dropped; ask where to carry on.
			var he *cloud.HTTPError
			if errors.As(err, &he) && he.Status == http.StatusRequestedRangeNotSatisfiable && realign < 3 && ctx.Err() == nil {
				o, rerr := c.resumeAt(ctx, sessURL, size)
				if rerr == nil {
					realign++
					off = o
					continue
				}
				if cloud.Temporary(rerr) {
					err = rerr
				}
			}
			stopped(err)
			return cloud.Item{}, err
		}
		if resp.StatusCode == http.StatusAccepted {
			var st struct {
				Next []string `json:"nextExpectedRanges"`
			}
			json.NewDecoder(resp.Body).Decode(&st)
			resp.Body.Close()
			off += n
			if len(st.Next) > 0 {
				if s, err := strconv.ParseInt(strings.SplitN(st.Next[0], "-", 2)[0], 10, 64); err == nil && s >= 0 && s <= size {
					off = s
				}
			}
			if progress != nil {
				progress(off)
			}
			continue
		}
		var d driveItem
		err = json.NewDecoder(resp.Body).Decode(&d)
		resp.Body.Close()
		done(false)
		if err != nil {
			return cloud.Item{}, err
		}
		if progress != nil {
			progress(size)
		}
		it := d.item()
		if it.ParentID == "" {
			it.ParentID = parentID
		}
		return it, nil
	}
	done(true)
	return cloud.Item{}, errors.New("upload session ended without the file")
}

func (c *Client) Mkdir(ctx context.Context, parentID, name string) (cloud.Item, error) {
	if invalidName(name) {
		return cloud.Item{}, cloud.ErrBadName
	}
	var d driveItem
	err := c.sendJSON(ctx, "POST", "/me/drive/items/"+url.PathEscape(parentID)+"/children",
		map[string]any{"name": name, "folder": map[string]any{}, "@microsoft.graph.conflictBehavior": "fail"}, nil, &d)
	if err != nil {
		return cloud.Item{}, err
	}
	it := d.item()
	if it.ParentID == "" {
		it.ParentID = parentID
	}
	return it, nil
}

func (c *Client) Move(ctx context.Context, id, newParentID, newName, ifMatch string) (cloud.Item, error) {
	if newName != "" && invalidName(newName) {
		return cloud.Item{}, cloud.ErrBadName
	}
	body := map[string]any{}
	if newName != "" {
		body["name"] = newName
	}
	if newParentID != "" {
		body["parentReference"] = map[string]any{"id": newParentID}
	}
	// OneDrive sets a file's modified date to now when it's renamed, unless the date comes with the new name
	cur, err := c.Item(ctx, id)
	if err != nil {
		return cloud.Item{}, err
	}
	if !cur.Folder && !cur.ModTime.IsZero() {
		body["fileSystemInfo"] = fsInfo(cur.ModTime)
	}
	h := map[string]string{}
	if ifMatch != "" {
		h["If-Match"] = ifMatch
	}
	var d driveItem
	if err := c.sendJSON(ctx, "PATCH", "/me/drive/items/"+url.PathEscape(id)+"?@microsoft.graph.conflictBehavior=fail", body, h, &d); err != nil {
		return cloud.Item{}, err
	}
	return d.item(), nil
}

func (c *Client) Delete(ctx context.Context, id, ifMatch string) error {
	h := map[string]string{}
	if ifMatch != "" {
		h["If-Match"] = ifMatch
	}
	resp, err := c.do(ctx, request{method: "DELETE", url: "/me/drive/items/" + url.PathEscape(id), headers: h, auth: true})
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

var _ cloud.Provider = (*Client)(nil)
