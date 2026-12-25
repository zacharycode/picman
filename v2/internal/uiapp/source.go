package uiapp

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"

	"picman/internal/darwin"
	"picman/internal/library"
	"picman/internal/protocol"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Where an image came from: the address the file itself keeps (the
// where-from browsers and the Picman extension write), else what the
// library noted when it collected the image, which is then written to
// the file too.

type sourceInfo struct {
	image, page string
}

type sourceKey struct {
	path       string
	bytes, mod int64
}

var sourceCache = map[sourceKey]sourceInfo{}

// assetSource returns where asset came from; zero when not known.
func assetSource(asset *library.AssetRecord) sourceInfo {
	k := sourceKey{asset.SourcePath, asset.Bytes, asset.ModifiedNS}
	if v, ok := sourceCache[k]; ok {
		return v
	}
	if len(sourceCache) > 2000 {
		clear(sourceCache)
	}
	var info sourceInfo
	urls := darwin.WhereFroms(asset.SourcePath)
	if len(urls) > 0 {
		info.image = urls[0]
		if len(urls) > 1 {
			info.page = urls[1]
		}
	} else if fm, err := protocol.ReadFolderMetadata(filepath.Dir(asset.SourcePath)); err == nil {
		if m, ok := fm.Assets[asset.Name]; ok {
			info.image = m.SourceURL
			if raw, ok := m.Extra["pageUrl"]; ok {
				_ = json.Unmarshal(raw, &info.page)
			}
			if len(darwin.SourceURLs(info.image, info.page)) > 0 {
				_ = darwin.SetWhereFroms(asset.SourcePath, info.image, info.page)
			}
		}
	}
	if len(darwin.SourceURLs(info.image)) == 0 {
		info.image = ""
	}
	if len(darwin.SourceURLs(info.page)) == 0 {
		info.page = ""
	}
	sourceCache[k] = info
	return info
}

// link is the address to open: the page, else the image.
func (s sourceInfo) link() string {
	if s.page != "" {
		return s.page
	}
	return s.image
}

// short is the address as the details show it: host and path.
func shortURL(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return u
	}
	host := strings.TrimPrefix(p.Host, "www.")
	path := strings.TrimSuffix(p.EscapedPath(), "/")
	if dec, err := url.PathUnescape(path); err == nil {
		path = dec
	}
	return host + path
}

// renderSourceRow is the details row with where the image came from,
// opening the page when clicked; hidden when not known.
func (a *AppState) renderSourceRow() {
	tok := a.tokens()
	src := func() sourceInfo {
		_ = a.selectionRev.Get()
		_ = a.libraryRev.Get()
		if r, _ := a.PrimaryAsset(); r != nil {
			return assetSource(r)
		}
		return sourceInfo{}
	}
	ui.Show(func() bool { return src().link() != "" }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(16), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("来源").Style(s.FontSize(fsBody), s.TextColor(tok.Text2), s.NoShrink(true))
			ui.Spacer()
			ui.Text(func() string { return shortURL(src().link()) }).
				Label("打开来源网页").
				Tooltip(func() string { return src().link() }).
				Style(s.SingleLine(true), s.MinWidth(0), s.FontSize(fsMeta), s.TextColor(tok.Accent), s.Cursor(s.CursorPointer)).
				OnClick(func() {
					if u := src().link(); u != "" && a.ctx != nil {
						a.ctx.OpenURL(u)
					}
				})
		})
	})
}
