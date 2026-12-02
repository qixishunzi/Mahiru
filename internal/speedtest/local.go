package speedtest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
)

// PanelSource is the "server" that stands for the panel itself (测速来源:
// 主控本机). Its results are stored without a server.
const PanelSource = "panel"

func resultServer(sid string) string {
	if sid == PanelSource {
		return ""
	}
	return sid
}

// localRunner tests nodes from the panel's own network. The panel does not
// carry a proxy core; it runs the agent binary it ships for installs
// (`mahiru-agent proxy-test`), one test at a time so downloads do not share
// the line.
type localRunner struct {
	m     *module
	queue chan localJob
	mu    sync.Mutex
	count map[string]int // queued or running jobs per speed test run
}

type localJob struct {
	stID   string
	params map[string]any
}

func newLocalRunner(m *module) *localRunner {
	return &localRunner{m: m, queue: make(chan localJob, 1000), count: map[string]int{}}
}

// binary is the bundled agent for this machine.
func (l *localRunner) binary() string {
	return filepath.Join(l.m.d.Cfg.Agent.BinaryDir, "mahiru-agent-linux-"+runtime.GOARCH)
}

// available says whether the panel can test by itself, and why not.
func (l *localRunner) available() (bool, string) {
	if runtime.GOOS != "linux" {
		return false, "the panel itself can test nodes only on Linux"
	}
	if st, err := os.Stat(l.binary()); err != nil || st.IsDir() {
		return false, "the panel has no agent program for " + runtime.GOARCH + " (installed with the panel release)"
	}
	return true, ""
}

func (l *localRunner) enqueue(stID string, p map[string]any) {
	l.mu.Lock()
	l.count[stID]++
	l.mu.Unlock()
	select {
	case l.queue <- localJob{stID, p}:
	default:
		l.done(stID)
		l.m.record(stID, "", p, nil, false, "too many tests waiting on the panel")
	}
}

func (l *localRunner) pending(stID string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.count[stID]
}

func (l *localRunner) done(stID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.count[stID]--; l.count[stID] <= 0 {
		delete(l.count, stID)
	}
}

func (l *localRunner) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-l.queue:
			res, err := l.exec(ctx, j.params)
			l.done(j.stID)
			msg := ""
			if err != nil {
				msg = err.Error()
				slog.Warn("node test on the panel failed", "err", err)
			}
			l.m.record(j.stID, "", j.params, res, err == nil, msg)
		}
	}
}

// exec runs one test with the bundled agent and reads its result line.
func (l *localRunner) exec(ctx context.Context, p map[string]any) (map[string]any, error) {
	in, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, l.binary(), "proxy-test")
	cmd.Stdin = bytes.NewReader(in)
	cmd.Dir = os.TempDir()
	var out, errOut limitedBuffer
	out.max, errOut.max = 1<<20, 8<<10
	cmd.Stdout, cmd.Stderr = &out, &errOut
	runErr := cmd.Run()
	sc := bufio.NewScanner(bytes.NewReader(out.b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if line, ok := strings.CutPrefix(sc.Text(), agentproto.ProxyTestResultPrefix); ok {
			var res map[string]any
			if err := json.Unmarshal([]byte(line), &res); err != nil {
				return nil, fmt.Errorf("unreadable result: %w", err)
			}
			return res, nil
		}
	}
	var ee *exec.ExitError
	if errors.As(runErr, &ee) && ee.ExitCode() == 2 {
		// an agent from before the proxy-test command prints its usage
		return nil, errors.New("the agent program bundled with the panel is too old to test from the panel; update the panel")
	}
	if runErr == nil {
		runErr = errors.New("no result")
	}
	if tail := strings.TrimSpace(lastLine(string(errOut.b))); tail != "" {
		return nil, fmt.Errorf("%v: %s", runErr, tail)
	}
	return nil, runErr
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// limitedBuffer keeps the first max bytes written to it.
type limitedBuffer struct {
	b   []byte
	max int
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	if room := w.max - len(w.b); room > 0 {
		w.b = append(w.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}
