package library

import (
	"os"
	"picman/internal/protocol"
)

// cacheLookup wraps the library's shared ThumbPack for O(1) RAM thumbnail discovery
// during ScanDirectory (zero per-file os.Stat or ProbeDimensions syscalls!).
type cacheLookup struct {
	pack *protocol.ThumbPack
}

func cachedFiles(root string) cacheLookup {
	return cacheLookup{pack: protocol.OpenThumbPack(root)}
}

func (lookup cacheLookup) find(_ string, r *AssetRecord, info os.FileInfo) {
	if lookup.pack == nil {
		return
	}
	key := protocol.ThumbPackKey(r.RelativePath, r.Kind, info.Size(), r.ModifiedUnix)
	meta, ok := lookup.pack.Lookup(key)
	if !ok || (r.Width > 0 && r.Height > 0 && !protocol.ThumbMeetsStandard(int(r.Width), int(r.Height), int(meta.Width), int(meta.Height))) {
		return
	}
	r.ThumbnailPath = protocol.PackThumbURI(key)
	r.ThumbnailReady = true
	r.ThumbSizeKB = max(1, uint64(meta.Length+1023)/1024)
	r.ThumbWidth, r.ThumbHeight = meta.Width, meta.Height
}
