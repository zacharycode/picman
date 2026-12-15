package library

import (
	"cmp"
	"fmt"
	"golang.org/x/text/unicode/norm"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"picman/internal/protocol"
)

type SortField int

const (
	SortName SortField = iota
	SortDate
	SortSize
	SortType
)

// AssetRecord is a compact in-memory entry designed to keep 25k-100k libraries
// under ~12-40MB RAM with sub-3ms filtering.
type AssetRecord struct {
	Bytes, ModifiedNS       int64
	ID                      string
	Name                    string
	NameLower               string
	Folder                  string // interned, e.g. "/" or "/Icons/Nav"
	FolderLower             string // interned lowercase folder for zero-alloc search
	RelativePath            string
	SourcePath              string
	Kind                    protocol.AssetKind
	SizeKB                  uint64
	Width                   uint32
	Height                  uint32
	ModifiedUnix            int64
	ModifiedAt              string
	Favorite                bool
	Note                    string
	Tags                    []string // interned tag strings
	ExtraSearch             string   // only allocated when Note or Tags are non-empty!
	ThumbWidth, ThumbHeight uint32
	ThumbSizeKB             uint64
	ThumbnailReady          bool
	ThumbnailPath           string
	ThumbHash               string
	Swatch                  string
	Palette                 []protocol.ColorSwatch
	PaletteOKLab            []OKLab
	PaletteShares           []float32
}

func (a *AssetRecord) AspectRatio() float32 {
	if a.Width > 0 && a.Height > 0 {
		r := float32(a.Width) / float32(a.Height)
		if r < 0.18 {
			return 0.18
		}
		if r > 6 {
			return 6
		}
		return r
	}
	return 4.0 / 3.0
}

type FolderNode struct {
	Path  string
	Name  string
	Count int
}

type FilterQuery struct {
	Folder        string // "" or "/" = all; "/Icons" = folder + children
	ExactFolder   bool
	Tag           string
	Kind          protocol.AssetKind
	FavoritesOnly bool
	Query         string
	HasColor      bool
	TargetColor   OKLab
	ColorDist     float32 // e.g. 0.16 in OKLab
	ColorMinShare float32 // e.g. 0.15
}

type Catalog struct {
	byID          map[string]int
	foldersOnDisk []string
	order         []string
	Root          string
	Name          string
	Assets        []AssetRecord
	Folders       []FolderNode
	Tags          []string
	intern        map[string]string
}

func newCatalog(root string, capHint int) *Catalog {
	clean := filepath.Clean(root)
	return &Catalog{
		Root:   clean,
		Name:   filepath.Base(clean),
		Assets: make([]AssetRecord, 0, capHint),
		intern: make(map[string]string, 256),
	}
}

func (c *Catalog) internStr(s string) string {
	if s == "" {
		return ""
	}
	if v, ok := c.intern[s]; ok {
		return v
	}
	// Detach from larger backing string if needed
	owned := strings.Clone(s)
	c.intern[owned] = owned
	return owned
}

func normalized(s string) string {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			return strings.ToLower(norm.NFKC.String(s))
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
		}
	}
	if !hasUpper {
		return s
	}
	buf := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return string(buf)
}
func buildExtraSearch(note string, tags []string) string {
	if note == "" && len(tags) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(note) + len(tags)*10 + 4)
	if note != "" {
		b.WriteString(normalized(note))
	}
	for _, t := range tags {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(normalized(t))
	}
	return b.String()
}

var swatchNames = [...]string{"swatch-blue", "swatch-violet", "swatch-emerald", "swatch-amber", "swatch-rose", "swatch-cyan"}

func deterministicSwatch(rel string) string {
	var h uint32 = 2166136261
	for i := 0; i < len(rel); i++ {
		h ^= uint32(rel[i])
		h *= 16777619
	}
	return swatchNames[h%uint32(len(swatchNames))]
}

