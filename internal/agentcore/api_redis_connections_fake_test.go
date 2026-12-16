package agentcore

import (
	"context"

	"saopanel/pkg/protocol"
)

func (f *apiRedisManager) ListConnections(context.Context) (protocol.RedisConnectionList, error) {
	f.calls++
	if f.connList.Connections == nil {
		f.connList.Connections = []protocol.RedisConnection{}
	}
	return f.connList, f.connErr
}

func (f *apiRedisManager) CreateConnection(_ context.Context,
	in protocol.RedisConnectionInput) (protocol.RedisConnection, error) {
	f.calls++
	f.connInput = in
	if f.connResult.ID == "" && f.connErr == nil {
		return protocol.RedisConnection{
			ID: in.ID, Name: in.Name, Host: in.Host, Port: in.Port,
			HasPassword: in.Password != "",
		}, nil
	}
	return f.connResult, f.connErr
}

func (f *apiRedisManager) DeleteConnection(_ context.Context, id string) error {
	f.calls++
	f.connID = id
	return f.connErr
}
