package file

// Argument and result shapes for the file tools. Split out of tools.go to keep
// both files inside the 400-line budget; these are DTOs, no behaviour.

import (
	"encoding/json"
	"time"
)

type pathArgs struct {
	Path string `json:"path"`
}

type readArgs struct {
	Path     string `json:"path"`
	MaxBytes int    `json:"max_bytes,omitempty"`
}

type moveArgs struct {
	Path string `json:"path"`
	Dest string `json:"dest"`
}

type searchArgs struct {
	Root  string `json:"root"`
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
}

type chmodArgs struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

// Field order matters: the HTTP handler hashes the raw JSON body against the
// approval minted from the same object, so the two sides must serialize the
// keys identically.
type chownArgs struct {
	Path  string `json:"path"`
	User  string `json:"user"`
	Group string `json:"group,omitempty"`
}

type compressArgs struct {
	Paths  []string `json:"paths"`
	Dest   string   `json:"dest"`
	Format string   `json:"format,omitempty"`
}

type extractArgs struct {
	Path string `json:"path"`
	Dest string `json:"dest"`
}

type trashIDArgs struct {
	ID string `json:"id"`
}

type trashPurgeArgs struct {
	ID  string `json:"id,omitempty"`
	All bool   `json:"all,omitempty"`
}

type entry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Dir     bool      `json:"dir"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	Perm    string    `json:"perm,omitempty"`
	ModTime time.Time `json:"mod_time"`
}

func mustJSON(raw string) json.RawMessage { return json.RawMessage(raw) }