// ScanDirectory performs a single-pass parallel directory walk adhering strictly to Picman v1 rules.
// Each directory is read exactly once, and .picman.folder.json is only opened when present.
func ScanDirectory(root string) (*Catalog, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", absRoot)
	}

	lookup := cachedFiles(absRoot)

	type dirTask struct {
		absPath     string
		relSlash    string // "" for root, "Icons/Nav" for subdirs
		folderSlash string // "/" for root, "/Icons/Nav" for subdirs
	}

	// Single-pass concurrent directory traversal using a synchronized dynamic work queue.
	var qMu sync.Mutex
	qCond := sync.NewCond(&qMu)
	queue := make([]dirTask, 0, 256)
	queue = append(queue, dirTask{absPath: absRoot, relSlash: "", folderSlash: "/"})
	inFlight := 1
	var discoveredDirs []string

	workers := min(max(4, runtime.NumCPU()), 10)
	results := make([][]AssetRecord, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			local := make([]AssetRecord, 0, 512)
			var subdirs []dirTask
			var subRelPaths []string
			for {
				qMu.Lock()
				for len(queue) == 0 && inFlight > 0 {
					qCond.Wait()
				}
				if len(queue) == 0 {
					qMu.Unlock()
					break
				}
				task := queue[len(queue)-1]
				queue = queue[:len(queue)-1]
				qMu.Unlock()

				entries, err := os.ReadDir(task.absPath)
				if err == nil {
					hasFolderMeta := false
					subdirs = subdirs[:0]
					subRelPaths = subRelPaths[:0]

					for _, entry := range entries {
						name := entry.Name()
						if entry.IsDir() {
							if name == protocol.MetadataDirName || strings.HasPrefix(name, ".") {
								continue
							}
							childRel := name
							if task.relSlash != "" {
								childRel = task.relSlash + "/" + name
							}
							childFolder := "/" + childRel
							subdirs = append(subdirs, dirTask{
								absPath:     filepath.Join(task.absPath, name),
								relSlash:    childRel,
								folderSlash: childFolder,
							})
							subRelPaths = append(subRelPaths, childFolder)
							continue
						}
						if name == protocol.FolderMetadataFile {
							hasFolderMeta = true
						}
					}

					if len(subdirs) > 0 {
						qMu.Lock()
						queue = append(queue, subdirs...)
						inFlight += len(subdirs)
						discoveredDirs = append(discoveredDirs, subRelPaths...)
						qCond.Broadcast()
						qMu.Unlock()
					}

					var folderMeta protocol.FolderMetadata
					if hasFolderMeta {
						folderMeta, _ = protocol.ReadFolderMetadata(task.absPath)
					}

					for _, entry := range entries {
						if entry.IsDir() || !entry.Type().IsRegular() {
							continue
						}
						name := entry.Name()
						if strings.HasPrefix(name, ".") {
							continue
						}
						kind, ok := protocol.KindFromExt(name)
						if !ok {
							continue
						}
						fi, err := entry.Info()
						if err != nil {
							continue
						}
						relPath := name
						if task.relSlash != "" {
							relPath = task.relSlash + "/" + name
						}
						var meta protocol.AssetMetadata
						if hasFolderMeta {
							meta = folderMeta.Assets[name]
						}
						mod := fi.ModTime()
						rec := AssetRecord{
							ID:           relPath,
							Bytes:        fi.Size(),
							ModifiedNS:   mod.UnixNano(),
							Name:         name,
							NameLower:    normalized(name),
							Folder:       task.folderSlash,
							RelativePath: relPath,
							SourcePath:   filepath.Join(task.absPath, name),
							Kind:         kind,
							SizeKB:       max(1, uint64((fi.Size()+1023)/1024)),
							ModifiedUnix: mod.Unix(),
							ModifiedAt:   mod.Format("2006-01-02 15:04"),
							Favorite:     meta.Favorite,
							Note:         meta.Note,
							Tags:         meta.Tags,
							ExtraSearch:  buildExtraSearch(meta.Note, meta.Tags),
							Swatch:       deterministicSwatch(relPath),
						}
						lookup.find(absRoot, &rec, fi)
						local = append(local, rec)
					}
				}

				qMu.Lock()
				inFlight--
				if inFlight == 0 {
					qCond.Broadcast()
				}
				qMu.Unlock()
			}
			results[workerID] = local
		}(w)
	}
	wg.Wait()

	total := 0
	for _, r := range results {
		total += len(r)
	}
	cat := newCatalog(absRoot, total)
	cat.foldersOnDisk = discoveredDirs
	folderLowerCache := make(map[string]string, len(discoveredDirs)+1)
	for _, r := range results {
		for i := range r {
			rec := &r[i]
			f := cat.internStr(rec.Folder)
			rec.Folder = f
			fl, ok := folderLowerCache[f]
			if !ok {
				fl = cat.internStr(normalized(f))
				folderLowerCache[f] = fl
			}
			rec.FolderLower = fl
			for j := range rec.Tags {
				rec.Tags[j] = cat.internStr(rec.Tags[j])
			}
			cat.Assets = append(cat.Assets, *rec)
		}
	}

	slices.SortFunc(cat.Assets, func(a, b AssetRecord) int {
		return strings.Compare(a.RelativePath, b.RelativePath)
	})
	cat.rebuildDerivedStats()
	return cat, nil
}

