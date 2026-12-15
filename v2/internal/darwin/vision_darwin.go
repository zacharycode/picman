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

	requests := objc.Send[objc.ID](objc.ID(visionState.clsNSArray), visionState.selArrayWithObject, req)

	var nsErr objc.ID
	ok := objc.Send[bool](handler, visionState.selPerformRequestsError, requests, &nsErr)
	if !ok {
		if nsErr != 0 {
			desc := objc.Send[objc.ID](nsErr, visionState.selLocalizedDescription)
			return "", fmt.Errorf("Vision OCR failed: %s", goStringFromNSString(desc))
		}
		return "", errors.New("Vision OCR failed")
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
