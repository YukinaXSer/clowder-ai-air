package runtime

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

type EventKind string

const (
	EventSessionInit   EventKind = "session_init"
	EventTextDelta     EventKind = "text_delta"
	EventThinkingDelta EventKind = "thinking_delta"
	EventToolUse       EventKind = "tool_use"
	EventToolResult    EventKind = "tool_result"
	EventUsage         EventKind = "usage"
	EventError         EventKind = "error"
	EventDone          EventKind = "done"
)

type Event struct {
	Kind         EventKind
	SessionID    string
	Text         string
	ToolUseID    string
	ToolName     string
	ToolInput    string
	ToolOutput   string
	ToolStatus   string // ok | error
	InputTokens  int
	OutputTokens int
	CostUSD      float64
	Err          string
}

type RunRequest struct {
	AgentID      string
	Model        string
	Cwd          string
	SessionID    string
	SystemPrompt string
	Prompt       string
}

// Runner executes a single agent turn and streams normalized events until close.
type Runner interface {
	Run(ctx context.Context, req RunRequest) (<-chan Event, error)
}

// Registry is the single list of supported CLI adapters.
type Registry struct {
	mu      sync.RWMutex
	runners map[string]Runner
}

func NewDefaultRegistry() *Registry {
	r := &Registry{runners: map[string]Runner{}}
	r.Register("claude", &ClaudeRunner{})
	r.Register("codex", &CodexRunner{})
	r.Register("gemini", &GeminiRunner{})
	r.Register("mock", NewMockRunner())
	return r
}

func (r *Registry) Register(name string, runner Runner) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runners[strings.ToLower(strings.TrimSpace(name))] = runner
}

func (r *Registry) Get(name string) (Runner, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	runner, ok := r.runners[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return nil, fmt.Errorf("unknown runtime adapter: %q", name)
	}
	return runner, nil
}

func (r *Registry) Adapters() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.runners))
	for k := range r.runners {
		out = append(out, k)
	}
	return out
}

const (
	maxLineBytes   = 10 * 1024 * 1024 // 10MB NDJSON line cap
	stderrTailCap  = 64 * 1024        // 64KB stderr diagnostic cap
	killGraceDelay = 3 * time.Second
)

// sanitizeEnv copies os.Environ, strips unwanted vars, and syncs PWD/INIT_CWD when cwd is set.
func sanitizeEnv(cwd string, stripKeys []string, extra map[string]string) []string {
	strip := map[string]bool{
		"LS_COLORS": true,
		"LSCOLORS":  true,
	}
	for _, k := range stripKeys {
		strip[k] = true
	}

	env := make([]string, 0, len(os.Environ())+len(extra)+2)
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || strip[k] {
			continue
		}
		if cwd != "" && (k == "PWD" || k == "INIT_CWD") {
			continue
		}
		if _, overridden := extra[k]; overridden {
			continue
		}
		env = append(env, kv)
	}
	if cwd != "" {
		env = append(env, "PWD="+cwd, "INIT_CWD="+cwd)
	}
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

// tailBuffer keeps only the last capBytes written to it.
type tailBuffer struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	capBytes int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.Write(p)
	if t.buf.Len() > t.capBytes {
		excess := t.buf.Len() - t.capBytes
		t.buf.Next(excess)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(t.buf.String())
}

type lineHandler func(line []byte, emit func(Event))

// runStreamingCLI spawns a CLI command, feeds stdinPrompt on stdin, parses stdout
// line-by-line via handleLine, and ensures SIGTERM -> SIGKILL cleanup on ctx cancel.
func runStreamingCLI(
	ctx context.Context,
	binary string,
	args []string,
	cwd string,
	env []string,
	stdinPrompt string,
	cleanup func(),
	handleLine lineHandler,
) (<-chan Event, error) {
	if _, err := exec.LookPath(binary); err != nil {
		if cleanup != nil {
			cleanup()
		}
		return nil, fmt.Errorf("CLI %q not found in PATH: %w", binary, err)
	}

	cmd := exec.Command(binary, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		return nil, err
	}
	stderrTail := &tailBuffer{capBytes: stderrTailCap}
	cmd.Stderr = stderrTail

	if err := cmd.Start(); err != nil {
		if cleanup != nil {
			cleanup()
		}
		return nil, fmt.Errorf("start %s: %w", binary, err)
	}

	// Feed prompt on stdin asynchronously and close EOF.
	go func() {
		_, _ = io.WriteString(stdin, stdinPrompt)
		_ = stdin.Close()
	}()

	ch := make(chan Event, 64)
	doneProc := make(chan struct{})

	// Watch context cancellation and escalate SIGTERM -> SIGKILL on process group.
	go func() {
		select {
		case <-ctx.Done():
			pgid := cmd.Process.Pid
			_ = syscall.Kill(-pgid, syscall.SIGTERM)
			timer := time.NewTimer(killGraceDelay)
			defer timer.Stop()
			select {
			case <-doneProc:
			case <-timer.C:
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
			}
		case <-doneProc:
		}
	}()

	go func() {
		defer close(ch)
		defer func() {
			if cleanup != nil {
				cleanup()
			}
		}()

		emit := func(ev Event) {
			select {
			case ch <- ev:
			case <-ctx.Done():
			}
		}

		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), maxLineBytes)
		var sawError bool
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			handleLine(line, func(ev Event) {
				if ev.Kind == EventError {
					sawError = true
				}
				emit(ev)
			})
		}

		waitErr := cmd.Wait()
		close(doneProc)

		if ctx.Err() != nil {
			emit(Event{Kind: EventError, Err: "已取消执行"})
			emit(Event{Kind: EventDone})
			return
		}
		if waitErr != nil && !sawError {
			msg := waitErr.Error()
			if tail := stderrTail.String(); tail != "" {
				msg = fmt.Sprintf("%s: %s", msg, tail)
			}
			emit(Event{Kind: EventError, Err: msg})
		}
		emit(Event{Kind: EventDone})
	}()

	return ch, nil
}
