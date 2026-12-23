package library

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"picman/internal/protocol"
)

// TextIndex holds the text recognized inside each image (OCR), so the search box finds
// images by the words they show. It is derived data: it lives in
// .picman/cache/text-index.jsonl and is rebuilt from the images when missing or when the
// recognizer changes. This file stays on this Mac; what it holds reaches other devices
// through the shared index (sharedindex.go).
//
// Entries are keyed by relative path and remember the file's size and modification
// time; an entry whose file changed no longer matches and the image is read again. A
// file moved to another folder keeps its text (matched by name, size and time).
//
// The index is shared between the UI thread (search) and the background indexer, so
// every access goes through mu.
type TextIndex struct {
	mu      sync.RWMutex
	root    string
	entries map[string]*textEntry
	// gen counts changes; saved is the gen last written to disk.
	gen, saved uint64
}

type textEntry struct {
	Bytes      int64
	ModifiedNS int64
	Text       string // as recognized, one line per text line
	search     string // normalized, whitespace removed
	Failed     bool   // the image could not be read; not retried until it changes
}

// TextIndexEngine names the recognizer and its settings. Changing it discards every
// stored result so the library is read again with the new recognizer.
const TextIndexEngine = "apple-vision-accurate-zh-en-2048-v1"

const (
	textIndexFile    = "text-index.jsonl"
	textIndexVersion = 1
)

type textIndexHeader struct {
	Version int    `json:"version"`
	Engine  string `json:"engine"`
}

type textIndexLine struct {
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	ModifiedNS int64  `json:"mtimeNs"`
	Text       string `json:"text,omitempty"`
	Failed     bool   `json:"failed,omitempty"`
}

// TextIndexPath is where the text index of a library is stored.
func TextIndexPath(root string) string {
	return filepath.Join(protocol.CacheDir(root), textIndexFile)
}

// LoadTextIndex reads the library's text index, or returns an empty one when there is
// none or it was written by another recognizer.
func LoadTextIndex(root string) *TextIndex {
	x := &TextIndex{root: root, entries: map[string]*textEntry{}}
	f, err := os.Open(TextIndexPath(root))
	if err != nil {
		return x
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	if !sc.Scan() {
		return x
	}
	var h textIndexHeader
	if json.Unmarshal(sc.Bytes(), &h) != nil || h.Version != textIndexVersion || h.Engine != TextIndexEngine {
		x.gen++ // rewrite without the stale results
		return x
	}
	for sc.Scan() {
		var l textIndexLine
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.Path == "" {
			continue
		}
		x.entries[l.Path] = &textEntry{Bytes: l.Bytes, ModifiedNS: l.ModifiedNS, Text: l.Text, search: textSearchForm(l.Text), Failed: l.Failed}
	}
	return x
}

// Root is the library the index belongs to.
func (x *TextIndex) Root() string { return x.root }

// textSearchForm lowercases and NFKC-normalizes text like the rest of search, and drops
// all whitespace: OCR often splits a Chinese phrase ("年终 特惠") or joins words
// unpredictably, so "年终特惠" must still match.
func textSearchForm(text string) string {
	if text == "" {
		return ""
	}
	n := normalized(text)
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, n)
}

func (x *TextIndex) current(a *AssetRecord) *textEntry {
	e := x.entries[a.RelativePath]
	if e == nil || e.Bytes != a.Bytes || e.ModifiedNS != a.ModifiedNS {
		return nil
	}
	return e
}

// lookup is current with locking, for readers outside a matcher.
func (x *TextIndex) lookup(a *AssetRecord) *textEntry {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.current(a)
}

// Text returns the recognized text of an asset and whether the asset has been read.
func (x *TextIndex) Text(a *AssetRecord) (string, bool) {
	if x == nil {
		return "", false
	}
	x.mu.RLock()
	defer x.mu.RUnlock()
	e := x.current(a)
	if e == nil {
		return "", false
	}
	return e.Text, true
}

// Put stores the text recognized in the file at rel with the given size and time.
func (x *TextIndex) Put(rel string, bytes, modifiedNS int64, text string, failed bool) {
	x.mu.Lock()
	x.entries[rel] = &textEntry{Bytes: bytes, ModifiedNS: modifiedNS, Text: text, search: textSearchForm(text), Failed: failed}
	x.gen++
	x.mu.Unlock()
}

// Indexable reports whether batch OCR reads this kind of file (raster images only).
func Indexable(k protocol.AssetKind) bool {
	return k != protocol.KindSVG && k != protocol.KindPDF && !k.IsVideo()
}

