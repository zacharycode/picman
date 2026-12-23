//go:build darwin

package darwin

import (
	"errors"
	"fmt"
	"github.com/egoist/mygo/ui"
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

type cgRect struct {
	_          structs.HostLayout
	X, Y, W, H float64
}

const (
	cgPremultipliedLast = 1
	cgByteOrder32Big    = 4 << 12

	kCFStringEncodingUTF8 = 0x08000100
	kCFURLPOSIXPathStyle  = 0
	kCFNumberSInt32Type   = 3
	kCFNumberIntType      = 9
	kCFNumberFloat64Type  = 13
)

var imgIO struct {
	once sync.Once
	ok   bool
	err  error

	// CoreFoundation
	cfRelease            func(cf uintptr)
	cfStringCreateWithC  func(alloc uintptr, cStr *byte, encoding uint32) uintptr
	cfURLCreateWithPath  func(alloc uintptr, filePath uintptr, pathStyle int64, isDir bool) uintptr
	cfDataCreate         func(alloc uintptr, bytes *byte, length int64) uintptr
	cfDataCreateMutable  func(alloc uintptr, capacity int64) uintptr
	cfDataGetLength      func(data uintptr) int64
	cfDataGetBytePtr     func(data uintptr) unsafe.Pointer
	cfDictionaryCreate   func(alloc uintptr, keys, values *uintptr, numValues int64, keyCB, valCB uintptr) uintptr
	cfDictionaryGetValue func(dict, key uintptr) uintptr
	cfNumberCreate       func(alloc uintptr, theType int64, valuePtr unsafe.Pointer) uintptr
	cfNumberGetValue     func(num uintptr, theType int64, valuePtr unsafe.Pointer) bool
	cfBooleanTrue        uintptr
	cfBooleanFalse       uintptr
	kCFTypeDictKeyCB     uintptr
	kCFTypeDictValCB     uintptr

	// CoreGraphics
	cgColorSpaceCreateSRGB     func(name uintptr) uintptr
	cgColorSpaceCreateRGB      func() uintptr
	cgColorSpaceRelease        func(space uintptr)
	kCGColorSpaceSRGB          uintptr
	cgBitmapContextCreate      func(data unsafe.Pointer, width, height, bitsPerComponent, bytesPerRow, space uintptr, info uint32) uintptr
	cgBitmapContextCreateImage func(ctx uintptr) uintptr
	cgContextRelease           func(ctx uintptr)
	cgContextDrawImage         func(ctx uintptr, rect cgRect, img uintptr)
	cgContextSetRGBFill        func(ctx uintptr, r, g, b, a float64)
	cgContextFillRect          func(ctx uintptr, rect cgRect)
	cgContextScaleCTM          func(ctx uintptr, sx, sy float64)
	cgContextSetInterpolation  func(ctx uintptr, quality int32)
	cgContextTranslateCTM      func(ctx uintptr, tx, ty float64)
	cgImageGetWidth            func(img uintptr) uintptr
	cgImageGetHeight           func(img uintptr) uintptr
	cgImageRelease             func(img uintptr)

	// PDF fallback via CoreGraphics
	cgPDFDocumentCreateWithURL    func(url uintptr) uintptr
	cgPDFDocumentGetNumberOfPages func(doc uintptr) uintptr
	cgPDFDocumentGetPage          func(doc uintptr, pageNumber uintptr) uintptr
	cgPDFDocumentRelease          func(doc uintptr)
	cgPDFPageGetBoxRect           func(page uintptr, box int32) cgRect
	cgContextDrawPDFPage          func(ctx uintptr, page uintptr)

	// ImageIO Decode & Hardware Encode
	cgImageSourceCreateWithURL          func(url, opts uintptr) uintptr
	cgImageSourceCreateWithData         func(data, opts uintptr) uintptr
	cgImageSourceCopyPropertiesAtIndex  func(src uintptr, idx uintptr, opts uintptr) uintptr
	cgImageSourceCreateThumbnailAtIndex func(src uintptr, idx uintptr, opts uintptr) uintptr
	cgImageSourceCreateImageAtIndex     func(src uintptr, idx uintptr, opts uintptr) uintptr
	cgImageDestCreateWithURL            func(url, utType uintptr, count uintptr, opts uintptr) uintptr
	cgImageDestCreateWithData           func(data, utType uintptr, count uintptr, opts uintptr) uintptr
	cgImageDestAddImage                 func(dest, cgImg, props uintptr)
	cgImageDestFinalize                 func(dest uintptr) bool

	kPropPixelWidth                 uintptr
	kPropPixelHeight                uintptr
	kPropOrientation                uintptr
	kCreateThumbnailFromImageAlways uintptr
	kCreateThumbnailWithTransform   uintptr
	kThumbnailMaxPixelSize          uintptr
	kShouldCache                    uintptr
	kShouldCacheImmediately         uintptr
	kDestLossyCompressionQuality    uintptr

	// Reusable immutable CoreGraphics / CoreFoundation handles (thread-safe, never released)
	srgbSpace      uintptr
	noCacheSrcOpts uintptr
}

func loadSymbolPtr(lib uintptr, name string) (uintptr, error) {
	sym, err := purego.Dlsym(lib, name)
	if err != nil {
		return 0, fmt.Errorf("dlsym %s: %w", name, err)
	}
	ptr := *(*unsafe.Pointer)(unsafe.Pointer(&sym))
	return *(*uintptr)(ptr), nil
}

func loadImageIO() error {
	imgIO.once.Do(func() {
		cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			imgIO.err = err
			return
		}
		cgLib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			imgIO.err = err
			return
		}
		ioLib, err := purego.Dlopen("/System/Library/Frameworks/ImageIO.framework/ImageIO", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			imgIO.err = err
			return
		}

		purego.RegisterLibFunc(&imgIO.cfRelease, cfLib, "CFRelease")
		purego.RegisterLibFunc(&imgIO.cfStringCreateWithC, cfLib, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&imgIO.cfURLCreateWithPath, cfLib, "CFURLCreateWithFileSystemPath")
		purego.RegisterLibFunc(&imgIO.cfDataCreate, cfLib, "CFDataCreate")
		purego.RegisterLibFunc(&imgIO.cfDataCreateMutable, cfLib, "CFDataCreateMutable")
		purego.RegisterLibFunc(&imgIO.cfDataGetLength, cfLib, "CFDataGetLength")
		purego.RegisterLibFunc(&imgIO.cfDataGetBytePtr, cfLib, "CFDataGetBytePtr")
		purego.RegisterLibFunc(&imgIO.cfDictionaryCreate, cfLib, "CFDictionaryCreate")
		purego.RegisterLibFunc(&imgIO.cfDictionaryGetValue, cfLib, "CFDictionaryGetValue")
		purego.RegisterLibFunc(&imgIO.cfNumberCreate, cfLib, "CFNumberCreate")
		purego.RegisterLibFunc(&imgIO.cfNumberGetValue, cfLib, "CFNumberGetValue")

		if imgIO.cfBooleanTrue, err = loadSymbolPtr(cfLib, "kCFBooleanTrue"); err != nil {
			imgIO.err = err
			return
		}
		if imgIO.cfBooleanFalse, err = loadSymbolPtr(cfLib, "kCFBooleanFalse"); err != nil {
			imgIO.err = err
			return
		}
		if imgIO.kCFTypeDictKeyCB, err = purego.Dlsym(cfLib, "kCFTypeDictionaryKeyCallBacks"); err != nil {
			imgIO.err = err
			return
		}
		if imgIO.kCFTypeDictValCB, err = purego.Dlsym(cfLib, "kCFTypeDictionaryValueCallBacks"); err != nil {
			imgIO.err = err
			return
		}

		purego.RegisterLibFunc(&imgIO.cgColorSpaceCreateSRGB, cgLib, "CGColorSpaceCreateWithName")
		purego.RegisterLibFunc(&imgIO.cgColorSpaceCreateRGB, cgLib, "CGColorSpaceCreateDeviceRGB")
		purego.RegisterLibFunc(&imgIO.cgColorSpaceRelease, cgLib, "CGColorSpaceRelease")
		imgIO.kCGColorSpaceSRGB, _ = loadSymbolPtr(cgLib, "kCGColorSpaceSRGB")

		purego.RegisterLibFunc(&imgIO.cgBitmapContextCreate, cgLib, "CGBitmapContextCreate")
		purego.RegisterLibFunc(&imgIO.cgBitmapContextCreateImage, cgLib, "CGBitmapContextCreateImage")
		purego.RegisterLibFunc(&imgIO.cgContextRelease, cgLib, "CGContextRelease")
		purego.RegisterLibFunc(&imgIO.cgContextDrawImage, cgLib, "CGContextDrawImage")
		purego.RegisterLibFunc(&imgIO.cgContextSetRGBFill, cgLib, "CGContextSetRGBFillColor")
		purego.RegisterLibFunc(&imgIO.cgContextFillRect, cgLib, "CGContextFillRect")
		purego.RegisterLibFunc(&imgIO.cgContextScaleCTM, cgLib, "CGContextScaleCTM")
		purego.RegisterLibFunc(&imgIO.cgContextSetInterpolation, cgLib, "CGContextSetInterpolationQuality")
		purego.RegisterLibFunc(&imgIO.cgContextTranslateCTM, cgLib, "CGContextTranslateCTM")
		purego.RegisterLibFunc(&imgIO.cgImageGetWidth, cgLib, "CGImageGetWidth")
		purego.RegisterLibFunc(&imgIO.cgImageGetHeight, cgLib, "CGImageGetHeight")
		purego.RegisterLibFunc(&imgIO.cgImageRelease, cgLib, "CGImageRelease")

		purego.RegisterLibFunc(&imgIO.cgPDFDocumentCreateWithURL, cgLib, "CGPDFDocumentCreateWithURL")
		purego.RegisterLibFunc(&imgIO.cgPDFDocumentGetNumberOfPages, cgLib, "CGPDFDocumentGetNumberOfPages")
		purego.RegisterLibFunc(&imgIO.cgPDFDocumentGetPage, cgLib, "CGPDFDocumentGetPage")
		purego.RegisterLibFunc(&imgIO.cgPDFDocumentRelease, cgLib, "CGPDFDocumentRelease")
		purego.RegisterLibFunc(&imgIO.cgPDFPageGetBoxRect, cgLib, "CGPDFPageGetBoxRect")
		purego.RegisterLibFunc(&imgIO.cgContextDrawPDFPage, cgLib, "CGContextDrawPDFPage")

		purego.RegisterLibFunc(&imgIO.cgImageSourceCreateWithURL, ioLib, "CGImageSourceCreateWithURL")
		purego.RegisterLibFunc(&imgIO.cgImageSourceCreateWithData, ioLib, "CGImageSourceCreateWithData")
		purego.RegisterLibFunc(&imgIO.cgImageSourceCopyPropertiesAtIndex, ioLib, "CGImageSourceCopyPropertiesAtIndex")
		purego.RegisterLibFunc(&imgIO.cgImageSourceCreateThumbnailAtIndex, ioLib, "CGImageSourceCreateThumbnailAtIndex")
		purego.RegisterLibFunc(&imgIO.cgImageSourceCreateImageAtIndex, ioLib, "CGImageSourceCreateImageAtIndex")
		purego.RegisterLibFunc(&imgIO.cgImageDestCreateWithURL, ioLib, "CGImageDestinationCreateWithURL")
		purego.RegisterLibFunc(&imgIO.cgImageDestCreateWithData, ioLib, "CGImageDestinationCreateWithData")
		purego.RegisterLibFunc(&imgIO.cgImageDestAddImage, ioLib, "CGImageDestinationAddImage")
		purego.RegisterLibFunc(&imgIO.cgImageDestFinalize, ioLib, "CGImageDestinationFinalize")

		for _, item := range []struct {
			dst  *uintptr
			name string
		}{
			{&imgIO.kPropPixelWidth, "kCGImagePropertyPixelWidth"},
			{&imgIO.kPropPixelHeight, "kCGImagePropertyPixelHeight"},
			{&imgIO.kPropOrientation, "kCGImagePropertyOrientation"},
			{&imgIO.kCreateThumbnailFromImageAlways, "kCGImageSourceCreateThumbnailFromImageAlways"},
			{&imgIO.kCreateThumbnailWithTransform, "kCGImageSourceCreateThumbnailWithTransform"},
			{&imgIO.kThumbnailMaxPixelSize, "kCGImageSourceThumbnailMaxPixelSize"},
			{&imgIO.kShouldCache, "kCGImageSourceShouldCache"},
			{&imgIO.kShouldCacheImmediately, "kCGImageSourceShouldCacheImmediately"},
			{&imgIO.kDestLossyCompressionQuality, "kCGImageDestinationLossyCompressionQuality"},
		} {
			if *item.dst, err = loadSymbolPtr(ioLib, item.name); err != nil {
				imgIO.err = err
				return
			}
		}

		if imgIO.kCGColorSpaceSRGB != 0 {
			imgIO.srgbSpace = imgIO.cgColorSpaceCreateSRGB(imgIO.kCGColorSpaceSRGB)
		}
		if imgIO.srgbSpace == 0 {
			imgIO.srgbSpace = imgIO.cgColorSpaceCreateRGB()
		}
		srcKey := imgIO.kShouldCache
		srcVal := imgIO.cfBooleanFalse
		imgIO.noCacheSrcOpts = imgIO.cfDictionaryCreate(0, &srcKey, &srcVal, 1, imgIO.kCFTypeDictKeyCB, imgIO.kCFTypeDictValCB)
		runtime.KeepAlive(srcKey)
		runtime.KeepAlive(srcVal)

		imgIO.ok = true
	})
	return imgIO.err
}

