package api

// End-to-end bridge test for external SSH: a one-process fake sshd, the real
// service (dial, host-key verify, PTY) and the real WebSocket handler. No
// external host is involved.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

	"saopanel/internal/core/sshtargets"
)

func startAPIFakeSSH(t *testing.T, password string) (host string, port int) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == password {
				return nil, nil
			}
			return nil, fmt.Errorf("bad password")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveAPIFakeSSH(conn, cfg)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port
}

func serveAPIFakeSSH(conn net.Conn, cfg *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		_ = conn.Close()
		return
	}
	defer sc.Close()
	go ssh.DiscardRequests(reqs)
	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			continue
		}
		go serveAPISession(ch, chReqs)
	}
}

func serveAPISession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "pty-req":
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			go echoAPISession(ch)
		default:
			_ = req.Reply(false, nil)
		}
	}
}

func echoAPISession(ch ssh.Channel) {
	_, _ = io.WriteString(ch, "api-bridge> ")
	buf := make([]byte, 256)
	for {
		n, err := ch.Read(buf)
		if n > 0 {
			text := strings.TrimSpace(string(buf[:n]))
			if text == "exit" {
				_ = ch.Close()
				return
			}
			if text != "" {
				_, _ = fmt.Fprintf(ch, "got:%s\r\napi-bridge> ", text)
			}
		}
		if err != nil {
			return
		}
	}
}

func prepareBridgeTarget(t *testing.T, svc *sshtargets.Service, host string, port int) string {
	t.Helper()
	ctx := context.Background()
	view, err := svc.Create(ctx, sshtargets.Input{
		Name: "bridge-" + fmt.Sprint(port), Host: host, Port: port, User: "root",
		AuthType: sshtargets.AuthPassword, Secret: "pw",
	}, "admin")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	probe, err := svc.Probe(ctx, view.ID)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if _, err := svc.ConfirmHostKey(ctx, view.ID, probe.Fingerprint); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	return view.ID
}

func bridgeTicket(t *testing.T, serverURL, id string) sshTicketBody {
	t.Helper()
	resp, err := http.Post(serverURL+"/v1/ssh-targets/"+id+"/tickets",
		"application/json", strings.NewReader(`{"cols":100,"rows":30}`))
	if err != nil {
		t.Fatalf("ticket request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("ticket = %d: %s", resp.StatusCode, body)
	}
	var ticket sshTicketBody
	if err := json.NewDecoder(resp.Body).Decode(&ticket); err != nil {
		t.Fatalf("ticket body: %v", err)
	}
	return ticket
}

func dialBridge(t *testing.T, serverURL string, ticket sshTicketBody) *websocket.Conn {
	t.Helper()
	wsPath := strings.TrimPrefix(ticket.WSPath, "/api")
	wsURL := "ws" + strings.TrimPrefix(serverURL, "http") + wsPath + "?ticket=" + ticket.Ticket
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("dial ws: %v (status %d)", err, status)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	return conn
}

func awaitBridgePrompt(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	opened, prompt := false, false
	for !prompt {
		var frame sshServerFrame
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("read frame: %v", err)
		}
		if frame.Type == "opened" {
			opened = true
		}
		if frame.Type == "output" && strings.Contains(string(frame.Data), "api-bridge>") {
			prompt = true
		}
	}
	if !opened {
		t.Fatal("bridge did not send the opened frame")
	}
}

func sendBridgeInput(t *testing.T, conn *websocket.Conn, text string) {
	t.Helper()
	raw, _ := json.Marshal(sshClientFrame{
		Type: "input", Data: base64.StdEncoding.EncodeToString([]byte(text)),
	})
	if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatalf("write input: %v", err)
	}
}

func TestSSHTerminalWebSocketBridge(t *testing.T) {
	host, port := startAPIFakeSSH(t, "pw")
	svc, h := newSSHTestHandler(t, "admin")
	targetID := prepareBridgeTarget(t, svc, host, port)
	server := httptest.NewServer(h)
	defer server.Close()
	ticket := bridgeTicket(t, server.URL, targetID)
	conn := dialBridge(t, server.URL, ticket)
	awaitBridgePrompt(t, conn)
	sendBridgeInput(t, conn, "hello\n")
	seen := false
	for !seen {
		var frame sshServerFrame
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("read echo: %v", err)
		}
		seen = strings.Contains(string(frame.Data), "got:hello")
	}
	closeFrame, _ := json.Marshal(sshClientFrame{Type: "close"})
	_ = conn.WriteMessage(websocket.TextMessage, closeFrame)
}
