//go:build darwin

package darwin

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const nsUTF8StringEncoding = 4

var visionState struct {
	once     sync.Once
	err      error
	poolPush func() uintptr
	poolPop  func(uintptr)

	clsNSString               objc.Class
	clsNSURL                  objc.Class
	clsNSArray                objc.Class
	clsNSMutableArray         objc.Class
	clsNSDictionary           objc.Class
	clsVNImageRequestHandler  objc.Class
	clsVNRecognizeTextRequest objc.Class
	clsVNDetectTextRequest    objc.Class
	clsNSProcessInfo          objc.Class

	selAlloc                   objc.SEL
	selInit                    objc.SEL
	selRelease                 objc.SEL
	selStringWithUTF8          objc.SEL
	selUTF8String              objc.SEL
	selFileURLWithPath         objc.SEL
	selDictionary              objc.SEL
	selArrayWithObject         objc.SEL
	selArray                   objc.SEL
	selAddObject               objc.SEL
	selCount                   objc.SEL
	selObjectAtIndex           objc.SEL
	selInitWithURLOptions      objc.SEL
	selInitWithCGImageOptions  objc.SEL
	selProcessInfo             objc.SEL
	selLowPowerMode            objc.SEL
	selThermalState            objc.SEL
	selSetRecognitionLevel     objc.SEL
	selSetUsesLanguageCorr     objc.SEL
	selSetRecognitionLanguages objc.SEL
	selSetUsesCPUOnly          objc.SEL
	selSetAutoDetectLanguage   objc.SEL
	selRespondsToSelector      objc.SEL
	selPerformRequestsError    objc.SEL
	selResults                 objc.SEL
	selTopCandidates           objc.SEL
	selFirstObject             objc.SEL
	selString                  objc.SEL
	selLocalizedDescription    objc.SEL
}

func loadVision() error {
	visionState.once.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			visionState.err = err
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/Vision.framework/Vision", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			visionState.err = err
			return
		}
		libobjc, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			visionState.err = err
			return
		}
		purego.RegisterLibFunc(&visionState.poolPush, libobjc, "objc_autoreleasePoolPush")
		purego.RegisterLibFunc(&visionState.poolPop, libobjc, "objc_autoreleasePoolPop")

		visionState.clsNSString = objc.GetClass("NSString")
		visionState.clsNSURL = objc.GetClass("NSURL")
		visionState.clsNSArray = objc.GetClass("NSArray")
		visionState.clsNSMutableArray = objc.GetClass("NSMutableArray")
		visionState.clsNSDictionary = objc.GetClass("NSDictionary")
		visionState.clsVNImageRequestHandler = objc.GetClass("VNImageRequestHandler")
		visionState.clsVNRecognizeTextRequest = objc.GetClass("VNRecognizeTextRequest")
		visionState.clsVNDetectTextRequest = objc.GetClass("VNDetectTextRectanglesRequest")
		visionState.clsNSProcessInfo = objc.GetClass("NSProcessInfo")
		if visionState.clsVNImageRequestHandler == 0 || visionState.clsVNRecognizeTextRequest == 0 {
			visionState.err = errors.New("Vision framework classes unavailable")
			return
		}

		visionState.selAlloc = objc.RegisterName("alloc")
		visionState.selInit = objc.RegisterName("init")
		visionState.selRelease = objc.RegisterName("release")
		visionState.selStringWithUTF8 = objc.RegisterName("stringWithUTF8String:")
		visionState.selUTF8String = objc.RegisterName("UTF8String")
		visionState.selFileURLWithPath = objc.RegisterName("fileURLWithPath:")
		visionState.selDictionary = objc.RegisterName("dictionary")
		visionState.selArrayWithObject = objc.RegisterName("arrayWithObject:")
		visionState.selArray = objc.RegisterName("array")
		visionState.selAddObject = objc.RegisterName("addObject:")
		visionState.selCount = objc.RegisterName("count")
		visionState.selObjectAtIndex = objc.RegisterName("objectAtIndex:")
		visionState.selInitWithURLOptions = objc.RegisterName("initWithURL:options:")
		visionState.selInitWithCGImageOptions = objc.RegisterName("initWithCGImage:options:")
		visionState.selProcessInfo = objc.RegisterName("processInfo")
		visionState.selLowPowerMode = objc.RegisterName("isLowPowerModeEnabled")
		visionState.selThermalState = objc.RegisterName("thermalState")
		visionState.selSetRecognitionLevel = objc.RegisterName("setRecognitionLevel:")
		visionState.selSetUsesLanguageCorr = objc.RegisterName("setUsesLanguageCorrection:")
		visionState.selSetRecognitionLanguages = objc.RegisterName("setRecognitionLanguages:")
		visionState.selSetUsesCPUOnly = objc.RegisterName("setUsesCPUOnly:")
		visionState.selSetAutoDetectLanguage = objc.RegisterName("setAutomaticallyDetectsLanguage:")
		visionState.selRespondsToSelector = objc.RegisterName("respondsToSelector:")
		visionState.selPerformRequestsError = objc.RegisterName("performRequests:error:")
		visionState.selResults = objc.RegisterName("results")
		visionState.selTopCandidates = objc.RegisterName("topCandidates:")
		visionState.selFirstObject = objc.RegisterName("firstObject")
		visionState.selString = objc.RegisterName("string")
		visionState.selLocalizedDescription = objc.RegisterName("localizedDescription")
	})
	return visionState.err
}

