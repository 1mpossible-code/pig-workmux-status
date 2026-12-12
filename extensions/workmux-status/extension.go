package workmux_status

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	sdk "github.com/MichaelKinsy/PiG/extensions/sdk"
)

// Port of workmux-status.ts: reports agent status to workmux for tmux
// window icons and desktop notifications (waiting/done when unfocused).
// Status writes run synchronously on the handler Context (request-scoped).

type pendingPrompt struct {
	text string
	cwd  string
}

type statusState struct {
	mu            sync.Mutex
	sessionActive bool
	parentWorking bool
	confirmations int
	activeCount   *int
	lastStatus    string
	pendingPrompt *pendingPrompt
	unsub         func()
}

func Extension() *sdk.Extension {
	e := sdk.New("workmux-status")
	st := &statusState{}

	setStatus := func(ctx sdk.Context, status string) {
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.confirmations > 0 {
			status = "waiting"
		}
		dedupe := st.activeCount != nil
		var prompt *pendingPrompt
		if status == "working" {
			prompt = st.pendingPrompt
			st.pendingPrompt = nil
		}
		if dedupe && status == st.lastStatus && prompt == nil {
			return
		}
		if runWorkmux(ctx, status, prompt) == 0 {
			st.lastStatus = status
		} else {
			st.lastStatus = ""
		}
	}

	isWorking := func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.parentWorking {
			return true
		}
		return st.activeCount != nil && *st.activeCount > 0
	}

	reportActivity := func(ctx sdk.Context) {
		if isWorking() {
			setStatus(ctx, "working")
		} else {
			setStatus(ctx, "done")
		}
	}

	_, confirmationErr := e.Events().On("safe-guard:confirmation", func(ctx sdk.Context, data any) error {
		open, ok := data.(bool)
		st.mu.Lock()
		if !st.sessionActive || !ok {
			st.mu.Unlock()
			return nil
		}
		if open {
			st.confirmations++
		} else if st.confirmations > 0 {
			st.confirmations--
		}
		st.mu.Unlock()
		if isWorking() {
			setStatus(ctx, "working")
		} else {
			setStatus(ctx, "clear")
		}
		return nil
	})

	e.OnEvent(sdk.EventSessionStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		st.mu.Lock()
		if st.unsub != nil {
			st.unsub()
			st.unsub = nil
		}
		st.sessionActive = false
		st.activeCount = nil
		st.confirmations = 0
		st.lastStatus = ""
		st.pendingPrompt = nil
		idle, _ := ctx.IsIdle()
		st.parentWorking = !idle
		st.mu.Unlock()

		_, _ = ctx.Exec("workmux", []string{"register-agent"})

		st.mu.Lock()
		st.sessionActive = true
		st.mu.Unlock()

		unsub, err := ctx.Events().On("suba:activity", func(busCtx sdk.Context, data any) error {
			st.mu.Lock()
			active := st.sessionActive
			st.mu.Unlock()
			if !active {
				return nil
			}
			m, ok := data.(map[string]any)
			if !ok {
				return nil
			}
			raw, ok := m["activeCount"]
			if !ok {
				return nil
			}
			count, ok := asInt(raw)
			if !ok || count < 0 {
				return nil
			}
			st.mu.Lock()
			st.activeCount = &count
			st.mu.Unlock()
			reportActivity(busCtx)
			return nil
		})
		if err == nil {
			st.mu.Lock()
			st.unsub = unsub
			st.mu.Unlock()
		}
		_ = ctx.Events().Emit("suba:activity:request", map[string]any{})
		return nil, confirmationErr
	})

	e.OnEvent(sdk.EventInput, func(ctx sdk.Context, data map[string]any) (any, error) {
		st.mu.Lock()
		active := st.sessionActive
		st.mu.Unlock()
		if !active {
			return nil, nil
		}
		source, _ := data["source"].(string)
		if source == "extension" {
			return nil, nil
		}
		text, _ := data["text"].(string)
		if strings.TrimSpace(text) == "" {
			return nil, nil
		}
		st.mu.Lock()
		st.pendingPrompt = &pendingPrompt{text: text, cwd: ctx.Cwd()}
		st.mu.Unlock()
		if isWorking() {
			setStatus(ctx, "working")
		}
		return nil, nil
	})

	e.OnEvent(sdk.EventAgentStart, func(ctx sdk.Context, _ map[string]any) (any, error) {
		st.mu.Lock()
		active := st.sessionActive
		st.parentWorking = true
		st.mu.Unlock()
		if !active {
			return nil, nil
		}
		setStatus(ctx, "working")
		return nil, nil
	})

	e.OnEvent(sdk.EventAgentSettled, func(ctx sdk.Context, _ map[string]any) (any, error) {
		st.mu.Lock()
		active := st.sessionActive
		st.mu.Unlock()
		if !active {
			return nil, nil
		}
		wasAborted := latestAssistantWasAborted(ctx)
		idle, _ := ctx.IsIdle()
		st.mu.Lock()
		st.parentWorking = !idle || wasAborted
		wasWaiting := idle && st.confirmations > 0
		if wasWaiting {
			st.confirmations = 0 // A cancelled request cannot emit its close event.
		}
		hasCount := st.activeCount != nil
		st.mu.Unlock()
		if hasCount {
			reportActivity(ctx)
		} else if !wasAborted {
			setStatus(ctx, "done")
		} else if wasWaiting {
			setStatus(ctx, "clear")
		}
		return nil, nil
	})

	e.OnEvent(sdk.EventSessionShutdown, func(ctx sdk.Context, _ map[string]any) (any, error) {
		st.mu.Lock()
		if st.unsub != nil {
			st.unsub()
			st.unsub = nil
		}
		wasActive := st.sessionActive
		st.sessionActive = false
		wasWaiting := st.confirmations > 0
		st.confirmations = 0
		hasCount := st.activeCount != nil
		st.mu.Unlock()
		if wasActive && hasCount {
			setStatus(ctx, "done")
		} else if wasActive && wasWaiting {
			setStatus(ctx, "clear")
		}
		return nil, nil
	})

	if os.Getenv("TMUX_PANE") != "" {
		for _, event := range []string{sdk.EventSessionStart, sdk.EventSessionInfoChanged, sdk.EventAgentStart, sdk.EventAgentSettled} {
			e.OnEvent(event, setPaneTitle)
		}
	}
	return e
}

