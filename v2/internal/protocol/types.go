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
	SyncDirName           = "sync"
	TrashIndexFileName    = "trash.json"
	CatalogSchemaName     = "picman.catalog"
	CatalogSchemaVersion  = 1
	MetadataSchemaVersion = 1
)

// AssetKind enumerates supported file formats in Picman v2.
// Includes all v1 formats plus HEIC, and videos.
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
	KindJXL  AssetKind = "jxl"

	// Videos.
	KindMP4 AssetKind = "mp4"
	KindMOV AssetKind = "mov"
	KindM4V AssetKind = "m4v"
	Kind3GP AssetKind = "3gp"

	// KindVideo is not a file's kind: as a filter it matches every video.
	KindVideo AssetKind = "video"
)

// IsVideo reports whether k is a video's kind.
func (k AssetKind) IsVideo() bool {
	switch k {
	case KindMP4, KindMOV, KindM4V, Kind3GP:
		return true
	}
	return false
}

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
	case ".jxl":
		return KindJXL, true
	case ".mp4":
		return KindMP4, true
	case ".mov":
		return KindMOV, true
	case ".m4v":
		return KindM4V, true
	case ".3gp", ".3g2":
		return Kind3GP, true
	default:
		return "", false
	}
}

// LibrarySettings represents .picman/settings.json (v1), preserving unknown fields.
type LibrarySettings struct {
	Version       int                        `json:"version"`
	FolderOrder   []string                   `json:"folderOrder,omitempty"`
	PinnedFolders []string                   `json:"pinnedFolders,omitempty"`
	SmartFolders  []SmartFolder              `json:"smartFolders,omitempty"`
	Extra         map[string]json.RawMessage `json:"-"`
}

// SmartFolder is a saved set of filters shown in the sidebar. It is stored in the
// library so it travels with it; clients that do not know it keep it as an unknown field.
type SmartFolder struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Query         string    `json:"query,omitempty"`
	Folder        string    `json:"folder,omitempty"`
	Tag           string    `json:"tag,omitempty"`
	Kind          AssetKind `json:"kind,omitempty"`
	FavoritesOnly bool      `json:"favoritesOnly,omitempty"`
	UntaggedOnly  bool      `json:"untaggedOnly,omitempty"`
	MinRating     int       `json:"minRating,omitempty"`
	Color         string    `json:"color,omitempty"` // "#RRGGBB" dominant color
	ColorMinShare float64   `json:"colorMinShare,omitempty"`
}

func (s *LibrarySettings) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Version = MetadataSchemaVersion
	s.FolderOrder = nil
	s.PinnedFolders = nil
	s.SmartFolders = nil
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
		case "pinnedFolders":
			_ = json.Unmarshal(v, &s.PinnedFolders)
		case "smartFolders":
			_ = json.Unmarshal(v, &s.SmartFolders)
		default:
			s.Extra[k] = v
		}
	}
	return nil
}

func (s LibrarySettings) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(s.Extra)+4)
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
	if len(s.PinnedFolders) > 0 {
		out["pinnedFolders"] = s.PinnedFolders
	}
	if len(s.SmartFolders) > 0 {
		out["smartFolders"] = s.SmartFolders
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
	Rating     int                        `json:"rating,omitempty"` // 0 = unrated, 1..5 stars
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
		case "rating":
			_ = json.Unmarshal(v, &m.Rating)
			m.Rating = min(max(m.Rating, 0), 5)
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
	if m.Rating > 0 {
		out["rating"] = min(m.Rating, 5)
	}
	return json.Marshal(out)
}

// IsEmpty returns true when the metadata carries no user or extra fields.
func (m AssetMetadata) IsEmpty() bool {
	return !m.Favorite && m.Note == "" && len(m.Tags) == 0 && m.SourceURL == "" && m.CapturedAt == "" && m.Rating == 0 && len(m.Extra) == 0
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
	Rating           int           `json:"rating,omitempty"`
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
