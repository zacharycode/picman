package uiapp

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"picman/internal/darwin"
	"picman/internal/imaging"
	"picman/internal/protocol"
)

// Export writes copies of the selection to a folder outside the library, optionally
// converting the format and downscaling. Originals are never touched, and EXIF/GPS
// and the color profile are carried over by ImageIO.

var exportFormats = []string{"原格式", "JPG", "PNG", "HEIC", "WebP", "JPEG XL"}

var errExportNeedsFormat = errors.New("原格式无法缩放导出，请选择 JPG、PNG、HEIC、WebP 或 JPEG XL")

func exportExt(format, srcPath string) string {
	switch format {
	case "JPG":
		return ".jpg"
	case "PNG":
		return ".png"
	case "HEIC":
		return ".heic"
	case "WebP":
		return ".webp"
	case "JPEG XL":
		return ".jxl"
	}
	return strings.ToLower(filepath.Ext(srcPath))
}

// freeExportPath returns dir/base+ext, or "base (2)+ext" etc. when taken.
func freeExportPath(dir, base, ext string) string {
	p := filepath.Join(dir, base+ext)
	for n := 2; ; n++ {
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, n, ext))
	}
}

// exportFile writes one exported copy of src into dir and returns its path.
func exportFile(src, dir, format string, maxEdge, quality int) (string, error) {
	ext := exportExt(format, src)
	srcExt := strings.ToLower(filepath.Ext(src))
	base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	sameFormat := strings.EqualFold(ext, filepath.Ext(src)) || (format == "原格式")
	if darwin.IsVideoPath(src) {
		// A video is exported as it is: its format and size are not changed.
		ext, sameFormat, maxEdge = filepath.Ext(src), true, 0
	}
	dst := freeExportPath(dir, base, ext)
	tmp := filepath.Join(dir, ".picman-export-"+filepath.Base(dst))
	defer os.Remove(tmp)

	switch {
	case sameFormat && maxEdge <= 0:
		if err := copyFile(src, tmp); err != nil {
			return "", err
		}
	case ext == ".jxl":
		distance := imaging.JpegliDistance(quality)
		if quality >= 100 {
			distance = 0 // lossless
		}
		data, err := imaging.ConvertToJXL(src, maxEdge, distance)
		if err != nil {
			return "", fmt.Errorf("转换失败：%w", err)
		}
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return "", err
		}
	case srcExt == ".jxl" && (ext == ".jpg" || ext == ".jpeg"):
		data, err := os.ReadFile(src)
		if err != nil {
			return "", err
		}
		if data, err = imaging.JXLToJPEG(data, maxEdge, imaging.JpegliDistance(quality)); err != nil {
			return "", fmt.Errorf("转换失败：%w", err)
		}
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return "", err
		}
	case ext == ".webp" || srcExt == ".jxl":
		// libwebp for WebP; JPEG XL sources are decoded with libjxl, which
		// works on every supported macOS (ImageIO reads it from macOS 14).
		img, err := darwin.DecodeThumbnail(src, exportDecodeEdge(src, maxEdge))
		if err != nil {
			return "", fmt.Errorf("读取失败：%w", err)
		}
		var data []byte
		if ext == ".webp" {
			data, err = imaging.EncodeWebPFromRGBA(img, quality)
		} else {
			data, err = darwin.EncodeImageData(img, ext, quality)
		}
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return "", err
		}
	case ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".heic" || ext == ".heif":
		if _, _, err := darwin.TranscodeWithMetadata(src, tmp, ext, maxEdge, quality); err != nil {
			return "", err
		}
	default:
		return "", errExportNeedsFormat
	}
	if _, err := os.Lstat(dst); err == nil {
		dst = freeExportPath(dir, base, ext)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", err
	}
	return dst, nil
}

func exportDecodeEdge(src string, maxEdge int) int {
	w, h, err := darwin.ProbeDimensions(src)
	if err != nil {
		return max(maxEdge, 4096)
	}
	if maxEdge <= 0 || maxEdge > max(w, h) {
		return max(w, h)
	}
	return maxEdge
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = darwin.CopyWhereFroms(src, dst)
	return nil
}

// OpenExport shows the export dialog for the selection.
func (a *AppState) OpenExport() {
	if a.catalog == nil || len(a.selectedSet) == 0 || a.batchRunning.Peek() {
		return
	}
	a.activeModal.Set(ModalExport)
}

// StartExport asks for a destination folder and exports the selection there.
func (a *AppState) StartExport() {
	format := a.exportFormat.Peek()
	maxEdge := 0
	if a.exportResize.Peek() {
		maxEdge = int(a.exportMaxEdge.Peek())
	}
	quality := int(a.exportQuality.Peek())
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.window,
			Title:             "选择导出位置",
			ButtonLabel:       "导出到这里",
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 || a.ctx == nil {
			return
		}
		a.ctx.Post(func() { a.exportTo(paths[0], format, maxEdge, quality) })
	}()
}

