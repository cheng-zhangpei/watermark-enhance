package carrier

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

const pngMagic = "\x89PNG\r\n\x1a\n"
const pngType = "wmAR"
const jpegTag = "WatermarkEnhance\x00\x01"

func pngSlot(data []byte) (metadataSlot, error) {
	if !bytes.HasPrefix(data, []byte(pngMagic)) {
		return metadataSlot{}, fmt.Errorf("invalid PNG header")
	}
	var slot metadataSlot
	for p := len(pngMagic); len(data)-p >= 12; {
		size := uint64(binary.BigEndian.Uint32(data[p:]))
		if size > uint64(len(data)-p-12) {
			break
		}
		end := p + 12 + int(size)
		kind := string(data[p+4 : p+8])
		if p == len(pngMagic) && (kind != "IHDR" || size != 13) {
			break
		}
		switch kind {
		case pngType:
			if slot.value != nil || size == 0 || size > maxMetadata || crc32.ChecksumIEEE(data[p+4:end-4]) != binary.BigEndian.Uint32(data[end-4:end]) {
				return metadataSlot{}, fmt.Errorf("invalid or duplicate PNG watermark chunk")
			}
			slot = metadataSlot{p, end, data[p+8 : end-4]}
		case "IEND":
			if size != 0 || end != len(data) {
				return metadataSlot{}, fmt.Errorf("invalid PNG ending")
			}
			if slot.value == nil {
				slot = metadataSlot{start: p, end: p}
			}
			return slot, nil
		}
		p = end
	}
	return metadataSlot{}, fmt.Errorf("invalid PNG chunks")
}

func encodePNG(raw []byte) []byte {
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(raw)))
	chunk = append(chunk, pngType...)
	chunk = append(chunk, raw...)
	return binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
}

func jpegSlot(data []byte) (metadataSlot, error) {
	if !bytes.HasPrefix(data, []byte{0xff, 0xd8}) {
		return metadataSlot{}, fmt.Errorf("invalid JPEG header")
	}
	var slot metadataSlot
	for p := 2; p+3 < len(data); {
		start := p
		if data[p] != 0xff {
			break
		}
		for p+1 < len(data) && data[p+1] == 0xff {
			p++
		}
		if p+3 >= len(data) {
			break
		}
		marker := data[p+1]
		size := int(binary.BigEndian.Uint16(data[p+2:]))
		if marker == 0 || marker == 0xd8 || marker == 0xd9 || (0xd0 <= marker && marker <= 0xd7) || size < 2 || size > len(data)-p-2 {
			break
		}
		end := p + 2 + size
		segment := data[p+4 : end]
		if marker == 0xef && bytes.HasPrefix(segment, []byte(jpegTag)) {
			raw := segment[len(jpegTag):]
			if slot.value != nil || len(raw) == 0 || len(raw) > maxMetadata {
				return metadataSlot{}, fmt.Errorf("invalid or duplicate JPEG watermark segment")
			}
			// Preserve any 0xff fill bytes preceding the replaced marker.
			slot = metadataSlot{p, end, raw}
		}
		if marker == 0xda {
			if slot.value == nil {
				slot = metadataSlot{start: start, end: start}
			}
			return slot, nil
		}
		p = end
	}
	return metadataSlot{}, fmt.Errorf("invalid JPEG segments")
}

func encodeJPEG(raw []byte) []byte {
	segment := binary.BigEndian.AppendUint16([]byte{0xff, 0xef}, uint16(len(jpegTag)+len(raw)+2))
	segment = append(segment, jpegTag...)
	return append(segment, raw...)
}
