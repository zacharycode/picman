package protocol

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	packURIPrefix = "pack://"
	packIdxMagic  = "PMTP"
	// packIdxVer 2: thumbnails are JPEG/PNG. A pack of another version (v1 held
	// HEIC thumbnails, slow to decode) is deleted on open and regenerated.
	packIdxVer = uint32(2)

	// DefaultThumbCacheMaxBytes is the default for an explicit PruneToLimit call.
	// The app never prunes automatically: every asset keeps its thumbnail
	// (~70-130 KB each, ~1-1.5 GB per 10,000 images).
	DefaultThumbCacheMaxBytes int64 = 2 * 1024 * 1024 * 1024
)

// PackThumbURI builds a catalog thumbnail URI referencing a blob inside thumbs.pack.
func PackThumbURI(key string) string {
	return packURIPrefix + key
}

// ParsePackThumbURI extracts the pack key if path is a pack:// URI.
func ParsePackThumbURI(path string) (string, bool) {
	if key, ok := strings.CutPrefix(path, packURIPrefix); ok && key != "" {
		return key, true
	}
	return "", false
}

// ThumbPackMeta describes an indexed thumbnail entry inside thumbs.pack.
type ThumbPackMeta struct {
	Offset     int64
	Length     uint32
	Width      uint32
	Height     uint32
	LastAccess int64
}

type packEntry struct {
	offset     int64
	length     uint32
	width      uint16
	height     uint16
	lastAccess atomic.Int64
}

// ThumbPack stores all Retina thumbnails in a single append-only packfile
// (.picman/cache/thumbnails/thumbs.pack) with a compact atomic binary index (thumbs.idx).
// Benefits on Apple Silicon / APFS:
//   - Zero 4KB APFS block alignment waste and zero 25k inode/dir-scan overhead.
//   - Concurrent lock-free POSIX pread(2) reads (1 syscall per thumbnail, ~5µs).
//   - Atomic O(1) LRU compaction when total size exceeds the automatic capacity limit.
type ThumbPack struct {
	root     string
	dir      string
	packPath string
	idxPath  string

	mu        sync.RWMutex
	file      *os.File
	fileSize  int64
	liveBytes int64
	entries   map[string]*packEntry
	dirty     bool
	dirReady  bool

	flushMu    sync.Mutex
	flushTimer *time.Timer
}

var (
	packRegistryMu sync.Mutex
	packRegistry   = map[string]*ThumbPack{}
)

// OpenThumbPack returns the shared ThumbPack instance for a library root.
func OpenThumbPack(root string) *ThumbPack {
	clean := filepath.Clean(root)
	packRegistryMu.Lock()
	defer packRegistryMu.Unlock()
	if tp, ok := packRegistry[clean]; ok {
		return tp
	}
	dir := ThumbnailsDir(clean)
	tp := &ThumbPack{
		root:     clean,
		dir:      dir,
		packPath: filepath.Join(dir, "thumbs.pack"),
		idxPath:  filepath.Join(dir, "thumbs.idx"),
		entries:  make(map[string]*packEntry, 256),
	}
	tp.loadExisting()
	packRegistry[clean] = tp
	return tp
}

// CloseThumbPack flushes and closes the shared pack for root.
func CloseThumbPack(root string) {
	clean := filepath.Clean(root)
	packRegistryMu.Lock()
	tp, ok := packRegistry[clean]
	if ok {
		delete(packRegistry, clean)
	}
	packRegistryMu.Unlock()
	if ok {
		tp.Close()
	}
}

// CloseAllThumbPacks flushes and closes every open ThumbPack cleanly.
func CloseAllThumbPacks() {
	packRegistryMu.Lock()
	list := make([]*ThumbPack, 0, len(packRegistry))
	for k, tp := range packRegistry {
		list = append(list, tp)
		delete(packRegistry, k)
	}
	packRegistryMu.Unlock()
	for _, tp := range list {
		tp.Close()
	}
}

