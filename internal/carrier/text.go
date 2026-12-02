package carrier

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

const textStart = "\u2060\u2060\u2064\u2061\u2060"
const textEnd = "\u2060\u2061\u2064\u2060\u2060"
const textDigit = '\u2061'

func textSlot(data []byte) (metadataSlot, error) {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return metadataSlot{}, fmt.Errorf("TXT must use UTF-8 text")
	}
	start := bytes.LastIndex(data, []byte(textStart))
	if start < 0 {
		return metadataSlot{start: len(data), end: len(data)}, nil
	}
	code := data[start+len(textStart):]
	if !bytes.HasSuffix(code, []byte(textEnd)) {
		return metadataSlot{}, fmt.Errorf("unterminated TXT watermark")
	}
	code = code[:len(code)-len(textEnd)]
	if len(code) == 0 || len(code) > maxMetadata*12 || len(code)%12 != 0 {
		return metadataSlot{}, fmt.Errorf("invalid TXT watermark length")
	}
	raw := make([]byte, 0, len(code)/12)
	var value byte
	count := 0
	for _, r := range string(code) {
		if r < textDigit || r > textDigit+3 {
			return metadataSlot{}, fmt.Errorf("invalid TXT watermark character")
		}
		value = value<<2 | byte(r-textDigit)
		count++
		if count%4 == 0 {
			raw = append(raw, value)
		}
	}
	return metadataSlot{start: start, end: len(data), value: raw}, nil
}

func encodeText(raw []byte) []byte {
	var out strings.Builder
	out.Grow(len(raw)*12 + len(textStart) + len(textEnd))
	out.WriteString(textStart)
	for _, b := range raw {
		for _, shift := range []uint{6, 4, 2, 0} {
			out.WriteRune(textDigit + rune(b>>shift&3))
		}
	}
	out.WriteString(textEnd)
	return []byte(out.String())
}