func makeNSString(s string) objc.ID {
	b := append([]byte(s), 0)
	id := objc.Send[objc.ID](objc.ID(visionState.clsNSString), visionState.selStringWithUTF8, &b[0])
	runtime.KeepAlive(b)
	return id
}

func goStringFromNSString(ns objc.ID) string {
	if ns == 0 {
		return ""
	}
	ptr := objc.Send[*byte](ns, visionState.selUTF8String)
	if ptr == nil {
		return ""
	}
	var length int
	for *(*byte)(unsafe.Add(unsafe.Pointer(ptr), length)) != 0 {
		length++
	}
	return string(unsafe.Slice(ptr, length))
}

// RecognizeText runs 100% local, offline Apple Vision OCR on an image file,
// prioritizing Simplified Chinese, Traditional Chinese, and English.
func RecognizeText(path string) (string, error) {
	if err := loadVision(); err != nil {
		return "", err
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := visionState.poolPush()
	defer visionState.poolPop(pool)

	nsPath := makeNSString(path)
	url := objc.Send[objc.ID](objc.ID(visionState.clsNSURL), visionState.selFileURLWithPath, nsPath)
	if url == 0 {
		return "", fmt.Errorf("invalid URL for path %s", path)
	}
	emptyDict := objc.Send[objc.ID](objc.ID(visionState.clsNSDictionary), visionState.selDictionary)

	handlerAlloc := objc.Send[objc.ID](objc.ID(visionState.clsVNImageRequestHandler), visionState.selAlloc)
	handler := objc.Send[objc.ID](handlerAlloc, visionState.selInitWithURLOptions, url, emptyDict)
	if handler == 0 {
		return "", fmt.Errorf("VNImageRequestHandler init failed for %s", path)
	}
	defer objc.Send[uintptr](handler, visionState.selRelease)
	return recognizeWithHandler(handler)
}

// IndexMaxPixelSize is the longest side images are scaled to before batch OCR. Text
// that is still legible at this size is found; decoding a 48 MP photo whole would cost
// far more than the recognition itself.
const IndexMaxPixelSize = 2048

// RecognizeTextForIndex is the batch-indexing variant of RecognizeText: it decodes the
// image at most IndexMaxPixelSize on its longest side and first runs Vision's cheap
// text detector, so photos without any text return "" without running the recognizer.
// Only raster formats are supported (not SVG or PDF).
func RecognizeTextForIndex(path string) (string, error) {
	if err := loadVision(); err != nil {
		return "", err
	}
	if err := loadImageIO(); err != nil {
		return "", err
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := visionState.poolPush()
	defer visionState.poolPop(pool)

	url, err := makeCFURL(path)
	if err != nil {
		return "", err
	}
	defer imgIO.cfRelease(url)
	cgImg, _, _, err := rasterThumbnailCGImage(url, path, IndexMaxPixelSize, false)
	if err != nil {
		return "", err
	}
	defer imgIO.cgImageRelease(cgImg)

	emptyDict := objc.Send[objc.ID](objc.ID(visionState.clsNSDictionary), visionState.selDictionary)
	handlerAlloc := objc.Send[objc.ID](objc.ID(visionState.clsVNImageRequestHandler), visionState.selAlloc)
	handler := objc.Send[objc.ID](handlerAlloc, visionState.selInitWithCGImageOptions, cgImg, emptyDict)
	if handler == 0 {
		return "", fmt.Errorf("VNImageRequestHandler init failed for %s", path)
	}
	defer objc.Send[uintptr](handler, visionState.selRelease)

	if visionState.clsVNDetectTextRequest != 0 {
		has, err := detectAnyText(handler)
		if err != nil {
			return "", err
		}
		if !has {
			return "", nil
		}
	}
	return recognizeWithHandler(handler)
}

func performRequest(handler, req objc.ID) error {
	requests := objc.Send[objc.ID](objc.ID(visionState.clsNSArray), visionState.selArrayWithObject, req)
	var nsErr objc.ID
	if objc.Send[bool](handler, visionState.selPerformRequestsError, requests, &nsErr) {
		return nil
	}
	if nsErr != 0 {
		desc := objc.Send[objc.ID](nsErr, visionState.selLocalizedDescription)
		return fmt.Errorf("Vision OCR failed: %s", goStringFromNSString(desc))
	}
	return errors.New("Vision OCR failed")
}

// detectAnyText reports whether Vision's text-region detector finds any text at all.
func detectAnyText(handler objc.ID) (bool, error) {
	reqAlloc := objc.Send[objc.ID](objc.ID(visionState.clsVNDetectTextRequest), visionState.selAlloc)
	req := objc.Send[objc.ID](reqAlloc, visionState.selInit)
	if req == 0 {
		return true, nil // can't pre-check; let the recognizer decide
	}
	defer objc.Send[uintptr](req, visionState.selRelease)
	if err := performRequest(handler, req); err != nil {
		return false, err
	}
	results := objc.Send[objc.ID](req, visionState.selResults)
	return results != 0 && objc.Send[uint64](results, visionState.selCount) > 0, nil
}

func recognizeWithHandler(handler objc.ID) (string, error) {
	reqAlloc := objc.Send[objc.ID](objc.ID(visionState.clsVNRecognizeTextRequest), visionState.selAlloc)
	req := objc.Send[objc.ID](reqAlloc, visionState.selInit)
	if req == 0 {
		return "", errors.New("VNRecognizeTextRequest init failed")
	}
	defer objc.Send[uintptr](req, visionState.selRelease)

	// 0 = VNRequestTextRecognitionLevelAccurate, explicitly prefer Apple Neural Engine + Metal GPU
	objc.Send[uintptr](req, visionState.selSetRecognitionLevel, int64(0))
	objc.Send[uintptr](req, visionState.selSetUsesLanguageCorr, true)
	objc.Send[uintptr](req, visionState.selSetUsesCPUOnly, false)
	if objc.Send[bool](req, visionState.selRespondsToSelector, visionState.selSetAutoDetectLanguage) {
		objc.Send[uintptr](req, visionState.selSetAutoDetectLanguage, true)
	}

	langs := objc.Send[objc.ID](objc.ID(visionState.clsNSMutableArray), visionState.selArray)
	for _, lang := range []string{"zh-Hans", "zh-Hant", "en-US"} {
		objc.Send[uintptr](langs, visionState.selAddObject, makeNSString(lang))
	}
	objc.Send[uintptr](req, visionState.selSetRecognitionLanguages, langs)

	if err := performRequest(handler, req); err != nil {
		return "", err
	}

	results := objc.Send[objc.ID](req, visionState.selResults)
	if results == 0 {
		return "", nil
	}
	count := objc.Send[uint64](results, visionState.selCount)
	if count == 0 {
		return "", nil
	}

	lines := make([]string, 0, count)
	for i := uint64(0); i < count; i++ {
		obs := objc.Send[objc.ID](results, visionState.selObjectAtIndex, i)
		if obs == 0 {
			continue
		}
		cands := objc.Send[objc.ID](obs, visionState.selTopCandidates, uint64(1))
		if cands == 0 {
			continue
		}
		top := objc.Send[objc.ID](cands, visionState.selFirstObject)
		if top == 0 {
			continue
		}
		nsText := objc.Send[objc.ID](top, visionState.selString)
		line := strings.TrimSpace(goStringFromNSString(nsText))
		if line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n"), nil
}

// BackgroundWorkPaused reports why heavy background work (batch OCR) should wait right
// now, or "" when it may run: on battery power, in Low Power Mode, or when the Mac is
// running hot.
func BackgroundWorkPaused() string {
	if err := loadVision(); err != nil {
		return ""
	}
	if onBatteryPower() {
		return "正在使用电池，接通电源后继续"
	}
	if visionState.clsNSProcessInfo == 0 {
		return ""
	}
	pool := visionState.poolPush()
	defer visionState.poolPop(pool)
	info := objc.Send[objc.ID](objc.ID(visionState.clsNSProcessInfo), visionState.selProcessInfo)
	if info == 0 {
		return ""
	}
	if objc.Send[bool](info, visionState.selRespondsToSelector, visionState.selLowPowerMode) &&
		objc.Send[bool](info, visionState.selLowPowerMode) {
		return "低电量模式已开启"
	}
	// NSProcessInfoThermalStateSerious = 2, Critical = 3.
	if objc.Send[int64](info, visionState.selThermalState) >= 2 {
		return "电脑温度较高，降温后继续"
	}
	return ""
}

var powerState struct {
	once          sync.Once
	timeRemaining func() float64
}

// onBatteryPower uses IOPSGetTimeRemainingEstimate, which returns
// kIOPSTimeRemainingUnlimited (-2) when the Mac is on AC power (or has no battery).
func onBatteryPower() bool {
	powerState.once.Do(func() {
		lib, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err == nil {
			purego.RegisterLibFunc(&powerState.timeRemaining, lib, "IOPSGetTimeRemainingEstimate")
		}
	})
	if powerState.timeRemaining == nil {
		return false
	}
	return powerState.timeRemaining() != -2
}

var qosState struct {
	once   sync.Once
	setQoS func(class uint32, relPriority int32) int32
}

// LowerCurrentThreadQoS moves the calling OS thread to the utility QoS class, so macOS
// schedules it on efficiency cores and behind anything the user is doing. Call it only
// from a goroutine that has called runtime.LockOSThread and exits without unlocking,
// so the lowered thread is discarded rather than reused for other goroutines.
func LowerCurrentThreadQoS() {
	qosState.once.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err == nil {
			purego.RegisterLibFunc(&qosState.setQoS, lib, "pthread_set_qos_class_self_np")
		}
	})
	if qosState.setQoS != nil {
		const qosClassUtility = 0x11
		qosState.setQoS(qosClassUtility, 0)
	}
}
