package server

import (
	"encoding/binary"
	"reflect"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func structure(kind byte, length int, texts string, set func(s []byte)) []byte {
	s := make([]byte, length)
	s[0], s[1] = kind, byte(length)
	set(s)
	return append(s, texts+"\x00\x00"...)
}

func module(size, speed, running uint16, kind byte, large uint32, texts string) []byte {
	return structure(memoryDevice, 0x54, texts, func(s []byte) {
		binary.LittleEndian.PutUint16(s[0x0C:], size)
		binary.LittleEndian.PutUint16(s[0x15:], speed)
		binary.LittleEndian.PutUint16(s[0x20:], running)
		binary.LittleEndian.PutUint32(s[0x1C:], large)
		s[0x12], s[0x17] = kind, 2
	})
}

func TestMemoryModules(t *testing.T) {
	var table []byte
	for _, part := range [][]byte{
		structure(0, 24, "BIOS", func([]byte) {}),
		structure(memoryArray, 23, "", func(s []byte) { s[5], s[6] = 3, 6 }),
		module(16384, 5600, 4800, 0x22, 0, "DIMM 0\x00Samsung\x00SERIAL"),
		module(0x7FFF, 3200, 0, 0x1A, 65536, "DIMM 1\x000x04CB"),
		module(0, 0, 0, 2, 0, "DIMM 2\x00Not Specified"),
		structure(127, 4, "", func([]byte) {}),
	} {
		table = append(table, part...)
	}
	want := ops.SystemMemoryOut{Slots: 3, Ecc: true, Modules: []ops.MemoryModule{
		{Bytes: 16 << 30, Type: "DDR5", Speed: 4800, Maker: "Samsung"}, {Bytes: 64 << 30, Type: "DDR4", Speed: 3200},
	}}
	if got := memoryModules(table); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for end := range table { // a damaged table must not stop the agent
		memoryModules(table[:end])
	}
}

func TestParsePrograms(t *testing.T) {
	got := parsePrograms("installed nginx 1.24.0-2ubuntu7\nconfig-files redis-server 5:7.0.15-1\ninstalled php8.4-fpm 8.4.29-1\n" +
		"installed postgresql-16 16.11-0ubuntu1\ninstalled postgresql-client-16 16.11\n")
	want := []ops.Program{
		{ID: "nginx", Package: "nginx", Version: "1.24.0-2ubuntu7"}, {ID: "php8.4", Package: "php8.4-fpm", Version: "8.4.29-1"},
		{ID: "postgresql", Package: "postgresql-16", Version: "16.11-0ubuntu1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}