func setPaneTitle(ctx sdk.Context, _ map[string]any) (any, error) {
	if !ctx.HasUI() || ctx.Mode() == "rpc" {
		return nil, nil
	}
	name, err := ctx.GetSessionName()
	if err != nil {
		return nil, err
	}
	label := "🐷 - "
	if name != nil && *name != "" {
		label += *name + " - "
	}
	ctx.SetTitle(label + filepath.Base(ctx.Cwd()))
	return nil, nil
}

func runWorkmux(ctx sdk.Context, status string, prompt *pendingPrompt) int {
	if prompt == nil {
		res, err := ctx.Exec("workmux", []string{"set-window-status", status})
		if err != nil || res == nil {
			return 1
		}
		return res.ExitCode
	}
	payload, err := json.Marshal(map[string]string{"prompt": prompt.text})
	if err != nil {
		return 1
	}
	b64 := base64.StdEncoding.EncodeToString(payload)
	script := fmt.Sprintf(`echo %s | base64 -d | workmux set-window-status %s`, b64, status)
	res, err := ctx.ExecWithOptions("bash", []string{"-c", script}, sdk.ExecOptions{Cwd: prompt.cwd})
	if err != nil || res == nil {
		return 1
	}
	return res.ExitCode
}

func asInt(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		if t != float64(int(t)) {
			return 0, false
		}
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	case json.Number:
		i, err := t.Int64()
		return int(i), err == nil
	case string:
		i, err := strconv.Atoi(t)
		return i, err == nil
	default:
		return 0, false
	}
}

func latestAssistantWasAborted(ctx sdk.Context) bool {
	branch, err := ctx.SessionManager().GetBranch(nil)
	if err != nil || len(branch) == 0 {
		return false
	}
	for i := len(branch) - 1; i >= 0; i-- {
		entry := branch[i]
		typ, _ := entry["type"].(string)
		if typ != "message" {
			continue
		}
		msg, _ := entry["message"].(map[string]any)
		if msg == nil {
			continue
		}
		role, _ := msg["role"].(string)
		if role != "assistant" {
			continue
		}
		stop, _ := msg["stopReason"].(string)
		if stop == "aborted" {
			return true
		}
		if stop == "error" {
			errMsg, _ := msg["errorMessage"].(string)
			if strings.Contains(strings.ToLower(errMsg), "operation was aborted") {
				return true
			}
		}
		return false
	}
	return false
}
