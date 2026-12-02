package worker

import (
	"context"

	"github.com/cheng-zhangpei/watermark-enhance/internal/ipc"
)

func dispatch(ctx context.Context, service string, command ipc.Command) (int, any) {
	switch service {
	case "image":
		return handleImage(ctx, command)
	case "file":
		return handleFile(ctx, command)
	default:
		return handleFlow(ctx, command)
	}
}
