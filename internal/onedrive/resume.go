package onedrive

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// resumeAt asks an upload session where to carry on. ok is false when the session is gone.
func (c *Client) resumeAt(ctx context.Context, sessURL string, size int64) (int64, bool) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, "GET", sessURL, nil)
	if err != nil {
		return 0, false
	}
	resp, err := c.bulk().Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}
	var st struct {
		Next []string `json:"nextExpectedRanges"`
	}
	if json.NewDecoder(resp.Body).Decode(&st) != nil || len(st.Next) == 0 {
		return 0, false
	}
	off, err := strconv.ParseInt(strings.SplitN(st.Next[0], "-", 2)[0], 10, 64)
	if err != nil || off < 0 || off > size {
		return 0, false
	}
	return off, true
}

// cancelUpload ends an upload session, which frees the file's name in OneDrive.
func (c *Client) cancelUpload(sessURL string) {
	cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(cctx, "DELETE", sessURL, nil)
	if resp, err := c.bulk().Do(req); err == nil {
		resp.Body.Close()
	}
}
