//go:build darwin

package darwin

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Metadata-preserving edits.
//
// Rotation of JPEG/HEIC is done losslessly by rewriting only the orientation tag
// (CGImageDestinationCopyImageSource). Re-encoding paths copy the source's
// EXIF/GPS/TIFF/IPTC dictionaries and color profile into the output and reset
// the orientation to 1, because the written pixels are already upright.

var meta struct {
	once sync.Once
	err  error

	cfDictCreateMutableCopy func(alloc uintptr, capacity int64, dict uintptr) uintptr
	cfDictSetValue          func(dict, key, value uintptr)
	cfDictRemoveValue       func(dict, key uintptr)
	cgImageSourceGetType    func(src uintptr) uintptr
	cgImageDestCopySource   func(dest, src, opts uintptr, errOut *uintptr) bool

	kTIFFDict          uintptr
	kTIFFOrientation   uintptr
	kExifDict          uintptr
	kExifPixelX        uintptr
	kExifPixelY        uintptr
	kDestOrientation   uintptr
	kDestMergeMetadata uintptr
}

func loadMeta() error {
	if err := loadImageIO(); err != nil {
		return err
	}
	meta.once.Do(func() {
		cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			meta.err = err
			return
		}
		ioLib, err := purego.Dlopen("/System/Library/Frameworks/ImageIO.framework/ImageIO", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			meta.err = err
			return
		}
		purego.RegisterLibFunc(&meta.cfDictCreateMutableCopy, cfLib, "CFDictionaryCreateMutableCopy")
		purego.RegisterLibFunc(&meta.cfDictSetValue, cfLib, "CFDictionarySetValue")
		purego.RegisterLibFunc(&meta.cfDictRemoveValue, cfLib, "CFDictionaryRemoveValue")
		purego.RegisterLibFunc(&meta.cgImageSourceGetType, ioLib, "CGImageSourceGetType")
		purego.RegisterLibFunc(&meta.cgImageDestCopySource, ioLib, "CGImageDestinationCopyImageSource")
		for _, item := range []struct {
			dst  *uintptr
			name string
		}{
			{&meta.kTIFFDict, "kCGImagePropertyTIFFDictionary"},
			{&meta.kTIFFOrientation, "kCGImagePropertyTIFFOrientation"},
			{&meta.kExifDict, "kCGImagePropertyExifDictionary"},
			{&meta.kExifPixelX, "kCGImagePropertyExifPixelXDimension"},
			{&meta.kExifPixelY, "kCGImagePropertyExifPixelYDimension"},
			{&meta.kDestOrientation, "kCGImageDestinationOrientation"},
			{&meta.kDestMergeMetadata, "kCGImageDestinationMergeMetadata"},
		} {
			if *item.dst, err = loadSymbolPtr(ioLib, item.name); err != nil {
				meta.err = err
				return
			}
		}
	})
	return meta.err
}

func openSource(path string) (uintptr, error) {
	url, err := makeCFURL(path)
	if err != nil {
		return 0, err
	}
	defer imgIO.cfRelease(url)
	src := imgIO.cgImageSourceCreateWithURL(url, imgIO.noCacheSrcOpts)
	if src == 0 {
		return 0, fmt.Errorf("无法读取图片 %s", path)
	}
	return src, nil
}

func cfInt32(v int32) uintptr {
	return imgIO.cfNumberCreate(0, kCFNumberSInt32Type, unsafe.Pointer(&v))
}

// ReadOrientation returns the EXIF orientation (1..8) of the first image in path; 1 when absent.
func ReadOrientation(path string) (int, error) {
	if err := loadMeta(); err != nil {
		return 0, err
	}
	src, err := openSource(path)
	if err != nil {
		return 0, err
	}
	defer imgIO.cfRelease(src)
	return sourceOrientation(src), nil
}

func sourceOrientation(src uintptr) int {
	props := imgIO.cgImageSourceCopyPropertiesAtIndex(src, 0, 0)
	if props == 0 {
		return 1
	}
	defer imgIO.cfRelease(props)
	var o int32
	if v := imgIO.cfDictionaryGetValue(props, imgIO.kPropOrientation); v != 0 {
		imgIO.cfNumberGetValue(v, kCFNumberSInt32Type, unsafe.Pointer(&o))
	}
	if o < 1 || o > 8 {
		return 1
	}
	return int(o)
}

