package main

import (
	"context"

	"saopanel/internal/core/nodehub"
	terminalpkg "saopanel/internal/modules/terminal"
)

// terminalDialer adapts the hub's concrete session to the terminal module's
// narrow interface. The module and nodehub never import each other.
type terminalDialer struct {
	hub *nodehub.Hub
}

func (d terminalDialer) TerminalNode(ctx context.Context) (string, error) {
	return d.hub.TerminalNode(ctx)
}

func (d terminalDialer) DialTerminal(ctx context.Context, cwd string) (terminalpkg.Peer, error) {
	peer, err := d.hub.DialTerminal(ctx, cwd)
	if err != nil {
		return nil, err
	}
	return peer, nil
}

func (d terminalDialer) DialContainerTerminal(ctx context.Context, target, shell string) (terminalpkg.Peer, error) {
	peer, err := d.hub.DialContainerTerminal(ctx, target, shell)
	if err != nil {
		return nil, err
	}
	return peer, nil
}
