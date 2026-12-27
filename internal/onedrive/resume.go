package onedrive

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
)

// resumeAt asks an upload session where to carry on. A temporary error (see cloud.Temporary) says nothing about the
// session: OneDrive couldn't be reached, or was busy. With any other error, the session is gone.
func (c *Client) resumeAt(ctx context.Context, sessURL string, size int64) (int64, error) {
	resp, err := c.do(ctx, request{method: "GET", url: sessURL})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var st struct {
		Next []string `json:"nextExpectedRanges"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return 0, fmt.Errorf("%w: %v", cloud.ErrOffline, err) // the answer was cut off
	}
	if len(st.Next) == 0 {
		return 0, cloud.ErrNotFound
	}
	off, err := strconv.ParseInt(strings.SplitN(st.Next[0], "-", 2)[0], 10, 64)
	if err != nil || off < 0 || off > size {
		return 0, cloud.ErrNotFound
	}
	return off, nil
}

// cancelUpload ends an upload session, which frees the file's name in OneDrive. It fails only if OneDrive can't be
// reached or is busy, so the session may still be there.
func (c *Client) cancelUpload(sessURL string) error {
	cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, "DELETE", sessURL, nil)
	if err != nil {
		return nil // not an address: nothing to cancel
	}
	resp, err := c.bulk().Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", cloud.ErrOffline, err)
	}
	resp.Body.Close()
	if herr := (&cloud.HTTPError{Status: resp.StatusCode, Msg: "cancelling an upload"}); cloud.Temporary(herr) {
		return herr
	}
	return nil
}
