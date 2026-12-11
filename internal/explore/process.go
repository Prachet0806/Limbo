package explore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

type lockedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String()
}

type child struct {
	cmd     *exec.Cmd
	log     lockedBuffer
	done    chan struct{}
	waitErr error
	url     string
}

var listenLog = regexp.MustCompile(`limbo_listen proxy=([^ ]+) admin=([^\r\n ]+)`)

const token = "limbo-explore-local"

func launch(ctx context.Context, cfg Settings, policy, prefix string, point Point, mutant string) (*child, error) {
	ch := &child{done: make(chan struct{})}
	ch.cmd = exec.CommandContext(ctx, cfg.Proxy, "-listen", "127.0.0.1:0", "-admin-listen", "127.0.0.1:0",
		"-config", policy, "-redis", cfg.Redis, "-namespace", prefix)
	armed := ""
	if point.Name != "" {
		armed = fmt.Sprintf("%s:exit:%d", point.Name, point.Hit)
	}
	ch.cmd.Env = append(os.Environ(),
		"LIMBO_ADMIN_TOKEN="+token,
		"LIMBO_BODY_KEY=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"LIMBO_FAILPOINT="+armed, "LIMBO_MUTANT="+mutant)
	ch.cmd.Stdout, ch.cmd.Stderr = &ch.log, &ch.log
	if err := ch.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		ch.waitErr = ch.cmd.Wait()
		close(ch.done)
	}()
	startup, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	httpClient := &http.Client{Timeout: 250 * time.Millisecond}
	for startup.Err() == nil {
		match := listenLog.FindStringSubmatch(ch.log.String())
		if len(match) == 3 {
			ch.url = "http://" + match[1]
			req, _ := http.NewRequestWithContext(startup, http.MethodGet, "http://"+match[2]+"/v1/operations?limit=1", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := httpClient.Do(req)
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return ch, nil
				}
			}
		}
		select {
		case <-ch.done:
			// A restarted worker may hit its point before the readiness request.
			if point.Name != "" && ch.crashed(point) == nil {
				return ch, nil
			}
			return nil, fmt.Errorf("proxy exited during startup: %v: %s", ch.waitErr, ch.log.String())
		case <-startup.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
	ch.stop()
	return nil, fmt.Errorf("proxy readiness timed out: %s", ch.log.String())
}

func (ch *child) stop() {
	select {
	case <-ch.done:
	default:
		_ = ch.cmd.Process.Kill()
		<-ch.done
	}
}

func (ch *child) crashed(point Point) error {
	var exit *exec.ExitError
	marker := fmt.Sprintf("limbo_failpoint %s %d", point.Name, point.Hit)
	if errors.As(ch.waitErr, &exit) && exit.ExitCode() == 137 && strings.Contains(ch.log.String(), marker+"\n") {
		return nil
	}
	return fmt.Errorf("expected %s and exit 137, got %v: %s", marker, ch.waitErr, ch.log.String())
}