func makeCFURL(path string) (uintptr, error) {
	cstr := append([]byte(path), 0)
	cfStr := imgIO.cfStringCreateWithC(0, &cstr[0], kCFStringEncodingUTF8)
	runtime.KeepAlive(cstr)
	if cfStr == 0 {
		return 0, errors.New("CFStringCreateWithCString failed")
	}
	defer imgIO.cfRelease(cfStr)
	url := imgIO.cfURLCreateWithPath(0, cfStr, kCFURLPOSIXPathStyle, false)
	if url == 0 {
		return 0, errors.New("CFURLCreateWithFileSystemPath failed")
	}
	return url, nil
}

func probeDimensionsFromSource(src uintptr) (int, int, bool) {
	props := imgIO.cgImageSourceCopyPropertiesAtIndex(src, 0, 0)
	if props == 0 {
		return 0, 0, false
	}
	defer imgIO.cfRelease(props)

	var w, h, orient int32
	if v := imgIO.cfDictionaryGetValue(props, imgIO.kPropPixelWidth); v != 0 {
		imgIO.cfNumberGetValue(v, kCFNumberSInt32Type, unsafe.Pointer(&w))
	}
	if v := imgIO.cfDictionaryGetValue(props, imgIO.kPropPixelHeight); v != 0 {
		imgIO.cfNumberGetValue(v, kCFNumberSInt32Type, unsafe.Pointer(&h))
	}
	if v := imgIO.cfDictionaryGetValue(props, imgIO.kPropOrientation); v != 0 {
		imgIO.cfNumberGetValue(v, kCFNumberSInt32Type, unsafe.Pointer(&orient))
	}
	if orient >= 5 && orient <= 8 {
		w, h = h, w
	}
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// ProbeDimensions reads pixel width & height via ImageIO without decoding pixels.
// Handles EXIF orientation swaps (5-8) and PDF page 1 bounds.
func ProbeDimensions(path string) (int, int, error) {
	if IsVideoPath(path) {
		w, h, _, err := VideoInfo(path)
		return w, h, err
	}
	if strings.EqualFold(filepath.Ext(path), ".jxl") {
		return probeJXL(path)
	}
	if strings.EqualFold(filepath.Ext(path), ".svg") {
		_, w, h, err := loadSVG(path)
		return w, h, err
	}
	if err := loadImageIO(); err != nil {
		return 0, 0, err
	}
	url, err := makeCFURL(path)
	if err != nil {
		return 0, 0, err
	}
	defer imgIO.cfRelease(url)

	if strings.EqualFold(filepath.Ext(path), ".pdf") {
		doc := imgIO.cgPDFDocumentCreateWithURL(url)
		if doc == 0 {
			return 0, 0, fmt.Errorf("open pdf %s failed", path)
		}
		defer imgIO.cgPDFDocumentRelease(doc)
		if imgIO.cgPDFDocumentGetNumberOfPages(doc) == 0 {
			return 0, 0, errors.New("pdf has no pages")
		}
		page := imgIO.cgPDFDocumentGetPage(doc, 1)
		if page == 0 {
			return 0, 0, errors.New("pdf page 1 unavailable")
		}
		box := imgIO.cgPDFPageGetBoxRect(page, 0) // kCGPDFMediaBox
		return int(box.W + 0.5), int(box.H + 0.5), nil
	}

	src := imgIO.cgImageSourceCreateWithURL(url, imgIO.noCacheSrcOpts)
	if src == 0 {
		return 0, 0, fmt.Errorf("CGImageSourceCreateWithURL failed for %s", path)
	}
	defer imgIO.cfRelease(src)

	w, h, ok := probeDimensionsFromSource(src)
	if !ok {
		return 0, 0, fmt.Errorf("invalid image dimensions for %s", path)
	}
	return w, h, nil
}

// DecodeThumbnail decodes an image (PNG, JPG, WebP, GIF, AVIF, HEIC, PDF) into a
// bounded RGBA image using macOS hardware-accelerated ImageIO with EXIF orientation applied.
func DecodeThumbnail(path string, maxPixelSize int) (*image.RGBA, error) {
	rgba, _, _, err := decodeThumbnailInternal(path, maxPixelSize, false)
	return rgba, err
}

// DecodeThumbnailWithMeta decodes a bounded RGBA thumbnail and reads original pixel dimensions
// from the same CGImageSource handle, avoiding a second file open / header parse.
func DecodeThumbnailWithMeta(path string, maxPixelSize int) (*image.RGBA, int, int, error) {
	return decodeThumbnailInternal(path, maxPixelSize, true)
}

func decodeThumbnailInternal(path string, maxPixelSize int, wantMeta bool) (*image.RGBA, int, int, error) {
	if IsVideoPath(path) {
		return decodeVideoPoster(path, maxPixelSize)
	}
	if err := loadImageIO(); err != nil {
		return nil, 0, 0, err
	}
	if maxPixelSize <= 0 {
		maxPixelSize = 512
	}
	ext := filepath.Ext(path)
	if strings.EqualFold(ext, ".jxl") {
		// libjxl: works on every supported macOS (ImageIO reads JPEG XL only
		// from macOS 14) and decodes large images multithreaded.
		return decodeJXLFile(path, maxPixelSize)
	}
	if strings.EqualFold(ext, ".svg") {
		svg, w, h, err := loadSVG(path)
		if err != nil {
			return nil, 0, 0, err
		}
		scale := float64(maxPixelSize) / float64(max(w, h))
		return svg.Image(max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale))), nil), w, h, nil
	}
	url, err := makeCFURL(path)
	if err != nil {
		return nil, 0, 0, err
	}
	defer imgIO.cfRelease(url)

	if strings.EqualFold(ext, ".pdf") {
		return decodePDFPage(url, maxPixelSize)
	}

	cgImg, origW, origH, err := rasterThumbnailCGImage(url, path, maxPixelSize, wantMeta)
	if err != nil {
		return nil, origW, origH, err
	}
	defer imgIO.cgImageRelease(cgImg)

	rgba, err := cgImageToRGBA(cgImg)
	return rgba, origW, origH, err
}

