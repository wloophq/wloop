package orca

import (
	"context"
	"fmt"
	"strings"
)

// chatPrefix starts Orca's address of an agent chat: a session Orca hosts in
// its chat view, with no terminal, which terminal.list leaves out.
const chatPrefix = "orca_session_id:"

// chatID is the id of the chat handle addresses; ok is false for a terminal's.
func chatID(handle string) (id string, ok bool) { return strings.CutPrefix(handle, chatPrefix) }

func chatOp(method, id string) op {
	return op{method: "agentSession." + method, params: map[string]any{"sessionId": id}}
}

// sendToChat reports whether the chat took the prompt; a busy one queues it
// behind its turn.
func (m *Manager) sendToChat(ctx context.Context, handle, prompt string) (bool, error) {
	var res struct {
		Status  string `json:"status"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := m.do(ctx, &res, cliOp("agent", "send", "--id", handle, "--text", prompt)); err != nil {
		return false, err
	}
	if res.Status != "accepted" {
		return false, fmt.Errorf("orca agent send %s: %s: %s: %s", handle, res.Status, res.Code, res.Message)
	}
	return true, nil
}
