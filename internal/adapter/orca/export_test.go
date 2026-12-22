package orca

import (
	"github.com/wloophq/wloop/internal/workspace"
	wsorca "github.com/wloophq/wloop/internal/workspace/orca"
)

// NewAdapter is an adapter over a cache whose clock the test moves.
func NewAdapter(m *wsorca.Manager, c *workspace.Cache) *Adapter {
	return newAdapter(m, c, Columns{}, nil)
}
