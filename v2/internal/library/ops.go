package library

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"picman/internal/protocol"
)

func (c *Catalog) checkedFolder(folder string) (string, error) {
	if folder == "" || folder == "/" {
		return c.Root, nil
	}
	rel, ok := protocol.SanitizeRelativePath(strings.TrimPrefix(folder, "/"))
	if !ok {
		return "", errors.New("无效的目标文件夹")
	}
	dir := c.Root
	for _, part := range strings.Split(rel, "/") {
		dir = filepath.Join(dir, part)
		if st, err := os.Lstat(dir); err == nil && !st.IsDir() {
			return "", errors.New("目标不是普通目录")
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return dir, nil
}

func (c *Catalog) FindIndexByID(id string) int {
	if c.byID != nil {
		if i, ok := c.byID[id]; ok && i < len(c.Assets) && c.Assets[i].ID == id {
			return i
		}
		return -1
	}
	for i := range c.Assets {
		if c.Assets[i].ID == id {
			return i
		}
	}
	return -1
}

// ApplyFolderOrder sorts Folders according to .picman/settings.json folderOrder.
func (c *Catalog) ApplyFolderOrder(order []string) {
	c.order = order
	if len(order) == 0 || len(c.Folders) <= 2 {
		return
	}
	rank := make(map[string]int, len(order))
	for i, p := range order {
		rank[p] = i
	}
	sort.SliceStable(c.Folders, func(i, j int) bool {
		a, b := c.Folders[i], c.Folders[j]
		if a.Path == "/" {
			return true
		}
		if b.Path == "/" {
			return false
		}
		ra, oka := rank[a.Path]
		rb, okb := rank[b.Path]
		if oka && okb {
			return ra < rb
		}
		if oka {
			return true
		}
		if okb {
			return false
		}
		return a.Path < b.Path
	})
}

func (c *Catalog) SaveFolderOrder(order []string) error {
	settings, err := protocol.ReadLibrarySettings(c.Root)
	if err != nil {
		return err
	}
	settings.FolderOrder = order
	if err := protocol.WriteLibrarySettings(c.Root, settings); err != nil {
		return err
	}
	c.ApplyFolderOrder(order)
	return nil
}

// UpdateAssetMeta mutates a single asset's metadata atomically in .picman.folder.json
// and syncs the in-memory record immediately.
func (c *Catalog) UpdateAssetMeta(assetIdx int, mutate func(m *protocol.AssetMetadata)) error {
	return c.updateAssetMeta(assetIdx, true, mutate)
}

func (c *Catalog) updateAssetMeta(assetIdx int, tagsChanged bool, mutate func(m *protocol.AssetMetadata)) error {
	if assetIdx < 0 || assetIdx >= len(c.Assets) {
		return errors.New("asset index out of range")
	}
	asset := &c.Assets[assetIdx]
	dir := filepath.Dir(asset.SourcePath)
	fm, err := protocol.ReadFolderMetadata(dir)
	if err != nil {
		return err
	}
	entry := fm.Assets[asset.Name]
	mutate(&entry)
	if entry.IsEmpty() {
		delete(fm.Assets, asset.Name)
	} else {
		fm.Assets[asset.Name] = entry
	}
	if err := protocol.WriteFolderMetadata(dir, fm); err != nil {
		return err
	}

	asset.Favorite = entry.Favorite
	asset.Note = entry.Note
	if len(entry.Tags) > 0 {
		tags := make([]string, len(entry.Tags))
		for i, t := range entry.Tags {
			tags[i] = c.internStr(t)
		}
		asset.Tags = tags
	} else {
		asset.Tags = nil
	}
	asset.ExtraSearch = buildExtraSearch(asset.Note, asset.Tags)
	if tagsChanged {
		c.rebuildTagsOnly()
	}
	return nil
}

func (c *Catalog) rebuildTagsOnly() {
	tagSet := make(map[string]struct{}, max(16, len(c.Tags)+4))
	for i := range c.Assets {
		for _, t := range c.Assets[i].Tags {
			if t != "" {
				tagSet[t] = struct{}{}
			}
		}
	}
	c.Tags = make([]string, 0, len(tagSet))
	for t := range tagSet {
		c.Tags = append(c.Tags, t)
	}
	sort.Strings(c.Tags)
}

func (c *Catalog) SetFavorite(assetIdx int, fav bool) error {
	return c.updateAssetMeta(assetIdx, false, func(m *protocol.AssetMetadata) {
		m.Favorite = fav
	})
}

func (c *Catalog) SetNote(assetIdx int, note string) error {
	return c.updateAssetMeta(assetIdx, false, func(m *protocol.AssetMetadata) {
		m.Note = strings.TrimSpace(note)
	})
}

func (c *Catalog) AddTag(assetIdx int, tag string) error {
	clean := strings.TrimSpace(tag)
	if clean == "" {
		return nil
	}
	alreadyKnown := slices.Contains(c.Tags, clean)
	if err := c.updateAssetMeta(assetIdx, false, func(m *protocol.AssetMetadata) {
		if !slices.Contains(m.Tags, clean) {
			m.Tags = append(m.Tags, clean)
		}
	}); err != nil {
		return err
	}
	if !alreadyKnown {
		c.Tags = append(c.Tags, c.internStr(clean))
		sort.Strings(c.Tags)
	}
	return nil
}

func (c *Catalog) RemoveTag(assetIdx int, tag string) error {
	return c.updateAssetMeta(assetIdx, true, func(m *protocol.AssetMetadata) {
		next := m.Tags[:0]
		for _, t := range m.Tags {
			if t != tag {
				next = append(next, t)
			}
		}
		m.Tags = next
	})
}

// RenameAsset renames the file on disk and migrates its .picman.folder.json entry atomically.
func (c *Catalog) RenameAsset(assetIdx int, newBaseName string) error {
	if assetIdx < 0 || assetIdx >= len(c.Assets) {
		return errors.New("asset index out of range")
	}
	cleanName := strings.TrimSpace(newBaseName)
	if cleanName == "" || strings.ContainsAny(cleanName, `/\`) || cleanName == "." || cleanName == ".." {
		return errors.New("无效的文件名")
	}
	asset := &c.Assets[assetIdx]
	// Preserve extension if user omitted it
	if filepath.Ext(cleanName) == "" {
		cleanName += filepath.Ext(asset.Name)
	}
	if target, ok := protocol.KindFromExt(cleanName); !ok || target != asset.Kind || strings.HasPrefix(cleanName, ".") {
		return fmt.Errorf("不支持的文件扩展名：%s", filepath.Ext(cleanName))
	}
	if cleanName == asset.Name {
		return nil
	}

	dir := filepath.Dir(asset.SourcePath)
	destPath := filepath.Join(dir, cleanName)
	if _, err := os.Stat(destPath); err == nil {
		return fmt.Errorf("目标文件已存在：%s", cleanName)
	}

	fm, err := protocol.ReadFolderMetadata(dir)
	if err != nil {
		return err
	}
	if err := os.Rename(asset.SourcePath, destPath); err != nil {
		return err
	}

	// Migrate folder metadata entry
	{
		if entry, ok := fm.Assets[asset.Name]; ok {
			delete(fm.Assets, asset.Name)
			fm.Assets[cleanName] = entry
			if err := protocol.WriteFolderMetadata(dir, fm); err != nil {
				return errors.Join(err, os.Rename(destPath, asset.SourcePath))
			}
		}
	}

	relDir := filepath.Dir(asset.RelativePath)
	newRel := cleanName
	if relDir != "." && relDir != "" {
		newRel = filepath.ToSlash(relDir) + "/" + cleanName
	}
	asset.Name = cleanName
	asset.NameLower = strings.ToLower(cleanName)
	asset.RelativePath = newRel
	if c.byID != nil {
		delete(c.byID, asset.ID)
		c.byID[newRel] = assetIdx
	}
	asset.ID = newRel
	asset.ThumbnailPath = ""
	asset.ThumbnailReady = false
	asset.SourcePath = destPath
	asset.Kind, _ = protocol.KindFromExt(cleanName)
	asset.ExtraSearch = buildExtraSearch(asset.Note, asset.Tags)
	return nil
}

func uniqueDestPath(dir, name string) (string, string) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	candidate := filepath.Join(dir, name)
	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate, name
	}
	for i := 1; i < 10000; i++ {
		alt := fmt.Sprintf("%s-%d%s", stem, i, ext)
		p := filepath.Join(dir, alt)
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			return p, alt
		}
	}
	return candidate, name
}

// CreateFolder creates a subfolder inside parentFolder ("/" or "/Icons").
func (c *Catalog) CreateFolder(parentFolder, name string) (string, error) {
	clean := strings.TrimSpace(name)
	if clean == "" || strings.ContainsAny(clean, `/\`) || strings.HasPrefix(clean, ".") {
		return "", errors.New("无效的文件夹名称")
	}
	parentAbs, err := c.checkedFolder(parentFolder)
	if err != nil {
		return "", err
	}
	targetAbs := filepath.Join(parentAbs, clean)
	if err := os.MkdirAll(targetAbs, 0o755); err != nil {
		return "", err
	}
	newSlash := "/" + clean
	if parentFolder != "" && parentFolder != "/" {
		newSlash = strings.TrimSuffix(parentFolder, "/") + "/" + clean
	}
	// Ensure it appears in Folders list even while empty
	exists := false
	for _, f := range c.Folders {
		if f.Path == newSlash {
			exists = true
			break
		}
	}
	if !exists {
		c.foldersOnDisk = append(c.foldersOnDisk, newSlash)
		c.Folders = append(c.Folders, FolderNode{Path: newSlash, Name: clean, Count: 0})
	}
	return newSlash, nil
}

// RenameFolder renames a folder on disk and updates all descendant asset paths in memory.
func (c *Catalog) RenameFolder(folderSlash, newName string) (string, error) {
	if folderSlash == "" || folderSlash == "/" {
		return "", errors.New("无法重命名资源库根目录")
	}
	clean := strings.TrimSpace(newName)
	if clean == "" || strings.ContainsAny(clean, `/\`) || strings.HasPrefix(clean, ".") {
		return "", errors.New("无效的文件夹名称")
	}
	oldAbs, err := c.checkedFolder(folderSlash)
	if err != nil {
		return "", err
	}
	parentAbs := filepath.Dir(oldAbs)
	newAbs := filepath.Join(parentAbs, clean)
	if _, err := os.Stat(newAbs); err == nil {
		return "", fmt.Errorf("目标文件夹已存在：%s", clean)
	}
	if err := os.Rename(oldAbs, newAbs); err != nil {
		return "", err
	}

	parentSlash := "/"
	if idx := strings.LastIndexByte(folderSlash, '/'); idx > 0 {
		parentSlash = folderSlash[:idx]
	}
	newSlash := "/" + clean
	if parentSlash != "/" {
		newSlash = parentSlash + "/" + clean
	}

	oldPrefix := folderSlash + "/"
	for _, paths := range [][]string{c.foldersOnDisk, c.order} {
		for i, p := range paths {
			if p == folderSlash || strings.HasPrefix(p, oldPrefix) {
				paths[i] = newSlash + strings.TrimPrefix(p, folderSlash)
			}
		}
	}
	oldRelPrefix := strings.TrimPrefix(folderSlash, "/") + "/"
	newRelPrefix := strings.TrimPrefix(newSlash, "/") + "/"

	for i := range c.Assets {
		a := &c.Assets[i]
		if a.Folder == folderSlash {
			a.Folder = c.internStr(newSlash)
		} else if strings.HasPrefix(a.Folder, oldPrefix) {
			a.Folder = c.internStr(newSlash + strings.TrimPrefix(a.Folder, folderSlash))
		} else {
			continue
		}
		if strings.HasPrefix(a.RelativePath, oldRelPrefix) {
			a.FolderLower = c.internStr(strings.ToLower(a.Folder))
			a.RelativePath = newRelPrefix + strings.TrimPrefix(a.RelativePath, oldRelPrefix)
			a.ID = a.RelativePath
			a.ThumbnailPath = ""
			a.ThumbnailReady = false
			a.SourcePath = filepath.Join(c.Root, filepath.FromSlash(a.RelativePath))
			a.ExtraSearch = buildExtraSearch(a.Note, a.Tags)
		}
	}
	c.rebuildDerivedStats()
	if len(c.order) > 0 {
		if e := c.SaveFolderOrder(c.order); e != nil {
			return newSlash, e
		}
	}
	return newSlash, nil
}

func randomID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

// Compare actual file contents within the chosen directory only. Two images
// may share the same name, size or capture time.
func digestFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return string(h.Sum(nil)), nil
}
func (c *Catalog) duplicate(dir string, size int64, digest string) int {
	for i := range c.Assets {
		r := &c.Assets[i]
		if filepath.Dir(r.SourcePath) != dir {
			continue
		}
		st, err := os.Lstat(r.SourcePath)
		if err != nil || !st.Mode().IsRegular() || st.Size() != size {
			continue
		}
		if sum, e := digestFile(r.SourcePath); e == nil && sum == digest {
			return i
		}
	}
	return -1
}

// CollectFiles copies external image files into destFolder (default "/Inbox") and adds them to catalog.
func (c *Catalog) CollectFiles(paths []string, destFolder string) (int, error) {
	if destFolder == "" {
		destFolder = "/Inbox"
	}
	destDir, dirErr := c.checkedFolder(destFolder)
	if dirErr != nil {
		return 0, dirErr
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return 0, err
	}
	fm, err := protocol.ReadFolderMetadata(destDir)
	if err != nil {
		return 0, err
	}
	capturedAt := time.Now().Format("2006-01-02T15:04:05")
	added := 0
	var failed error

	for _, src := range paths {
		kind, ok := protocol.KindFromExt(src)
		if !ok {
			continue
		}
		st, e := os.Stat(src)
		if e != nil {
			failed = errors.Join(failed, e)
			continue
		}
		if !st.Mode().IsRegular() {
			failed = errors.Join(failed, errors.New("只能采集普通文件"))
			continue
		}
		sum, e := digestFile(src)
		if e != nil {
			failed = errors.Join(failed, e)
			continue
		}
		if c.duplicate(destDir, st.Size(), sum) >= 0 {
			continue
		}
		base := filepath.Base(src)
		finalPath, finalName := uniqueDestPath(destDir, base)
		if err := copyFile(src, finalPath); err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		entry := fm.Assets[finalName]
		entry.CapturedAt = capturedAt
		fm.Assets[finalName] = entry
		if err := protocol.WriteFolderMetadata(destDir, fm); err != nil {
			return added, errors.Join(err, os.Remove(finalPath))
		}
		fi, statErr := os.Stat(finalPath)
		if statErr != nil {
			return added, statErr
		}
		var sizeKB uint64 = 1
		mod := time.Now()
		if fi != nil {
			sizeKB = max(1, uint64((fi.Size()+1023)/1024))
			mod = fi.ModTime()
		}
		newRel := finalName
		if destFolder != "/" {
			newRel = strings.TrimPrefix(destFolder, "/") + "/" + finalName
		}
		nameLower := strings.ToLower(finalName)
		c.Assets = append(c.Assets, AssetRecord{
			ID:           newRel,
			Name:         finalName,
			NameLower:    nameLower,
			Folder:       c.internStr(destFolder),
			FolderLower:  c.internStr(strings.ToLower(destFolder)),
			RelativePath: newRel,
			SourcePath:   finalPath,
			Kind:         kind,
			SizeKB:       sizeKB, Bytes: fi.Size(), ModifiedNS: mod.UnixNano(),
			ModifiedUnix: mod.Unix(),
			ModifiedAt:   mod.Format("2006-01-02 15:04"),
			Swatch:       deterministicSwatch(newRel),
		})
		added++
	}
	if added > 0 {
		c.rebuildDerivedStats()
	}
	return added, failed
}

// CollectImageBytes saves pasted/collected image bytes into destFolder with optional sourceUrl.
func (c *Catalog) CollectImageBytes(data []byte, suggestedName, sourceURL, destFolder string) (int, error) {
	if len(data) == 0 {
		return 0, errors.New("空的图片数据")
	}
	if destFolder == "" {
		destFolder = "/Inbox"
	}
	if suggestedName == "" {
		suggestedName = fmt.Sprintf("clip-%s.png", time.Now().Format("20060102-150405"))
	}
	kind, ok := protocol.KindFromExt(suggestedName)
	if !ok {
		suggestedName += ".png"
		kind = protocol.KindPNG
	}
	destDir, dirErr := c.checkedFolder(destFolder)
	if dirErr != nil {
		return 0, dirErr
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return 0, err
	}
	if filepath.Base(suggestedName) != suggestedName || strings.HasPrefix(suggestedName, ".") {
		return 0, errors.New("无效的文件名")
	}
	fm, err := protocol.ReadFolderMetadata(destDir)
	if err != nil {
		return 0, err
	}
	hash := sha256.Sum256(data)
	if i := c.duplicate(destDir, int64(len(data)), string(hash[:])); i >= 0 {
		return i, nil
	}
	finalPath, finalName := uniqueDestPath(destDir, suggestedName)
	f, err := os.OpenFile(finalPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return 0, err
	}
	_, err = f.Write(data)
	err = errors.Join(err, f.Close())
	if err != nil {
		return 0, errors.Join(err, os.Remove(finalPath))
	}
	entry := fm.Assets[finalName]
	entry.CapturedAt = time.Now().Format("2006-01-02T15:04:05")
	if sourceURL != "" {
		entry.SourceURL = sourceURL
	}
	fm.Assets[finalName] = entry
	if err := protocol.WriteFolderMetadata(destDir, fm); err != nil {
		return 0, errors.Join(err, os.Remove(finalPath))
	}

	newRel := finalName
	if destFolder != "/" {
		newRel = strings.TrimPrefix(destFolder, "/") + "/" + finalName
	}
	now := time.Now()
	if info, e := os.Stat(finalPath); e == nil {
		now = info.ModTime()
	}
	nameLower := normalized(finalName)
	c.Assets = append(c.Assets, AssetRecord{
		ID:           newRel,
		Name:         finalName,
		NameLower:    nameLower,
		Folder:       c.internStr(destFolder),
		FolderLower:  c.internStr(strings.ToLower(destFolder)),
		RelativePath: newRel,
		SourcePath:   finalPath,
		Kind:         kind,
		SizeKB:       max(1, uint64((len(data)+1023)/1024)), Bytes: int64(len(data)), ModifiedNS: now.UnixNano(),
		ModifiedUnix: now.Unix(),
		ModifiedAt:   now.Format("2006-01-02 15:04"),
		Swatch:       deterministicSwatch(newRel),
	})
	c.rebuildDerivedStats()
	return len(c.Assets) - 1, nil
}
