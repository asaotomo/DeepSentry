package operatorcli

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var loadVision = sync.OnceValue(func() error {
	_, err := purego.Dlopen("/System/Library/Frameworks/Vision.framework/Vision", purego.RTLD_NOW)
	return err
})

func recognizeLocalImage(ctx context.Context, data []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errors.New("图片内容为空")
	}
	if err := loadVision(); err != nil {
		return "", errors.New("无法加载 macOS 本机文字识别")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objcClass("NSAutoreleasePool").Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	return recognizeVisionText(ctx, cocoaData(data))
}

func objcClass(name string) objc.ID {
	return objc.ID(objc.GetClass(name))
}

func cocoaData(data []byte) objc.ID {
	image := objcClass("NSData").Send(objc.RegisterName("dataWithBytes:length:"), unsafe.Pointer(&data[0]), uint(len(data)))
	runtime.KeepAlive(data)
	return image
}

func recognizeVisionText(ctx context.Context, image objc.ID) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := loadVision(); err != nil {
		return "", errors.New("无法加载 macOS 本机文字识别")
	}
	selector := objc.RegisterName
	request := objcClass("VNRecognizeTextRequest").Send(selector("new"))
	if request == 0 {
		return "", errors.New("当前 macOS 无法初始化本机文字识别")
	}
	defer request.Send(selector("release"))
	autoLanguage := selector("setAutomaticallyDetectsLanguage:")
	if objc.Send[bool](request, selector("respondsToSelector:"), autoLanguage) {
		request.Send(autoLanguage, true)
	}
	request.Send(selector("setUsesLanguageCorrection:"), false)
	handler := objcClass("VNImageRequestHandler").Send(selector("alloc"))
	handler = handler.Send(selector("initWithData:options:"), image, objcClass("NSDictionary").Send(selector("dictionary")))
	if handler == 0 {
		return "", errors.New("macOS 无法打开图片进行文字识别")
	}
	defer handler.Send(selector("release"))
	requests := objcClass("NSArray").Send(selector("arrayWithObject:"), request)
	if !objc.Send[bool](handler, selector("performRequests:error:"), requests, uintptr(0)) {
		return "", errors.New("macOS 本机文字识别失败")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	results := request.Send(selector("results"))
	at, top, asString, utf8String := selector("objectAtIndex:"), selector("topCandidates:"), selector("string"), selector("UTF8String")
	var text strings.Builder
	for idx, count := uint(0), objc.Send[uint](results, selector("count")); idx < count; idx++ {
		candidates := results.Send(at, idx).Send(top, uint(1))
		candidate := candidates.Send(selector("firstObject"))
		if candidate != 0 {
			text.WriteString(objc.Send[string](candidate.Send(asString), utf8String))
			text.WriteByte('\n')
		}
	}
	return strings.TrimSpace(text.String()), nil
}
