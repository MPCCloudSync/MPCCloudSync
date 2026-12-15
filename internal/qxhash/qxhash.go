// Package qxhash implements Microsoft's QuickXorHash, the content hash OneDrive (personal and business) reports for
// every file. It is a 160-bit hash: each input byte is XORed into a circular 160-bit register at a bit offset that
// advances by 11 per byte, and the total length is XORed into the last 8 bytes at the end.
package qxhash

import (
	"encoding/base64"
	"hash"
)

const (
	widthBits = 160
	shift     = 11
	cells     = (widthBits-1)/64 + 1 // 3 x 64-bit cells; the last one holds 32 bits
	Size      = (widthBits-1)/8 + 1  // 20 bytes
	BlockSize = 64
)

type digest struct {
	data       [cells]uint64
	shiftSoFar int
	length     uint64
}

// New returns a hash.Hash computing QuickXorHash.
func New() hash.Hash { return &digest{} }

func (d *digest) Size() int      { return Size }
func (d *digest) BlockSize() int { return BlockSize }
func (d *digest) Reset()         { *d = digest{} }

func (d *digest) Write(p []byte) (int, error) {
	n := len(p)
	if n == 0 {
		return 0, nil
	}
	cur := d.shiftSoFar
	idx := cur / 64
	off := cur % 64
	iterations := n
	if iterations > widthBits {
		iterations = widthBits
	}
	for i := 0; i < iterations; i++ {
		last := idx == cells-1
		bitsInCell := 64
		if last {
			bitsInCell = widthBits % 64
		}
		if off <= bitsInCell-8 {
			for j := i; j < n; j += widthBits {
				d.data[idx] ^= uint64(p[j]) << uint(off)
			}
		} else {
			idx2 := idx + 1
			if last {
				idx2 = 0
			}
			low := uint(bitsInCell - off)
			var x byte
			for j := i; j < n; j += widthBits {
				x ^= p[j]
			}
			d.data[idx] ^= uint64(x) << uint(off)
			d.data[idx2] ^= uint64(x) >> low
		}
		off += shift
		for off >= bitsInCell {
			if last {
				idx = 0
			} else {
				idx++
			}
			off -= bitsInCell
			last = idx == cells-1
			bitsInCell = 64
			if last {
				bitsInCell = widthBits % 64
			}
		}
	}
	d.shiftSoFar = (d.shiftSoFar + shift*(n%widthBits)) % widthBits
	d.length += uint64(n)
	return n, nil
}

func (d *digest) Sum(b []byte) []byte {
	var out [cells * 8]byte
	for i, v := range d.data {
		for k := 0; k < 8; k++ {
			out[i*8+k] = byte(v >> (8 * uint(k)))
		}
	}
	res := out[:Size]
	for k := 0; k < 8; k++ {
		res[widthBits/8-8+k] ^= byte(d.length >> (8 * uint(k)))
	}
	return append(b, res...)
}

// Base64 is the form OneDrive reports (hashes.quickXorHash).
func Base64(h hash.Hash) string { return base64.StdEncoding.EncodeToString(h.Sum(nil)) }
