//go:build !linux || !cgo || !desktop_x11

package desktop

import (
	"context"
	"errors"
)

func Run(context.Context, func(context.Context, int, int) ([]byte, error), func()) error {
	return errors.New("desktop watermark requires a Linux build with CGO_ENABLED=1 and -tags desktop_x11")
}
