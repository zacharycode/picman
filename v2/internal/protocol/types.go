package protocol

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

const (
	MetadataDirName       = ".picman"
	LibrarySettingsFile   = "settings.json"
	FolderMetadataFile    = ".picman.folder.json"
	CacheDirName          = "cache"
	CatalogFileName       = "catalog.jsonl"
	ThumbnailsDirName     = "thumbnails"
	TrashDirName          = "trash"
	TrashIndexFileName    = "trash.json"
	CatalogSchemaName     = "picman.catalog"
	CatalogSchemaVersion  = 1
	MetadataSchemaVersion = 1
)

// AssetKind enumerates supported file formats in Picman v2.
// Includes all v1 formats plus HEIC (no video per v2 scope).
type AssetKind string

const (
	KindPNG  AssetKind = "png"
	KindJPG  AssetKind = "jpg"
	KindWebP AssetKind = "webp"
	KindGIF  AssetKind = "gif"
	KindAVIF AssetKind = "avif"
	KindSVG  AssetKind = "svg"
	KindPDF  AssetKind = "pdf"
	KindHEIC AssetKind = "heic"
)

// KindFromExt maps a filename or extension to its AssetKind.
func KindFromExt(name string) (AssetKind, bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return KindPNG, true
	case ".jpg", ".jpeg":
		return KindJPG, true
	case ".webp":
		return KindWebP, true
	case ".gif":
		return KindGIF, true
	case ".avif":
		return KindAVIF, true
	case ".svg":
		return KindSVG, true
	case ".pdf":
		return KindPDF, true
	case ".heic", ".heif":
		return KindHEIC, true
	default:
		return "", false
	}
}

// LibrarySettings represents .picman/settings.json (v1), preserving unknown fields.
type LibrarySettings struct {
	Version     int                        `json:"version"`
	FolderOrder []string                   `json:"folderOrder,omitempty"`
	Extra       map[string]json.RawMessage `json:"-"`
}

func (s *LibrarySettings) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Version = MetadataSchemaVersion
	s.FolderOrder = nil
	s.Extra = make(map[string]json.RawMessage)

	for k, v := range raw {
		switch k {
		case "version":
			var ver int
			if err := json.Unmarshal(v, &ver); err == nil && ver > 0 {
				s.Version = ver
			}
		case "folderOrder":
			_ = json.Unmarshal(v, &s.FolderOrder)
		default:
			s.Extra[k] = v
		}
	}
	return nil
}

func (s LibrarySettings) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(s.Extra)+2)
	for k, v := range s.Extra {
		out[k] = v
	}
	ver := s.Version
	if ver == 0 {
		ver = MetadataSchemaVersion
	}
	out["version"] = ver
	if s.FolderOrder != nil {
		out["folderOrder"] = s.FolderOrder
	}
	return json.MarshalIndent(out, "", "  ")
}

// AssetMetadata represents a single file's metadata entry in .picman.folder.json,
// preserving any unknown fields for forward compatibility across Web/iOS/external tools.
type AssetMetadata struct {
	Favorite   bool                       `json:"favorite,omitempty"`
	Note       string                     `json:"note,omitempty"`
	Tags       []string                   `json:"tags,omitempty"`
	SourceURL  string                     `json:"sourceUrl,omitempty"`
	CapturedAt string                     `json:"capturedAt,omitempty"`
	Extra      map[string]json.RawMessage `json:"-"`
}

func (m *AssetMetadata) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*m = AssetMetadata{Extra: make(map[string]json.RawMessage)}
	for k, v := range raw {
		switch k {
		case "favorite":
			_ = json.Unmarshal(v, &m.Favorite)
		case "note":
			_ = json.Unmarshal(v, &m.Note)
		case "tags":
			_ = json.Unmarshal(v, &m.Tags)
		case "sourceUrl":
			_ = json.Unmarshal(v, &m.SourceURL)
		case "capturedAt":
			_ = json.Unmarshal(v, &m.CapturedAt)
		default:
			m.Extra[k] = v
		}
	}
	return nil
}

func (m AssetMetadata) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(m.Extra)+5)
	for k, v := range m.Extra {
		out[k] = v
	}
	if m.Favorite {
		out["favorite"] = true
	}
	if m.Note != "" {
		out["note"] = m.Note
	}
	if len(m.Tags) > 0 {
		out["tags"] = m.Tags
	}
	if m.SourceURL != "" {
		out["sourceUrl"] = m.SourceURL
	}
	if m.CapturedAt != "" {
		out["capturedAt"] = m.CapturedAt
	}
	return json.Marshal(out)
}

