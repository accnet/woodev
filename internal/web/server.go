package web

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"time"

	webassets "github.com/accnet/woodev/web"
)

// Server wraps the localhost-only HTTP panel server with ADR-013 middleware and graceful shutdown.
type Server struct {
	Port     int
	Security *Security
	Mux      *http.ServeMux
	HTTP     *http.Server
	logger   *slog.Logger
}

// NewServer constructs a panel HTTP server bound strictly to 127.0.0.1:<port>.
func NewServer(port int, bootstrapToken string, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	sec := NewSecurity(SecurityConfig{
		Port:           port,
		BootstrapToken: bootstrapToken,
		Logger:         logger,
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth", sec.HandleBootstrapAuth)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	assetsSub, _ := fs.Sub(webassets.Assets, "assets")
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(assetsSub))))

	srv := &http.Server{
		Addr:              fmt.Sprintf("127.0.0.1:%d", port),
		Handler:           sec.Wrap(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return &Server{
		Port:     port,
		Security: sec,
		Mux:      mux,
		HTTP:     srv,
		logger:   logger,
	}
}

// ListenAndServe binds 127.0.0.1:<port> and serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.HTTP.Addr)
	if err != nil {
		return err
	}
	errCh := make(chan error, 1)
	go func() {
		if err := s.HTTP.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return s.HTTP.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}
