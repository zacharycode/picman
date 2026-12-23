//go:build darwin

package darwin

import (
	"errors"
	"os"

	"github.com/ebitengine/purego/objc"
)

// AirDropFiles opens the AirDrop sheet for the files at paths, to send them
// as they are to a nearby iPhone, iPad or Mac. Call it on the main thread.
func AirDropFiles(paths []string) error {
	if len(paths) == 0 {
		return errors.New("没有要发送的文件")
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			return err
		}
	}
	if err := loadPasteboard(); err != nil {
		return err
	}
	pool := pbState.poolPush()
	defer pbState.poolPop(pool)
	svc := objc.ID(objc.GetClass("NSSharingService")).Send(objc.RegisterName("sharingServiceNamed:"), makeNSString("com.apple.share.AirDrop.send"))
	if svc == 0 {
		return errors.New("这台 Mac 不支持隔空投送")
	}
	items := objc.ID(visionState.clsNSMutableArray).Send(objc.RegisterName("array"))
	for _, p := range paths {
		if url := objc.ID(pbState.clsNSURL).Send(pbState.selFileURLWithPath, makeNSString(p)); url != 0 {
			items.Send(objc.RegisterName("addObject:"), url)
		}
	}
	if !objc.Send[bool](svc, objc.RegisterName("canPerformWithItems:"), items) {
		return errors.New("隔空投送现在不可用：请在控制中心打开隔空投送和蓝牙")
	}
	svc.Send(objc.RegisterName("performWithItems:"), items)
	return nil
}
