package objectcli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"github.com/cheng-zhangpei/watermark-enhance/internal/ipc"
)

func Run(service string, args []string, stdout, stderr io.Writer) int {
	name := "wm-" + service
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(stdout, usage(service))
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	command, err := parse(service, args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(stderr, name+":", err)
		return 2
	}
	root, err := ipc.RuntimeDir()
	if err == nil {
		var status int
		var data []byte
		status, data, err = ipc.Call(root, service, "/command", command, 120*time.Second)
		if err == nil {
			if status == http.StatusOK {
				_, _ = stdout.Write(data)
				var result struct{ Status string }
				if json.Unmarshal(data, &result) == nil && result.Status == "rejected" {
					return 1
				}
				return 0
			}
			_, _ = stderr.Write(data)
			return 2
		}
	}
	fmt.Fprintf(stderr, "%s: %v (check wmctl status %s)\n", name, err, service)
	return 2
}

func usage(service string) string {
	if service == "flow" {
		return "Usage: wm-flow embed --from A --to B [--id ID] input output | wm-flow extract input"
	}
	return "Usage: wm-file embed --id ID input output | wm-file extract input"
}

func parse(service string, args []string, stderr io.Writer) (ipc.Command, error) {
	action := args[0]
	flags := flag.NewFlagSet("wm-"+service+" "+action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	var id, from, to string
	var count int
	switch action {
	case "embed":
		flags.StringVar(&id, "id", "", "source or trace ID (before the paths)")
		if service == "flow" {
			flags.StringVar(&from, "from", "", "sending node")
			flags.StringVar(&to, "to", "", "receiving node")
		}
		count = 2
	case "extract":
		count = 1
	default:
		return ipc.Command{}, fmt.Errorf("expected embed or extract")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return ipc.Command{}, err
	}
	if flags.NArg() != count || (action == "embed" && ((service == "file" && id == "") || (service == "flow" && (from == "" || to == "")))) {
		return ipc.Command{}, errors.New(usage(service))
	}
	input, err := filepath.Abs(flags.Arg(0))
	if err != nil {
		return ipc.Command{}, err
	}
	payload := map[string]string{"input": input}
	if action == "embed" {
		output, err := filepath.Abs(flags.Arg(1))
		if err != nil {
			return ipc.Command{}, err
		}
		payload["source_id"], payload["output"] = id, output
		if service == "flow" {
			payload["from"], payload["to"] = from, to
		}
	}
	body, err := json.Marshal(payload)
	return ipc.Command{Action: action, Payload: body}, err
}
