// Package cloud is the provider-neutral view of a cloud drive: items, changes and the operations the sync engine
// needs. OneDrive implements it today (internal/onedrive); Google Drive can be added behind the same interface.
package cloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// Item is a file or folder in a cloud drive.
type Item struct {
	ID       string
	ParentID string
	Name     string
	Folder   bool
	Size     int64
	ModTime  time.Time // the file's own modification time (fileSystemInfo), not the upload time
	ETag     string    // changes on any change (content or metadata)
	CTag     string    // changes on content change only (OneDrive)
	Hash     string    // content hash in the provider's form (OneDrive: QuickXorHash, base64); "" for folders
	Deleted  bool      // only in change feeds
	Root     bool      // the drive's root folder
}

// AccountInfo describes the signed-in user and their drive.
type AccountInfo struct {
	UserID      string
	DisplayName string
	Email       string
	DriveID     string
	DriveType   string // "personal", "business", "documentLibrary"
	Used, Total int64  // bytes; Total 0 = unknown
}

// Changes is one batch from a change feed.
type Changes struct {
	Items []Item
	// Next is the cursor to pass to the next Delta call. Reset is true when the provider lost track of the old cursor
	// and the caller must re-list what it keeps (the items here are then a full listing, not changes).
	Next  string
	Reset bool
}

// Provider is one signed-in cloud drive.
type Provider interface {
	Kind() string // "onedrive", "gdrive"
	// HashFile computes a content hash in the form Item.Hash has, to compare a local file with the cloud's copy.
	HashFile(r io.Reader) (string, error)
	// BadName reports a name the cloud refuses (such files stay on the MPC, marked).
	BadName(name string) bool
	// NameProblem says why the cloud refuses a name, in plain words ("" when it doesn't).
	NameProblem(name string) string
	Info(ctx context.Context) (AccountInfo, error)
	RootItem(ctx context.Context) (Item, error)
	Item(ctx context.Context, id string) (Item, error)
	ItemByPath(ctx context.Context, path string) (Item, error) // "/A/B"; "/" is the root
	Children(ctx context.Context, id string) ([]Item, error)
	// LatestCursor returns a change-feed cursor for "now", without listing anything.
	LatestCursor(ctx context.Context) (string, error)
	// Delta returns every change since cursor (following pages).
	Delta(ctx context.Context, cursor string) (Changes, error)
	// Download writes the item's content from offset onward to w.
	Download(ctx context.Context, id string, offset int64, w io.Writer) error
	// Upload creates or replaces the file name in folder parentID. If ifMatch is set, the existing item must still have
	// that ETag (ErrPrecondition otherwise). If ifMatch is empty and the name exists, ErrConflict.
	Upload(ctx context.Context, parentID, name string, r io.ReaderAt, size int64, modTime time.Time, existingID, ifMatch string, progress func(done int64)) (Item, error)
	Mkdir(ctx context.Context, parentID, name string) (Item, error) // ErrConflict if the name exists
	Move(ctx context.Context, id, newParentID, newName, ifMatch string) (Item, error)
	Delete(ctx context.Context, id, ifMatch string) error
}

// Part is a part of a file as a request's body. It's a type of its own so that the request can also be sent by another
// program, which gets the open file instead of its content (internal/background).
type Part struct {
	*io.SectionReader
	ended bool
}

func NewPart(r io.ReaderAt, off, n int64) *Part { return &Part{SectionReader: io.NewSectionReader(r, off, n)} }

// Read has nothing more after an end, also if the file has grown again since. Go sends a body, and then reads on to see if
// its length was right. For a file that's emptied and written again just then, the length would be right, but nothing was
// sent, and the cloud would wait for it for a minute.
func (p *Part) Read(b []byte) (int, error) {
	if p.ended {
		return 0, io.EOF
	}
	n, err := p.SectionReader.Read(b)
	p.ended = err == io.EOF
	return n, err
}

func (p *Part) Seek(off int64, whence int) (int64, error) {
	p.ended = false
	return p.SectionReader.Seek(off, whence)
}

func (*Part) Close() error { return nil }

var (
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("name already exists")
	ErrPrecondition = errors.New("changed in the cloud since it was last seen")
	ErrAuth         = errors.New("access expired; sign in again")
	ErrOffline      = errors.New("no connection")
	ErrBadName      = errors.New("name not allowed in the cloud")
	// ErrUnwanted, as the cause of an upload's cancelled context, says that the file is gone. The unfinished upload is
	// ended in the cloud too, instead of kept to carry on later.
	ErrUnwanted = errors.New("the file was deleted while it was uploading")
)

// HTTPError is an unexpected response from the provider.
type HTTPError struct {
	Status int
	Code   string
	Msg    string
}

func (e *HTTPError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Msg)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Msg)
}

// Temporary reports whether an error is worth retrying later (network trouble, throttling, server errors).
func Temporary(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrOffline) {
		return true
	}
	var h *HTTPError
	if errors.As(err, &h) {
		return h.Status == 408 || h.Status == 429 || h.Status >= 500
	}
	return errors.Is(err, context.DeadlineExceeded)
}