// WriteOrientationLossless copies srcPath to dstPath without re-encoding pixel data,
// setting the orientation tag to orientation and keeping every other metadata field.
func WriteOrientationLossless(srcPath, dstPath string, orientation int) error {
	if err := loadMeta(); err != nil {
		return err
	}
	if orientation < 1 || orientation > 8 {
		return fmt.Errorf("invalid orientation %d", orientation)
	}
	src, err := openSource(srcPath)
	if err != nil {
		return err
	}
	defer imgIO.cfRelease(src)
	utType := meta.cgImageSourceGetType(src)
	if utType == 0 {
		return errors.New("无法识别图片格式")
	}
	url, err := makeCFURL(dstPath)
	if err != nil {
		return err
	}
	defer imgIO.cfRelease(url)
	dest := imgIO.cgImageDestCreateWithURL(url, utType, 1, 0)
	if dest == 0 {
		return errors.New("无法创建输出文件")
	}
	defer imgIO.cfRelease(dest)

	cfO := cfInt32(int32(orientation))
	if cfO == 0 {
		return errors.New("CFNumberCreate failed")
	}
	defer imgIO.cfRelease(cfO)
	keys := [2]uintptr{meta.kDestOrientation, meta.kDestMergeMetadata}
	vals := [2]uintptr{cfO, imgIO.cfBooleanTrue}
	opts := imgIO.cfDictionaryCreate(0, &keys[0], &vals[0], 2, imgIO.kCFTypeDictKeyCB, imgIO.kCFTypeDictValCB)
	runtime.KeepAlive(keys)
	runtime.KeepAlive(vals)
	if opts == 0 {
		return errors.New("CFDictionaryCreate failed")
	}
	defer imgIO.cfRelease(opts)

	var cfErr uintptr
	// CopyImageSource finalizes the destination itself; do not call Finalize afterwards.
	if !meta.cgImageDestCopySource(dest, src, opts, &cfErr) {
		if cfErr != 0 {
			imgIO.cfRelease(cfErr)
		}
		return errors.New("该格式不支持无损写入方向信息")
	}
	return nil
}

// metadataProps builds AddImage properties from the source's metadata, resetting
// orientation to 1 and dropping stale pixel dimensions. Caller releases the result.
func metadataProps(src uintptr, quality int) uintptr {
	var props uintptr
	if src != 0 {
		if orig := imgIO.cgImageSourceCopyPropertiesAtIndex(src, 0, 0); orig != 0 {
			props = meta.cfDictCreateMutableCopy(0, 0, orig)
			imgIO.cfRelease(orig)
		}
	}
	if props == 0 {
		props = meta.cfDictCreateMutableCopy(0, 0, emptyDict())
		if props == 0 {
			return 0
		}
	}
	meta.cfDictRemoveValue(props, imgIO.kPropPixelWidth)
	meta.cfDictRemoveValue(props, imgIO.kPropPixelHeight)
	one := cfInt32(1)
	if one != 0 {
		meta.cfDictSetValue(props, imgIO.kPropOrientation, one)
		if tiff := imgIO.cfDictionaryGetValue(props, meta.kTIFFDict); tiff != 0 {
			if mt := meta.cfDictCreateMutableCopy(0, 0, tiff); mt != 0 {
				meta.cfDictSetValue(mt, meta.kTIFFOrientation, one)
				meta.cfDictSetValue(props, meta.kTIFFDict, mt)
				imgIO.cfRelease(mt)
			}
		}
		imgIO.cfRelease(one)
	}
	if exif := imgIO.cfDictionaryGetValue(props, meta.kExifDict); exif != 0 {
		if me := meta.cfDictCreateMutableCopy(0, 0, exif); me != 0 {
			meta.cfDictRemoveValue(me, meta.kExifPixelX)
			meta.cfDictRemoveValue(me, meta.kExifPixelY)
			meta.cfDictSetValue(props, meta.kExifDict, me)
			imgIO.cfRelease(me)
		}
	}
	if quality > 0 {
		q := float64(min(max(quality, 30), 100)) / 100.0
		if cfQ := imgIO.cfNumberCreate(0, kCFNumberFloat64Type, unsafe.Pointer(&q)); cfQ != 0 {
			meta.cfDictSetValue(props, imgIO.kDestLossyCompressionQuality, cfQ)
			imgIO.cfRelease(cfQ)
		}
	}
	return props
}

var emptyDictOnce struct {
	once sync.Once
	d    uintptr
}

func emptyDict() uintptr {
	emptyDictOnce.once.Do(func() {
		emptyDictOnce.d = imgIO.cfDictionaryCreate(0, nil, nil, 0, imgIO.kCFTypeDictKeyCB, imgIO.kCFTypeDictValCB)
	})
	return emptyDictOnce.d
}

