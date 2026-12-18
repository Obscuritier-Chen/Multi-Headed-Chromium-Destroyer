package main

import (
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const(
	pongWait = 60 * time.Second
	writeWait = 10 * time.Second
)

type Frame struct {
	Kind int
	Data []byte
}

// NodeID 是服务端为每条连接分配的唯一编号，从 1 开始递增，进程内不会重复。
// 浏览器断开后节点即被丢弃，重连会得到新的编号。
type NodeID uint64

var nextNodeID atomic.Uint64

type Node struct {
	id 		NodeID
	conn 	*websocket.Conn
	send 	chan Frame
	recv 	chan Frame
	done 	chan struct{}
	once 	sync.Once
}

func NewNode(conn *websocket.Conn) *Node {
	n := &Node{
		id:   NodeID(nextNodeID.Add(1)),
		conn: conn,
		send: make(chan Frame, 64),
		recv: make(chan Frame, 64),
		done: make(chan struct{}),
	}

	go n.writePump()
	go n.readPump()
	return n;
}

func (n *Node) Send(f Frame) bool {
	select{
	case <-n.done:
		return false
	default:
	}
	select {
	case n.send<-f:
		return true
	default:
		n.Close()
		return false
	}
}
func (n *Node) ID() NodeID {return n.id}
func (n *Node) Recv() <-chan Frame {return n.recv}
func (n *Node) Close() {
	n.once.Do(func() {
		close(n.done)
		n.conn.Close()
	})
}
func (n *Node) Done() <- chan struct{} {return n.done}

func (n *Node) writePump() {
	defer n.Close()

	for{
		select {
		case f := <- n.send:
			n.conn.SetWriteDeadline(time.Now().Add(writeWait))

			if err := n.conn.WriteMessage(f.Kind, f.Data); err != nil {
				return
			}
		case <- n.done:
			return
		}
	}
}

func (n *Node) readPump() {
	defer close(n.recv)
	defer n.Close()

	n.conn.SetReadLimit(64<<20)
	n.conn.SetReadDeadline(time.Now().Add(pongWait))
	
	for {
		kind, data, err := n.conn.ReadMessage(); if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				log.Printf("node %d read error: %v", n.id, err)
			}
			return
		}

		n.conn.SetReadDeadline(time.Now().Add(pongWait))

		if kind == websocket.TextMessage && string(data) == "PING" {
			n.Send(Frame{kind, []byte("PONG")})
			continue
		}

		select {
		case n.recv <- Frame{kind, data}:
		case <- n.done:
			return
		}
	} 
}