// rasterThumbnailCGImage decodes a raster image file (not SVG or PDF) into a CGImage
// whose longest side is at most maxPixelSize, with EXIF orientation applied. The caller
// releases the result with imgIO.cgImageRelease. With wantMeta it also reports the
// original pixel size.
func rasterThumbnailCGImage(url uintptr, path string, maxPixelSize int, wantMeta bool) (uintptr, int, int, error) {
	// Reuse shared immutable noCacheSrcOpts ({kCGImageSourceShouldCache: false}).
	src := imgIO.cgImageSourceCreateWithURL(url, imgIO.noCacheSrcOpts)
	if src == 0 {
		return 0, 0, 0, fmt.Errorf("CGImageSourceCreateWithURL failed for %s", path)
	}
	defer imgIO.cfRelease(src)

	var origW, origH int
	if wantMeta {
		origW, origH, _ = probeDimensionsFromSource(src)
	}

	maxPx := int32(maxPixelSize)
	cfMax := imgIO.cfNumberCreate(0, kCFNumberSInt32Type, unsafe.Pointer(&maxPx))
	if cfMax == 0 {
		return 0, origW, origH, errors.New("CFNumberCreate failed")
	}
	defer imgIO.cfRelease(cfMax)

	keys := [4]uintptr{
		imgIO.kCreateThumbnailFromImageAlways,
		imgIO.kCreateThumbnailWithTransform,
		imgIO.kThumbnailMaxPixelSize,
		imgIO.kShouldCacheImmediately,
	}
	vals := [4]uintptr{
		imgIO.cfBooleanTrue,
		imgIO.cfBooleanTrue,
		cfMax,
		imgIO.cfBooleanTrue,
	}
	opts := imgIO.cfDictionaryCreate(0, &keys[0], &vals[0], 4, imgIO.kCFTypeDictKeyCB, imgIO.kCFTypeDictValCB)
	runtime.KeepAlive(keys)
	runtime.KeepAlive(vals)
	if opts == 0 {
		return 0, origW, origH, errors.New("CFDictionaryCreate failed")
	}
	defer imgIO.cfRelease(opts)

	cgImg := imgIO.cgImageSourceCreateThumbnailAtIndex(src, 0, opts)
	if cgImg == 0 {
		cgImg = imgIO.cgImageSourceCreateImageAtIndex(src, 0, 0)
		if cgImg == 0 {
			return 0, origW, origH, fmt.Errorf("ImageIO decode failed for %s", path)
		}
	}
	return cgImg, origW, origH, nil
}

