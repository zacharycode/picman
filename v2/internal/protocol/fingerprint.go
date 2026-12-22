package protocol

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"path/filepath"
)

// The native v1 backend hashes the raw byte count and UNIX seconds in
// little-endian order. An in-memory selection uses relative paths separately.
func fileFingerprint(size, modified int64) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint64(b, uint64(size))
	binary.LittleEndian.PutUint64(b[8:], uint64(max(modified, 0)))
	return b
}
func AssetID(rel string, size, modified int64) string {
	h := sha256.New()
	h.Write([]byte(rel))
	h.Write(fileFingerprint(size, modified))
	return "asset_" + hex.EncodeToString(h.Sum(nil)[:8])
}
func ThumbnailHash(root, rel string, k AssetKind, quality string, size, modified int64) string {
	h := sha256.New()
	for _, part := range []string{"rust-image-lanczos-v2-alpha-aware", quality, filepath.ToSlash(root), AssetID(rel, size, modified), string(k), rel} {
		h.Write([]byte(part))
	}
	h.Write(fileFingerprint(size, modified))
	return hex.EncodeToString(h.Sum(nil))
}

// ThumbPackKey returns a root-independent 32-char hex key for the unified thumbnail packfile.
// The key is stable across thumbnail standards; ThumbMeetsStandard decides whether a cached
// entry must be regenerated (Put replaces the blob under the same key).
// Moving or renaming the library folder preserves 100% of cached thumbnails!
func ThumbPackKey(rel string, k AssetKind, size, modified int64) string {
	h := sha256.New()
	h.Write([]byte("picman-heic-384-v2\x00"))
	h.Write([]byte(k))
	h.Write([]byte{0})
	h.Write([]byte(rel))
	h.Write(fileFingerprint(size, modified))
	return hex.EncodeToString(h.Sum(nil)[:16])
}
