package uiapp

import (
	"bytes"
	"embed"
	"encoding/json"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"time"

	"github.com/HugoSmits86/nativewebp"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"picman/internal/protocol"
)

//go:embed sample
var exampleFiles embed.FS

type sampleItem struct {
	Name, RelativePath, PreviewURL, Note, Swatch, ModifiedAt string
	Width, Height                                            int
	SizeKB                                                   uint64
	Tags                                                     []string
	Favorite                                                 bool
}

func (a *AppState) sampleRoot() string {
	return filepath.Join(filepath.Dir(a.settingsPath), "Examples", "DesignAssets")
}
func samples() []sampleItem {
	b, _ := exampleFiles.ReadFile("sample/assets.json")
	var res []sampleItem
	if err := json.Unmarshal(b, &res); err != nil {
		panic(err)
	}
	return res
}

// Build in a private staging directory so opening an existing example library
// never overwrites the user's edits, additions or deletions.
func (a *AppState) openSample() error {
	root := a.sampleRoot()
	if _, err := os.Stat(root); os.IsNotExist(err) {
		parent := filepath.Dir(root)
		if err = os.MkdirAll(parent, 0700); err != nil {
			return err
		}
		stage, err := os.MkdirTemp(parent, ".sample-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		for _, it := range samples() {
			path := filepath.Join(stage, it.RelativePath)
			dir := filepath.Dir(path)
			if err = os.MkdirAll(dir, 0700); err != nil {
				return err
			}
			b, err := exampleFiles.ReadFile("sample/" + filepath.Base(it.PreviewURL))
			if err != nil {
				return err
			}
			if filepath.Ext(path) != ".svg" {
				svg, e := ui.ParseSVG(b)
				if e != nil {
					return e
				}
				img := svg.Image(it.Width, it.Height, nil)
				var buf bytes.Buffer
				switch filepath.Ext(path) {
				case ".jpg":
					err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92})
				case ".webp":
					err = nativewebp.Encode(&buf, img, nil)
				default:
					err = png.Encode(&buf, img)
				}
				if err != nil {
					return err
				}
				b = buf.Bytes()
			}
			if err = os.WriteFile(path, b, 0600); err != nil {
				return err
			}
			stamp, _ := time.ParseInLocation("2006-01-02", it.ModifiedAt, time.Local)
			if err = os.Chtimes(path, stamp, stamp); err != nil {
				return err
			}
			meta, e := protocol.ReadFolderMetadata(dir)
			if e != nil {
				return e
			}
			meta.Assets[it.Name] = protocol.AssetMetadata{Tags: it.Tags, Note: it.Note, Favorite: it.Favorite}
			if err = protocol.WriteFolderMetadata(dir, meta); err != nil {
				return err
			}
		}
		if err = os.Rename(stage, root); err != nil {
			return err
		}
	}
	a.OpenLibrarySync(root)
	return nil
}
func (a *AppState) isSample() bool { return a.catalog != nil && a.catalog.Root == a.sampleRoot() }
func (a *AppState) sampleLayout() {
	examples := samples()
	for pos, idx := range a.visibleIdx {
		r := &a.catalog.Assets[idx]
		for _, it := range examples {
			if r.RelativePath == it.RelativePath && r.ModifiedAt[:min(len(r.ModifiedAt), 10)] == it.ModifiedAt {
				r.Swatch = it.Swatch
				r.SizeKB = it.SizeKB
				r.Width = uint32(it.Width)
				r.Height = uint32(it.Height)
				if it.Name == "navigation-home.png" {
					a.SelectSingle(pos)
				}
			}
		}
	}
	a.statusMsg.Set("示例资源库已加载")
}

var gradients = map[string][2]string{"mint": {"#1c7b64", "#9ed8b3"}, "steel": {"#22313f", "#8fa7b3"}, "coral": {"#ba4a3e", "#f0b39a"}, "amber": {"#80591b", "#f1ce7d"}, "ink": {"#111827", "#5e6472"}, "blue": {"#1f5a8a", "#94c7dd"}}

func placeholder(p *ui.Painter, r ui.Rect, swatch string, large, failed bool) {
	colors, ok := gradients[swatch]
	if !ok {
		colors = gradients["steel"]
	}
	size, radius, text, icon := float32(28), float32(3), "待生成", "FileImage"
	if large {
		size = 40
		radius = 7
		text = "待生成缩略图"
	}
	if failed {
		text = "生成失败"
		icon = "TriangleAlert"
	}
	p.FillGradient(r, ui.LinearGradient{From: s.Hex(colors[0]), To: s.Hex(colors[1]), Angle: 145}, radius)
	c := s.RGBA(255, 255, 255, .75)
	y := r.Y + (r.H-size-20)/2
	p.Icon(icons[icon], ui.Rect{X: r.X + (r.W-size)/2, Y: y, W: size, H: size}, c)
	l := p.ShapeText(text, s.Of(s.FontSize(fsMeta)), r.W)
	p.Text(l, r.X+(r.W-l.Width)/2, y+size+5, c)
}