func (tp *ThumbPack) loadExisting() {
	st, err := os.Stat(tp.packPath)
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	data, err := os.ReadFile(tp.idxPath)
	if err != nil || len(data) < 12 {
		return
	}
	if string(data[:4]) != packIdxMagic || binary.LittleEndian.Uint32(data[4:8]) != packIdxVer {
		// Another format: start over rather than append behind dead bytes. The
		// catalog sees its thumbnails missing and regenerates them.
		_ = os.Remove(tp.packPath)
		_ = os.Remove(tp.idxPath)
		return
	}
	count := int(binary.LittleEndian.Uint32(data[8:12]))
	if count < 0 || count > 5_000_000 {
		return
	}
	f, err := os.OpenFile(tp.packPath, os.O_RDWR, 0o644)
	if err != nil {
		return
	}
	fileSize := st.Size()
	entries := make(map[string]*packEntry, count)
	var live int64

	pos := 12
	for i := 0; i < count && pos < len(data); i++ {
		if pos+1 > len(data) {
			break
		}
		kLen := int(data[pos])
		pos++
		if pos+kLen+24 > len(data) {
			break
		}
		key := string(data[pos : pos+kLen])
		pos += kLen
		off := int64(binary.LittleEndian.Uint64(data[pos : pos+8]))
		length := binary.LittleEndian.Uint32(data[pos+8 : pos+12])
		w := binary.LittleEndian.Uint16(data[pos+12 : pos+14])
		h := binary.LittleEndian.Uint16(data[pos+14 : pos+16])
		lastAcc := int64(binary.LittleEndian.Uint64(data[pos+16 : pos+24]))
		pos += 24
		if off < 0 || off+int64(length) > fileSize || length == 0 {
			continue
		}
		ent := &packEntry{
			offset: off,
			length: length,
			width:  w,
			height: h,
		}
		ent.lastAccess.Store(lastAcc)
		entries[key] = ent
		live += int64(length)
	}
	tp.file = f
	tp.fileSize = fileSize
	tp.liveBytes = live
	tp.entries = entries
	tp.dirReady = true
}