func loadSVG(path string) (*ui.SVG, int, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, 0, err
	}
	svg, err := ui.ParseSVG(data)
	if err != nil {
		return nil, 0, 0, err
	}
	w, h := svg.Size()
	if w <= 0 || h <= 0 {
		return nil, 0, 0, errors.New("SVG 尺寸无效")
	}
	return svg, max(1, int(w+.5)), max(1, int(h+.5)), nil
}

// DecodeFull is for editing. A preview must never replace the original.
func DecodeFull(path string) (*image.RGBA, error) {
	w, h, err := ProbeDimensions(path)
	if err != nil {
		return nil, err
	}
	im, err := DecodeThumbnail(path, max(w, h))
	if err != nil {
		return nil, err
	}
	if im.Bounds().Dx() != w || im.Bounds().Dy() != h {
		return nil, fmt.Errorf("原图尺寸校验失败 %dx%d", w, h)
	}
	return im, nil
}

func sharedColorSpace() uintptr {
	return imgIO.srgbSpace
}

func cgImageToRGBA(cgImg uintptr) (*image.RGBA, error) {
	w := int(imgIO.cgImageGetWidth(cgImg))
	h := int(imgIO.cgImageGetHeight(cgImg))
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("decoded empty CGImage %dx%d", w, h)
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	space := sharedColorSpace()
	if space == 0 {
		return nil, errors.New("CGColorSpaceCreate failed")
	}

	ctx := imgIO.cgBitmapContextCreate(
		unsafe.Pointer(&rgba.Pix[0]),
		uintptr(w),
		uintptr(h),
		8,
		uintptr(rgba.Stride),
		space,
		cgPremultipliedLast|cgByteOrder32Big,
	)
	if ctx == 0 {
		return nil, errors.New("CGBitmapContextCreate failed")
	}
	defer imgIO.cgContextRelease(ctx)

	imgIO.cgContextDrawImage(ctx, cgRect{X: 0, Y: 0, W: float64(w), H: float64(h)}, cgImg)
	runtime.KeepAlive(rgba.Pix)
	return rgba, nil
}

