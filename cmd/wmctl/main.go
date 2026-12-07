package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/cheng-zhangpei/watermark-enhance/internal/ipc"
	"github.com/cheng-zhangpei/watermark-enhance/internal/worker"
)

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println("Usage: wmctl {start|status|stop} [all|image|file|flow] | wmctl page")
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	root, err := ipc.RuntimeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "wmctl:", err)
		return 2
	}
	if len(args) == 1 && args[0] == "page" {
		info := ipc.Status(root, "image")
		if info.PageURL == "" {
			fmt.Fprintln(os.Stderr, "wmctl: start the image service with WATERMARK_PAGE_REFERENCE to enable the page")
			return 2
		}
		fmt.Println(info.PageURL)
		return 0
	}
	if len(args) == 2 && args[0] == "service-run" {
		if err := worker.Run(root, args[1]); err != nil {
			fmt.Fprintln(os.Stderr, "wmctl:", err)
			return 2
		}
		return 0
	}
	action := args[0]
	if len(args) > 2 || (action != "start" && action != "status" && action != "stop") {
		fmt.Fprintln(os.Stderr, "Usage: wmctl {start|status|stop} [all|image|file|flow] | wmctl page")
		return 2
	}
	services := ipc.Services[:]
	if len(args) == 2 && args[1] != "all" {
		if !ipc.ValidService(args[1]) {
			fmt.Fprintln(os.Stderr, "wmctl: unknown service", args[1])
			return 2
		}
		services = []string{args[1]}
	}
	rows := make([]ipc.Health, 0, len(services))
	exit := 0
	for _, service := range services {
		var info ipc.Health
		var err error
		switch action {
		case "start":
			info, err = ipc.Start(root, service)
		case "stop":
			info, err = ipc.Stop(root, service)
		case "status":
			info = ipc.Status(root, service)
		}
		if err != nil {
			info = ipc.Health{Service: service, Status: "error", Error: err.Error()}
			exit = 2
		}
		rows = append(rows, info)
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"services": rows})
	return exit
}
