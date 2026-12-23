package protocol

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
)

// SanitizeRelativePath validates a library-relative path and prevents path traversal.
func SanitizeRelativePath(rel string) (string, bool) {
	if rel == "" {
		return "", false
	}
	clean := filepath.ToSlash(filepath.Clean(rel))
	if strings.HasPrefix(clean, "/") || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == ".." || strings.EqualFold(part, MetadataDirName) {
			return "", false
		}
	}
	if strings.Contains(clean, "\x00") {
		return "", false
	}
	return clean, true
}

// externalMeta maps the root of an external folder to where its metadata
// lives instead of root/.picman: a folder in Downloads stays as it was.
var externalMeta sync.Map

// UseExternalMetaDir keeps root's metadata (cache, thumbnails, trash, folder
// order) under Application Support instead of inside the folder. A folder
// that already has .picman (it is, or was, a library) keeps using it.
func UseExternalMetaDir(root string) {
	root = filepath.Clean(root)
	if st, err := os.Stat(filepath.Join(root, MetadataDirName)); err == nil && st.IsDir() {
		return
	}
	base, err := AppSettingsPath()
	if err != nil {
		return
	}
	// Deleting moves files into the trash by rename: on another volume (an
	// external disk) that cannot work, so such a folder keeps root/.picman.
	home, err := os.UserHomeDir()
	if err != nil || !sameVolume(root, home) { // Application Support is in home
		return
	}
	sum := sha1.Sum([]byte(root))
	externalMeta.Store(root, filepath.Join(filepath.Dir(base), "external", hex.EncodeToString(sum[:8])))
}

func sameVolume(a, b string) bool {
	sa, ea := os.Stat(a)
	sb, eb := os.Stat(b)
	if ea != nil || eb != nil {
		return false
	}
	da, oka := sa.Sys().(*syscall.Stat_t)
	db, okb := sb.Sys().(*syscall.Stat_t)
	return oka && okb && da.Dev == db.Dev
}

// MetaDir is root's metadata directory: root/.picman, or for an external
// folder its directory under Application Support.
func MetaDir(root string) string {
	if d, ok := externalMeta.Load(filepath.Clean(root)); ok {
		return d.(string)
	}
	return filepath.Join(root, MetadataDirName)
}

func LibrarySettingsPath(root string) string {
	return filepath.Join(MetaDir(root), LibrarySettingsFile)
}

func FolderMetadataPath(folderAbs string) string {
	return filepath.Join(folderAbs, FolderMetadataFile)
}

func CacheDir(root string) string {
	return filepath.Join(MetaDir(root), CacheDirName)
}

func CatalogPath(root string) string {
	return filepath.Join(CacheDir(root), CatalogFileName)
}

func ThumbnailsDir(root string) string {
	return filepath.Join(CacheDir(root), ThumbnailsDirName)
}

// AtomicWriteFile is atomicWriteFile for other packages that store files in a library.
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	return atomicWriteFile(path, data, perm)
}

// atomicWriteFile writes data to a sibling temp file, fsyncs it, and atomically renames.
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".picman-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	success = true
	return nil
}

