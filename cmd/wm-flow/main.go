package main

import (
	"os"

	"github.com/cheng-zhangpei/watermark-enhance/internal/objectcli"
)

func main() { os.Exit(objectcli.Run("flow", os.Args[1:], os.Stdout, os.Stderr)) }
