package runner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"

	"github.com/soumajitgh/mobius/server/internal/opencode"
)

const buildInput = "/run/mobius-input/"
const buildHome = "/var/lib/mobius-builder"

func Builder(ctx context.Context, action string) error {
	password, err := os.ReadFile(buildInput + "password")
	if err != nil {
		return err
	}
	client := opencode.Client{Origin: "http://127.0.0.1:4096", Password: string(password)}
	switch action {
	case "builder-serve":
		key, err := os.ReadFile(buildInput + "key")
		if err != nil {
			return err
		}
		buildCtx, stop := context.WithCancel(ctx)
		defer stop()
		cmd := exec.CommandContext(buildCtx, "/usr/local/bin/opencode", "serve", "--hostname", "127.0.0.1", "--port", "4096")
		cmd.Dir = "/workspace"
		cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + buildHome, "OPENCODE_CONFIG=" + buildInput + "opencode.json", "MOBIUS_MODEL_KEY=" + string(key), "OPENCODE_SERVER_PASSWORD=" + string(password)}
		listener, err := net.Listen("tcp", "127.0.0.1:8081")
		if err != nil {
			return err
		}
		defer listener.Close()
		if err = cmd.Start(); err != nil {
			return err
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait(); stop() }()
		serveErr := serve(buildCtx, listener)
		stop()
		return errors.Join(serveErr, <-done)
	case "builder-health":
		return client.Health(ctx)
	case "builder-turn", "builder-abort":
		sessionFile := buildHome + "/session-id"
		id, err := os.ReadFile(sessionFile)
		if errors.Is(err, os.ErrNotExist) && action == "builder-turn" {
			provider, err := os.ReadFile(buildInput + "provider")
			if err != nil {
				return err
			}
			model, err := os.ReadFile(buildInput + "model")
			if err != nil {
				return err
			}
			session, err := client.CreateSession(ctx, "mobius-builder", string(provider), string(model))
			if err != nil {
				return err
			}
			id = []byte(session)
			if err := os.WriteFile(sessionFile, id, 0600); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if action == "builder-abort" {
			return client.AbortSession(ctx, string(id))
		}
		prompt, err := os.ReadFile(buildInput + "prompt")
		if err != nil {
			return err
		}
		if err := client.SendPrompt(ctx, string(id), string(prompt)); err != nil {
			return err
		}
		if err := client.Wait(ctx, string(id)); err != nil {
			return err
		}
		reply, err := client.LastReply(ctx, string(id))
		if err == nil {
			_, err = fmt.Fprint(os.Stdout, reply)
		}
		return err
	}
	return errors.New("unknown builder operation")
}