// TextTarget is an image the background indexer still has to read.
type TextTarget struct {
	Rel, Path  string
	Bytes      int64
	ModifiedNS int64
}

// Plan compares the index with the catalog. It drops entries of files that are gone,
// carries text over to files that were moved or renamed, and returns the images still
// to read (newest first, so recent work becomes searchable soonest) along with how many
// indexable images the library has in total.
func (x *TextIndex) Plan(assets []AssetRecord) (todo []TextTarget, total int) {
	x.mu.Lock()
	defer x.mu.Unlock()

	live := make(map[string]bool, len(assets))
	for i := range assets {
		live[assets[i].RelativePath] = true
	}
	// Entries of files that are no longer at their path are candidates for a move.
	type moveKey struct {
		name       string
		bytes, mod int64
	}
	orphans := map[moveKey]*textEntry{}
	for rel, e := range x.entries {
		if !live[rel] {
			orphans[moveKey{filepath.Base(rel), e.Bytes, e.ModifiedNS}] = e
			delete(x.entries, rel)
			x.gen++
		}
	}

	var newest []int
	for i := range assets {
		a := &assets[i]
		if !Indexable(a.Kind) {
			continue
		}
		total++
		if x.current(a) != nil {
			continue
		}
		k := moveKey{a.Name, a.Bytes, a.ModifiedNS}
		if e := orphans[k]; e != nil {
			x.entries[a.RelativePath] = e
			delete(orphans, k)
			x.gen++
			continue
		}
		newest = append(newest, i)
	}
	slices.SortStableFunc(newest, func(i, j int) int {
		ai, aj := assets[i].ModifiedNS, assets[j].ModifiedNS
		switch {
		case ai > aj:
			return -1
		case ai < aj:
			return 1
		}
		return 0
	})
	todo = make([]TextTarget, len(newest))
	for n, i := range newest {
		a := &assets[i]
		todo[n] = TextTarget{Rel: a.RelativePath, Path: a.SourcePath, Bytes: a.Bytes, ModifiedNS: a.ModifiedNS}
	}
	return todo, total
}

// Counts reports how many of the catalog's indexable images have been read and how many
// of those contain text.
func (x *TextIndex) Counts(assets []AssetRecord) (done, withText, total int) {
	x.mu.RLock()
	defer x.mu.RUnlock()
	for i := range assets {
		a := &assets[i]
		if !Indexable(a.Kind) {
			continue
		}
		total++
		if e := x.current(a); e != nil {
			done++
			if e.Text != "" {
				withText++
			}
		}
	}
	return
}

// Save writes the index if it changed since it was loaded or last saved.
func (x *TextIndex) Save() error {
	x.mu.RLock()
	if x.gen == x.saved {
		x.mu.RUnlock()
		return nil
	}
	gen := x.gen
	rels := make([]string, 0, len(x.entries))
	for rel := range x.entries {
		rels = append(rels, rel)
	}
	slices.Sort(rels)
	var b strings.Builder
	head, _ := json.Marshal(textIndexHeader{Version: textIndexVersion, Engine: TextIndexEngine})
	b.Write(head)
	b.WriteByte('\n')
	for _, rel := range rels {
		e := x.entries[rel]
		line, _ := json.Marshal(textIndexLine{Path: rel, Bytes: e.Bytes, ModifiedNS: e.ModifiedNS, Text: e.Text, Failed: e.Failed})
		b.Write(line)
		b.WriteByte('\n')
	}
	x.mu.RUnlock()

	dir := protocol.CacheDir(x.root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	_ = protocol.MarkCacheLocal(dir)
	tmp, err := os.CreateTemp(dir, textIndexFile+".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), TextIndexPath(x.root)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	x.mu.Lock()
	x.saved = max(x.saved, gen)
	x.mu.Unlock()
	return nil
}

// Clear forgets every result, so the whole library is read again.
func (x *TextIndex) Clear() {
	x.mu.Lock()
	clear(x.entries)
	x.gen++
	x.mu.Unlock()
}

// Size reports how many entries the index holds, for tests and diagnostics.
func (x *TextIndex) Size() int {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return len(x.entries)
}

// matchText reports whether the recognized text of a still-current entry contains tok.
// The caller holds x.mu for reading.
func (x *TextIndex) matchText(a *AssetRecord, tok string) bool {
	e := x.current(a)
	return e != nil && e.search != "" && strings.Contains(e.search, tok)
}
