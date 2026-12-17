package orca

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// chatPrefix starts Orca's address of an agent chat: a session Orca hosts in
// its chat view, with no terminal, which terminal.list leaves out.
const chatPrefix = "orca_session_id:"

const (
	// chatPane starts the pane key of a chat, before its session id.
	chatPane = "structured-agent-session-"
	// workerChat starts the terminal handle Orca gives a chat that an
	// orchestration dispatched to; no terminal answers to it.
	workerChat = "structworker_"
)

// chatHandle is the handle of the chat an agent row of Orca stands for, ""
// for an agent in a terminal.
func chatHandle(paneKey, address string) string {
	if IsChat(address) {
		return address
	}
	if key, ok := strings.CutPrefix(paneKey, chatPane); ok {
		id, _, _ := strings.Cut(key, ":")
		return chatPrefix + id
	}
	return ""
}

// chatID is the id of the chat handle addresses; ok is false for a terminal's.
func chatID(handle string) (id string, ok bool) { return strings.CutPrefix(handle, chatPrefix) }

// IsChat says whether handle addresses a chat.
func IsChat(handle string) bool {
	_, ok := chatID(handle)
	return ok
}

func chatOp(method, id string) op {
	return op{method: "agentSession." + method, params: map[string]any{"sessionId": id}}
}

// outcomeUnknown are the codes of a send the chat may have taken. Orca names its
// request then, and replaying that request never sends twice.
var outcomeUnknown = []string{"runtime_timeout", "runtime_unavailable", "operation_unknown"}

// notReplayable answers a replay whose request Orca keeps no receipt of, which
// the chat may have taken too.
const notReplayable = "retry_not_replayable"

// sendToChat reports whether the chat took the prompt; a busy one queues it
// behind its turn. A send whose outcome Orca cannot tell, not even when asked
// again, is one not seen taken, never an error: the prompt may be in the chat,
// and a caller sends again after an error.
func (m *Manager) sendToChat(ctx context.Context, handle, prompt string) (bool, error) {
	send := []string{"agent", "send", "--id", handle, "--text", prompt}
	taken, err := m.sendOnce(ctx, handle, send)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false, nil
	}
	var oe *orcaError
	if !errors.As(err, &oe) || !slices.Contains(outcomeUnknown, oe.code) {
		return taken, err
	}
	if oe.request == "" {
		return false, nil
	}
	taken, err = m.sendOnce(ctx, handle, append(send, "--retry-request", oe.request))
	if errors.As(err, &oe) && (oe.code == notReplayable || slices.Contains(outcomeUnknown, oe.code)) {
		return false, nil
	}
	return taken, err
}

func (m *Manager) sendOnce(ctx context.Context, handle string, send []string) (bool, error) {
	var res struct {
		Status  string `json:"status"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := m.do(ctx, &res, cliOp(send...)); err != nil {
		return false, err
	}
	if res.Status != "accepted" {
		return false, fmt.Errorf("orca agent send %s: %s: %s: %s", handle, res.Status, res.Code, res.Message)
	}
	return true, nil
}
