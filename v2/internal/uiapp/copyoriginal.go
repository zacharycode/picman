package uiapp

import (
	"fmt"
	"net/url"
	"os"

	"picman/internal/darwin"
	"picman/internal/protocol"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

// Copying puts the originals on the clipboard: each file as a file (Finder,
// chat apps and mail take the file itself), and its bytes as they are, in
// its own type, for apps that take a picture. A format few apps read
// (HEIC, WebP, AVIF, JPEG XL) also comes as PNG, after the original.

// clipboardWrite writes the clipboard (a variable for tests, which have no
// main thread for it).
var clipboardWrite = func(d transfer.Data) error { return mygo.Clipboard.Write(d) }

func mimeOfKind(k protocol.AssetKind) string {
	switch k {
	case protocol.KindJPG:
		return "image/jpeg"
	case protocol.KindPNG:
		return "image/png"
	case protocol.KindGIF:
		return "image/gif"
	case protocol.KindWebP:
		return "image/webp"
	case protocol.KindHEIC:
		return "image/heic"
	case protocol.KindAVIF:
		return "image/avif"
	case protocol.KindSVG:
		return "image/svg+xml"
	case protocol.KindPDF:
		return "application/pdf"
	case protocol.KindJXL:
		return "image/jxl"
	}
	return ""
}

// needsPNG reports whether a kind is one few apps read when pasted.
func needsPNG(k protocol.AssetKind) bool {
	switch k {
	case protocol.KindWebP, protocol.KindHEIC, protocol.KindAVIF, protocol.KindJXL:
		return true
	}
	return false
}

// copyItem is the clipboard's item for one file. The bytes are read, and
// the PNG made, only when an app pastes them.
func copyItem(path string, kind protocol.AssetKind) transfer.Item {
	u := (&url.URL{Scheme: "file", Path: path}).String()
	var reps []transfer.Representation
	if mime := mimeOfKind(kind); mime != "" {
		reps = append(reps, transfer.Lazy(transfer.Format(mime), func() ([]byte, error) { return os.ReadFile(path) }))
	}
	if needsPNG(kind) {
		reps = append(reps, transfer.Lazy(transfer.PNG, func() ([]byte, error) {
			img, err := darwin.DecodeThumbnail(path, 16384)
			if err != nil {
				return nil, err
			}
			return darwin.EncodeImageData(img, ".png", 100)
		}))
	}
	reps = append(reps, transfer.Bytes(transfer.FileList, []byte(u)), transfer.Bytes(transfer.URIList, []byte(u)))
	return transfer.NewItem(reps...)
}

// copyOriginals copies the images selected (the one shown, in the viewer).
func (a *AppState) copyOriginals() {
	if a.catalog == nil {
		return
	}
	var idxs []int
	if a.lightbox.IsOpen() {
		if _, i := a.PrimaryAsset(); i >= 0 {
			idxs = []int{i}
		}
	} else {
		idxs = a.SelectedCatalogIndices()
	}
	if len(idxs) == 0 {
		return
	}
	items := make([]transfer.Item, 0, len(idxs))
	for _, i := range idxs {
		as := &a.catalog.Assets[i]
		items = append(items, copyItem(as.SourcePath, as.Kind))
	}
	if err := clipboardWrite(transfer.New(items...)); err != nil {
		a.ToastError("复制图片", err)
		return
	}
	if len(idxs) == 1 {
		a.Toast("已复制原图：" + a.catalog.Assets[idxs[0]].Name)
	} else {
		a.Toast(fmt.Sprintf("已复制 %d 个原文件", len(idxs)))
	}
}
