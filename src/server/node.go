package main

import (
	"sync"

	"github.com/gorilla/websocket"
)

type Node struct {
	conn 	*websocket.Conn
	send 	chan []byte
	mu 		sync.Mutex
	closed 	bool
}

func NewNode(conn *websocket.Conn) *Node {
	n := &Node{
		conn: conn,
		send: make(chan []byte, 64),
	}

	go n.writePump()
	return n;
}

func (n *Node) Send(data []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !n.closed {
		n.send <- data
	}
}

func (n *Node) writePump() {
	for msg := range n.send {
		if err := n.conn.WriteMessage(websocket.TextMessage, msg); err!=nil {
			break
		}
	}
}

func (n *Node) readPump() {
	defer n.conn.Close()
	
	for 
}

func (n *Node) Close() {
	n.mu.Lock()
	defer n.mu.Unlock()

	if !n.closed {
		n.closed = true
		close(n.send)
		n.conn.Close()
	}
}