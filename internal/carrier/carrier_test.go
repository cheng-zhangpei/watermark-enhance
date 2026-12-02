package carrier

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCarrierRoundTrip(t *testing.T) {
	ctx := context.Background()
	formats := []string{".pdf", ".docx", ".pptx", ".xlsx", ".txt", ".png", ".jpg"}
	for _, format := range formats {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(dir, "input"+format)
			marked := filepath.Join(dir, "marked"+format)
			updated := filepath.Join(dir, "updated"+format)
			original := fixture(t, format)
			if err := os.WriteFile(input, original, 0600); err != nil {
				t.Fatal(err)
			}
			file, err := Load(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			if file.Mark.Source != "" || len(file.Mark.Hops) != 0 {
				t.Fatal("unmarked fixture was detected as marked")
			}
			file.Mark.Source = "wm1.fixture"
			if err := file.Save(ctx, marked); err != nil {
				t.Fatal(err)
			}
			if err := file.Save(ctx, input); err == nil {
				t.Fatal("input overwrite was allowed")
			}
			file, err = Load(ctx, marked)
			if err != nil || file.Mark.Source != "wm1.fixture" {
				t.Fatalf("could not extract source metadata: %v", err)
			}
			file.Mark.Hops = []string{"wm1.first", "wm1.second"}
			if err := file.Save(ctx, updated); err != nil {
				t.Fatal(err)
			}
			got, err := Load(ctx, updated)
			if err != nil || !reflect.DeepEqual(got.Mark, file.Mark) {
				t.Fatalf("did not recover the appended metadata: %v", err)
			}
			if format != ".pdf" {
				assertContentPreserved(t, format, original, got.data)
			}
		})
	}
}

func assertContentPreserved(t *testing.T, format string, source, marked []byte) {
	t.Helper()
	before, err := findSlot(format, source)
	if err != nil {
		t.Fatal(err)
	}
	after, err := findSlot(format, marked)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(source[:before.start], marked[:after.start]) || !bytes.Equal(source[before.end:], marked[after.end:]) {
		t.Fatal("carrier bytes outside the metadata slot changed")
	}
	if format == ".png" {
		_, err = png.Decode(bytes.NewReader(marked))
	} else if format == ".jpg" {
		_, err = jpeg.Decode(bytes.NewReader(marked))
	}
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T, format string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	var err error
	switch format {
	case ".pdf":
		return pdfFixture()
	case ".txt":
		return []byte("原始正文\r\n第二行\r\n")
	case ".png":
		err = png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 10, 10)))
	case ".jpg":
		err = jpeg.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 10, 10)), nil)
	default:
		archive := zip.NewWriter(&buffer)
		main := map[string]string{".docx": "word/document.xml", ".pptx": "ppt/presentation.xml", ".xlsx": "xl/workbook.xml"}[format]
		for _, name := range []string{"[Content_Types].xml", main} {
			writer, err := archive.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fmt.Fprint(writer, "<fixture/>"); err != nil {
				t.Fatal(err)
			}
		}
		if err := archive.SetComment("original comment"); err != nil {
			t.Fatal(err)
		}
		err = archive.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func pdfFixture() []byte {
	var buffer bytes.Buffer
	buffer.WriteString("%PDF-1.4\n")
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> /Contents 4 0 R >>",
		"<< /Length 4 >>\nstream\nq Q\nendstream",
	}
	offsets := make([]int, 0, len(objects))
	for i, value := range objects {
		offsets = append(offsets, buffer.Len())
		fmt.Fprintf(&buffer, "%d 0 obj\n%s\nendobj\n", i+1, value)
	}
	xref := buffer.Len()
	fmt.Fprintf(&buffer, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&buffer, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buffer, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return buffer.Bytes()
}
