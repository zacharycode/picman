package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"picman/internal/protocol"
	"slices"
	"strings"
	"time"
)

// Stage all sidecar changes before touching files. Roll back completed moves
// and writes on error, so a failed batch can safely be retried.
type transferPlan struct {
	moves    [][2]string
	reserved map[string]bool
	meta     map[string]protocol.FolderMetadata
	before   map[string]protocol.FolderMetadata
	dirty    map[string]bool
}

func newPlan() *transferPlan {
	return &transferPlan{reserved: map[string]bool{}, meta: map[string]protocol.FolderMetadata{}, before: map[string]protocol.FolderMetadata{}, dirty: map[string]bool{}}
}
func (p *transferPlan) folder(dir string) (map[string]protocol.AssetMetadata, error) {
	if m, ok := p.meta[dir]; ok {
		return m.Assets, nil
	}
	m, e := protocol.ReadFolderMetadata(dir)
	if e != nil {
		return nil, e
	}
	p.before[dir] = m
	cp := make(map[string]protocol.AssetMetadata, len(m.Assets))
	for k, v := range m.Assets {
		cp[k] = v
	}
	m.Assets = cp
	p.meta[dir] = m
	return cp, nil
}
func (p *transferPlan) take(path string) (protocol.AssetMetadata, error) {
	d, n := filepath.Dir(path), filepath.Base(path)
	m, e := p.folder(d)
	if e != nil {
		return protocol.AssetMetadata{}, e
	}
	v, ok := m[n]
	if ok {
		delete(m, n)
		p.dirty[d] = true
	}
	return v, nil
}
func (p *transferPlan) put(path string, v protocol.AssetMetadata) error {
	d, n := filepath.Dir(path), filepath.Base(path)
	m, e := p.folder(d)
	if e != nil {
		return e
	}
	if !v.IsEmpty() {
		m[n] = v
		p.dirty[d] = true
	}
	return nil
}
func (p *transferPlan) dest(dir, name string) (string, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	m, err := p.folder(dir)
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	for i := 0; i <= 10000; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, ext), i, ext)
		}
		path := filepath.Join(dir, n)
		if _, ok := m[n]; ok || p.reserved[strings.ToLower(path)] {
			continue
		}
		if _, err := os.Lstat(path); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		p.reserved[strings.ToLower(path)] = true
		return path, nil
	}
	return "", errors.New("找不到可用文件名")
}
func (p *transferPlan) commit(finalize func() error) (err error) {
	var moved [][2]string
	var saved []string
	defer func() {
		if err == nil {
			return
		}
		for _, d := range saved {
			err = errors.Join(err, protocol.WriteFolderMetadata(d, p.before[d]))
		}
		for i := len(moved) - 1; i >= 0; i-- {
			m := moved[i]
			err = errors.Join(err, os.Rename(m[1], m[0]))
		}
	}()
	for _, m := range p.moves {
		if st, e := os.Lstat(m[0]); e != nil {
			return e
		} else if !st.Mode().IsRegular() {
			return errors.New("只能移动普通文件")
		}
		if _, e := os.Lstat(m[1]); !errors.Is(e, os.ErrNotExist) {
			return fmt.Errorf("目标不可用 %s", m[1])
		}
		if err = os.Rename(m[0], m[1]); err != nil {
			return err
		}
		moved = append(moved, m)
	}
	for d := range p.dirty {
		if err = protocol.WriteFolderMetadata(d, p.meta[d]); err != nil {
			return err
		}
		saved = append(saved, d)
	}
	if finalize != nil {
		return finalize()
	}
	return nil
}