// LoadFromSnapshot restores a Catalog from .picman/cache/catalog.jsonl.
func LoadFromSnapshot(root string) (*Catalog, bool) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, false
	}
	raw, ok := protocol.ReadCatalog(absRoot)
	if !ok {
		return nil, false
	}
	cat := newCatalog(absRoot, len(raw))
	folderLowerCache := make(map[string]string, 128)
	for i := range raw {
		a := &raw[i]
		folder := cat.internStr(a.Folder)
		if folder == "" {
			folder = "/"
		}
		fl, ok := folderLowerCache[folder]
		if !ok {
			fl = cat.internStr(normalized(folder))
			folderLowerCache[folder] = fl
		}
		var tags []string
		if len(a.Tags) > 0 {
			tags = make([]string, len(a.Tags))
			for j, t := range a.Tags {
				tags[j] = cat.internStr(t)
			}
		}
		nameLower := normalized(a.Name)
		var w, h uint32
		if a.Width != nil {
			w = *a.Width
		}
		if a.Height != nil {
			h = *a.Height
		}
		var thumbPath string
		if a.ThumbnailPath != nil {
			thumbPath = *a.ThumbnailPath
		}
		modUnix := a.ModifiedUnix
		if modUnix == 0 && a.ModifiedAt != "" {
			if tm, err := time.ParseInLocation("2006-01-02 15:04", a.ModifiedAt, time.Local); err == nil {
				modUnix = tm.Unix()
			}
		}
		rec := AssetRecord{
			ID: a.RelativePath, Bytes: a.Bytes, ModifiedNS: a.ModifiedNS,
			Name:           a.Name,
			NameLower:      nameLower,
			Folder:         folder,
			FolderLower:    fl,
			RelativePath:   a.RelativePath,
			SourcePath:     a.SourcePath,
			Kind:           a.Kind,
			SizeKB:         a.SizeKB,
			Width:          w,
			Height:         h,
			ModifiedUnix:   modUnix,
			ModifiedAt:     a.ModifiedAt,
			Favorite:       a.Favorite,
			Note:           a.Note,
			Tags:           tags,
			ExtraSearch:    buildExtraSearch(a.Note, tags),
			ThumbnailReady: a.ThumbnailReady,
			ThumbnailPath:  thumbPath,
			ThumbHash:      a.ThumbHash,
			Swatch:         a.Swatch,
			Palette:        a.Palette,
		}
		if len(a.Palette) > 0 {
			rec.PaletteOKLab = make([]OKLab, len(a.Palette))
			rec.PaletteShares = make([]float32, len(a.Palette))
			for k, sw := range a.Palette {
				rec.PaletteOKLab[k] = RGBToOKLab(sw.R, sw.G, sw.B)
				rec.PaletteShares[k] = sw.Share
			}
		}
		if a.ThumbnailWidth != nil {
			rec.ThumbWidth = *a.ThumbnailWidth
		}
		if a.ThumbnailHeight != nil {
			rec.ThumbHeight = *a.ThumbnailHeight
		}
		if a.ThumbnailSizeKB != nil {
			rec.ThumbSizeKB = *a.ThumbnailSizeKB
		}
		cat.Assets = append(cat.Assets, rec)
	}
	cat.rebuildDerivedStats()
	return cat, true
}

