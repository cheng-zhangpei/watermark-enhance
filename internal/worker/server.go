package worker

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"time"

	"github.com/cheng-zhangpei/watermark-enhance/internal/ipc"
	"github.com/cheng-zhangpei/watermark-enhance/internal/platform"
)

func Run(root, service string) error {
	if !ipc.ValidService(service) {
		return fmt.Errorf("unknown service %q", service)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(root, service+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := platform.Lock(lock); err != nil {
		return fmt.Errorf("could not acquire %s worker lock: %w", service, err)
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort(ipc.Host, "0"))
	if err != nil {
		return err
	}
	defer listener.Close()
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	shutdown := make(chan struct{})
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	port := listener.Addr().(*net.TCPAddr).Port
	var page *markedPage
	var desktop *markedDesktop
	if service == "image" {
		page, err = preparePage(ctx, root, port)
		if err != nil {
			return fmt.Errorf("prepare watermarked page: %w", err)
		}
		if os.Getenv("WATERMARK_DESKTOP_ID") != "" {
			desktop, err = startDesktop(ctx)
			if err != nil {
				return fmt.Errorf("start desktop watermark: %w", err)
			}
			defer desktop.stop()
		}
	}
	server := &http.Server{
		Handler:           routes(service, token, shutdown, page, desktop),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      120 * time.Second,
		MaxHeaderBytes:    8 * 1024,
	}
	path := ipc.StatePath(root, service)
	if err := saveState(path, ipc.State{Port: port, Token: token}); err != nil {
		return err
	}
	defer os.Remove(path)
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	select {
	case err := <-stopped:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-shutdown:
	case <-ctx.Done():
	}
	if desktop != nil {
		desktop.stop()
	}
	// Let any active, bounded image job complete before removing the state.
	drain, end := context.WithTimeout(context.Background(), 115*time.Second)
	defer end()
	return server.Shutdown(drain)
}

func saveState(path string, state ipc.State) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(state)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func routes(service, token string, shutdown chan struct{}, page *markedPage, desktop *markedDesktop) http.Handler {
	mux := http.NewServeMux()
	// Check methods explicitly so the local protocol works even when the
	// service inherits GODEBUG=httpmuxgo121=1 from the host.
	route := func(method, path string, handler http.HandlerFunc) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != method {
				w.Header().Set("Allow", method)
				writeJSON(w, http.StatusMethodNotAllowed, ipc.Failure{Code: "invalid_method", Error: "method not allowed"})
				return
			}
			handler(w, r)
		})
	}
	var once sync.Once
	var operation sync.Mutex
	mode := "metadata"
	if service == "image" {
		mode = "prototype"
	}
	route(http.MethodGet, "/health", func(w http.ResponseWriter, r *http.Request) {
		info := ipc.Health{Service: service, Status: "running", PID: os.Getpid(), Mode: mode, Implementation: "go"}
		if page != nil {
			info.PageURL = page.url
		}
		if desktop != nil {
			info.Desktop = "inactive"
			if desktop.active.Load() {
				info.Desktop = "active"
			}
		}
		writeJSON(w, http.StatusOK, info)
	})
	route(http.MethodPost, "/shutdown", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "stopping"})
		once.Do(func() { close(shutdown) })
	})
	route(http.MethodPost, "/command", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, ipc.MaxMessage)
		var command ipc.Command
		decoder := json.NewDecoder(r.Body)
		if decoder.Decode(&command) != nil || decoder.Decode(new(any)) != io.EOF ||
			(command.Action != "embed" && command.Action != "extract") || len(command.Payload) == 0 || command.Payload[0] != '{' {
			writeJSON(w, http.StatusBadRequest, ipc.Failure{Code: "invalid_command", Error: "invalid command"})
			return
		}
		select {
		case <-shutdown:
			writeJSON(w, http.StatusServiceUnavailable, ipc.Failure{Code: "busy", Error: "service is stopping"})
			return
		default:
		}
		if !operation.TryLock() {
			writeJSON(w, http.StatusServiceUnavailable, ipc.Failure{Code: "busy", Error: "service is busy"})
			return
		}
		defer operation.Unlock()
		status, result := dispatch(r.Context(), service, command)
		writeJSON(w, status, result)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if page != nil && (r.URL.Path == page.path || r.URL.Path == page.path+"image.png") {
			page.serve(w, r)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			writeJSON(w, http.StatusUnauthorized, ipc.Failure{Code: "unauthorized", Error: "unauthorized"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
