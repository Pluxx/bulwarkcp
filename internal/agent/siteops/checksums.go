package siteops

import (
	"crypto/md5" //nolint:gosec // it finds damage, not forgery: whoever changes a file in the drive changes its checksum, too
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
)

// Checksums are the kinds that Google Drive and OneDrive offer and we can compute, by their names in rclone, the best first.
var Checksums = []string{"sha256", "quickxor", "md5"}

func newChecksum(kind string) (hash.Hash, error) {
	switch kind {
	case "sha256":
		return sha256.New(), nil
	case "quickxor":
		return &quickXor{}, nil
	case "md5":
		return md5.New(), nil //nolint:gosec // see above
	}
	return nil, errors.New("unknown kind of checksum")
}

const (
	quickXorSize  = 20
	quickXorShift = 11
)

// quickXor is the only checksum that every kind of OneDrive has: each byte is XORed into a ring of 160 bits, 11 bits after the last one.
// https://learn.microsoft.com/en-us/onedrive/developer/code-snippets/quickxorhash
type quickXor struct {
	ring [quickXorSize]byte
	bit  int
	size uint64
}

func (q *quickXor) Write(p []byte) (int, error) {
	for _, b := range p {
		at, shift := q.bit/8, q.bit%8
		q.ring[at] ^= b << shift
		q.ring[(at+1)%quickXorSize] ^= byte(uint16(b) << shift >> 8)
		q.bit = (q.bit + quickXorShift) % (quickXorSize * 8)
	}
	q.size += uint64(len(p))
	return len(p), nil
}

func (q *quickXor) Sum(b []byte) []byte {
	out := q.ring
	var size [8]byte
	binary.LittleEndian.PutUint64(size[:], q.size)
	for i, part := range size {
		out[quickXorSize-len(size)+i] ^= part
	}
	return append(b, out[:]...)
}

func (q *quickXor) Reset()       { *q = quickXor{} }
func (*quickXor) Size() int      { return quickXorSize }
func (*quickXor) BlockSize() int { return 64 }