func (a *AppState) exportTo(dir, format string, maxEdge, quality int) {
	if a.catalog != nil && (dir == a.catalog.Root || strings.HasPrefix(dir, a.catalog.Root+string(filepath.Separator))) {
		a.Toast("无法导出到资源库内部，请选择资源库以外的文件夹")
		return
	}
	a.lastExportDir = dir
	a.startImageJob(imageJob{
		title: "导出", verb: "导出",
		accept: func(protocol.AssetKind) bool { return true },
		work: func(path string) (int, int, error) {
			_, err := exportFile(path, dir, format, maxEdge, quality)
			return 0, 0, err
		},
	})
}

func (a *AppState) renderExportModal() {
	tok := a.tokens()
	count := len(a.selectedSet)
	a.modalCard(400, func() {
		ui.Text(fmt.Sprintf("导出 %d 个素材", count)).Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
		hint("导出副本到资源库以外的文件夹，不会改动原图。照片的拍摄信息、位置和色彩配置会一并保留。")
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text("格式").Style(s.FontSize(fsMeta), s.TextColor(tok.Text2))
			ui.Select(a.exportFormat, exportFormats).Label("导出格式").Style(s.Width(s.Fill), s.Height(27), s.FontSize(fsBody))
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Checkbox(a.exportResize, "限制最长边").Style(s.Grow(1), s.FontSize(fsBody))
			ui.NumberInput(a.exportMaxEdge, 64, 16000, 1).Style(s.Width(110)).Disabled(func() bool { return !a.exportResize.Get() })
			ui.Text("px").Style(s.FontSize(fsMeta), s.TextColor(tok.Muted))
		})
		ui.Show(func() bool {
			f := a.exportFormat.Get()
			return f == "JPG" || f == "HEIC" || f == "WebP" || f == "JPEG XL"
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(func() string { return fmt.Sprintf("质量 %.0f", a.exportQuality.Get()) }).Style(s.FontSize(fsMeta), s.TextColor(tok.Text2))
				ui.Slider(a.exportQuality, 30, 100).Style(s.Width(s.Fill), s.Height(22))
				ui.Show(func() bool { f := a.exportFormat.Get(); return f == "WebP" || f == "JPEG XL" }, func() {
					hint("质量 100 为无损。由 JPG 导出的 JPEG XL 会尽量无损转码。")
				})
				ui.Show(func() bool { return a.exportFormat.Get() == "JPG" }, func() {
					hint("由 JPEG XL 无损转码而来的图片会原样还原为原来的 JPG。")
				})
			})
		})
		line(func() {
			ui.Spacer()
			a.action("取消", "", a.closeDialog)
			ui.PrimaryButton("选择位置并导出…").Disabled(func() bool { return count == 0 || a.batchRunning.Get() }).OnClick(a.StartExport)
		})
	})
}

func (a *AppState) selectionHasJXL() bool {
	if a.catalog == nil {
		return false
	}
	for _, i := range a.SelectedCatalogIndices() {
		if a.catalog.Assets[i].Kind == protocol.KindJXL {
			return true
		}
	}
	return false
}

// ShareSelectedAsJPEG shares the selection with JPEG XL files converted to
// JPEG, for apps and people that cannot open JPEG XL.
func (a *AppState) ShareSelectedAsJPEG() {
	paths := a.SelectedFilePaths()
	if len(paths) == 0 {
		return
	}
	go func() {
		dir, err := os.MkdirTemp("", "picman-share-")
		if err == nil {
			for i, p := range paths {
				if !strings.EqualFold(filepath.Ext(p), ".jxl") {
					continue
				}
				var data []byte
				if data, err = os.ReadFile(p); err == nil {
					data, err = imaging.JXLToJPEG(data, 0, imaging.JpegliDistance(92))
				}
				if err != nil {
					break
				}
				out := freeExportPath(dir, strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)), ".jpg")
				if err = os.WriteFile(out, data, 0o600); err != nil {
					break
				}
				paths[i] = out
			}
		}
		if err == nil {
			err = mygo.Share(mygo.ShareOptions{Files: paths})
		}
		if err != nil && a.ctx != nil {
			a.ctx.Post(func() { a.ToastError("分享", err) })
		}
	}()
}

// jxlAsJPEGTemp writes a JPEG version of a JPEG XL file to a temporary
// folder (reused, so it does not grow) and returns its path.
func jxlAsJPEGTemp(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if data, err = imaging.JXLToJPEG(data, 0, imaging.JpegliDistance(92)); err != nil {
		return "", err
	}
	dir := filepath.Join(os.TempDir(), "picman-jpeg")
	os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	out := filepath.Join(dir, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))+".jpg")
	return out, os.WriteFile(out, data, 0o600)
}
