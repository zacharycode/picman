package library

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"picman/internal/protocol"
)

// Compressed copies replace their originals as one library operation: the
// original goes to the Picman trash (so it can be restored), the copy takes
// its place under the new extension, and the asset keeps its tags, rating,
// note and favorite, and its thumbnail.

// Replacement is a compressed copy waiting to replace an original.
type Replacement struct {
	ID      string      // asset to replace
	Info    os.FileInfo // the original as it was read, to detect later changes
	TmpPath string      // the compressed copy, in the original's folder
	Ext     string      // its extension, e.g. ".jxl"
	W, H    int         // its displayed size
}

// ReplaceResult reports one replacement.
type ReplaceResult struct {
	OldID string // the asset's ID before (Replacement.ID)
	ID    string // the asset's new ID
	Trash protocol.TrashItem
}

var errReplaceChanged = errors.New("处理期间原图被修改或移动，已保留原图")

// ReplaceWithCompressed swaps compressed copies in for their originals. The
// whole batch succeeds or none of it does, except entries whose original
// changed meanwhile: those are skipped (their temp file removed) and
// reported in skipped.
func (c *Catalog) ReplaceWithCompressed(reps []Replacement) (done []ReplaceResult, skipped map[string]error, err error) {
	skipped = map[string]error{}
	existing, err := protocol.ReadTrash(c.Root)
	if err != nil {
		return nil, nil, err
	}
	trashDir := protocol.TrashDir(c.Root)
	if err = os.MkdirAll(trashDir, 0755); err != nil {
		return nil, nil, err
	}
	p := newPlan()
	type change struct {
		idx      int
		newPath  string
		rep      Replacement
		trash    protocol.TrashItem
		newBytes int64
	}
	var changes []change
	for _, r := range reps {
		i := c.FindIndexByID(r.ID)
		if i < 0 {
			skipped[r.ID] = errReplaceChanged
			os.Remove(r.TmpPath)
			continue
		}
		a := c.Assets[i]
		st, e := os.Lstat(a.SourcePath)
		if e != nil || r.Info == nil || !st.Mode().IsRegular() || !os.SameFile(st, r.Info) || !st.ModTime().Equal(r.Info.ModTime()) || st.Size() != r.Info.Size() {
			skipped[r.ID] = errReplaceChanged
			os.Remove(r.TmpPath)
			continue
		}
		tmp, e := os.Stat(r.TmpPath)
		if e != nil {
			skipped[r.ID] = e
			continue
		}
		dir := filepath.Dir(a.SourcePath)
		meta, e := p.take(a.SourcePath)
		if e != nil {
			return nil, nil, e
		}
		newPath, e := p.dest(dir, strings.TrimSuffix(a.Name, filepath.Ext(a.Name))+r.Ext)
		if e != nil {
			return nil, nil, e
		}
		if e = p.put(newPath, meta); e != nil {
			return nil, nil, e
		}
		id := "trash_" + randomID()
		trashName := id + filepath.Ext(a.Name)
		trashPath := filepath.Join(trashDir, trashName)
		newRel, _ := filepath.Rel(c.Root, newPath)
		item := protocol.TrashItem{
			ID: id, Name: a.Name, Kind: a.Kind, OriginalRelativePath: a.RelativePath,
			TrashFileName: trashName, TrashFilePath: trashPath, SizeKB: a.SizeKB,
			DeletedAt: time.Now().Format("2006-01-02T15:04:05"), Metadata: meta,
			ReplacedBy: filepath.ToSlash(newRel), Width: a.Width, Height: a.Height,
		}
		p.moves = append(p.moves, [2]string{a.SourcePath, trashPath}, [2]string{r.TmpPath, newPath})
		changes = append(changes, change{idx: i, newPath: newPath, rep: r, trash: item, newBytes: tmp.Size()})
	}
	if len(changes) == 0 {
		return nil, skipped, nil
	}
	items := make([]protocol.TrashItem, len(changes))
	for i, ch := range changes {
		items[i] = ch.trash
	}
	if err = p.commit(func() error { return protocol.WriteTrash(c.Root, append(slices.Clone(items), existing...)) }); err != nil {
		for _, ch := range changes {
			os.Remove(ch.rep.TmpPath)
		}
		return nil, skipped, err
	}
	pack := protocol.OpenThumbPack(c.Root)
	for _, ch := range changes {
		a := &c.Assets[ch.idx]
		oldKey := protocol.ThumbPackKey(a.RelativePath, a.Kind, a.Bytes, a.ModifiedUnix)
		c.moveRecord(ch.idx, ch.newPath)
		a.Width, a.Height = uint32(ch.rep.W), uint32(ch.rep.H)
		a.ThumbnailReady, a.ThumbnailPath = false, ""
		c.carryThumbnail(pack, a, oldKey)
		done = append(done, ReplaceResult{OldID: ch.rep.ID, ID: a.ID, Trash: ch.trash})
	}
	c.rebuildDerivedStats()
	return done, skipped, nil
}

