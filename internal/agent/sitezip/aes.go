// Package sitezip packs a site into one ZIP and turns such a ZIP back into a tar stream. Its files run only inside the sealed unit
// of the agent.
package sitezip

import (
	"archive/zip"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // the format prescribes it
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

// The encryption is that of WinZip, version AE-2 with AES-256: https://www.winzip.com/en/support/aes-encryption/
const (
	methodAES   = 99
	extraAES    = 0x9901
	extraTime   = 0x5455 // of Info-ZIP
	versionAES  = 51
	saltSize    = 16
	checkSize   = 2 // tells most wrong passwords at once
	macSize     = 10
	keySize     = 32
	kdfRounds   = 1000
	flagSecret  = 1
	flagUTF8    = 0x800
	flagSizes   = 8 // the sizes follow the content
	withCRC     = 1 // AE-1
	withoutCRC  = 2 // AE-2
	deflateRate = 5 // the level archive/zip uses, too
)

var (
	errPassword = errors.New("the password of this ZIP is not the right one")
	errDamaged  = errors.New("the ZIP is damaged")
)

// aesExtra describes an encrypted entry. method is how it was compressed before.
func aesExtra(method uint16) []byte {
	extra := binary.LittleEndian.AppendUint16(nil, extraAES)
	extra = binary.LittleEndian.AppendUint16(extra, 7)
	extra = binary.LittleEndian.AppendUint16(extra, withoutCRC)
	extra = append(extra, 'A', 'E', 3) // AES-256
	return binary.LittleEndian.AppendUint16(extra, method)
}

// innerMethod reads what aesExtra wrote. The panel wrote AE-1 at first, so both are fine.
func innerMethod(extra []byte) (method, version uint16, err error) {
	for len(extra) >= 4 {
		id, size := binary.LittleEndian.Uint16(extra), int(binary.LittleEndian.Uint16(extra[2:]))
		if extra = extra[4:]; size > len(extra) {
			break
		}
		if field := extra[:size]; id == extraAES {
			if size != 7 || string(field[2:4]) != "AE" || field[4] != 3 {
				return 0, 0, errDamaged
			}
			version = binary.LittleEndian.Uint16(field)
			if version != withCRC && version != withoutCRC {
				return 0, 0, errDamaged
			}
			return binary.LittleEndian.Uint16(field[5:]), version, nil
		}
		extra = extra[size:]
	}
	return 0, 0, errDamaged
}

// stream is AES in counter mode as the format wants it: the counter starts at 1 and its lowest byte comes first, unlike in
// cipher.NewCTR.
type stream struct {
	block   cipher.Block
	counter uint64
	key     [4096]byte
	left    []byte
}

func (s *stream) XORKeyStream(dst, src []byte) {
	for len(src) > 0 {
		if len(s.left) == 0 {
			for at := 0; at < len(s.key); at += aes.BlockSize {
				var in [aes.BlockSize]byte
				s.counter++
				binary.LittleEndian.PutUint64(in[:], s.counter)
				s.block.Encrypt(s.key[at:], in[:])
			}
			s.left = s.key[:]
		}
		n := subtle.XORBytes(dst, src, s.left)
		dst, src, s.left = dst[n:], src[n:], s.left[n:]
	}
}

// entryKeys are of one entry only: each has a salt of its own, so no counter is used twice with the same key.
func entryKeys(password string, salt []byte) (s *stream, mac hash.Hash, check []byte, err error) {
	keys, err := pbkdf2.Key(sha1.New, password, salt, kdfRounds, 2*keySize+checkSize)
	if err != nil {
		return nil, nil, nil, err
	}
	block, err := aes.NewCipher(keys[:keySize])
	if err != nil {
		return nil, nil, nil, err
	}
	return &stream{block: block}, hmac.New(sha1.New, keys[keySize:2*keySize]), keys[2*keySize:], nil
}

// sealer encrypts what is written to it.
type sealer struct {
	out    io.Writer
	stream *stream
	mac    hash.Hash
	buffer []byte
}

func newSealer(out io.Writer, password string) (*sealer, error) {
	salt := make([]byte, saltSize)
	_, _ = rand.Read(salt) // never fails
	s, mac, check, err := entryKeys(password, salt)
	if err != nil {
		return nil, err
	}
	if _, err := out.Write(append(salt, check...)); err != nil {
		return nil, err
	}
	return &sealer{out: out, stream: s, mac: mac, buffer: make([]byte, 32<<10)}, nil
}

func (s *sealer) Write(p []byte) (written int, err error) {
	for len(p) > 0 {
		part := s.buffer[:min(len(p), len(s.buffer))]
		s.stream.XORKeyStream(part, p[:len(part)])
		_, _ = s.mac.Write(part) // never fails
		if _, err := s.out.Write(part); err != nil {
			return written, err
		}
		written, p = written+len(part), p[len(part):]
	}
	return written, nil
}

func (s *sealer) finish() error {
	_, err := s.out.Write(s.mac.Sum(nil)[:macSize])
	return err
}

// sealingCompressor compresses, then encrypts, one entry after another.
type sealingCompressor struct {
	password string
	deflate  *flate.Writer
}

type counter struct {
	io.Writer
	count uint64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.count += uint64(n) //nolint:gosec // never negative
	return n, err
}

// add writes an entry by itself, because archive/zip always notes the CRC of the content, and that tells what is in a short file. Without
// it the checksum of the encryption protects the entry.
func (c *sealingCompressor) add(z *zip.Writer, header *zip.FileHeader, content io.Reader) error {
	store := header.Method == zip.Store
	sealHeader(header)
	raw, err := z.CreateRaw(header)
	if err != nil {
		return err
	}
	out := &counter{Writer: raw}
	size, err := c.seal(out, content, store)
	if err != nil {
		return err
	}
	// archive/zip writes these behind the content and into the directory at the end.
	header.CompressedSize64, header.UncompressedSize64 = out.count, uint64(size)                                      //nolint:gosec // never negative
	header.CompressedSize, header.UncompressedSize = short(header.CompressedSize64), short(header.UncompressedSize64) //nolint:staticcheck // archive/zip reads them
	return nil
}

// sealHeader fills in what archive/zip leaves to the caller of CreateRaw.
func sealHeader(h *zip.FileHeader) {
	h.Extra = aesExtra(h.Method)
	h.Method = methodAES
	h.Flags |= flagSecret | flagSizes
	if utf8.ValidString(h.Name) && strings.ContainsFunc(h.Name, func(r rune) bool { return r >= utf8.RuneSelf }) {
		h.Flags |= flagUTF8
	}
	h.ReaderVersion = versionAES
	h.CreatorVersion = h.CreatorVersion&0xff00 | versionAES
	h.SetModTime(h.Modified) //nolint:staticcheck // the only way to the old time fields, which this format needs
	h.Extra = binary.LittleEndian.AppendUint16(h.Extra, extraTime)
	h.Extra = append(h.Extra, 5, 0, 1)                                             // size, and that only the time of the last change follows
	h.Extra = binary.LittleEndian.AppendUint32(h.Extra, uint32(h.Modified.Unix())) //nolint:gosec // the format has 32 bits
}

func short(size uint64) uint32 { return uint32(min(size, math.MaxUint32)) } //nolint:gosec // limited

func (c *sealingCompressor) seal(out io.Writer, content io.Reader, store bool) (size int64, err error) {
	s, err := newSealer(out, c.password)
	if err != nil {
		return 0, err
	}
	if store {
		size, err = io.Copy(s, content)
		return size, errors.Join(err, s.finish())
	}
	if c.deflate == nil {
		if c.deflate, err = flate.NewWriter(s, deflateRate); err != nil {
			return 0, err
		}
	} else {
		c.deflate.Reset(s)
	}
	size, err = io.Copy(c.deflate, content)
	return size, errors.Join(err, c.deflate.Close(), s.finish())
}

// opener decrypts an entry. check says at the end whether it is unchanged.
type opener struct {
	in     io.Reader // without salt, check and checksum
	raw    io.Reader
	stream *stream
	mac    hash.Hash
}

func newOpener(raw io.Reader, size uint64, password string) (*opener, error) {
	const around = saltSize + checkSize + macSize
	if size < around {
		return nil, errDamaged
	}
	head := make([]byte, saltSize+checkSize)
	if _, err := io.ReadFull(raw, head); err != nil {
		return nil, errors.Join(errDamaged, err)
	}
	s, mac, check, err := entryKeys(password, head[:saltSize])
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(check, head[saltSize:]) != 1 {
		return nil, errPassword
	}
	return &opener{in: io.LimitReader(raw, int64(size-around)), raw: raw, stream: s, mac: mac}, nil //nolint:gosec // archive/zip refuses sizes beyond the file
}

func (o *opener) Read(p []byte) (int, error) {
	n, err := o.in.Read(p)
	_, _ = o.mac.Write(p[:n])
	o.stream.XORKeyStream(p[:n], p[:n])
	return n, err
}

func (o *opener) check() error {
	if _, err := io.Copy(io.Discard, o); err != nil { // what follows the end of the compressed data
		return err
	}
	want := make([]byte, macSize)
	if _, err := io.ReadFull(o.raw, want); err != nil {
		return errors.Join(errDamaged, err)
	}
	if !hmac.Equal(want, o.mac.Sum(nil)[:macSize]) {
		return errDamaged
	}
	return nil
}

// hasCRC is false for entries that only their encryption protects.
func hasCRC(f *zip.File) bool {
	_, version, err := innerMethod(f.Extra)
	return f.Method != methodAES || err != nil || version != withoutCRC
}

// openEntry returns the content of an entry, and a check for the time after it was read. The CRC is up to the caller, see hasCRC.
func openEntry(f *zip.File, password string) (io.Reader, func() error, error) {
	raw, err := f.OpenRaw()
	if err != nil {
		return nil, nil, err
	}
	method, check := f.Method, func() error { return nil }
	if method == methodAES {
		if password == "" {
			return nil, nil, errPassword
		}
		o, err := newOpener(raw, f.CompressedSize64, password)
		if err != nil {
			return nil, nil, err
		}
		if method, _, err = innerMethod(f.Extra); err != nil {
			return nil, nil, err
		}
		raw, check = o, o.check
	} else if f.Flags&flagSecret != 0 {
		return nil, nil, errors.New("this kind of encryption is not supported")
	}
	switch method {
	case zip.Store:
		return raw, check, nil
	case zip.Deflate:
		return flate.NewReader(raw), check, nil
	}
	return nil, nil, errDamaged
}