func (tp *ThumbPack) ensureOpenLocked() error {
	if tp.file != nil {
		return nil
	}
	if !tp.dirReady {
		if err := os.MkdirAll(tp.dir, 0o755); err != nil {
			return err
		}
		_ = MarkCacheLocal(CacheDir(tp.root))
		tp.dirReady = true
	}
	f, err := os.OpenFile(tp.packPath, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	tp.file = f
	tp.fileSize = st.Size()
	return nil
}

// Lookup checks in-memory O(1) index without touching disk.
func (tp *ThumbPack) Lookup(key string) (ThumbPackMeta, bool) {
	tp.mu.RLock()
	ent, ok := tp.entries[key]
	if !ok {
		tp.mu.RUnlock()
		return ThumbPackMeta{}, false
	}
	meta := ThumbPackMeta{
		Offset:     ent.offset,
		Length:     ent.length,
		Width:      uint32(ent.width),
		Height:     uint32(ent.height),
		LastAccess: ent.lastAccess.Load(),
	}
	tp.mu.RUnlock()
	return meta, true
}

// Has reports whether key is cached in the packfile.
func (tp *ThumbPack) Has(key string) bool {
	tp.mu.RLock()
	_, ok := tp.entries[key]
	tp.mu.RUnlock()
	return ok
}

// Read fetches encoded thumbnail bytes via a single concurrent POSIX pread(2) syscall.
func (tp *ThumbPack) Read(key string) ([]byte, ThumbPackMeta, bool) {
	tp.mu.RLock()
	ent, ok := tp.entries[key]
	if !ok || tp.file == nil {
		tp.mu.RUnlock()
		return nil, ThumbPackMeta{}, false
	}
	buf := make([]byte, ent.length)
	n, err := tp.file.ReadAt(buf, ent.offset)
	if err != nil || n != int(ent.length) {
		tp.mu.RUnlock()
		return nil, ThumbPackMeta{}, false
	}
	now := time.Now().Unix()
	ent.lastAccess.Store(now)
	meta := ThumbPackMeta{
		Offset:     ent.offset,
		Length:     ent.length,
		Width:      uint32(ent.width),
		Height:     uint32(ent.height),
		LastAccess: now,
	}
	tp.mu.RUnlock()
	return buf, meta, true
}

// Put appends an encoded thumbnail blob into thumbs.pack and updates the index.
func (tp *ThumbPack) Put(key string, data []byte, width, height uint32) error {
	if key == "" || len(data) == 0 || len(key) > 255 {
		return errors.New("invalid pack entry")
	}
	tp.mu.Lock()
	if err := tp.ensureOpenLocked(); err != nil {
		tp.mu.Unlock()
		return err
	}
	off := tp.fileSize
	n, err := tp.file.WriteAt(data, off)
	if err != nil || n != len(data) {
		tp.mu.Unlock()
		if err == nil {
			err = io.ErrShortWrite
		}
		return err
	}
	tp.fileSize = off + int64(len(data))
	if old, exists := tp.entries[key]; exists {
		tp.liveBytes -= int64(old.length)
	}
	ent := &packEntry{
		offset: off,
		length: uint32(len(data)),
		width:  uint16(min(width, 65535)),
		height: uint16(min(height, 65535)),
	}
	ent.lastAccess.Store(time.Now().Unix())
	tp.entries[key] = ent
	tp.liveBytes += int64(len(data))
	tp.dirty = true
	tp.mu.Unlock()

	tp.scheduleFlush()
	return nil
}

func (tp *ThumbPack) scheduleFlush() {
	tp.flushMu.Lock()
	if tp.flushTimer == nil {
		tp.flushTimer = time.AfterFunc(300*time.Millisecond, func() {
			tp.flushMu.Lock()
			tp.flushTimer = nil
			tp.flushMu.Unlock()
			_ = tp.FlushIndex()
		})
	}
	tp.flushMu.Unlock()
}

// FlushIndex atomically persists thumbs.idx to disk if dirty.
func (tp *ThumbPack) FlushIndex() error {
	tp.mu.Lock()
	if !tp.dirty || len(tp.entries) == 0 {
		tp.mu.Unlock()
		return nil
	}
	if err := os.MkdirAll(tp.dir, 0o755); err != nil {
		tp.mu.Unlock()
		return err
	}
	tmp, err := os.CreateTemp(tp.dir, ".thumbs-idx-*.tmp")
	if err != nil {
		tp.mu.Unlock()
		return err
	}
	tmpPath := tmp.Name()
	bw := bufio.NewWriterSize(tmp, 128*1024)

	var hdr [12]byte
	copy(hdr[:4], packIdxMagic)
	binary.LittleEndian.PutUint32(hdr[4:8], packIdxVer)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(tp.entries)))
	_, err = bw.Write(hdr[:])

	var rec [24]byte
	for k, ent := range tp.entries {
		if err != nil {
			break
		}
		_ = bw.WriteByte(byte(len(k)))
		_, err = bw.WriteString(k)
		if err != nil {
			break
		}
		binary.LittleEndian.PutUint64(rec[0:8], uint64(ent.offset))
		binary.LittleEndian.PutUint32(rec[8:12], ent.length)
		binary.LittleEndian.PutUint16(rec[12:14], ent.width)
		binary.LittleEndian.PutUint16(rec[14:16], ent.height)
		binary.LittleEndian.PutUint64(rec[16:24], uint64(ent.lastAccess.Load()))
		_, err = bw.Write(rec[:])
	}
	if err == nil {
		err = bw.Flush()
	}
	if err == nil {
		err = tmp.Close()
	} else {
		_ = tmp.Close()
	}
	if err != nil {
		_ = os.Remove(tmpPath)
		tp.mu.Unlock()
		return err
	}
	if err := os.Rename(tmpPath, tp.idxPath); err != nil {
		_ = os.Remove(tmpPath)
		tp.mu.Unlock()
		return err
	}
	tp.dirty = false
	tp.mu.Unlock()
	return nil
}

// Stats returns O(1) cached entry count and total packfile bytes on disk.
func (tp *ThumbPack) Stats() (count int, diskBytes int64) {
	tp.mu.RLock()
	count = len(tp.entries)
	diskBytes = tp.fileSize
	tp.mu.RUnlock()
	return count, diskBytes
}

