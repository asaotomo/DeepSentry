//go:build !darwin

package operatorcli

import (
	"context"
	"errors"
)

func recognizeLocalImage(_ context.Context, _ []byte) (string, error) {
	return "", errors.New("当前系统没有可用的本机图片文字识别，请改用文本")
}

func recognizeLocalPDF(_ context.Context, _ []byte) ([]ocrPage, error) {
	return nil, errors.New("当前系统没有可用的本机 PDF 文字识别，请改用文本")
}
