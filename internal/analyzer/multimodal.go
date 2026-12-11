package analyzer

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	MaxImagesPerMessage = 8
	MaxImageBytes       = int64(20 << 20)
	MaxImageBatchBytes  = int64(40 << 20)
)

type openAIChatMessage struct {
	ID               string      `json:"id,omitempty"`
	Role             string      `json:"role"`
	Content          interface{} `json:"content,omitempty"`
	ReasoningContent string      `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall  `json:"tool_calls,omitempty"`
	ToolCallID       string      `json:"tool_call_id,omitempty"`
	Name             string      `json:"name,omitempty"`
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

type materializedImage struct {
	Attachment ImageAttachment
	Data       []byte
}

// imageInputError is a local validation failure. A retry or provider failover
// cannot repair a missing, changed or invalid local image file.
type imageInputError struct{ err error }

func (e *imageInputError) Error() string { return e.err.Error() }
func (e *imageInputError) Unwrap() error { return e.err }

// pruneUnavailableHistoryImages preserves text and valid attachments while
// replacing missing historical images with an explicit evidence boundary.
// The latest real user input stays strict; tool screenshots can be recaptured.
// Copy on change keeps request conversion from mutating its caller's history.
func pruneUnavailableHistoryImages(messages []Message) []Message {
	latestUser := -1
	for i, message := range messages {
		if IsRealUserTurn(message) || (message.Role == "user" && !message.Synthetic && strings.TrimSpace(message.Content) == "") {
			latestUser = i
		}
	}
	var next []Message
	for i, message := range messages {
		var kept []ImageAttachment
		var missing []string
		for j, attachment := range message.Attachments {
			eligible := i < latestUser || (message.Synthetic && isHistoryDesktopShot(attachment.Path))
			if eligible {
				_, err := os.Stat(attachment.Path)
				if errors.Is(err, os.ErrNotExist) {
					if kept == nil {
						kept = append(make([]ImageAttachment, 0, len(message.Attachments)), message.Attachments[:j]...)
					}
					name := attachment.Name
					if name == "" {
						name = filepath.Base(attachment.Path)
					}
					missing = append(missing, name)
					continue
				}
			}
			if kept != nil {
				kept = append(kept, attachment)
			}
		}
		if len(missing) == 0 {
			continue
		}
		if next == nil {
			next = append([]Message(nil), messages...)
		}
		next[i].Attachments = kept
		next[i].Content = strings.TrimSpace(message.Content + "\n[此前图片附件已不可用：" + strings.Join(missing, "、") + "。原文件已不存在；需要时请重新附加图片或重新观察，不得据此推断当前画面。]")
	}
	if next != nil {
		return next
	}
	return messages
}

// PrepareImageAttachment validates an image without retaining its bytes in
// memory or history. Paths are absolute so resumed sessions remain stable.
func PrepareImageAttachment(path string) (ImageAttachment, error) {
	image, err := readImage(path)
	return image.Attachment, err
}

func readImage(path string) (materializedImage, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return materializedImage{}, fmt.Errorf("图片路径不能为空")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return materializedImage{}, fmt.Errorf("解析图片路径失败: %w", err)
	}
	file, err := os.Open(abs)
	if err != nil {
		return materializedImage{}, fmt.Errorf("打开图片失败: %w", err)
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return materializedImage{}, fmt.Errorf("读取图片属性失败: %w", err)
	}
	if !stat.Mode().IsRegular() {
		return materializedImage{}, fmt.Errorf("图片必须是普通文件: %s", abs)
	}
	if stat.Size() <= 0 || stat.Size() > MaxImageBytes {
		return materializedImage{}, fmt.Errorf("图片大小必须在 1 字节到 %d MiB 之间", MaxImageBytes>>20)
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxImageBytes+1))
	if err != nil {
		return materializedImage{}, fmt.Errorf("读取图片失败: %w", err)
	}
	if int64(len(data)) != stat.Size() {
		return materializedImage{}, fmt.Errorf("读取过程中图片大小已变化: %s", abs)
	}
	mediaType, err := validatedImageMediaType(data)
	if err != nil {
		return materializedImage{}, err
	}
	sum := sha256.Sum256(data)
	attachment := ImageAttachment{
		Path: abs, Name: filepath.Base(abs), MediaType: mediaType,
		Size: stat.Size(), SHA256: hex.EncodeToString(sum[:]), Detail: "auto",
	}
	return materializedImage{Attachment: attachment, Data: data}, nil
}

func (a ImageAttachment) materialize() (materializedImage, error) {
	image, err := readImage(a.Path)
	if err != nil {
		return materializedImage{}, err
	}
	if a.SHA256 != "" && !strings.EqualFold(a.SHA256, image.Attachment.SHA256) {
		return materializedImage{}, fmt.Errorf("图片在加入会话后已发生变化: %s", image.Attachment.Path)
	}
	if a.Detail != "" {
		image.Attachment.Detail = a.Detail
	}
	return image, nil
}

// ReadBytes returns the same validated bytes whose checksum was checked.
func (a ImageAttachment) ReadBytes() ([]byte, error) {
	image, err := a.materialize()
	return image.Data, err
}

func MessagesHaveImages(messages []Message) bool {
	for _, message := range messages {
		if len(message.Attachments) > 0 {
			return true
		}
	}
	return false
}

func materializeImages(attachments []ImageAttachment) (_ []materializedImage, resultErr error) {
	defer func() {
		if resultErr != nil {
			resultErr = &imageInputError{err: resultErr}
		}
	}()
	if len(attachments) > MaxImagesPerMessage {
		return nil, fmt.Errorf("单条消息最多允许 %d 张图片", MaxImagesPerMessage)
	}
	out := make([]materializedImage, 0, len(attachments))
	var total int64
	for _, attachment := range attachments {
		image, err := attachment.materialize()
		if err != nil {
			return nil, err
		}
		total += image.Attachment.Size
		if total > MaxImageBatchBytes {
			return nil, fmt.Errorf("单条消息图片总大小不能超过 %d MiB", MaxImageBatchBytes>>20)
		}
		out = append(out, image)
	}
	return out, nil
}

func validatedImageMediaType(data []byte) (string, error) {
	if len(data) < 12 {
		return "", fmt.Errorf("图片内容过短或格式无效")
	}
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return mediaType, nil
	default:
		return "", fmt.Errorf("不支持的图片格式 %q；仅支持 PNG/JPEG/GIF/WebP", mediaType)
	}
}

func buildOpenAIChatMessages(messages []Message) ([]openAIChatMessage, error) {
	out := make([]openAIChatMessage, 0, len(messages))
	for _, message := range messages {
		converted := openAIChatMessage{
			ID: message.ID, Role: message.Role, Content: message.Content,
			ReasoningContent: message.ReasoningContent, ToolCalls: message.ToolCalls,
			ToolCallID: message.ToolCallID, Name: message.Name,
		}
		if len(message.Attachments) > 0 {
			if message.Role != "user" {
				return nil, fmt.Errorf("图片附件只能出现在 user 消息中，当前 role=%s", message.Role)
			}
			images, err := materializeImages(message.Attachments)
			if err != nil {
				return nil, err
			}
			parts := make([]openAIContentPart, 0, len(images)+1)
			text := strings.TrimSpace(message.Content)
			if text == "" {
				text = "请分析所附图片，并结合当前任务继续。"
			}
			parts = append(parts, openAIContentPart{Type: "text", Text: text})
			for _, image := range images {
				detail := image.Attachment.Detail
				if detail == "" {
					detail = "auto"
				}
				parts = append(parts, openAIContentPart{Type: "image_url", ImageURL: &openAIImageURL{
					URL:    "data:" + image.Attachment.MediaType + ";base64," + base64.StdEncoding.EncodeToString(image.Data),
					Detail: detail,
				}})
			}
			converted.Content = parts
		}
		out = append(out, converted)
	}
	return out, nil
}