// ReadLibrarySettings reads .picman/settings.json, returning defaults if absent.
func ReadLibrarySettings(root string) (LibrarySettings, error) {
	path := LibrarySettingsPath(root)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return LibrarySettings{Version: MetadataSchemaVersion}, nil
	}
	if err != nil {
		return LibrarySettings{}, err
	}
	var settings LibrarySettings
	if err := json.Unmarshal(data, &settings); err != nil {
		return LibrarySettings{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return settings, nil
}

// WriteLibrarySettings atomically writes .picman/settings.json, preserving unknown fields.
func WriteLibrarySettings(root string, settings LibrarySettings) error {
	if settings.Version == 0 {
		settings.Version = MetadataSchemaVersion
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(LibrarySettingsPath(root), data, 0o644)
}

// ReadFolderMetadata reads .picman.folder.json in folderAbs, returning empty metadata if absent.
func ReadFolderMetadata(folderAbs string) (FolderMetadata, error) {
	path := FolderMetadataPath(folderAbs)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return FolderMetadata{
			Version: MetadataSchemaVersion,
			Assets:  map[string]AssetMetadata{},
		}, nil
	}
	if err != nil {
		return FolderMetadata{}, err
	}
	var meta FolderMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return FolderMetadata{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return meta, nil
}

// WriteFolderMetadata atomically writes .picman.folder.json, preserving unknown fields.
func WriteFolderMetadata(folderAbs string, meta FolderMetadata) error {
	if meta.Version == 0 {
		meta.Version = MetadataSchemaVersion
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(FolderMetadataPath(folderAbs), data, 0o644)
}

// ReadCatalogHeader reads only line 1 of .picman/cache/catalog.jsonl without parsing all assets.
func ReadCatalogHeader(root string) (CatalogHeader, bool) {
	f, err := os.Open(CatalogPath(root))
	if err != nil {
		return CatalogHeader{}, false
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 4*1024), 256*1024)
	if !scanner.Scan() {
		return CatalogHeader{}, false
	}
	var header CatalogHeader
	if err := json.Unmarshal(scanner.Bytes(), &header); err != nil {
		return CatalogHeader{}, false
	}
	if header.Schema != CatalogSchemaName || header.Version != CatalogSchemaVersion {
		return CatalogHeader{}, false
	}
	return header, true
}

// buildThumbDirSet scans standard/high/compact thumbnail directories once via ReadDir
// to avoid tens of thousands of per-asset os.Stat syscalls during snapshot restore.
func buildThumbDirSet(thumbDir string) (knownDirs map[string]struct{}, validFiles map[string]struct{}) {
	knownDirs = make(map[string]struct{}, 3)
	for _, q := range []string{"standard", "high", "compact"} {
		dir := filepath.Join(thumbDir, q)
		knownDirs[dir] = struct{}{}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) == 0 {
			continue
		}
		if validFiles == nil {
			validFiles = make(map[string]struct{}, len(entries))
		}
		for _, e := range entries {
			if e.Type().IsRegular() {
				validFiles[filepath.Join(dir, e.Name())] = struct{}{}
			}
		}
	}
	return knownDirs, validFiles
}

// ReadCatalog reads .picman/cache/catalog.jsonl and rebinds paths safely to root.
// Uses parallel JSONL unmarshaling across Apple Silicon cores and batch ReadDir validation.
func ReadCatalog(root string) ([]CatalogAsset, bool) {
	data, err := os.ReadFile(CatalogPath(root))
	if err != nil || len(data) == 0 {
		return nil, false
	}

	nl := bytes.IndexByte(data, '\n')
	headerLine := data
	var body []byte
	if nl >= 0 {
		headerLine = bytes.TrimSuffix(data[:nl], []byte{'\r'})
		body = data[nl+1:]
	}
	var header CatalogHeader
	if err := json.Unmarshal(headerLine, &header); err != nil {
		return nil, false
	}
	if header.Schema != CatalogSchemaName || header.Version != CatalogSchemaVersion {
		return nil, false
	}
	if len(body) == 0 {
		return []CatalogAsset{}, true
	}

	thumbDir := filepath.Clean(ThumbnailsDir(root))
	thumbRoot := thumbDir + string(filepath.Separator)
	knownThumbDirs, validThumbFiles := buildThumbDirSet(thumbDir)
	pack := OpenThumbPack(root)

	parseChunk := func(chunk []byte, capHint int) []CatalogAsset {
		out := make([]CatalogAsset, 0, capHint)
		for len(chunk) > 0 {
			idx := bytes.IndexByte(chunk, '\n')
			var line []byte
			if idx >= 0 {
				line = chunk[:idx]
				chunk = chunk[idx+1:]
			} else {
				line = chunk
				chunk = nil
			}
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			if len(line) == 0 {
				continue
			}
			var a CatalogAsset
			if err := json.Unmarshal(line, &a); err != nil {
				continue
			}
			rel, ok := SanitizeRelativePath(a.RelativePath)
			if !ok {
				continue
			}
			a.RelativePath = rel
			a.SourcePath = filepath.Join(root, filepath.FromSlash(rel))
			if a.ThumbnailPath != nil {
				thumbValid := false
				if key, isPack := ParsePackThumbURI(*a.ThumbnailPath); isPack {
					thumbValid = pack.Has(key)
				} else {
					cleanThumb := filepath.Clean(*a.ThumbnailPath)
					if strings.HasPrefix(cleanThumb, thumbRoot) {
						if _, inKnown := knownThumbDirs[filepath.Dir(cleanThumb)]; inKnown {
							_, thumbValid = validThumbFiles[cleanThumb]
						} else if st, err := os.Stat(cleanThumb); err == nil && st.Mode().IsRegular() {
							thumbValid = true
						}
					}
				}
				// Thumbnails from the old 384 px long-edge standard are dropped here so the
				// background generator rebuilds them at the short-edge standard.
				if thumbValid && a.Width != nil && a.Height != nil && a.ThumbnailWidth != nil && a.ThumbnailHeight != nil &&
					!ThumbMeetsStandard(int(*a.Width), int(*a.Height), int(*a.ThumbnailWidth), int(*a.ThumbnailHeight)) {
					thumbValid = false
				}
				// Real thumbnails of originals now shown directly are dropped too:
				// regeneration replaces them with the tiny marker and frees the space.
				if thumbValid && a.Width != nil && a.Height != nil && a.ThumbnailSizeKB != nil && *a.ThumbnailSizeKB > 1 {
					w, h := int(*a.Width), int(*a.Height)
					// Sizes are stored rounded up to KB: take the lower bound, so this
					// never drops a thumbnail that regeneration would keep (a loop).
					thumbBytes := int64(*a.ThumbnailSizeKB-1) * 1024
					if ThumbUseOriginal(a.Kind, w, h, a.Bytes) || ThumbOriginalNotLarger(a.Kind, w, h, a.Bytes, thumbBytes) {
						thumbValid = false
					}
				}
				if !thumbValid {
					a.ThumbnailReady = false
					a.ThumbnailPath = nil
					a.ThumbnailFormat = nil
					a.ThumbnailQuality = nil
					a.ThumbnailWidth = nil
					a.ThumbnailHeight = nil
					a.ThumbnailSizeKB = nil
				}
			}
			out = append(out, a)
		}
		return out
	}

	// Single-threaded fast path for small catalogs (< 64 KB)
	if len(body) < 64*1024 {
		capHint := 128
		if header.AssetCount != nil && *header.AssetCount > 0 && *header.AssetCount < 2_000_000 {
			capHint = *header.AssetCount
		}
		return parseChunk(body, capHint), true
	}

	// Split body on newline boundaries across P-cores while preserving exact order.
	workers := min(max(2, runtime.NumCPU()-2), 8)
	chunks := make([][]byte, 0, workers)
	step := len(body) / workers
	start := 0
	for w := 0; w < workers && start < len(body); w++ {
		if w == workers-1 {
			chunks = append(chunks, body[start:])
			break
		}
		cut := start + step
		if cut >= len(body) {
			chunks = append(chunks, body[start:])
			break
		}
		if nextNL := bytes.IndexByte(body[cut:], '\n'); nextNL >= 0 {
			cut = cut + nextNL + 1
		} else {
			cut = len(body)
		}
		chunks = append(chunks, body[start:cut])
		start = cut
	}

	parts := make([][]CatalogAsset, len(chunks))
	perCap := 256
	if header.AssetCount != nil && *header.AssetCount > 0 && *header.AssetCount < 2_000_000 {
		perCap = (*header.AssetCount / len(chunks)) + 32
	}
	var wg sync.WaitGroup
	for i, ch := range chunks {
		wg.Add(1)
		go func(idx int, slice []byte) {
			defer wg.Done()
			parts[idx] = parseChunk(slice, perCap)
		}(i, ch)
	}
	wg.Wait()

	total := 0
	for _, p := range parts {
		total += len(p)
	}
	assets := make([]CatalogAsset, 0, total)
	for _, p := range parts {
		assets = append(assets, p...)
	}
	return assets, true
}

// WriteCatalog atomically writes .picman/cache/catalog.jsonl and marks .picman/cache as local-only.
func WriteCatalog(root string, assets []CatalogAsset) error {
	cacheDir := CacheDir(root)
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	_ = MarkCacheLocal(cacheDir)

	tmp, err := os.CreateTemp(cacheDir, "catalog.jsonl.tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpName)
		}
	}()

	bw := bufio.NewWriterSize(tmp, 512*1024)
	enc := json.NewEncoder(bw)
	enc.SetEscapeHTML(false)

	count := len(assets)
	if err := enc.Encode(CatalogHeader{
		AssetCount: &count,
		Schema:     CatalogSchemaName,
		Version:    CatalogSchemaVersion,
	}); err != nil {
		_ = tmp.Close()
		return err
	}
	for i := range assets {
		if err := enc.Encode(&assets[i]); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, CatalogPath(root)); err != nil {
		return err
	}
	success = true
	return nil
}