func decodePDFPage(url uintptr, maxPixelSize int) (*image.RGBA, int, int, error) {
	doc := imgIO.cgPDFDocumentCreateWithURL(url)
	if doc == 0 {
		return nil, 0, 0, errors.New("CGPDFDocumentCreateWithURL failed")
	}
	defer imgIO.cgPDFDocumentRelease(doc)
	if imgIO.cgPDFDocumentGetNumberOfPages(doc) == 0 {
		return nil, 0, 0, errors.New("PDF has zero pages")
	}
	page := imgIO.cgPDFDocumentGetPage(doc, 1)
	if page == 0 {
		return nil, 0, 0, errors.New("PDF page 1 unavailable")
	}
	box := imgIO.cgPDFPageGetBoxRect(page, 0) // kCGPDFMediaBox
	if box.W <= 0 || box.H <= 0 {
		return nil, 0, 0, errors.New("PDF page has invalid bounds")
	}
	origW := int(box.W + 0.5)
	origH := int(box.H + 0.5)
	scale := float64(maxPixelSize) / max(box.W, box.H)
	if scale <= 0 {
		scale = 1
	}
	w := max(1, int(box.W*scale+0.5))
	h := max(1, int(box.H*scale+0.5))

	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	space := sharedColorSpace()
	if space == 0 {
		return nil, origW, origH, errors.New("CGColorSpaceCreate failed")
	}

	ctx := imgIO.cgBitmapContextCreate(
		unsafe.Pointer(&rgba.Pix[0]),
		uintptr(w),
		uintptr(h),
		8,
		uintptr(rgba.Stride),
		space,
		cgPremultipliedLast|cgByteOrder32Big,
	)
	if ctx == 0 {
		return nil, origW, origH, errors.New("CGBitmapContextCreate failed")
	}
	defer imgIO.cgContextRelease(ctx)

	// Fill white background for transparent PDFs
	imgIO.cgContextSetRGBFill(ctx, 1, 1, 1, 1)
	imgIO.cgContextFillRect(ctx, cgRect{X: 0, Y: 0, W: float64(w), H: float64(h)})
	imgIO.cgContextScaleCTM(ctx, scale, scale)
	imgIO.cgContextTranslateCTM(ctx, -box.X, -box.Y)
	imgIO.cgContextDrawPDFPage(ctx, page)
	runtime.KeepAlive(rgba.Pix)
	return rgba, origW, origH, nil
}

func utTypeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "public.jpeg"
	case ".heic", ".heif":
		return "public.heic"
	case ".webp":
		return "org.webmproject.webp"
	case ".tiff", ".tif":
		return "public.tiff"
	default:
		return "public.png"
	}
}

// EncodeImage writes an RGBA image using Apple Silicon hardware-accelerated ImageIO
// (supports native HEIC, JPEG, PNG, WebP encoding on M-series Media Engine).
func EncodeImage(img *image.RGBA, destPath string, extHint string, quality int) error {
	if err := loadImageIO(); err != nil {
		return err
	}
	if img == nil {
		return errors.New("nil image")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return errors.New("empty image")
	}
	if quality < 30 {
		quality = 30
	}
	if quality > 100 {
		quality = 100
	}

	space := sharedColorSpace()
	if space == 0 {
		return errors.New("CGColorSpaceCreate failed")
	}

	ctx := imgIO.cgBitmapContextCreate(
		unsafe.Pointer(&img.Pix[0]),
		uintptr(w),
		uintptr(h),
		8,
		uintptr(img.Stride),
		space,
		cgPremultipliedLast|cgByteOrder32Big,
	)
	if ctx == 0 {
		return errors.New("CGBitmapContextCreate failed")
	}
	defer imgIO.cgContextRelease(ctx)

	cgImg := imgIO.cgBitmapContextCreateImage(ctx)
	runtime.KeepAlive(img.Pix)
	if cgImg == 0 {
		return errors.New("CGBitmapContextCreateImage failed")
	}
	defer imgIO.cgImageRelease(cgImg)

	url, err := makeCFURL(destPath)
	if err != nil {
		return err
	}
	defer imgIO.cfRelease(url)

	utStr := utTypeForExt(extHint)
	utBytes := append([]byte(utStr), 0)
	cfUT := imgIO.cfStringCreateWithC(0, &utBytes[0], kCFStringEncodingUTF8)
	runtime.KeepAlive(utBytes)
	if cfUT == 0 {
		return errors.New("CFStringCreateWithCString failed for UTType")
	}
	defer imgIO.cfRelease(cfUT)

	dest := imgIO.cgImageDestCreateWithURL(url, cfUT, 1, 0)
	if dest == 0 {
		return fmt.Errorf("CGImageDestinationCreateWithURL failed for %s", utStr)
	}
	defer imgIO.cfRelease(dest)

	q := float64(quality) / 100.0
	cfQ := imgIO.cfNumberCreate(0, kCFNumberFloat64Type, unsafe.Pointer(&q))
	var props uintptr
	if cfQ != 0 {
		defer imgIO.cfRelease(cfQ)
		k := imgIO.kDestLossyCompressionQuality
		v := cfQ
		props = imgIO.cfDictionaryCreate(0, &k, &v, 1, imgIO.kCFTypeDictKeyCB, imgIO.kCFTypeDictValCB)
		runtime.KeepAlive(k)
		runtime.KeepAlive(v)
		if props != 0 {
			defer imgIO.cfRelease(props)
		}
	}

	imgIO.cgImageDestAddImage(dest, cgImg, props)
	if !imgIO.cgImageDestFinalize(dest) {
		return fmt.Errorf("CGImageDestinationFinalize failed for %s", destPath)
	}
	return nil
}