// moveRecord points a record at a new file in the same folder and refreshes
// what depends on its name and contents. Library metadata stays.
func (c *Catalog) moveRecord(idx int, newPath string) {
	a := &c.Assets[idx]
	rel, _ := filepath.Rel(c.Root, newPath)
	rel = filepath.ToSlash(rel)
	if c.byID != nil {
		delete(c.byID, a.ID)
	}
	name := filepath.Base(newPath)
	a.SourcePath = newPath
	a.RelativePath = rel
	a.ID = rel
	a.Name = name
	a.NameLower = normalized(name)
	a.Kind, _ = protocol.KindFromExt(name)
	if st, err := os.Stat(newPath); err == nil {
		a.Bytes = st.Size()
		a.ModifiedNS = st.ModTime().UnixNano()
		a.ModifiedUnix = st.ModTime().Unix()
		a.ModifiedAt = st.ModTime().Format("2006-01-02 15:04")
		a.SizeKB = max(1, uint64(st.Size()+1023)/1024)
	}
	a.PinyinSearch = buildPinyinSearch(a.Name, a.Folder, a.Note, a.Tags)
	if c.byID != nil {
		c.byID[a.ID] = idx
	}
}

// carryThumbnail reuses the thumbnail stored under oldKey for a record whose
// file was replaced by one with (nearly) the same pixels. Thumbnails that only
// point at the original file (small images) are generated again.
func (c *Catalog) carryThumbnail(pack *protocol.ThumbPack, a *AssetRecord, oldKey string) {
	if pack == nil {
		return
	}
	data, meta, ok := pack.Read(oldKey)
	if !ok || protocol.IsThumbOriginalMarker(data) || !protocol.ThumbMeetsStandard(int(a.Width), int(a.Height), int(meta.Width), int(meta.Height)) {
		return
	}
	key := protocol.ThumbPackKey(a.RelativePath, a.Kind, a.Bytes, a.ModifiedUnix)
	if pack.Put(key, data, meta.Width, meta.Height) != nil {
		return
	}
	a.ThumbnailPath = protocol.PackThumbURI(key)
	a.ThumbnailReady = true
	a.ThumbWidth, a.ThumbHeight = meta.Width, meta.Height
	a.ThumbSizeKB = max(1, uint64(len(data)+1023)/1024)
}

// undoReplacement handles a trash item made by ReplaceWithCompressed while it
// is restored: the compressed copy is moved out of the way (deleted once the
// restore succeeded) and its current library metadata goes back to the
// original. It returns the copy's catalog index (-1 if it is gone).
func (c *Catalog) undoReplacement(p *transferPlan, it *protocol.TrashItem, trashDir string, discard *[]string) (int, error) {
	if it.ReplacedBy == "" {
		return -1, nil
	}
	i := c.FindIndexByID(it.ReplacedBy)
	if i < 0 {
		return -1, nil
	}
	a := c.Assets[i]
	meta, err := p.take(a.SourcePath)
	if err != nil {
		return -1, err
	}
	it.Metadata = meta
	away := filepath.Join(trashDir, "undo_"+randomID()+filepath.Ext(a.Name))
	p.moves = append(p.moves, [2]string{a.SourcePath, away})
	*discard = append(*discard, away)
	return i, nil
}