// PruneToLimit compacts thumbs.pack keeping the most-recently-accessed thumbnails within maxBytes.
func (tp *ThumbPack) PruneToLimit(maxBytes int64) (removed int, count int, diskBytes int64) {
	if maxBytes <= 0 {
		maxBytes = DefaultThumbCacheMaxBytes
	}
	tp.mu.Lock()
	defer tp.mu.Unlock()

	if tp.file == nil || (tp.fileSize <= maxBytes && tp.fileSize-tp.liveBytes < 16*1024*1024) {
		return 0, len(tp.entries), tp.fileSize
	}

	type kv struct {
		key string
		ent *packEntry
		acc int64
	}
	all := make([]kv, 0, len(tp.entries))
	for k, e := range tp.entries {
		all = append(all, kv{key: k, ent: e, acc: e.lastAccess.Load()})
	}
	// Keep newest accessed entries first
	slices.SortFunc(all, func(a, b kv) int {
		if a.acc > b.acc {
			return -1
		}
		if a.acc < b.acc {
			return 1
		}
		return strings.Compare(a.key, b.key)
	})

	targetBytes := maxBytes
	if tp.fileSize > maxBytes {
		targetBytes = int64(float64(maxBytes) * 0.88)
	}
	var kept []kv
	var accBytes int64
	for _, item := range all {
		if accBytes+int64(item.ent.length) > targetBytes && len(kept) > 0 {
			removed++
			continue
		}
		kept = append(kept, item)
		accBytes += int64(item.ent.length)
	}

	tmpPack, err := os.CreateTemp(tp.dir, ".thumbs-pack-*.tmp")
	if err != nil {
		return 0, len(tp.entries), tp.fileSize
	}
	tmpPackPath := tmpPack.Name()
	bw := bufio.NewWriterSize(tmpPack, 256*1024)

	newEntries := make(map[string]*packEntry, len(kept))
	var newOff int64
	var copyBuf []byte
	for _, item := range kept {
		if cap(copyBuf) < int(item.ent.length) {
			copyBuf = make([]byte, item.ent.length)
		}
		buf := copyBuf[:item.ent.length]
		n, rerr := tp.file.ReadAt(buf, item.ent.offset)
		if rerr != nil || n != int(item.ent.length) {
			removed++
			continue
		}
		if _, werr := bw.Write(buf); werr != nil {
			_ = tmpPack.Close()
			_ = os.Remove(tmpPackPath)
			return 0, len(tp.entries), tp.fileSize
		}
		ne := &packEntry{
			offset: newOff,
			length: item.ent.length,
			width:  item.ent.width,
			height: item.ent.height,
		}
		ne.lastAccess.Store(item.acc)
		newEntries[item.key] = ne
		newOff += int64(item.ent.length)
	}
	if err := bw.Flush(); err != nil {
		_ = tmpPack.Close()
		_ = os.Remove(tmpPackPath)
		return 0, len(tp.entries), tp.fileSize
	}
	if err := tmpPack.Close(); err != nil {
		_ = os.Remove(tmpPackPath)
		return 0, len(tp.entries), tp.fileSize
	}

	_ = tp.file.Close()
	tp.file = nil
	if err := os.Rename(tmpPackPath, tp.packPath); err != nil {
		_ = os.Remove(tmpPackPath)
		return 0, len(tp.entries), tp.fileSize
	}
	if f, err := os.OpenFile(tp.packPath, os.O_RDWR, 0o644); err == nil {
		tp.file = f
	}
	tp.entries = newEntries
	tp.fileSize = newOff
	tp.liveBytes = newOff
	tp.dirty = true

	// Persist compacted index immediately
	tp.mu.Unlock()
	_ = tp.FlushIndex()
	tp.mu.Lock()
	return removed, len(tp.entries), tp.fileSize
}

// Clear removes thumbs.pack, thumbs.idx, and any legacy thumbnail subdirectories.
func (tp *ThumbPack) Clear() error {
	tp.flushMu.Lock()
	if tp.flushTimer != nil {
		tp.flushTimer.Stop()
		tp.flushTimer = nil
	}
	tp.flushMu.Unlock()

	tp.mu.Lock()
	if tp.file != nil {
		_ = tp.file.Close()
		tp.file = nil
	}
	clear(tp.entries)
	tp.fileSize = 0
	tp.liveBytes = 0
	tp.dirty = false
	tp.dirReady = false
	tp.mu.Unlock()

	return os.RemoveAll(tp.dir)
}

// Close flushes pending index updates and closes the underlying packfile descriptor.
func (tp *ThumbPack) Close() {
	tp.flushMu.Lock()
	if tp.flushTimer != nil {
		tp.flushTimer.Stop()
		tp.flushTimer = nil
	}
	tp.flushMu.Unlock()

	_ = tp.FlushIndex()

	tp.mu.Lock()
	if tp.file != nil {
		_ = tp.file.Close()
		tp.file = nil
	}
	tp.mu.Unlock()
}
