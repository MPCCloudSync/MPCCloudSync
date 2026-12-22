package gdrive

import "testing"

// A file is the same while its content is, whatever its version number: Drive raises that on its own. The number still
// counts for lists saved by 1.4.4 and earlier.
func TestFileIs(t *testing.T) {
	f := file{ID: "a", MD5: "0cc175b9c0f1b6a831c399e269772661", Version: "5"}
	before := f.item().ETag
	f.Version = "6"
	if !f.is(before) || !f.is("6") || !f.is("") || f.is("5") {
		t.Errorf("the same content: %q", f.item().ETag)
	}
	f.MD5 = "92eb5ffee6ae2fec3ad71c777531578f"
	if f.is(before) {
		t.Error("another content counts as the same")
	}
	dir := file{ID: "d", MimeType: folderMime, Version: "3"}
	if dir.item().ETag != "3" || !dir.is("3") || dir.is("2") {
		t.Error("a folder has no content: its version number counts")
	}
}
