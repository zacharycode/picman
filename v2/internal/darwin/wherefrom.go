package darwin

import (
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf16"
)

// Where a file came from, as macOS keeps it: the extended attribute
// com.apple.metadata:kMDItemWhereFroms, a binary property list of strings,
// the file's address first and the page it was on after, as browsers write
// it for downloads. Finder shows it as 来源 (Where from) in Get Info and
// Spotlight finds files by it. It is part of the file on the Mac: copies
// and moves in Finder, AirDrop and iCloud Drive keep it, while the image's
// bytes are not changed.

const whereFromsAttr = "com.apple.metadata:kMDItemWhereFroms"

// SourceURLs returns http(s) addresses among urls, in order, without
// repeats: what is worth keeping as where a file came from.
func SourceURLs(urls ...string) []string {
	var out []string
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			continue
		}
		dup := false
		for _, o := range out {
			dup = dup || o == u
		}
		if !dup {
			out = append(out, u)
		}
	}
	return out
}

// encodeStringsPlist writes strs as a binary property list array.
func encodeStringsPlist(strs []string) []byte {
	n := len(strs) + 1 // the array is object 0
	refSize := 1
	if n > 255 {
		refSize = 2
	}
	buf := []byte("bplist00")
	offsets := make([]int, 0, n)
	marker := func(kind byte, count int) {
		if count < 15 {
			buf = append(buf, kind<<4|byte(count))
			return
		}
		buf = append(buf, kind<<4|0xF)
		switch {
		case count < 1<<8:
			buf = append(buf, 0x10, byte(count))
		case count < 1<<16:
			buf = append(buf, 0x11, byte(count>>8), byte(count))
		default:
			buf = append(buf, 0x12, byte(count>>24), byte(count>>16), byte(count>>8), byte(count))
		}
	}
	ref := func(i int) {
		if refSize == 1 {
			buf = append(buf, byte(i))
		} else {
			buf = append(buf, byte(i>>8), byte(i))
		}
	}
	offsets = append(offsets, len(buf))
	marker(0xA, len(strs))
	for i := range strs {
		ref(i + 1)
	}
	for _, s := range strs {
		offsets = append(offsets, len(buf))
		ascii := true
		for i := 0; i < len(s); i++ {
			ascii = ascii && s[i] < 0x80
		}
		if ascii {
			marker(0x5, len(s))
			buf = append(buf, s...)
		} else {
			u := utf16.Encode([]rune(s))
			marker(0x6, len(u))
			for _, c := range u {
				buf = append(buf, byte(c>>8), byte(c))
			}
		}
	}
	tableAt := len(buf)
	offSize := 1
	for tableAt >= 1<<(8*offSize) {
		offSize++
	}
	for _, o := range offsets {
		for b := offSize - 1; b >= 0; b-- {
			buf = append(buf, byte(o>>(8*b)))
		}
	}
	trailer := make([]byte, 32)
	trailer[6] = byte(offSize)
	trailer[7] = byte(refSize)
	binary.BigEndian.PutUint64(trailer[8:], uint64(n))
	binary.BigEndian.PutUint64(trailer[16:], 0)
	binary.BigEndian.PutUint64(trailer[24:], uint64(tableAt))
	return append(buf, trailer...)
}

var errPlist = errors.New("not a list of strings")

// decodeStringsPlist reads the strings of a binary property list that is
// an array of strings (or one string).
func decodeStringsPlist(b []byte) ([]string, error) {
	if len(b) < 40 || string(b[:8]) != "bplist00" {
		return nil, errPlist
	}
	t := b[len(b)-32:]
	offSize, refSize := int(t[6]), int(t[7])
	count := binary.BigEndian.Uint64(t[8:])
	top := binary.BigEndian.Uint64(t[16:])
	tableAt := binary.BigEndian.Uint64(t[24:])
	if offSize < 1 || offSize > 8 || refSize < 1 || refSize > 8 || count > 1<<16 || top >= count || tableAt+count*uint64(offSize) > uint64(len(b)-32) {
		return nil, errPlist
	}
	readN := func(at, size int) (int, bool) {
		if at < 0 || at+size > len(b) {
			return 0, false
		}
		v := 0
		for i := 0; i < size; i++ {
			v = v<<8 | int(b[at+i])
		}
		return v, true
	}
	offset := func(i int) (int, bool) {
		if i < 0 || uint64(i) >= count {
			return 0, false
		}
		return readN(int(tableAt)+i*offSize, offSize)
	}
	// length reads an object's count at at, and where its data starts.
	length := func(at int) (kind byte, n, data int, ok bool) {
		if at >= len(b) {
			return 0, 0, 0, false
		}
		kind, n, data = b[at]>>4, int(b[at]&0xF), at+1
		if n == 0xF {
			if data >= len(b) || b[data]>>4 != 0x1 {
				return 0, 0, 0, false
			}
			size := 1 << (b[data] & 0xF)
			if size > 4 {
				return 0, 0, 0, false
			}
			n, ok = readN(data+1, size)
			if !ok {
				return 0, 0, 0, false
			}
			data += 1 + size
		}
		return kind, n, data, true
	}
	str := func(i int) (string, bool) {
		at, ok := offset(i)
		if !ok {
			return "", false
		}
		kind, n, data, ok := length(at)
		if !ok {
			return "", false
		}
		switch kind {
		case 0x5:
			if data+n > len(b) {
				return "", false
			}
			return string(b[data : data+n]), true
		case 0x6:
			if data+2*n > len(b) {
				return "", false
			}
			u := make([]uint16, n)
			for k := range u {
				u[k] = binary.BigEndian.Uint16(b[data+2*k:])
			}
			return string(utf16.Decode(u)), true
		}
		return "", false
	}
	at, ok := offset(int(top))
	if !ok {
		return nil, errPlist
	}
	kind, n, data, ok := length(at)
	if !ok {
		return nil, errPlist
	}
	if kind != 0xA {
		if s, ok := str(int(top)); ok {
			return []string{s}, nil
		}
		return nil, errPlist
	}
	var out []string
	for k := 0; k < n; k++ {
		r, ok := readN(data+k*refSize, refSize)
		if !ok {
			return nil, errPlist
		}
		if s, ok := str(r); ok {
			out = append(out, s)
		}
	}
	return out, nil
}
