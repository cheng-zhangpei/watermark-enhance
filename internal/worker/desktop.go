package worker

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cheng-zhangpei/watermark-enhance/internal/desktop"
)

type markedDesktop struct {
	active atomic.Bool
	cancel context.CancelFunc
	done   chan struct{}
}

func (session *markedDesktop) stop() {
	session.cancel()
	<-session.done
}

func startDesktop(parent context.Context) (*markedDesktop, error) {
	ctx, cancel := context.WithCancel(parent)
	session := &markedDesktop{cancel: cancel, done: make(chan struct{})}
	started := make(chan error, 1)
	go func() {
		defer close(session.done)
		err := desktop.Run(ctx, desktopPixels, func() {
			session.active.Store(true)
			started <- nil
		})
		if session.active.Swap(false) {
			if err != nil && ctx.Err() == nil {
				log.Printf("desktop watermark stopped: %v", err)
			}
		} else {
			started <- err
		}
	}()
	select {
	case err := <-started:
		if err != nil {
			session.stop()
			return nil, err
		}
		return session, nil
	case <-ctx.Done():
		session.stop()
		return nil, ctx.Err()
	}
}

func desktopPixels(ctx context.Context, width, height int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, imagePython(), "-P", "-m", "watermark_enhance.desktop", strconv.Itoa(width), strconv.Itoa(height))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pixels, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("generate desktop pixels: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return pixels, nil
}
