package database

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"saopanel/pkg/tool"
)

type serverUserCreateArgs struct {
	ServerID string `json:"server_id"`
	User     string `json:"user"`
	Host     string `json:"host,omitempty"`
	Password string `json:"password"`
}

type serverUserDeleteArgs struct {
	ServerID string `json:"server_id"`
	User     string `json:"user"`
	Host     string `json:"host,omitempty"`
	Confirm  string `json:"confirm"`
}

type serverAdoptArgs struct {
	ID             string `json:"id"`
	Engine         string `json:"engine"`
	DSN            string `json:"dsn"`
	ManagementMode string `json:"management_mode"`
	Confirm        string `json:"confirm"`
}

func (m *Module) serverAdoptTool() tool.Tool {
	return tool.Tool{
		Name: "database.server.adopt", Title: "纳管已有数据库服务器",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 30 * time.Second,
		Desc: "验证管理员 DSN 后注册为 adopted/readonly；confirm 必须等于 server id",
		Schema: json.RawMessage(`{"type":"object","required":["id","engine","dsn","management_mode","confirm"],
			"properties":{"id":{"type":"string"},"engine":{"type":"string","enum":["mysql","postgres"]},
			"dsn":{"type":"string"},"management_mode":{"type":"string","enum":["adopted","readonly"]},
			"confirm":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in serverAdoptArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ID) == "" || strings.TrimSpace(in.Engine) == "" ||
				strings.TrimSpace(in.DSN) == "" || strings.TrimSpace(in.ManagementMode) == "" ||
				strings.TrimSpace(in.Confirm) == "" {
				return errors.New("id, engine, dsn, management_mode and confirm are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in serverAdoptArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.AdoptServer(ctx, AdoptServerInput{
				ID: in.ID, Engine: in.Engine, DSN: in.DSN,
				ManagementMode: in.ManagementMode, Confirm: in.Confirm,
			})
		},
	}
}

func (m *Module) serverUserCreateTool() tool.Tool {
	return tool.Tool{
		Name: "database.server_user_create", Title: "创建服务器数据库账号",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 30 * time.Second,
		Desc: "在纳管服务器上建号；密码只进入调用参数，不回显",
		Schema: json.RawMessage(`{"type":"object","required":["server_id","user","password"],
			"properties":{"server_id":{"type":"string"},"user":{"type":"string"},
			"host":{"type":"string"},"password":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in serverUserCreateArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ServerID) == "" || strings.TrimSpace(in.User) == "" ||
				in.Password == "" {
				return errors.New("server_id, user and password are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in serverUserCreateArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.CreateServerUser(ctx, in.ServerID, CreateServerUserInput{
				User: in.User, Host: in.Host, Password: in.Password,
			})
		},
	}
}

func (m *Module) serverUserDeleteTool() tool.Tool {
	return tool.Tool{
		Name: "database.server_user_delete", Title: "删除服务器数据库账号",
		Risk: tool.RiskDestructive, Idempotent: false, Timeout: 30 * time.Second,
		Desc: "删除账号；confirm 必须等于用户名，拒绝受保护账号",
		Schema: json.RawMessage(`{"type":"object","required":["server_id","user","confirm"],
			"properties":{"server_id":{"type":"string"},"user":{"type":"string"},
			"host":{"type":"string"},"confirm":{"type":"string"}}}`),
		Validate: func(raw json.RawMessage) error {
			var in serverUserDeleteArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return err
			}
			if strings.TrimSpace(in.ServerID) == "" || strings.TrimSpace(in.User) == "" ||
				strings.TrimSpace(in.Confirm) == "" {
				return errors.New("server_id, user and confirm are required")
			}
			return nil
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in serverUserDeleteArgs
			if err := decodeToolArgs(raw, &in); err != nil {
				return nil, err
			}
			return m.DeleteServerUser(ctx, in.ServerID, in.User, in.Host, in.Confirm)
		},
	}
}
