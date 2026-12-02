package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/JoelTeoGom/ledger/transfer-service/internal/ports"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 15 * time.Second
	idleTimeout       = 60 * time.Second
)

type Options struct {
	Address        string
	ServiceName    string
	ServiceVersion string
}

type Server struct {
	serviceName     string
	serviceVersion  string
	transferService ports.TransferService
	httpServer      *http.Server
}

// handlerFunc returns its error so the status mapping lives only in writeError.
type handlerFunc func(w http.ResponseWriter, r *http.Request) error

func NewServer(options Options, transferService ports.TransferService) *Server {
	server := &Server{
		serviceName:     options.ServiceName,
		serviceVersion:  options.ServiceVersion,
		transferService: transferService,
	}
	server.httpServer = &http.Server{
		Addr:              options.Address,
		Handler:           server.routes(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	return server
}

func (s *Server) Start() error {
	return s.httpServer.ListenAndServe()
}

// Shutdown stops accepting connections and waits for in-flight requests until ctx expires.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", s.health)

	mux.Handle("POST /transfers", handle(s.createTransfer))
	mux.Handle("GET /transfers/{id}", handle(s.getTransfer))
	mux.Handle("GET /accounts/{id}/movements", handle(s.listMovements))

	return mux
}

func handle(handler handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := handler(w, r); err != nil {
			writeError(w, r, err)
		}
	})
}
