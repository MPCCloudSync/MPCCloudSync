// Package firmware tells whether this MPC runs a build the Cloud Sync tile works on: the MPC program's GNU
// build-id must be one the mode slot shim has a profile for (shim/profiles_*.h). Any other build gets no tile,
// and MPC Cloud Sync doesn't run there.
package firmware

import (
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"mpccloudsync.com/cloudsync/internal/device"
)

// Known: the builds the shim supports, by build-id (kept equal to the shim's profiles by a test).
var Known = map[string]string{
	"851d050eb03ce0b8663aaa572b2599813cbf53d4": "MPC 3.10.1 (first generation)",
	"1d93533452bc330028ca60b735b83a4be3e4ebbd": "Force 3.10.1",
	"8b28179d89277a5f73c30be90740766e6166b837": "MPC 3.10.1.12 (second generation)",
}

// Need is what to tell someone whose firmware isn't supported: what works and what to do, in plain words. The build
// itself goes on a line of its own, for bug reports.
const Need = "MPC Cloud Sync works only with MPC OS 3.10.1, and this MPC has a different version. " +
	"For newer versions, go to mpccloudsync.com."

// Check finds the MPC program and says whether its build is supported, and which it is.
func Check() (ok bool, label string, err error) {
	p, err := mpcProgram()
	if err != nil {
		return false, "", err
	}
	id, err := BuildID(p)
	if err != nil {
		return false, "", fmt.Errorf("%s: %w", p, err)
	}
	if l, ok := Known[id]; ok {
		return true, l, nil
	}
	return false, "unknown MPC build " + id, nil
}

// mpcProgram: the running MPC's executable, else the usual place for it.
func mpcProgram() (string, error) {
	if pid := device.MPCPid(); pid > 0 { // the process the app works with (Gen1, Force and Gen2 all run "MPC")
		return fmt.Sprintf("/proc/%d/exe", pid), nil
	}
	for _, p := range []string{"/usr/bin/MPC"} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("can't find the MPC program (is this an MPC?)")
}

// BuildID reads an ELF file's GNU build-id, in hex.
func BuildID(path string) (string, error) {
	f, err := elf.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	for _, pr := range f.Progs {
		if pr.Type != elf.PT_NOTE {
			continue
		}
		b := make([]byte, pr.Filesz)
		if _, err := pr.ReadAt(b, 0); err != nil {
			continue
		}
		if id := gnuBuildID(b, f.ByteOrder); id != "" {
			return id, nil
		}
	}
	return "", errors.New("no build-id")
}

func gnuBuildID(b []byte, bo binary.ByteOrder) string {
	al := func(n uint32) int { return int((n + 3) &^ 3) }
	for len(b) >= 12 {
		nsz, dsz, typ := bo.Uint32(b), bo.Uint32(b[4:]), bo.Uint32(b[8:])
		b = b[12:]
		if al(nsz)+al(dsz) > len(b) {
			return ""
		}
		name, desc := b[:nsz], b[al(nsz):al(nsz)+int(dsz)]
		if typ == 3 && nsz == 4 && string(name) == "GNU\x00" { // NT_GNU_BUILD_ID
			return hex.EncodeToString(desc)
		}
		b = b[al(nsz)+al(dsz):]
	}
	return ""
}
