package restapi

import (
	"net/http"
	"time"

	"go.uber.org/zap"
)

// NewServer returns an HTTP server with the timeouts and limits Mobius uses.
func NewServer(handler http.Handler, logger *zap.SugaredLogger) *http.Server {
	errorLog, _ := zap.NewStdLogAt(logger.Desugar(), zap.ErrorLevel) // ErrorLevel is supported by Zap.
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 * 1024,
		ErrorLog:          errorLog,
	}
}