func (c *Catalog) MoveAssets(indices []int, destFolder string) (int, error) {
	destFolder = c.CanonicalFolder("/" + strings.Trim(destFolder, "/"))
	dir, err := c.checkedFolder(destFolder)
	if err != nil {
		return 0, err
	}
	p := newPlan()
	byIdx := map[int]string{}
	for _, idx := range indices {
		if idx < 0 || idx >= len(c.Assets) || byIdx[idx] != "" {
			continue
		}
		a := c.Assets[idx]
		if a.Folder == destFolder {
			continue
		}
		v, e := p.take(a.SourcePath)
		if e != nil {
			return 0, e
		}
		to, e := p.dest(dir, a.Name)
		if e != nil {
			return 0, e
		}
		if e = p.put(to, v); e != nil {
			return 0, e
		}

		byIdx[idx] = to
		p.moves = append(p.moves, [2]string{a.SourcePath, to})
	}
	if err = p.commit(nil); err != nil {
		return 0, err
	}
	for idx, path := range byIdx {
		a := &c.Assets[idx]
		a.SourcePath = path
		a.Name = filepath.Base(path)
		a.NameLower = normalized(a.Name)
		a.Folder = destFolder
		a.FolderLower = normalized(destFolder)
		rel, _ := filepath.Rel(c.Root, path)
		a.RelativePath = filepath.ToSlash(rel)
		a.ID = a.RelativePath
		a.ThumbnailReady = false
		a.ThumbnailPath = ""
	}
	c.rebuildDerivedStats()
	return len(byIdx), nil
}

