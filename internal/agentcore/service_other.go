//go:build !linux

package agentcore

import (
	"context"

	"saopanel/pkg/protocol"
)

type unsupportedService struct{}

func newPlatformService(string) serviceBackend { return unsupportedService{} }

func (unsupportedService) Services(context.Context, protocol.SystemServicesRequest) (protocol.SystemServicesResult, error) {
	return protocol.SystemServicesResult{}, unsupported()
}

func (unsupportedService) Service(context.Context, protocol.SystemServiceRequest) (protocol.SystemServiceResult, error) {
	return protocol.SystemServiceResult{}, unsupported()
}

func (unsupportedService) Processes(context.Context, protocol.SystemProcessesRequest) (protocol.SystemProcessesResult, error) {
	return protocol.SystemProcessesResult{}, unsupported()
}

func (unsupportedService) Kill(context.Context, protocol.SystemProcessKillRequest) (protocol.SystemProcessKillResult, error) {
	return protocol.SystemProcessKillResult{}, unsupported()
}

func unsupported() error {
	return protocol.SystemCoded(protocol.CodeSystemUnavailable, "此 agent 构建不支持宿主机服务/进程管理")
}
