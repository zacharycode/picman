package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Incremental reconcile: the file watcher only tells us which directories changed.
// ScanFolders lists those directories (off the UI thread); Catalog.ApplyFolderScan
// compares the listing with what the catalog already holds and changes nothing when
// they agree, which is what happens after Picman's own writes.

// FolderListing is one changed directory, listed without recursion.
type FolderListing struct {
	Folder  string // "/" or "/A/B"
	Exists  bool
	Assets  []AssetRecord
	Subdirs []string
}

// FolderScan is the background half of an incremental reconcile.
type FolderScan struct {
	Root     string
	Listings []FolderListing
	// NewAssets and NewDirs hold subtrees that appeared under a listed folder.
	NewAssets []AssetRecord
	NewDirs   []string
}

// KnownFolders returns the set of folders the catalog has seen on disk, for ScanFolders.
func (c *Catalog) KnownFolders() map[string]bool {
	known := make(map[string]bool, len(c.foldersOnDisk)+1)
	known["/"] = true
	for _, f := range c.foldersOnDisk {
		known[f] = true
	}
	return known
}

// NormalizeHintFolders turns watcher hints ("A/B", ".") into catalog folder slashes,
// dropping hidden and Picman-internal directories and duplicates.
func NormalizeHintFolders(hints []string) []string {
	out := make([]string, 0, len(hints))
	seen := make(map[string]bool, len(hints))
	for _, h := range hints {
		rel := strings.Trim(filepath.ToSlash(h), "/")
		if rel == "." {
			rel = ""
		}
		hidden := false
		for _, part := range strings.Split(rel, "/") {
			if strings.HasPrefix(part, ".") {
				hidden = true
				break
			}
		}
		if hidden {
			continue
		}
		f := "/" + rel
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

// ScanFolders lists each folder and fully scans any subdirectory not in known.
// It touches only the file system, never the catalog, so it is safe off the UI thread.
func ScanFolders(root string, folders []string, known map[string]bool) *FolderScan {
	fs := &FolderScan{Root: root}
	for _, f := range folders {
		abs := filepath.Join(root, filepath.FromSlash(folderToRel(f)))
		st, err := os.Stat(abs)
		if err != nil || !st.IsDir() {
			fs.Listings = append(fs.Listings, FolderListing{Folder: f})
			continue
		}
		recs, subdirs := scanTree(root, f, false)
		fs.Listings = append(fs.Listings, FolderListing{Folder: f, Exists: true, Assets: recs, Subdirs: subdirs})
		for _, sd := range subdirs {
			if known[sd] {
				continue
			}
			treeRecs, treeDirs := scanTree(root, sd, true)
			fs.NewAssets = append(fs.NewAssets, treeRecs...)
			fs.NewDirs = append(fs.NewDirs, sd)
			fs.NewDirs = append(fs.NewDirs, treeDirs...)
		}
	}
	return fs
}

func underFolder(folder, root string) bool {
	if root == "/" {
		return true
	}
	return folder == root || strings.HasPrefix(folder, root+"/")
}

func parentFolder(f string) string {
	i := strings.LastIndexByte(f, '/')
	if i <= 0 {
		return "/"
	}
	return f[:i]
}

func sameMeta(a, b *AssetRecord) bool {
	return a.Favorite == b.Favorite && a.Rating == b.Rating && a.Note == b.Note && slices.Equal(a.Tags, b.Tags)
}

func sameFile(a, b *AssetRecord) bool {
	return a.Bytes == b.Bytes && a.ModifiedNS == b.ModifiedNS && a.Kind == b.Kind
}

// ApplyFolderScan reconciles the catalog with fs. It reports whether anything changed
// and which asset IDs had their file content replaced or removed (their cached
// textures must be dropped). When nothing changed the catalog is left untouched.
func (c *Catalog) ApplyFolderScan(fs *FolderScan) (changed bool, contentChanged []string) {
	if fs == nil || fs.Root != c.Root {
		return false, nil
	}
	listed := make(map[string]*FolderListing, len(fs.Listings))
	var removedRoots []string
	known := c.KnownFolders()
	for i := range fs.Listings {
		l := &fs.Listings[i]
		if !l.Exists {
			if l.Folder != "/" && known[l.Folder] {
				removedRoots = append(removedRoots, l.Folder)
			}
			continue
		}
		listed[l.Folder] = l
		present := make(map[string]bool, len(l.Subdirs))
		for _, sd := range l.Subdirs {
			present[sd] = true
		}
		for _, f := range c.foldersOnDisk {
			if parentFolder(f) == l.Folder && !present[f] {
				removedRoots = append(removedRoots, f)
			}
		}
	}
	inRemoved := func(folder string) bool {
		for _, r := range removedRoots {
			if underFolder(folder, r) {
				return true
			}
		}
		return false
	}

	fresh := make(map[string]*AssetRecord, 64)
	for _, l := range listed {
		for i := range l.Assets {
			fresh[l.Assets[i].ID] = &l.Assets[i]
		}
	}

	type edit struct {
		idx  int
		rec  *AssetRecord
		meta bool // only metadata changed: keep thumbnails and palette
	}
	var edits []edit
	var drop []int
	seen := make(map[string]bool, len(fresh))
	for i := range c.Assets {
		a := &c.Assets[i]
		if inRemoved(a.Folder) {
			drop = append(drop, i)
			continue
		}
		if _, ok := listed[a.Folder]; !ok {
			continue
		}
		n, ok := fresh[a.ID]
		if !ok {
			drop = append(drop, i)
			continue
		}
		seen[a.ID] = true
		switch {
		case !sameFile(a, n):
			edits = append(edits, edit{idx: i, rec: n})
		case !sameMeta(a, n):
			edits = append(edits, edit{idx: i, rec: n, meta: true})
		}
	}
	var added []AssetRecord
	for _, l := range listed {
		for i := range l.Assets {
			if !seen[l.Assets[i].ID] {
				added = append(added, l.Assets[i])
			}
		}
	}
	added = append(added, fs.NewAssets...)

	if len(edits) == 0 && len(drop) == 0 && len(added) == 0 && len(fs.NewDirs) == 0 && len(removedRoots) == 0 {
		return false, nil
	}

	flc := make(map[string]string, 16)
	for _, e := range edits {
		a := &c.Assets[e.idx]
		if e.meta {
			a.Favorite, a.Rating, a.Note = e.rec.Favorite, e.rec.Rating, e.rec.Note
			tags := make([]string, len(e.rec.Tags))
			for j, t := range e.rec.Tags {
				tags[j] = c.internStr(t)
			}
			if len(tags) == 0 {
				tags = nil
			}
			a.Tags = tags
			a.ExtraSearch = buildExtraSearch(a.Note, a.Tags)
			a.PinyinSearch = buildPinyinSearch(a.Name, a.Folder, a.Note, a.Tags)
			continue
		}
		rec := *e.rec
		c.adoptRecord(&rec, flc)
		contentChanged = append(contentChanged, rec.ID)
		*a = rec
	}
	if len(drop) > 0 {
		for _, i := range drop {
			contentChanged = append(contentChanged, c.Assets[i].ID)
		}
		dropSet := make(map[int]bool, len(drop))
		for _, i := range drop {
			dropSet[i] = true
		}
		kept := c.Assets[:0]
		for i := range c.Assets {
			if !dropSet[i] {
				kept = append(kept, c.Assets[i])
			}
		}
		clear(c.Assets[len(kept):])
		c.Assets = kept
	}
	for i := range added {
		c.adoptRecord(&added[i], flc)
		contentChanged = append(contentChanged, added[i].ID)
	}
	c.Assets = append(c.Assets, added...)

	if len(removedRoots) > 0 {
		c.foldersOnDisk = slices.DeleteFunc(c.foldersOnDisk, inRemoved)
	}
	for _, d := range fs.NewDirs {
		if !slices.Contains(c.foldersOnDisk, d) {
			c.foldersOnDisk = append(c.foldersOnDisk, c.internStr(d))
		}
	}
	slices.SortFunc(c.Assets, func(a, b AssetRecord) int { return strings.Compare(a.RelativePath, b.RelativePath) })
	c.rebuildDerivedStats()
	return true, contentChanged
}

// SameContent reports whether fresh (a full scan) describes exactly the files, folders
// and metadata c already holds, so applying it would change nothing visible.
func (c *Catalog) SameContent(fresh *Catalog) bool {
	if fresh == nil || fresh.Root != c.Root || len(fresh.Assets) != len(c.Assets) {
		return false
	}
	for i := range c.Assets {
		a, b := &c.Assets[i], &fresh.Assets[i]
		if a.ID != b.ID || !sameFile(a, b) || !sameMeta(a, b) {
			return false
		}
	}
	if len(fresh.foldersOnDisk) != len(c.foldersOnDisk) {
		return false
	}
	known := c.KnownFolders()
	for _, f := range fresh.foldersOnDisk {
		if !known[f] {
			return false
		}
	}
	return true
}

// CarryOver copies derived, expensive data (dimensions, thumbnails, palettes) from
// old records into fresh wherever the file is unchanged, and returns the IDs whose
// content changed or disappeared. thumbOK reports whether a stored thumbnail is
// still usable. It reads only old and fresh, so it may run off the UI thread.
func CarryOver(fresh *Catalog, old []AssetRecord, thumbOK func(path string) bool) []string {
	oldByID := make(map[string]*AssetRecord, len(old))
	for i := range old {
		oldByID[old[i].ID] = &old[i]
	}
	var changed []string
	for i := range fresh.Assets {
		n := &fresh.Assets[i]
		o, ok := oldByID[n.ID]
		if !ok {
			changed = append(changed, n.ID)
			continue
		}
		delete(oldByID, n.ID)
		if !sameFile(o, n) {
			changed = append(changed, n.ID)
			continue
		}
		n.Width, n.Height = o.Width, o.Height
		if !n.ThumbnailReady && o.ThumbnailReady && thumbOK(o.ThumbnailPath) {
			n.ThumbWidth, n.ThumbHeight, n.ThumbSizeKB = o.ThumbWidth, o.ThumbHeight, o.ThumbSizeKB
			n.ThumbnailReady, n.ThumbnailPath = true, o.ThumbnailPath
		}
		if n.ThumbHash == "" {
			n.ThumbHash = o.ThumbHash
		}
		n.Palette, n.PaletteOKLab, n.PaletteShares = o.Palette, o.PaletteOKLab, o.PaletteShares
	}
	for id := range oldByID {
		changed = append(changed, id)
	}
	return changed
}
