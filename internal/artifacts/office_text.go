package artifacts

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
)

const (
	wordprocessingNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	strictOfficeRel  = "http://purl.oclc.org/ooxml/officeDocument/relationships/"
	maxOfficeXML     = 12 << 20
)

var errOfficeTextLimit = errors.New("Office 正文超出本次处理上限，请拆分文件后重试")

type officeRelationship struct {
	ID     string `xml:"Id,attr"`
	Type   string `xml:"Type,attr"`
	Target string `xml:"Target,attr"`
	Mode   string `xml:"TargetMode,attr"`
}

func (r officeRelationship) kind(name string) bool {
	return !strings.EqualFold(r.Mode, "External") && (r.Type == officeRel+name || r.Type == strictOfficeRel+name)
}

// ReadOfficeText reads explicitly selected package parts from a local DOCX or
// PPTX. Speaker notes, comment parts and external relationships are omitted.
func ReadOfficeText(ctx context.Context, file io.ReaderAt, size int64, extension string, limit int) (string, error) {
	if extension != ".docx" && extension != ".pptx" {
		return "", errors.New("请选择 DOCX 或 PPTX 文件")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return "", errors.New("无法读取 Office 文件压缩包")
	}
	parts := make(map[string]*zip.File, len(archive.File))
	for _, entry := range archive.File {
		if parts[entry.Name] != nil {
			return "", errors.New("Office 文件包含重复部件")
		}
		parts[entry.Name] = entry
	}
	rels, err := officePartRelationships(parts["_rels/.rels"])
	if err != nil {
		return "", err
	}
	for _, rel := range rels {
		if !rel.kind("officeDocument") {
			continue
		}
		main := officePartPath("", rel.Target)
		if main == "" {
			return "", errors.New("Office 主文档部件路径无效")
		}
		data, err := readOfficeXML(parts[main])
		if err != nil {
			return "", err
		}
		if extension == ".docx" {
			return officeBodyText(ctx, data, true, limit)
		}
		return presentationText(ctx, parts, main, data, limit)
	}
	return "", errors.New("Office 文件没有可读取的主文档")
}

func readOfficeXML(part *zip.File) ([]byte, error) {
	if part == nil || !part.Mode().IsRegular() {
		return nil, errors.New("Office 文件缺少所需部件")
	}
	if part.UncompressedSize64 > maxOfficeXML {
		return nil, errOfficeTextLimit
	}
	r, err := part.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, maxOfficeXML+1))
	if len(data) > maxOfficeXML {
		return nil, errOfficeTextLimit
	}
	return data, err
}

func officePartRelationships(part *zip.File) ([]officeRelationship, error) {
	data, err := readOfficeXML(part)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		XMLName xml.Name
		Items   []officeRelationship `xml:"Relationship"`
	}
	if err := xml.Unmarshal(data, &parsed); err != nil || parsed.XMLName != (xml.Name{Space: relNS, Local: "Relationships"}) {
		return nil, errors.New("Office 文件部件关系无效")
	}
	return parsed.Items, nil
}

func officePartPath(base, target string) string {
	u, err := url.Parse(target)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || u.Path == "" || strings.ContainsRune(u.Path, '\\') {
		return ""
	}
	if strings.HasPrefix(u.Path, "/") {
		return strings.TrimPrefix(path.Clean(u.Path), "/")
	}
	name := path.Join(base, u.Path)
	if name == "." || name == ".." || strings.HasPrefix(name, "../") {
		return ""
	}
	return name
}

