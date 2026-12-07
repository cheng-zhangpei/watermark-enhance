package worker

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/cheng-zhangpei/watermark-enhance/internal/ipc"
)

const maxPageImage = 32 << 20

type markedPage struct {
	path string
	url  string
	png  []byte
}

func preparePage(ctx context.Context, root string, port int) (*markedPage, error) {
	reference := os.Getenv("WATERMARK_PAGE_REFERENCE")
	if reference == "" {
		return nil, nil
	}
	original, err := filepath.Abs(reference)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(original)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxPageImage {
		return nil, fmt.Errorf("page reference must be a regular image no larger than 32 MiB")
	}
	sourceID := os.Getenv("WATERMARK_PAGE_ID")
	if sourceID == "" {
		return nil, fmt.Errorf("set WATERMARK_PAGE_ID to the page's candidate ID")
	}
	strength := 3.0
	if value := os.Getenv("WATERMARK_PAGE_STRENGTH"); value != "" {
		strength, err = strconv.ParseFloat(value, 64)
		if err != nil || !(strength > 0 && strength <= 16) {
			return nil, fmt.Errorf("WATERMARK_PAGE_STRENGTH must be in (0, 16]")
		}
	}
	work, err := os.MkdirTemp(root, "page-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	output := filepath.Join(work, "image.png")
	command, err := json.Marshal(imageRequest{Original: original, Output: output, SourceID: sourceID, Strength: strength})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()
	code, response := handleImage(ctx, ipc.Command{Action: "embed", Payload: command})
	if code != http.StatusOK {
		return nil, fmt.Errorf("image embedding failed: %v", response)
	}
	file, err := os.Open(output)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	png, err := io.ReadAll(io.LimitReader(file, maxPageImage+1))
	if err != nil {
		return nil, err
	}
	if len(png) > maxPageImage {
		return nil, fmt.Errorf("marked PNG exceeds 32 MiB")
	}
	var nonce [24]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	path := "/page/" + base64.RawURLEncoding.EncodeToString(nonce[:]) + "/"
	return &markedPage{path: path, url: fmt.Sprintf("http://%s:%d%s", ipc.Host, port, path), png: png}, nil
}

func (page *markedPage) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	if r.URL.Path == page.path+"image.png" {
		w.Header().Set("Content-Type", "image/png")
		http.ServeContent(w, r, "image.png", time.Time{}, bytes.NewReader(page.png))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, pageHTML)
	}
}

const pageHTML = `<!doctype html>
<html lang="zh-CN"><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>水印工作区</title>
<style>
*{box-sizing:border-box}body{font:16px system-ui,sans-serif;margin:0;padding:16px;color:#172437;background:#edf1f6}
header{display:flex;align-items:center;gap:16px;flex-wrap:wrap;margin:0 auto 12px;max-width:1440px}
h1{font-size:20px;margin:0 auto 0 0}label{cursor:pointer}img{display:block;width:auto;max-width:100%;height:auto}
.image{overflow:auto;background:white;border:1px solid #d2dbe7;max-width:1440px;margin:8px auto 0}
#native:checked ~ .image img{max-width:none}a{color:#174b88}
</style>
<header><h1>水印工作区</h1><a href="image.png" download="watermarked.png">保存当前图像</a></header>
<input id="native" type="checkbox"><label for="native">按原始尺寸查看</label>
<main class="image"><img src="image.png" alt="已嵌入水印的内容"></main></html>`
