package main

import (
	"os"

	"github.com/cheng-zhangpei/watermark-enhance/internal/cryptocli"
)

func main() {
	os.Exit(cryptocli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
