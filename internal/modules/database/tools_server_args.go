package database

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

type serverIDArgs struct {
	ServerID string `json:"server_id"`
}

type serverDatabaseArgs struct {
	ServerID string `json:"server_id"`
	Database string `json:"database"`
}

type createDatabaseArgs struct {
	ServerID string `json:"server_id"`
	Name     string `json:"name"`
	Charset  string `json:"charset,omitempty"`
}

type dropDatabaseArgs struct {
	ServerID string `json:"server_id"`
	Name     string `json:"name"`
	Confirm  string `json:"confirm"`
}

type databaseGrantArgs struct {
	ServerID   string   `json:"server_id"`
	User       string   `json:"user"`
	Host       string   `json:"host,omitempty"`
	Database   string   `json:"database"`
	Schema     string   `json:"schema,omitempty"`
	Table      string   `json:"table,omitempty"`
	Privileges []string `json:"privileges"`
	Confirm    string   `json:"confirm,omitempty"`
}

type databasePasswordArgs struct {
	ServerID string `json:"server_id"`
	User     string `json:"user"`
	Host     string `json:"host,omitempty"`
	Password string `json:"password"`
	Confirm  string `json:"confirm"`
}

type databaseFileJobArgs struct {
	ServerID string `json:"server_id"`
	Database string `json:"database"`
	Path     string `json:"path"`
}

type serverBackupArgs struct {
	ServerID string `json:"server_id"`
	Database string `json:"database"`
	Name     string `json:"name,omitempty"`
}

type serverRestoreArgs struct {
	ServerID string `json:"server_id"`
	Database string `json:"database"`
	Backup   string `json:"backup"`
	Confirm  string `json:"confirm"`
}

func decodeToolArgs(raw json.RawMessage, dst any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("extra JSON value")
		}
		return err
	}
	return nil
}

func validateServerID(raw json.RawMessage) error {
	var in serverIDArgs
	if err := decodeToolArgs(raw, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.ServerID) == "" {
		return errors.New("server_id is required")
	}
	return nil
}

func validateFileJobArgs(raw json.RawMessage) error {
	var in databaseFileJobArgs
	if err := decodeToolArgs(raw, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.ServerID) == "" || strings.TrimSpace(in.Database) == "" ||
		strings.TrimSpace(in.Path) == "" {
		return errors.New("server_id, database and path are required")
	}
	return nil
}

func requireServerDatabaseArgs(in serverDatabaseArgs) error {
	if strings.TrimSpace(in.ServerID) == "" || strings.TrimSpace(in.Database) == "" {
		return errors.New("server_id and database are required")
	}
	return nil
}
