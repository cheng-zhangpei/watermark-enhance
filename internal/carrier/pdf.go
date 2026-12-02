package carrier

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

const pdfProperty = "WatermarkEnhance"

func init() { api.DisableConfigDir() }

func readPDF(ctx context.Context, data []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	properties, err := api.Properties(bytes.NewReader(data), nil)
	if err != nil {
		return nil, err
	}
	if value, exists := properties[pdfProperty]; exists {
		return decodeBase64(value)
	}
	return nil, nil
}

func writePDF(ctx context.Context, data, raw []byte, w io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	config := model.NewDefaultConfiguration()
	config.Cmd = model.ADDPROPERTIES
	pdf, err := api.ReadValidateAndOptimize(bytes.NewReader(data), config)
	if err != nil {
		return err
	}
	if pdf.SignatureExist || pdf.AppendOnly || len(pdf.Signatures) > 0 {
		return fmt.Errorf("watermarking a signed PDF would invalidate its signatures; use an unsigned copy")
	}
	if err := pdfcpu.PropertiesAdd(pdf, map[string]string{pdfProperty: base64.RawURLEncoding.EncodeToString(raw)}); err != nil {
		return err
	}
	return api.Write(pdf, w, config)
}
