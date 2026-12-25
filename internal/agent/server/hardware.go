package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"strings"

	"bulwarkcp/internal/agent/ops"
)

// Only root may read this table of the firmware, because it also holds serial numbers. Those are never returned.
const firmwareTable = "/sys/firmware/dmi/tables/DMI"

func (a *Agent) SystemMemory(context.Context, ops.SystemMemoryIn) (ops.SystemMemoryOut, error) {
	table, err := os.ReadFile(firmwareTable)
	if errors.Is(err, fs.ErrNotExist) { // many ARM servers and containers have none
		return ops.SystemMemoryOut{}, nil
	}
	if err != nil {
		return ops.SystemMemoryOut{}, err
	}
	return memoryModules(table), nil
}

// Values of the SMBIOS specification, 7.18.2.
var memoryTypes = map[byte]string{
	0x12: "DDR", 0x13: "DDR2", 0x14: "DDR2", 0x18: "DDR3", 0x1A: "DDR4", 0x1B: "LPDDR", 0x1C: "LPDDR2", 0x1D: "LPDDR3", 0x1E: "LPDDR4",
	0x20: "HBM", 0x21: "HBM2", 0x22: "DDR5", 0x23: "LPDDR5", 0x24: "HBM3",
}

const (
	memoryArray  = 16
	memoryDevice = 17
	maxModules   = 256
)

// memoryModules reads the structures of SMBIOS: type, length, handle and fields, then strings that end with an empty one.
func memoryModules(table []byte) (out ops.SystemMemoryOut) {
	for len(table) >= 4 && int(table[1]) >= 4 && int(table[1]) <= len(table) {
		kind, s := table[0], table[:table[1]]
		rest := table[table[1]:]
		end := bytes.Index(rest, []byte{0, 0})
		if end < 0 {
			end = len(rest)
		}
		texts := bytes.Split(rest[:end], []byte{0})
		switch {
		case kind == memoryArray && len(s) > 6 && s[5] == 3: // used as system memory
			out.Ecc = out.Ecc || s[6] >= 4 && s[6] <= 7 // parity, single-bit, multi-bit, CRC
		case kind == memoryDevice && len(s) > 0x12 && out.Slots < maxModules:
			out.Slots++
			if m := memoryModule(s, texts); m.Bytes > 0 {
				out.Modules = append(out.Modules, m)
			}
		}
		table = rest[min(end+2, len(rest)):]
	}
	return out
}

func memoryModule(s []byte, texts [][]byte) (m ops.MemoryModule) {
	word := func(at int) int64 {
		if len(s) < at+2 {
			return 0
		}
		return int64(binary.LittleEndian.Uint16(s[at:]))
	}
	double := func(at int) int64 {
		if len(s) < at+4 {
			return 0
		}
		return int64(binary.LittleEndian.Uint32(s[at:]) & 0x7FFFFFFF)
	}
	switch size := word(0x0C); {
	case size == 0xFFFF: // unknown
	case size == 0x7FFF:
		m.Bytes = double(0x1C) << 20
	case size&0x8000 != 0:
		m.Bytes = (size & 0x7FFF) << 10
	default:
		m.Bytes = size << 20
	}
	m.Type = memoryTypes[s[0x12]]
	// The speed it runs at, else the one it is made for.
	for _, at := range [][2]int{{0x20, 0x58}, {0x15, 0x54}} {
		speed := word(at[0])
		if speed == 0xFFFF {
			speed = double(at[1])
		}
		if speed > 0 {
			m.Speed = speed
			break
		}
	}
	if len(s) > 0x17 {
		if n := int(s[0x17]); n > 0 && n <= len(texts) {
			m.Maker = makerName(texts[n-1])
		}
	}
	return m
}

// makerName leaves out placeholders and codes such as "0x04CB".
func makerName(text []byte) string {
	name := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return -1
		}
		return r
	}, string(text)))
	switch lower := strings.ToLower(name); {
	case strings.HasPrefix(lower, "0x"), strings.HasPrefix(lower, "unknown"), strings.HasPrefix(lower, "not specified"), strings.HasPrefix(lower, "undefined"), lower == "no dimm", lower == "qemu":
		return ""
	}
	return name[:min(len(name), 40)]
}