// IsEmpty returns true when the metadata carries no user or extra fields.
func (m AssetMetadata) IsEmpty() bool {
	return !m.Favorite && m.Note == "" && len(m.Tags) == 0 && m.SourceURL == "" && m.CapturedAt == "" && len(m.Extra) == 0
}

// FolderMetadata represents .picman.folder.json (v1), preserving unknown top-level fields.
type FolderMetadata struct {
	Version int                        `json:"version"`
	Assets  map[string]AssetMetadata   `json:"assets"`
	Extra   map[string]json.RawMessage `json:"-"`
}

func (f *FolderMetadata) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	f.Version = MetadataSchemaVersion
	f.Assets = make(map[string]AssetMetadata)
	f.Extra = make(map[string]json.RawMessage)

	for k, v := range raw {
		switch k {
		case "version":
			var ver int
			if err := json.Unmarshal(v, &ver); err == nil && ver > 0 {
				f.Version = ver
			}
		case "assets":
			if err := json.Unmarshal(v, &f.Assets); err != nil {
				return err
			}
		default:
			f.Extra[k] = v
		}
	}
	if f.Assets == nil {
		f.Assets = make(map[string]AssetMetadata)
	}
	return nil
}

func (f FolderMetadata) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(f.Extra)+2)
	for k, v := range f.Extra {
		out[k] = v
	}
	ver := f.Version
	if ver == 0 {
		ver = MetadataSchemaVersion
	}
	out["version"] = ver
	assets := f.Assets
	if assets == nil {
		assets = map[string]AssetMetadata{}
	}
	out["assets"] = assets
	return json.MarshalIndent(out, "", "  ")
}

// ColorSwatch is an optional derived color cluster stored only in local catalog.jsonl.
type ColorSwatch struct {
	R     uint8   `json:"r"`
	G     uint8   `json:"g"`
	B     uint8   `json:"b"`
	Share float32 `json:"share"` // 0..1 coverage share
}

// CatalogHeader is line 1 of .picman/cache/catalog.jsonl (100% v1 compatible).
type CatalogHeader struct {
	AssetCount *int   `json:"asset_count,omitempty"`
	Schema     string `json:"schema"`
	Version    uint32 `json:"version"`
}

// CatalogAsset matches the camelCase JSONL record written by Picman v0.1.96,
// plus optional derived fields (Palette) that v1 clients safely ignore.
type CatalogAsset struct {
	Bytes            int64         `json:"sizeBytes,omitempty"`
	ModifiedNS       int64         `json:"modifiedNs,omitempty"`
	ID               string        `json:"id"`
	Name             string        `json:"name"`
	Folder           string        `json:"folder"`
	RelativePath     string        `json:"relativePath"`
	SourcePath       string        `json:"sourcePath"`
	Kind             AssetKind     `json:"kind"`
	SizeKB           uint64        `json:"sizeKb"`
	Dimensions       string        `json:"dimensions"`
	Width            *uint32       `json:"width,omitempty"`
	Height           *uint32       `json:"height,omitempty"`
	Tags             []string      `json:"tags"`
	Favorite         bool          `json:"favorite"`
	Note             string        `json:"note"`
	ModifiedUnix     int64         `json:"modifiedUnix,omitempty"`
	ModifiedAt       string        `json:"modifiedAt"`
	Swatch           string        `json:"swatch"`
	PreviewURL       *string       `json:"previewUrl,omitempty"`
	ThumbnailReady   bool          `json:"thumbnailReady"`
	ThumbnailPath    *string       `json:"thumbnailPath,omitempty"`
	ThumbnailFormat  *string       `json:"thumbnailFormat,omitempty"`
	ThumbnailQuality *string       `json:"thumbnailQuality,omitempty"`
	ThumbnailWidth   *uint32       `json:"thumbnailWidth,omitempty"`
	ThumbnailHeight  *uint32       `json:"thumbnailHeight,omitempty"`
	ThumbnailSizeKB  *uint64       `json:"thumbnailSizeKb,omitempty"`
	ThumbnailVersion *string       `json:"thumbnailVersion,omitempty"`
	ThumbHash        string        `json:"thumbHash,omitempty"`
	Palette          []ColorSwatch `json:"palette,omitempty"`
}
