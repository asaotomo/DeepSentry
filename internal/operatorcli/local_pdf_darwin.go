package operatorcli

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var loadPDFKit = sync.OnceValue(func() error {
	_, err := purego.Dlopen("/System/Library/Frameworks/PDFKit.framework/PDFKit", purego.RTLD_NOW)
	return err
})

func recognizeLocalPDF(ctx context.Context, data []byte) ([]ocrPage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("PDF 内容为空")
	}
	if err := loadPDFKit(); err != nil {
		return nil, errors.New("无法加载 macOS 本机 PDF 识别")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	selector := objc.RegisterName
	pool := objcClass("NSAutoreleasePool").Send(selector("new"))
	defer pool.Send(selector("drain"))
	doc := objcClass("PDFDocument").Send(selector("alloc")).Send(selector("initWithData:"), cocoaData(data))
	if doc == 0 {
		return nil, errors.New("macOS 无法读取此 PDF")
	}
	defer doc.Send(selector("release"))
	if objc.Send[bool](doc, selector("isLocked")) {
		return nil, errors.New("PDF 已加密，请提供可在本机打开的副本")
	}
	count := objc.Send[uint](doc, selector("pageCount"))
	if count == 0 {
		return nil, errors.New("PDF 没有可处理的页面")
	}
	var pages []ocrPage
	pageAt := selector("pageAtIndex:")
	for i := uint(0); i < count; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text, err := localPDFPageText(ctx, doc.Send(pageAt, i))
		if err != nil {
			return nil, fmt.Errorf("PDF 第 %d 页: %w", i+1, err)
		}
		pages = append(pages, ocrPage{Text: text})
	}
	return pages, nil
}

func localPDFPageText(ctx context.Context, page objc.ID) (string, error) {
	selector := objc.RegisterName
	pool := objcClass("NSAutoreleasePool").Send(selector("new"))
	defer pool.Send(selector("drain"))
	if page == 0 {
		return "", errors.New("本机无法读取这页")
	}
	if text := page.Send(selector("string")); text != 0 {
		if value := strings.TrimSpace(objc.Send[string](text, selector("UTF8String"))); value != "" {
			return value, nil
		}
	}
	// PDFDisplayBox.cropBox selects what a reader sees, including page rotation.
	const pdfCropBox = int(1)
	size := struct{ Width, Height float64 }{2200, 2200}
	thumbnail := page.Send(selector("thumbnailOfSize:forBox:"), size, pdfCropBox)
	image := thumbnail.Send(selector("TIFFRepresentation"))
	if image == 0 {
		return "", errors.New("本机无法渲染这页")
	}
	return recognizeVisionText(ctx, image)
}