// SaveSnapshot writes the current catalog to .picman/cache/catalog.jsonl.
func (c *Catalog) SaveSnapshot() error {
	out := make([]protocol.CatalogAsset, len(c.Assets))
	for i := range c.Assets {
		a := &c.Assets[i]
		ca := protocol.CatalogAsset{
			ID: protocol.AssetID(a.RelativePath, a.Bytes, a.ModifiedUnix), Bytes: a.Bytes, ModifiedNS: a.ModifiedNS,
			Name:         a.Name,
			Folder:       a.Folder,
			RelativePath: a.RelativePath,
			SourcePath:   a.SourcePath,
			Kind:         a.Kind,
			SizeKB:       a.SizeKB,
			Favorite:     a.Favorite,
			Note:         a.Note,
			Tags:         a.Tags,
			ModifiedAt:   a.ModifiedAt, ModifiedUnix: a.ModifiedUnix,
			Swatch:         a.Swatch,
			ThumbnailReady: a.ThumbnailReady,
			ThumbHash:      a.ThumbHash,
			Palette:        a.Palette,
		}
		if ca.Tags == nil {
			ca.Tags = []string{}
		}
		if a.Width > 0 && a.Height > 0 {
			w, h := a.Width, a.Height
			ca.Width = &w
			ca.Height = &h
			ca.Dimensions = fmt.Sprintf("%d x %d", w, h)
		} else {
			ca.Dimensions = "—"
		}
		if a.ThumbnailPath != "" {
			tp := a.ThumbnailPath
			ca.ThumbnailPath = &tp
			if _, isPack := protocol.ParsePackThumbURI(tp); isPack {
				q := "retina"
				format := "heic"
				ca.ThumbnailQuality = &q
				ca.ThumbnailFormat = &format
			} else {
				q := filepath.Base(filepath.Dir(tp))
				format := strings.TrimPrefix(filepath.Ext(tp), ".")
				if format == "jpg" {
					format = "jpeg"
				}
				ca.ThumbnailQuality = &q
				ca.ThumbnailFormat = &format
			}
			ca.ThumbnailWidth = &a.ThumbWidth
			ca.ThumbnailHeight = &a.ThumbHeight
			ca.ThumbnailSizeKB = &a.ThumbSizeKB
		}
		out[i] = ca
	}
	return protocol.WriteCatalog(c.Root, out)
}

func (c *Catalog) rebuildDerivedStats() {
	if c.byID == nil {
		c.byID = make(map[string]int, len(c.Assets))
	} else {
		clear(c.byID)
	}
	folderCounts := make(map[string]int, 128)
	tagSet := make(map[string]struct{}, 64)
	for _, p := range c.foldersOnDisk {
		folderCounts[p] = 0
	}
	folderCounts["/"] = len(c.Assets)

	for i := range c.Assets {
		a := &c.Assets[i]
		c.byID[a.ID] = i
		if a.Folder != "/" && a.Folder != "" {
			// Count asset in its folder and every ancestor folder.
			cur := a.Folder
			for cur != "" && cur != "/" {
				folderCounts[cur]++
				idx := strings.LastIndexByte(cur, '/')
				if idx <= 0 {
					break
				}
				cur = cur[:idx]
			}
		}
		for _, t := range a.Tags {
			if t != "" {
				tagSet[t] = struct{}{}
			}
		}
	}

	c.Folders = make([]FolderNode, 0, len(folderCounts))
	for p, count := range folderCounts {
		name := c.Name
		if p != "/" {
			idx := strings.LastIndexByte(p, '/')
			name = p[idx+1:]
		}
		c.Folders = append(c.Folders, FolderNode{
			Path:  p,
			Name:  name,
			Count: count,
		})
	}
	sort.Slice(c.Folders, func(i, j int) bool {
		if c.Folders[i].Path == "/" {
			return true
		}
		if c.Folders[j].Path == "/" {
			return false
		}
		return c.Folders[i].Path < c.Folders[j].Path
	})

	c.Tags = make([]string, 0, len(tagSet))
	for t := range tagSet {
		c.Tags = append(c.Tags, t)
	}
	sort.Strings(c.Tags)
	if len(c.order) > 0 {
		c.ApplyFolderOrder(c.order)
	}
}

