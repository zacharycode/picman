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
	SortRating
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
	Rating                  uint8 // 0 = unrated, 1..5
	Note                    string
	Tags                    []string // interned tag strings
	ExtraSearch             string   // only allocated when Note or Tags are non-empty!
	PinyinSearch            string   // only allocated when Name/Folder/Note/Tags contain CJK!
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
	UntaggedOnly  bool
	MinRating     uint8 // 0 = any
	Query         string
	HasColor      bool
	TargetColor   OKLab
	ColorDist     float32 // e.g. 0.16 in OKLab
	ColorMinShare float32 // e.g. 0.15
	// Text, when set, lets the search words also match text recognized inside images.
	Text *TextIndex
}

type Catalog struct {
	byID          map[string]int
	foldersOnDisk []string
	order         []string
	pinned        map[string]bool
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

// buildPinyinSearch indexes the Pinyin initials and full Pinyin of the name, folder
// and tags. Notes are left out: free text produces long initial strings in which short
// queries match by accident.
func buildPinyinSearch(name, folder, _ string, tags []string) string {
	var b strings.Builder
	add := func(s string) {
		ini, full := pinyinForms(s)
		if ini == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(ini)
		if full != ini {
			b.WriteByte(' ')
			b.WriteString(full)
		}
	}
	add(name)
	if folder != "" && folder != "/" {
		add(folder)
	}
	for _, t := range tags {
		add(t)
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

	records, discoveredDirs := scanTree(absRoot, "/", true)
	cat := newCatalog(absRoot, len(records))
	cat.foldersOnDisk = discoveredDirs
	folderLowerCache := make(map[string]string, len(discoveredDirs)+1)
	for i := range records {
		cat.adoptRecord(&records[i], folderLowerCache)
	}
	cat.Assets = records

	slices.SortFunc(cat.Assets, func(a, b AssetRecord) int {
		return strings.Compare(a.RelativePath, b.RelativePath)
	})
	cat.rebuildDerivedStats()
	return cat, nil
}

// adoptRecord interns a freshly scanned record's strings into c and fills derived search fields.
func (c *Catalog) adoptRecord(rec *AssetRecord, folderLowerCache map[string]string) {
	f := c.internStr(rec.Folder)
	rec.Folder = f
	fl, ok := folderLowerCache[f]
	if !ok {
		fl = c.internStr(normalized(f))
		folderLowerCache[f] = fl
	}
	rec.FolderLower = fl
	for j := range rec.Tags {
		rec.Tags[j] = c.internStr(rec.Tags[j])
	}
	rec.PinyinSearch = buildPinyinSearch(rec.Name, rec.Folder, rec.Note, rec.Tags)
}

func folderToRel(folderSlash string) string {
	return strings.TrimPrefix(folderSlash, "/")
}

// scanTree lists image files under startFolder ("/" or "/A/B"). With recursive it walks
// every subdirectory in parallel; otherwise it lists startFolder alone. It returns raw
// records (not interned) and the folder slashes of every subdirectory it saw.
func scanTree(absRoot, startFolder string, recursive bool) ([]AssetRecord, []string) {
	lookup := cachedFiles(absRoot)

	type dirTask struct {
		absPath     string
		relSlash    string // "" for root, "Icons/Nav" for subdirs
		folderSlash string // "/" for root, "/Icons/Nav" for subdirs
	}
	startRel := folderToRel(startFolder)
	start := dirTask{absPath: filepath.Join(absRoot, filepath.FromSlash(startRel)), relSlash: startRel, folderSlash: startFolder}
	if startRel == "" {
		start = dirTask{absPath: absRoot, relSlash: "", folderSlash: "/"}
	}

	// Single-pass concurrent directory traversal using a synchronized dynamic work queue.
	var qMu sync.Mutex
	qCond := sync.NewCond(&qMu)
	queue := make([]dirTask, 0, 256)
	queue = append(queue, start)
	inFlight := 1
	var discoveredDirs []string

	workers := 1
	if recursive {
		workers = min(max(4, runtime.NumCPU()), 10)
	}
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

					if len(subRelPaths) > 0 {
						qMu.Lock()
						if recursive {
							queue = append(queue, subdirs...)
							inFlight += len(subdirs)
							qCond.Broadcast()
						}
						discoveredDirs = append(discoveredDirs, subRelPaths...)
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
							Rating:       uint8(min(max(meta.Rating, 0), 5)),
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
	out := make([]AssetRecord, 0, total)
	for _, r := range results {
		out = append(out, r...)
	}
	return out, discoveredDirs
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
			Rating:         uint8(min(max(a.Rating, 0), 5)),
			Note:           a.Note,
			Tags:           tags,
			ExtraSearch:    buildExtraSearch(a.Note, tags),
			PinyinSearch:   buildPinyinSearch(a.Name, folder, a.Note, tags),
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
			Rating:       int(a.Rating),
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
				format := "jpeg"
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
	if len(c.order) > 0 || len(c.pinned) > 0 {
		c.ApplyFolderOrder(c.order)
	}
}

// Filter scans the catalog in a single tight pass writing matching indices into dst.
func (c *Catalog) Filter(q FilterQuery, dst []int) []int {
	dst = dst[:0]
	m := newMatcher(q)
	defer m.release()
	for i := range c.Assets {
		if m.match(&c.Assets[i]) {
			dst = append(dst, i)
		}
	}
	return dst
}

// FilterOrdered is Filter walking the catalog in order (a permutation of its indices,
// typically a cached sort), so the result is already sorted.
func (c *Catalog) FilterOrdered(q FilterQuery, order []int, dst []int) []int {
	dst = dst[:0]
	m := newMatcher(q)
	defer m.release()
	for _, i := range order {
		if m.match(&c.Assets[i]) {
			dst = append(dst, i)
		}
	}
	return dst
}

type matcher struct {
	q             FilterQuery
	tokens        []string
	folderPrefix  string
	filterFolder  bool
	colorDist     float32
	colorMinShare float32
	text          *TextIndex // read-locked while the matcher is in use
}

func newMatcher(q FilterQuery) matcher {
	m := matcher{q: q}
	if trimmed := strings.TrimSpace(q.Query); trimmed != "" {
		m.tokens = strings.Fields(normalized(trimmed))
	}
	m.filterFolder = q.Folder != "" && q.Folder != "/"
	if m.filterFolder && !q.ExactFolder {
		m.folderPrefix = q.Folder + "/"
	}
	m.colorDist = q.ColorDist
	if m.colorDist <= 0 {
		m.colorDist = 0.16
	}
	m.colorMinShare = q.ColorMinShare
	if m.colorMinShare <= 0 {
		m.colorMinShare = 0.12
	}
	if len(m.tokens) > 0 && q.Text != nil {
		m.text = q.Text
		m.text.mu.RLock()
	} else {
		m.q.Text = nil
	}
	return m
}

// release ends the matcher's read access to the text index.
func (m *matcher) release() {
	if m.text != nil {
		m.text.mu.RUnlock()
		m.text = nil
	}
}

func (m *matcher) match(a *AssetRecord) bool {
	q := &m.q
	if q.FavoritesOnly && !a.Favorite {
		return false
	}
	if q.UntaggedOnly && len(a.Tags) > 0 {
		return false
	}
	if q.MinRating > 0 && a.Rating < q.MinRating {
		return false
	}
	if q.Kind != "" && a.Kind != q.Kind && !(q.Kind == protocol.KindVideo && a.Kind.IsVideo()) {
		return false
	}
	if m.filterFolder {
		if q.ExactFolder {
			if a.Folder != q.Folder {
				return false
			}
		} else if a.Folder != q.Folder && !strings.HasPrefix(a.Folder, m.folderPrefix) {
			return false
		}
	}
	if q.Tag != "" && !slices.Contains(a.Tags, q.Tag) {
		return false
	}
	for _, tok := range m.tokens {
		if !strings.Contains(a.NameLower, tok) &&
			!strings.Contains(a.FolderLower, tok) &&
			(a.ExtraSearch == "" || !strings.Contains(a.ExtraSearch, tok)) &&
			(a.PinyinSearch == "" || !strings.Contains(a.PinyinSearch, tok)) &&
			(m.text == nil || !m.text.matchText(a, tok)) {
			return false
		}
	}
	if q.HasColor && !MatchesColor(a.PaletteOKLab, a.PaletteShares, q.TargetColor, m.colorDist, m.colorMinShare) {
		return false
	}
	return true
}

// Sort sorts a slice of catalog indices in place using reflection-free generic pdqsort.
func (c *Catalog) Sort(indices []int, field SortField, desc bool) {
	slices.SortFunc(indices, c.comparator(field, desc))
}

// SortedOrder returns order (reused if it is a permutation of the current catalog)
// sorted by field. A still-sorted order is verified in one linear pass and returned
// as is, so repeated filtering never pays for a full sort; a nearly sorted order
// re-sorts cheaply. The second result reports whether a sort was needed.
func (c *Catalog) SortedOrder(order []int, field SortField, desc bool) ([]int, bool) {
	cmpFn := c.comparator(field, desc)
	if len(order) == len(c.Assets) {
		if slices.IsSortedFunc(order, cmpFn) {
			return order, false
		}
	} else {
		order = order[:0]
		for i := range c.Assets {
			order = append(order, i)
		}
	}
	slices.SortFunc(order, cmpFn)
	return order, true
}

func (c *Catalog) comparator(field SortField, desc bool) func(ia, ib int) int {
	assets := c.Assets
	return func(ia, ib int) int {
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
		case SortRating:
			order = cmp.Compare(a.Rating, b.Rating)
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
	}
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
