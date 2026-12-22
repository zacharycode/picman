package library

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"picman/internal/protocol"
)

// The shared index carries what this Mac worked out about each image — recognized text,
// pixel size, dominant colors, ThumbHash — to the other devices that sync the library
// (Picman on another Mac, iospic on a phone), so they don't have to compute it again.
//
// It lives in .picman/sync/<device>/<shard>.jsonl. Unlike .picman/cache it is synced:
//   - each device only ever writes its own directory, so two devices never produce a
//     Dropbox "conflicted copy";
//   - entries are spread over 64 shards by path, and a shard is rewritten only when its
//     content changed, so reading one more image re-uploads a small file.
//
// It is still derived data: deleting it loses nothing, the next save writes it again.

const (
	sharedIndexSchema  = "picman.shared-index"
	sharedIndexVersion = 1
	sharedIndexShards  = 64
)

type sharedHeader struct {
	Schema  string `json:"schema"`
	Version int    `json:"version"`
	Device  string `json:"device"`
	Engine  string `json:"engine"` // recognizer that produced the text
}

type sharedColor struct {
	Hex   string  `json:"hex"`
	Share float32 `json:"share"`
}

type sharedLine struct {
	Path      string        `json:"path"`
	Bytes     int64         `json:"bytes"`
	Modified  int64         `json:"mtime"` // seconds; Dropbox keeps no finer time
	Width     uint32        `json:"w,omitempty"`
	Height    uint32        `json:"h,omitempty"`
	ThumbHash string        `json:"thumbHash,omitempty"`
	Palette   []sharedColor `json:"palette,omitempty"`
	Text      string        `json:"text,omitempty"`
	Read      bool          `json:"read,omitempty"` // text recognition ran, even if it found none
}

// SharedIndexDir is the synced directory that holds every device's shared index.
func SharedIndexDir(root string) string {
	return filepath.Join(root, protocol.MetadataDirName, protocol.SyncDirName)
}

func sharedShard(rel string) int {
	// FNV-1a over the NFC form, so the same file lands in the same shard on every system.
	var h uint32 = 2166136261
	for _, c := range []byte(norm.NFC.String(rel)) {
		h ^= uint32(c)
		h *= 16777619
	}
	return int(h % sharedIndexShards)
}

func validDeviceID(id string) bool {
	if len(id) < 4 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// DeviceID returns this Mac's stable random id, created on first use in dir, where the app
// keeps its settings (never inside a library, which is synced).
func DeviceID(dir string) (string, error) {
	path := filepath.Join(dir, "device-id")
	if data, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(data)); validDeviceID(id) {
			return id, nil
		}
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	id := "mac-" + hex.EncodeToString(b[:])
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return id, os.WriteFile(path, []byte(id+"\n"), 0o644)
}

// WriteSharedIndex brings this device's shared index in line with assets and text (which
// may be nil), rewriting only the shards whose content changed. It returns how many were.
func WriteSharedIndex(root, device string, assets []AssetRecord, text *TextIndex) (int, error) {
	if !validDeviceID(device) {
		return 0, fmt.Errorf("invalid device id %q", device)
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return 0, fmt.Errorf("library is not available: %s", root)
	}
	var shards [sharedIndexShards][]sharedLine
	for i := range assets {
		a := &assets[i]
		l := sharedLine{
			Path: a.RelativePath, Bytes: a.Bytes, Modified: a.ModifiedUnix,
			Width: a.Width, Height: a.Height, ThumbHash: a.ThumbHash,
		}
		for _, c := range a.Palette {
			// Two decimals: the third changes nothing for color search and only bloats the file.
			l.Palette = append(l.Palette, sharedColor{Hex: fmt.Sprintf("%02X%02X%02X", c.R, c.G, c.B), Share: float32(int(c.Share*100+0.5)) / 100})
		}
		if text != nil {
			if e := text.lookup(a); e != nil && !e.Failed {
				l.Text, l.Read = e.Text, true
			}
		}
		if l.Width == 0 && l.ThumbHash == "" && len(l.Palette) == 0 && !l.Read {
			continue
		}
		n := sharedShard(a.RelativePath)
		shards[n] = append(shards[n], l)
	}

	dir := filepath.Join(SharedIndexDir(root), device)
	head, _ := json.Marshal(sharedHeader{Schema: sharedIndexSchema, Version: sharedIndexVersion, Device: device, Engine: TextIndexEngine})
	written := 0
	for n, lines := range shards {
		path := filepath.Join(dir, fmt.Sprintf("%02x.jsonl", n))
		if len(lines) == 0 {
			if err := os.Remove(path); err == nil {
				written++
			} else if !errors.Is(err, os.ErrNotExist) {
				return written, err
			}
			continue
		}
		slices.SortFunc(lines, func(a, b sharedLine) int { return strings.Compare(a.Path, b.Path) })
		var b bytes.Buffer
		b.Write(head)
		b.WriteByte('\n')
		for i := range lines {
			line, err := json.Marshal(&lines[i])
			if err != nil {
				return written, err
			}
			b.Write(line)
			b.WriteByte('\n')
		}
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b.Bytes()) {
			continue
		}
		if err := protocol.AtomicWriteFile(path, b.Bytes(), 0o644); err != nil {
			return written, err
		}
		written++
	}
	return written, nil
}

// ImportSharedText fills x with text other devices already recognized, for images x has
// not read yet, and returns how many it took. Only results of the same recognizer count.
func ImportSharedText(x *TextIndex, self string, assets []AssetRecord) int {
	missing := map[string]*AssetRecord{}
	for i := range assets {
		a := &assets[i]
		if Indexable(a.Kind) && x.lookup(a) == nil {
			missing[norm.NFC.String(a.RelativePath)] = a
		}
	}
	if len(missing) == 0 {
		return 0
	}
	files, _ := filepath.Glob(filepath.Join(SharedIndexDir(x.root), "*", "*.jsonl"))
	taken := 0
	for _, path := range files {
		if filepath.Base(filepath.Dir(path)) == self {
			continue
		}
		taken += importSharedShard(x, path, missing)
	}
	return taken
}

func importSharedShard(x *TextIndex, path string, missing map[string]*AssetRecord) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	var h sharedHeader
	if !sc.Scan() || json.Unmarshal(sc.Bytes(), &h) != nil ||
		h.Schema != sharedIndexSchema || h.Version != sharedIndexVersion || h.Engine != TextIndexEngine {
		return 0
	}
	taken := 0
	for sc.Scan() {
		var l sharedLine
		if json.Unmarshal(sc.Bytes(), &l) != nil || !l.Read {
			continue
		}
		key := norm.NFC.String(l.Path)
		a := missing[key]
		if a == nil || a.Bytes != l.Bytes || a.ModifiedUnix != l.Modified {
			continue
		}
		x.Put(a.RelativePath, a.Bytes, a.ModifiedNS, l.Text, false)
		delete(missing, key)
		taken++
	}
	return taken
}
