// Package agent defines the Runner's coding-agent boundary.
package agent

import (
	"context"
	"errors"

	"github.com/soumajitgh/mobius/server/runner/protocol"
)

var (
	ErrConflict    = errors.New("conflicting agent operation")
	ErrInvalid     = errors.New("invalid agent request")
	ErrUnavailable = errors.New("agent unavailable")
	ErrNotFound    = errors.New("turn not found")
	ErrProtocol    = errors.New("agent protocol failed")
	ErrModelPolicy = errors.New("agent did not select the approved model")
	ErrRejected    = errors.New("agent explicitly rejected the request")
)

type Update struct {
	Kind      string
	SessionID string
	Text      string
	ToolID    string
	ToolKind  string
	Status    string
	Used      uint64
	Size      uint64
}

type Adapter interface {
	Initialize(context.Context) (protocol.Capabilities, error)
	CreateSession(context.Context) (protocol.Session, error)
	ResumeSession(context.Context, string) (protocol.Session, error)
	Prompt(context.Context, string, []protocol.Content, func()) (string, error)
	Cancel(context.Context, string) error
	Done() <-chan struct{}
	Shutdown(context.Context) error
}

type Factory func(context.Context, func(Update)) (Adapter, error)