func writeCGImage(cgImg uintptr, destPath, ext string, props uintptr) error {
	url, err := makeCFURL(destPath)
	if err != nil {
		return err
	}
	defer imgIO.cfRelease(url)
	utBytes := append([]byte(utTypeForExt(ext)), 0)
	cfUT := imgIO.cfStringCreateWithC(0, &utBytes[0], kCFStringEncodingUTF8)
	runtime.KeepAlive(utBytes)
	if cfUT == 0 {
		return errors.New("CFStringCreateWithCString failed")
	}
	defer imgIO.cfRelease(cfUT)
	dest := imgIO.cgImageDestCreateWithURL(url, cfUT, 1, 0)
	if dest == 0 {
		return fmt.Errorf("无法创建 %s 输出", ext)
	}
	defer imgIO.cfRelease(dest)
	imgIO.cgImageDestAddImage(dest, cgImg, props)
	if !imgIO.cgImageDestFinalize(dest) {
		return fmt.Errorf("写入 %s 失败", ext)
	}
	return nil
}

// TranscodeWithMetadata decodes srcPath natively (upright, in its own color space),
// optionally downscales it so the long edge is at most maxPixel (0 keeps full size),
// and writes it to dstPath as ext with the source metadata and color profile preserved.
func TranscodeWithMetadata(srcPath, dstPath, ext string, maxPixel, quality int) (int, int, error) {
	if err := loadMeta(); err != nil {
		return 0, 0, err
	}
	src, err := openSource(srcPath)
	if err != nil {
		return 0, 0, err
	}
	defer imgIO.cfRelease(src)
	w, h, ok := probeDimensionsFromSource(src)
	if !ok {
		return 0, 0, errors.New("无法读取图片尺寸")
	}
	if maxPixel <= 0 || maxPixel > max(w, h) {
		maxPixel = max(w, h)
	}
	cfMax := cfInt32(int32(maxPixel))
	if cfMax == 0 {
		return 0, 0, errors.New("CFNumberCreate failed")
	}
	defer imgIO.cfRelease(cfMax)
	keys := [3]uintptr{imgIO.kCreateThumbnailFromImageAlways, imgIO.kCreateThumbnailWithTransform, imgIO.kThumbnailMaxPixelSize}
	vals := [3]uintptr{imgIO.cfBooleanTrue, imgIO.cfBooleanTrue, cfMax}
	opts := imgIO.cfDictionaryCreate(0, &keys[0], &vals[0], 3, imgIO.kCFTypeDictKeyCB, imgIO.kCFTypeDictValCB)
	runtime.KeepAlive(keys)
	runtime.KeepAlive(vals)
	if opts == 0 {
		return 0, 0, errors.New("CFDictionaryCreate failed")
	}
	defer imgIO.cfRelease(opts)
	cgImg := imgIO.cgImageSourceCreateThumbnailAtIndex(src, 0, opts)
	if cgImg == 0 {
		return 0, 0, errors.New("图片解码失败")
	}
	defer imgIO.cgImageRelease(cgImg)

	props := metadataProps(src, quality)
	if props != 0 {
		defer imgIO.cfRelease(props)
	}
	if err := writeCGImage(cgImg, dstPath, ext, props); err != nil {
		return 0, 0, err
	}
	return int(imgIO.cgImageGetWidth(cgImg)), int(imgIO.cgImageGetHeight(cgImg)), nil
}

// EncodeImageWithMetadata writes img as ext, copying metadata from metaSrcPath
// (orientation reset to 1, since img is already upright).
func EncodeImageWithMetadata(img *image.RGBA, destPath, ext string, quality int, metaSrcPath string) error {
	if err := loadMeta(); err != nil {
		return err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return errors.New("empty image")
	}
	ctx := imgIO.cgBitmapContextCreate(unsafe.Pointer(&img.Pix[0]), uintptr(w), uintptr(h), 8, uintptr(img.Stride), sharedColorSpace(), cgPremultipliedLast|cgByteOrder32Big)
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

	var src uintptr
	if metaSrcPath != "" {
		if s, err := openSource(metaSrcPath); err == nil {
			src = s
			defer imgIO.cfRelease(src)
		}
	}
	props := metadataProps(src, quality)
	if props != 0 {
		defer imgIO.cfRelease(props)
	}
	return writeCGImage(cgImg, destPath, ext, props)
}
