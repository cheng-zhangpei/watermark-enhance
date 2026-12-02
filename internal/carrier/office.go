package carrier

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
)

const officeMarker = "\n--watermark-enhance:v1--\n"

func officeSlot(format string, data []byte) (metadataSlot, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return metadataSlot{}, fmt.Errorf("invalid Office package: %w", err)
	}
	main := map[string]string{".docx": "word/document.xml", ".pptx": "ppt/presentation.xml", ".xlsx": "xl/workbook.xml"}[format]
	var hasTypes, hasMain bool
	for _, part := range reader.File {
		switch part.Name {
		case "[Content_Types].xml":
			hasTypes = true
		case main:
			hasMain = true
		}
	}
	if !hasTypes || !hasMain {
		return metadataSlot{}, fmt.Errorf("package does not match %s", format)
	}
	start := len(data) - len(reader.Comment) - 2
	if start < 20 || !bytes.Equal(data[start-20:start-16], []byte("PK\x05\x06")) || int(binary.LittleEndian.Uint16(data[start:start+2])) != len(reader.Comment) {
		return metadataSlot{}, fmt.Errorf("unsupported Office ZIP end record")
	}
	slot := metadataSlot{start: start, end: len(data)}
	if _, encoded, ok := strings.Cut(reader.Comment, officeMarker); ok {
		slot.value, err = decodeBase64(encoded)
		if err != nil {
			return metadataSlot{}, fmt.Errorf("invalid Office watermark metadata: %w", err)
		}
	}
	return slot, nil
}

func decodeBase64(encoded string) ([]byte, error) {
	if len(encoded) == 0 || len(encoded) > base64.RawURLEncoding.EncodedLen(maxMetadata) {
		return nil, fmt.Errorf("invalid metadata length")
	}
	return base64.RawURLEncoding.Strict().DecodeString(encoded)
}

func encodeOffice(old, raw []byte) ([]byte, error) {
	comment, _, _ := strings.Cut(string(old[2:]), officeMarker)
	comment += officeMarker + base64.RawURLEncoding.EncodeToString(raw)
	if len(comment) > 65535 {
		return nil, fmt.Errorf("Office ZIP comment capacity exceeded")
	}
	return append(binary.LittleEndian.AppendUint16(nil, uint16(len(comment))), comment...), nil
}