// EncodeImageData encodes an RGBA image directly into memory using Apple Silicon
// hardware-accelerated ImageIO (e.g. ".heic" via Media Engine HEVC with native Alpha),
// avoiding all temporary file creation on disk.
func EncodeImageData(img *image.RGBA, extHint string, quality int) ([]byte, error) {
	if err := loadImageIO(); err != nil {
		return nil, err
	}
	if img == nil {
		return nil, errors.New("nil image")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("empty image")
	}
	if quality < 30 {
		quality = 30
	}
	if quality > 100 {
		quality = 100
	}

	space := sharedColorSpace()
	if space == 0 {
		return nil, errors.New("CGColorSpaceCreate failed")
	}
	ctx := imgIO.cgBitmapContextCreate(
		unsafe.Pointer(&img.Pix[0]),
		uintptr(w),
		uintptr(h),
		8,
		uintptr(img.Stride),
		space,
		cgPremultipliedLast|cgByteOrder32Big,
	)
	if ctx == 0 {
		return nil, errors.New("CGBitmapContextCreate failed")
	}
	defer imgIO.cgContextRelease(ctx)

	cgImg := imgIO.cgBitmapContextCreateImage(ctx)
	runtime.KeepAlive(img.Pix)
	if cgImg == 0 {
		return nil, errors.New("CGBitmapContextCreateImage failed")
	}
	defer imgIO.cgImageRelease(cgImg)

	mdata := imgIO.cfDataCreateMutable(0, 0)
	if mdata == 0 {
		return nil, errors.New("CFDataCreateMutable failed")
	}
	defer imgIO.cfRelease(mdata)

	utStr := utTypeForExt(extHint)
	utBytes := append([]byte(utStr), 0)
	cfUT := imgIO.cfStringCreateWithC(0, &utBytes[0], kCFStringEncodingUTF8)
	runtime.KeepAlive(utBytes)
	if cfUT == 0 {
		return nil, errors.New("CFStringCreateWithCString failed for UTType")
	}
	defer imgIO.cfRelease(cfUT)

	dest := imgIO.cgImageDestCreateWithData(mdata, cfUT, 1, 0)
	if dest == 0 {
		return nil, fmt.Errorf("CGImageDestinationCreateWithData failed for %s", utStr)
	}
	defer imgIO.cfRelease(dest)

	q := float64(quality) / 100.0
	cfQ := imgIO.cfNumberCreate(0, kCFNumberFloat64Type, unsafe.Pointer(&q))
	var props uintptr
	if cfQ != 0 {
		defer imgIO.cfRelease(cfQ)
		k := imgIO.kDestLossyCompressionQuality
		v := cfQ
		props = imgIO.cfDictionaryCreate(0, &k, &v, 1, imgIO.kCFTypeDictKeyCB, imgIO.kCFTypeDictValCB)
		runtime.KeepAlive(k)
		runtime.KeepAlive(v)
		if props != 0 {
			defer imgIO.cfRelease(props)
		}
	}

	imgIO.cgImageDestAddImage(dest, cgImg, props)
	if !imgIO.cgImageDestFinalize(dest) {
		return nil, fmt.Errorf("CGImageDestinationFinalize failed for %s", utStr)
	}
	n := imgIO.cfDataGetLength(mdata)
	if n <= 0 {
		return nil, errors.New("encoded empty image data")
	}
	ptr := imgIO.cfDataGetBytePtr(mdata)
	if ptr == nil {
		return nil, errors.New("CFDataGetBytePtr returned nil")
	}
	out := make([]byte, n)
	copy(out, unsafe.Slice((*byte)(ptr), n))
	return out, nil
}

