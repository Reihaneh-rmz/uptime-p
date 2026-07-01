package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type kumaClient struct {
	conn *websocket.Conn

	mu        sync.Mutex
	nextAckID int
	pending   map[int]chan []json.RawMessage
	handlers  map[string]func([]json.RawMessage)
}

func connectKuma(baseURL string) (*kumaClient, error) {
	wsURL, err := toSocketIOWebSocketURL(baseURL)
	if err != nil {
		return nil, err
	}

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("dialing %s: %w", wsURL, err)
	}

	if _, msg, err := conn.ReadMessage(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("reading engine.io handshake: %w", err)
	} else if len(msg) == 0 || msg[0] != '0' {
		conn.Close()
		return nil, fmt.Errorf("unexpected engine.io handshake packet: %q", msg)
	}

	if err := conn.WriteMessage(websocket.TextMessage, []byte("40")); err != nil {
		conn.Close()
		return nil, fmt.Errorf("sending namespace connect: %w", err)
	}
	if _, msg, err := conn.ReadMessage(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("reading namespace connect ack: %w", err)
	} else if len(msg) == 0 || !strings.HasPrefix(string(msg), "40") {
		conn.Close()
		return nil, fmt.Errorf("namespace connect rejected: %q", msg)
	}

	c := &kumaClient{
		conn:     conn,
		pending:  map[int]chan []json.RawMessage{},
		handlers: map[string]func([]json.RawMessage){},
	}
	go c.readLoop()
	return c, nil
}

func toSocketIOWebSocketURL(base string) (string, error) {
	parsed, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	switch parsed.Scheme {
	case "https":
		parsed.Scheme = "wss"
	default:
		parsed.Scheme = "ws"
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/socket.io/"
	query := parsed.Query()
	query.Set("EIO", "4")
	query.Set("transport", "websocket")
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func (c *kumaClient) readLoop() {
	for {
		_, msg, err := c.conn.ReadMessage()
		if err != nil {
			c.failPending(err)
			return
		}
		if len(msg) == 0 {
			continue
		}
		switch msg[0] {
		case '2':
			_ = c.conn.WriteMessage(websocket.TextMessage, []byte("3"))
		case '4':
			c.handleSocketIOPacket(msg[1:])
		}
	}
}

func (c *kumaClient) failPending(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
}

func (c *kumaClient) handleSocketIOPacket(data []byte) {
	if len(data) == 0 {
		return
	}
	sioType := data[0]
	rest := data[1:]

	switch sioType {
	case '2', '3':
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		ackIDStr := string(rest[:i])
		payload := rest[i:]

		var args []json.RawMessage
		if len(payload) > 0 {
			if err := json.Unmarshal(payload, &args); err != nil {
				return
			}
		}

		if sioType == '3' {
			if ackIDStr == "" {
				return
			}
			id, err := strconv.Atoi(ackIDStr)
			if err != nil {
				return
			}
			c.mu.Lock()
			ch, ok := c.pending[id]
			if ok {
				delete(c.pending, id)
			}
			c.mu.Unlock()
			if ok {
				ch <- args
			}
			return
		}

		if len(args) == 0 {
			return
		}
		var name string
		if err := json.Unmarshal(args[0], &name); err != nil {
			return
		}
		c.mu.Lock()
		handler := c.handlers[name]
		c.mu.Unlock()
		if handler != nil {
			handler(args[1:])
		}
	}
}

func (c *kumaClient) on(event string, handler func([]json.RawMessage)) {
	c.mu.Lock()
	c.handlers[event] = handler
	c.mu.Unlock()
}

func (c *kumaClient) emitWithAck(timeout time.Duration, event string, args ...interface{}) ([]json.RawMessage, error) {
	body, err := json.Marshal(append([]interface{}{event}, args...))
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	id := c.nextAckID
	c.nextAckID++
	ch := make(chan []json.RawMessage, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	packet := append([]byte(fmt.Sprintf("42%d", id)), body...)
	if err := c.conn.WriteMessage(websocket.TextMessage, packet); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}

	select {
	case result, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("connection closed while waiting for %q acknowledgement", event)
		}
		return result, nil
	case <-time.After(timeout):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("timed out waiting for %q acknowledgement", event)
	}
}

func (c *kumaClient) close() error {
	return c.conn.Close()
}
