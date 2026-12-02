// Package carrier reads and writes non-rendered watermark metadata.
package carrier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxFile = 128 * 1024 * 1024
const maxMetadata = 40 * 1024

type Mark struct {
	Version int      `json:"v"`
	Source  string   `json:"source,omitempty"`
	Hops    []string `json:"flow,omitempty"`
}

type File struct {
	format string
	data   []byte
	Mark   Mark
}

type metadataSlot struct {
	start, end int
	value      []byte
}

func formatOf(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".jpeg" {
		return ".jpg"
	}
	return ext
}

func Load(ctx context.Context, path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFile {
		return nil, fmt.Errorf("input must be a regular file no larger than 128 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFile {
		return nil, fmt.Errorf("input exceeds 128 MiB")
	}
	file := &File{format: formatOf(path), data: data, Mark: Mark{Version: 1}}
	var raw []byte
	if file.format == ".pdf" {
		raw, err = readPDF(ctx, data)
	} else {
		var slot metadataSlot
		slot, err = findSlot(file.format, data)
		raw = slot.value
	}
	if err != nil {
		return nil, err
	}
	if raw != nil && (len(raw) > maxMetadata || json.Unmarshal(raw, &file.Mark) != nil || file.Mark.Version != 1 ||
		(file.Mark.Source == "" && len(file.Mark.Hops) == 0)) {
		return nil, fmt.Errorf("invalid watermark metadata")
	}
	return file, nil
}

func (f *File) Save(ctx context.Context, output string) error {
	if formatOf(output) != f.format {
		return fmt.Errorf("input and output must use the same format")
	}
	if _, err := os.Lstat(output); err == nil {
		return fmt.Errorf("output already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	raw, err := json.Marshal(f.Mark)
	if err != nil || len(raw) > maxMetadata {
		return fmt.Errorf("watermark metadata exceeds capacity")
	}
	temp, err := os.CreateTemp(filepath.Dir(output), ".watermark-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	var writeErr error
	if f.format == ".pdf" {
		writeErr = writePDF(ctx, f.data, raw, temp)
	} else {
		writeErr = writeAtSlot(f.format, f.data, raw, temp)
	}
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Publish the completed file at a new path without overwriting anything.
	return os.Link(temp.Name(), output)
}

func findSlot(format string, data []byte) (metadataSlot, error) {
	switch format {
	case ".txt":
		return textSlot(data)
	case ".docx", ".pptx", ".xlsx":
		return officeSlot(format, data)
	case ".png":
		return pngSlot(data)
	case ".jpg":
		return jpegSlot(data)
	default:
		return metadataSlot{}, fmt.Errorf("unsupported format %q: use PDF, DOCX, PPTX, XLSX, UTF-8 TXT, PNG or JPEG", format)
	}
}

func writeAtSlot(format string, data, raw []byte, w io.Writer) error {
	slot, err := findSlot(format, data)
	if err != nil {
		return err
	}
	var segment []byte
	switch format {
	case ".txt":
		segment = encodeText(raw)
	case ".docx", ".pptx", ".xlsx":
		segment, err = encodeOffice(data[slot.start:slot.end], raw)
	case ".png":
		segment = encodePNG(raw)
	case ".jpg":
		segment = encodeJPEG(raw)
	}
	if err != nil {
		return err
	}
	for _, part := range [][]byte{data[:slot.start], segment, data[slot.end:]} {
		if _, err := w.Write(part); err != nil {
			return err
		}
	}
	return nil
}