// Filter scans the catalog in a single tight pass writing matching indices into dst.
func (c *Catalog) Filter(q FilterQuery, dst []int) []int {
	dst = dst[:0]
	var tokens []string
	if trimmed := strings.TrimSpace(q.Query); trimmed != "" {
		tokens = strings.Fields(normalized(trimmed))
	}
	folderPrefix := ""
	filterFolder := q.Folder != "" && q.Folder != "/"
	if filterFolder && !q.ExactFolder {
		folderPrefix = q.Folder + "/"
	}
	colorDist := q.ColorDist
	if colorDist <= 0 {
		colorDist = 0.16
	}
	colorMinShare := q.ColorMinShare
	if colorMinShare <= 0 {
		colorMinShare = 0.12
	}

	assets := c.Assets
	for i := range assets {
		a := &assets[i]
		if q.FavoritesOnly && !a.Favorite {
			continue
		}
		if q.Kind != "" && a.Kind != q.Kind {
			continue
		}
		if filterFolder {
			if q.ExactFolder {
				if a.Folder != q.Folder {
					continue
				}
			} else if a.Folder != q.Folder && !strings.HasPrefix(a.Folder, folderPrefix) {
				continue
			}
		}
		if q.Tag != "" {
			hasTag := false
			for _, t := range a.Tags {
				if t == q.Tag {
					hasTag = true
					break
				}
			}
			if !hasTag {
				continue
			}
		}
		if len(tokens) > 0 {
			matched := true
			for _, tok := range tokens {
				if !strings.Contains(a.NameLower, tok) &&
					!strings.Contains(a.FolderLower, tok) &&
					(a.ExtraSearch == "" || !strings.Contains(a.ExtraSearch, tok)) {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
		}
		if q.HasColor {
			if !MatchesColor(a.PaletteOKLab, a.PaletteShares, q.TargetColor, colorDist, colorMinShare) {
				continue
			}
		}
		dst = append(dst, i)
	}
	return dst
}

// Sort sorts a slice of catalog indices in place using reflection-free generic pdqsort.
func (c *Catalog) Sort(indices []int, field SortField, desc bool) {
	assets := c.Assets
	slices.SortFunc(indices, func(ia, ib int) int {
		a := &assets[ia]
		b := &assets[ib]
		var order int
		switch field {
		case SortDate:
			order = cmp.Compare(a.ModifiedUnix, b.ModifiedUnix)
		case SortSize:
			order = cmp.Compare(a.SizeKB, b.SizeKB)
		case SortType:
			order = cmp.Compare(a.Kind, b.Kind)
		}
		if order == 0 && field != SortSize {
			order = naturalOrder(a.NameLower, b.NameLower)
		}
		if order == 0 {
			order = strings.Compare(a.RelativePath, b.RelativePath)
		}
		if desc {
			return -order
		}
		return order
	})
}

func naturalOrder(a, b string) int {
	ia, ib := 0, 0
	na, nb := len(a), len(b)
	for ia < na && ib < nb {
		ca, cb := a[ia], b[ib]
		if ca >= '0' && ca <= '9' && cb >= '0' && cb <= '9' {
			// Skip leading zeros for numeric magnitude comparison
			za := ia
			for za < na && a[za] == '0' {
				za++
			}
			ea := za
			for ea < na && a[ea] >= '0' && a[ea] <= '9' {
				ea++
			}
			zb := ib
			for zb < nb && b[zb] == '0' {
				zb++
			}
			eb := zb
			for eb < nb && b[eb] >= '0' && b[eb] <= '9' {
				eb++
			}
			lenA, lenB := ea-za, eb-zb
			if lenA != lenB {
				return lenA - lenB
			}
			for k := 0; k < lenA; k++ {
				if a[za+k] != b[zb+k] {
					return int(a[za+k]) - int(b[zb+k])
				}
			}
			ia, ib = ea, eb
		} else {
			if ca != cb {
				return int(ca) - int(cb)
			}
			ia++
			ib++
		}
	}
	return (na - ia) - (nb - ib)
}
