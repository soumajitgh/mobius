package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// outputMaxBytes bounds the browser tools' saved snapshots and screenshots;
// Playwright MCP evicts the oldest files past it.
const outputMaxBytes = 64 << 20

// RunMCP serves the browser tools on stdin and stdout until the harness
// closes them, and returns the tools' exit code. It runs Playwright MCP
// against a local proxy: the first connection through it asks the session
// host to start the browser, so a session that never browses never starts
// one.
func RunMCP(ctx context.Context, dir Dir) (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 1, err
	}
	defer ln.Close()
	go proxy(ctx, ln, dir)

	endpoint := "http://" + ln.Addr().String()
	cmd := exec.CommandContext(ctx, nodePath, mcpEntry,
		"--cdp-endpoint", endpoint,
		// Snapshots and screenshots stay in session state, out of the
		// repository.
		"--output-dir", dir.output(),
		"--output-max-size", strconv.Itoa(outputMaxBytes),
		"--file-paths", "absolute",
	)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		return 1, fmt.Errorf("start the browser tools: %w", err)
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	go func() {
		for sig := range signals {
			_ = cmd.Process.Signal(sig)
		}
	}()
	err = cmd.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

// proxy forwards each connection to the browser's DevTools endpoint, asking
// the session host to start the browser first.
func proxy(ctx context.Context, ln net.Listener, dir Dir) {
	for {
		client, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer client.Close()
			origin, err := ensure(ctx, dir)
			if err != nil {
				refuse(client, err)
				return
			}
			u, err := url.Parse(origin)
			if err != nil {
				return
			}
			upstream, err := net.DialTimeout("tcp", u.Host, 5*time.Second)
			if err != nil {
				refuse(client, err)
				return
			}
			defer upstream.Close()
			splice(client, upstream)
		}()
	}
}

// ensure asks the session host for the browser's endpoint over its control
// socket.
func ensure(ctx context.Context, dir Dir) (string, error) {
	var d net.Dialer
	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := d.DialContext(dialCtx, "unix", dir.socket())
	if err != nil {
		return "", errors.New("the session's browser is unavailable: the session host is not running")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))
	if _, err := io.WriteString(conn, ensureRequest+"\n"); err != nil {
		return "", err
	}
	var reply controlReply
	if err := json.NewDecoder(bufio.NewReader(io.LimitReader(conn, 64<<10))).Decode(&reply); err != nil {
		return "", fmt.Errorf("the session host did not answer: %w", err)
	}
	if reply.Error != "" {
		return "", errors.New(reply.Error)
	}
	return reply.Endpoint, nil
}

// refuse answers an HTTP request the proxy cannot serve, so Playwright
// reports why instead of a dropped connection.
func refuse(conn net.Conn, err error) {
	body := err.Error() + "\n"
	_, _ = fmt.Fprintf(conn, "HTTP/1.1 503 Service Unavailable\r\nContent-Type: text/plain\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
}

// splice copies both ways until either side closes.
func splice(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if tcp, ok := dst.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
	}
	go pipe(a, b)
	go pipe(b, a)
	wg.Wait()
}