// DecodeImageData decodes encoded image bytes (HEIC, JPEG, PNG, WebP) directly from memory
// via Apple Silicon ImageIO without touching the filesystem.
func DecodeImageData(data []byte, maxPixelSize int) (*image.RGBA, error) {
	if len(data) == 0 {
		return nil, errors.New("empty image data")
	}
	// Picman's own JPEG thumbnails are sRGB and upright: libjpeg-turbo decodes
	// them several times faster than ImageIO (see jpegturbo_darwin.go).
	if rgba, err := decodeJPEGFast(data, maxPixelSize); err == nil {
		return rgba, nil
	}
	return DecodeImageDataImageIO(data, maxPixelSize)
}

// DecodeImageDataImageIO is DecodeImageData without the libjpeg-turbo path.
func DecodeImageDataImageIO(data []byte, maxPixelSize int) (*image.RGBA, error) {
	if len(data) == 0 {
		return nil, errors.New("empty image data")
	}
	if err := loadImageIO(); err != nil {
		return nil, err
	}
	cfData := imgIO.cfDataCreate(0, &data[0], int64(len(data)))
	runtime.KeepAlive(data)
	if cfData == 0 {
		return nil, errors.New("CFDataCreate failed")
	}
	defer imgIO.cfRelease(cfData)

	src := imgIO.cgImageSourceCreateWithData(cfData, imgIO.noCacheSrcOpts)
	if src == 0 {
		return nil, errors.New("CGImageSourceCreateWithData failed")
	}
	defer imgIO.cfRelease(src)

	var cgImg uintptr
	if maxPixelSize > 0 {
		maxPx := int32(maxPixelSize)
		cfMax := imgIO.cfNumberCreate(0, kCFNumberSInt32Type, unsafe.Pointer(&maxPx))
		if cfMax == 0 {
			return nil, errors.New("CFNumberCreate failed")
		}
		defer imgIO.cfRelease(cfMax)

		keys := [4]uintptr{
			imgIO.kCreateThumbnailFromImageAlways,
			imgIO.kCreateThumbnailWithTransform,
			imgIO.kThumbnailMaxPixelSize,
			imgIO.kShouldCacheImmediately,
		}
		vals := [4]uintptr{
			imgIO.cfBooleanTrue,
			imgIO.cfBooleanTrue,
			cfMax,
			imgIO.cfBooleanTrue,
		}
		opts := imgIO.cfDictionaryCreate(0, &keys[0], &vals[0], 4, imgIO.kCFTypeDictKeyCB, imgIO.kCFTypeDictValCB)
		runtime.KeepAlive(keys)
		runtime.KeepAlive(vals)
		if opts != 0 {
			defer imgIO.cfRelease(opts)
			cgImg = imgIO.cgImageSourceCreateThumbnailAtIndex(src, 0, opts)
		}
	}
	if cgImg == 0 {
		cgImg = imgIO.cgImageSourceCreateImageAtIndex(src, 0, 0)
		if cgImg == 0 {
			return nil, errors.New("ImageIO memory decode failed")
		}
	}
	defer imgIO.cgImageRelease(cgImg)
	return cgImageToRGBA(cgImg)
}

// resizeRGBA scales img down so its long edge is maxPx, with CoreGraphics'
// high-quality interpolation.
func resizeRGBA(img *image.RGBA, maxPx int) *image.RGBA {
	if loadImageIO() != nil {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := float64(maxPx) / float64(max(w, h))
	if scale >= 1 {
		return img
	}
	nw, nh := max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
	space := sharedColorSpace()
	src := imgIO.cgBitmapContextCreate(unsafe.Pointer(&img.Pix[0]), uintptr(w), uintptr(h), 8, uintptr(img.Stride), space, cgPremultipliedLast|cgByteOrder32Big)
	if src == 0 {
		return img
	}
	defer imgIO.cgContextRelease(src)
	cgImg := imgIO.cgBitmapContextCreateImage(src)
	runtime.KeepAlive(img.Pix)
	if cgImg == 0 {
		return img
	}
	defer imgIO.cgImageRelease(cgImg)
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	dst := imgIO.cgBitmapContextCreate(unsafe.Pointer(&out.Pix[0]), uintptr(nw), uintptr(nh), 8, uintptr(out.Stride), space, cgPremultipliedLast|cgByteOrder32Big)
	if dst == 0 {
		return img
	}
	defer imgIO.cgContextRelease(dst)
	imgIO.cgContextSetInterpolation(dst, 3) // kCGInterpolationHigh
	imgIO.cgContextDrawImage(dst, cgRect{W: float64(nw), H: float64(nh)}, cgImg)
	runtime.KeepAlive(out.Pix)
	return out
}