func presentationText(ctx context.Context, parts map[string]*zip.File, main string, data []byte, limit int) (string, error) {
	var presentation struct {
		XMLName xml.Name
		Slides  []struct {
			Attrs []xml.Attr `xml:",any,attr"`
		} `xml:"sldIdLst>sldId"`
	}
	if err := xml.Unmarshal(data, &presentation); err != nil || presentation.XMLName.Local != "presentation" || !officeNamespace(presentation.XMLName.Space, presentationNS, "presentationml/main") {
		return "", errors.New("无法读取 PPTX 幻灯片顺序")
	}
	base := path.Dir(main)
	rels, err := officePartRelationships(parts[path.Join(base, "_rels", path.Base(main)+".rels")])
	if err != nil {
		return "", err
	}
	slides := make(map[string]string, len(rels))
	for _, rel := range rels {
		if rel.kind("slide") {
			if _, duplicate := slides[rel.ID]; duplicate {
				return "", errors.New("PPTX 包含重复的幻灯片关系")
			}
			slides[rel.ID] = officePartPath(base, rel.Target)
		}
	}
	var out strings.Builder
	for index, slide := range presentation.Slides {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var id string
		for _, attr := range slide.Attrs {
			if attr.Name.Local == "id" && (attr.Name.Space+"/" == officeRel || attr.Name.Space+"/" == strictOfficeRel) {
				id = attr.Value
				break
			}
		}
		if id == "" || slides[id] == "" {
			return "", fmt.Errorf("PPTX 第 %d 张幻灯片缺少本机内容", index+1)
		}
		raw, err := readOfficeXML(parts[slides[id]])
		if err != nil {
			return "", err
		}
		body, err := officeBodyText(ctx, raw, false, limit-out.Len())
		if err != nil {
			return "", err
		}
		if body == "" {
			body = "本张幻灯片未提取到正文文字。"
		}
		fmt.Fprintf(&out, "第 %d 张幻灯片\n%s\n\n", index+1, body)
		if out.Len() > limit {
			return "", errOfficeTextLimit
		}
	}
	return strings.TrimSpace(out.String()), nil
}

func officeNamespace(namespace, transitional, strict string) bool {
	return namespace == transitional || namespace == "http://purl.oclc.org/ooxml/"+strict
}

func officeBodyText(ctx context.Context, data []byte, word bool, limit int) (string, error) {
	parser := xml.NewDecoder(bytes.NewReader(data))
	root, space, strict := "sld", presentationNS, "presentationml/main"
	textSpace, textStrict := drawingNS, "drawingml/main"
	if word {
		root, space, strict = "document", wordprocessingNS, "wordprocessingml/main"
		textSpace, textStrict = space, strict
	}
	var out strings.Builder
	seenRoot, inBody := false, !word
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		token, err := parser.Token()
		if err == io.EOF && seenRoot {
			return strings.TrimSpace(out.String()), nil
		}
		if err != nil {
			return "", errors.New("Office 正文 XML 无效")
		}
		switch t := token.(type) {
		case xml.StartElement:
			if !seenRoot {
				if t.Name.Local != root || !officeNamespace(t.Name.Space, space, strict) {
					return "", errors.New("Office 正文类型不正确")
				}
				seenRoot = true
				if !word {
					for _, attr := range t.Attr {
						if attr.Name.Space == "" && attr.Name.Local == "show" && (attr.Value == "0" || attr.Value == "false") {
							return "本张幻灯片已隐藏。", nil
						}
					}
				}
			}
			if !officeNamespace(t.Name.Space, textSpace, textStrict) {
				continue
			}
			if word && t.Name.Local == "body" {
				inBody = true
			}
			if !inBody {
				continue
			}
			switch t.Name.Local {
			case "del", "moveFrom":
				if err := parser.Skip(); err != nil {
					return "", errors.New("Office 正文 XML 无效")
				}
			case "t":
				var value string
				if err := parser.DecodeElement(&value, &t); err != nil {
					return "", errors.New("Office 正文 XML 无效")
				}
				out.WriteString(value)
			case "tab":
				out.WriteByte('\t')
			case "br", "cr":
				out.WriteByte('\n')
			}
		case xml.EndElement:
			if !officeNamespace(t.Name.Space, textSpace, textStrict) {
				continue
			}
			switch t.Name.Local {
			case "p":
				if inBody {
					out.WriteByte('\n')
				}
			case "body":
				if word {
					inBody = false
				}
			}
		}
		if out.Len() > limit {
			return "", errOfficeTextLimit
		}
	}
}