func (c *Catalog) MoveToTrash(indices []int) ([]protocol.TrashItem, error) {
	existing, err := protocol.ReadTrash(c.Root)
	if err != nil {
		return nil, err
	}
	dir := protocol.TrashDir(c.Root)
	if err = os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	p := newPlan()
	deleted := map[int]bool{}
	var items []protocol.TrashItem
	for _, i := range indices {
		if i < 0 || i >= len(c.Assets) || deleted[i] {
			continue
		}
		a := c.Assets[i]
		v, e := p.take(a.SourcePath)
		if e != nil {
			return nil, e
		}
		id := "trash_" + randomID()
		name := id + filepath.Ext(a.Name)
		path := filepath.Join(dir, name)
		p.moves = append(p.moves, [2]string{a.SourcePath, path})
		items = append(items, protocol.TrashItem{ID: id, Name: a.Name, Kind: a.Kind, OriginalRelativePath: a.RelativePath, TrashFileName: name, TrashFilePath: path, SizeKB: a.SizeKB, DeletedAt: time.Now().Format("2006-01-02T15:04:05"), Metadata: v})
		deleted[i] = true
	}
	err = p.commit(func() error { return protocol.WriteTrash(c.Root, append(slices.Clone(items), existing...)) })
	if err != nil {
		return nil, err
	}
	kept := c.Assets[:0]
	for i, a := range c.Assets {
		if !deleted[i] {
			kept = append(kept, a)
		}
	}
	clear(c.Assets[len(kept):])
	c.Assets = kept
	c.rebuildDerivedStats()
	return items, nil
}
func (c *Catalog) RestoreFromTrash(ids []string) (int, error) {
	items, err := protocol.ReadTrash(c.Root)
	if err != nil {
		return 0, err
	}
	p := newPlan()
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	var remaining []protocol.TrashItem
	var restored []AssetRecord
	var discard []string      // compressed copies replaced by their restored originals
	replaced := map[int]int{} // catalog index of such a copy -> index in restored
	var restoredSize [][2]uint32
	trashDir := protocol.TrashDir(c.Root)
	for _, it := range items {
		if !wanted[it.ID] {
			remaining = append(remaining, it)
			continue
		}
		copyIdx, e := c.undoReplacement(p, &it, trashDir, &discard)
		if e != nil {
			return 0, e
		}
		if copyIdx >= 0 {
			replaced[copyIdx] = len(restored)
		}
		rel, ok := protocol.SanitizeRelativePath(it.OriginalRelativePath)
		if !ok {
			return 0, errors.New("还原路径无效")
		}
		folder := "/"
		if sub := filepath.Dir(rel); sub != "." {
			folder += filepath.ToSlash(sub)
		}
		folder = c.CanonicalFolder(folder)
		dir, e := c.checkedFolder(folder)
		if e != nil {
			return 0, e
		}
		path, e := p.dest(dir, filepath.Base(rel))
		if e != nil {
			return 0, e
		}
		if e = p.put(path, it.Metadata); e != nil {
			return 0, e
		}
		name := filepath.Base(path)

		p.moves = append(p.moves, [2]string{it.TrashFilePath, path})
		fi, e := os.Stat(it.TrashFilePath)
		if e != nil {
			return 0, e
		}
		rel, _ = filepath.Rel(c.Root, path)
		rel = filepath.ToSlash(rel)
		restoredSize = append(restoredSize, [2]uint32{it.Width, it.Height})
		restored = append(restored, AssetRecord{ID: rel, Bytes: fi.Size(), ModifiedNS: fi.ModTime().UnixNano(), RelativePath: rel, SourcePath: path, Folder: folder, FolderLower: normalized(folder), Name: name, NameLower: normalized(name), Kind: it.Kind, SizeKB: max(1, uint64(fi.Size()+1023)/1024), ModifiedUnix: fi.ModTime().Unix(), ModifiedAt: fi.ModTime().Format("2006-01-02 15:04"), Favorite: it.Metadata.Favorite, Rating: uint8(min(max(it.Metadata.Rating, 0), 5)), Note: it.Metadata.Note, Tags: it.Metadata.Tags, ExtraSearch: buildExtraSearch(it.Metadata.Note, it.Metadata.Tags), Swatch: deterministicSwatch(rel)})
	}
	if err = p.commit(func() error { return protocol.WriteTrash(c.Root, remaining) }); err != nil {
		return 0, err
	}
	for _, f := range discard {
		os.Remove(f)
	}
	if len(replaced) > 0 {
		pack := protocol.OpenThumbPack(c.Root)
		for copyIdx, ri := range replaced {
			cp := &c.Assets[copyIdx]
			r := &restored[ri]
			if r.Width, r.Height = restoredSize[ri][0], restoredSize[ri][1]; r.Width == 0 || r.Height == 0 {
				r.Width, r.Height = cp.Width, cp.Height
			}
			r.ThumbHash, r.Palette, r.PaletteOKLab, r.PaletteShares = cp.ThumbHash, cp.Palette, cp.PaletteOKLab, cp.PaletteShares
			if cp.ThumbnailReady {
				c.carryThumbnail(pack, r, protocol.ThumbPackKey(cp.RelativePath, cp.Kind, cp.Bytes, cp.ModifiedUnix))
			}
		}
		kept := c.Assets[:0]
		for i, a := range c.Assets {
			if _, gone := replaced[i]; !gone {
				kept = append(kept, a)
			}
		}
		clear(c.Assets[len(kept):])
		c.Assets = kept
	}
	c.Assets = append(c.Assets, restored...)
	c.rebuildDerivedStats()
	return len(restored), nil
}
func (c *Catalog) EmptyTrash() error {
	items, err := protocol.ReadTrash(c.Root)
	if err != nil {
		return err
	}
	var remaining []protocol.TrashItem
	for _, it := range items {
		if e := os.Remove(it.TrashFilePath); e != nil && !errors.Is(e, os.ErrNotExist) {
			remaining = append(remaining, it)
			err = errors.Join(err, e)
		}
	}
	return errors.Join(err, protocol.WriteTrash(c.Root, remaining))
}

// DeleteFromTrash permanently deletes the given trash items.
func (c *Catalog) DeleteFromTrash(ids []string) error {
	items, err := protocol.ReadTrash(c.Root)
	if err != nil {
		return err
	}
	del := map[string]bool{}
	for _, id := range ids {
		del[id] = true
	}
	var remaining []protocol.TrashItem
	for _, it := range items {
		if !del[it.ID] {
			remaining = append(remaining, it)
			continue
		}
		if e := os.Remove(it.TrashFilePath); e != nil && !errors.Is(e, os.ErrNotExist) {
			remaining = append(remaining, it)
			err = errors.Join(err, e)
		}
	}
	return errors.Join(err, protocol.WriteTrash(c.Root, remaining))
}
