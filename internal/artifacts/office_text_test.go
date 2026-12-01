package artifacts

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestOfficeBodyKeepsRunsTogetherAndSkipsRemovedText(t *testing.T) {
	data := []byte(`<w:document xmlns:w="` + wordprocessingNS + `"><w:body><w:p><w:r><w:t>Address: 192.0.</w:t></w:r><w:r><w:t>2.41</w:t></w:r></w:p><w:del><w:r><w:t>REMOVED</w:t></w:r></w:del><w:p><w:r><w:instrText>FIELD</w:instrText><w:t>Done</w:t></w:r></w:p></w:body></w:document>`)
	text, err := officeBodyText(t.Context(), data, true, 300)
	if err != nil || text != "Address: 192.0.2.41\nDone" {
		t.Fatalf("Word body = %q (%v)", text, err)
	}
	if _, err := officeBodyText(t.Context(), data, true, 8); err != errOfficeTextLimit {
		t.Fatalf("short text limit error = %v", err)
	}
}

func TestOfficeTextUsesPresentationOrderWithoutNotesOrHiddenSlides(t *testing.T) {
	parts := powerPointParts(Spec{Title: "巡检", Slides: []Slide{
		{Title: "Second", Notes: "NOTES-SECRET"},
		{Title: "First"},
		{Title: "HIDDEN-SECRET"},
	}})
	parts["ppt/presentation.xml"] = strings.Replace(parts["ppt/presentation.xml"], `id="256" r:id="rId1"/><p:sldId id="257" r:id="rId2"`, `id="257" r:id="rId2"/><p:sldId id="256" r:id="rId1"`, 1)
	parts["ppt/slides/slide3.xml"] = strings.Replace(parts["ppt/slides/slide3.xml"], "<p:sld ", `<p:sld show="0" `, 1)
	read := func() (string, error) {
		t.Helper()
		var data bytes.Buffer
		archive := zip.NewWriter(&data)
		for name, part := range parts {
			file, err := archive.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(file, part); err != nil {
				t.Fatal(err)
			}
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		return ReadOfficeText(t.Context(), bytes.NewReader(data.Bytes()), int64(data.Len()), ".pptx", 500)
	}
	text, err := read()
	if err != nil || !strings.Contains(text, "第 1 张幻灯片\nFirst") || !strings.Contains(text, "第 2 张幻灯片\nSecond") || !strings.Contains(text, "第 3 张幻灯片\n本张幻灯片已隐藏") || strings.Contains(text, "SECRET") {
		t.Fatalf("presentation order or body boundary = %q (%v)", text, err)
	}
	parts["ppt/_rels/presentation.xml.rels"] = strings.Replace(parts["ppt/_rels/presentation.xml.rels"], `Target="slides/slide2.xml"`, `Target="https://example.invalid/slide.xml" TargetMode="External"`, 1)
	if _, err := read(); err == nil {
		t.Fatal("accepted an external slide relationship")
	}
}
