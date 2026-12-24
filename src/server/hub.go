package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/gorilla/websocket"
)

type hub struct {
	nodes  map[NodeID]*Node
	inited map[NodeID]bool
	topo   *Topology
	job    Job
	events chan Event
	store  *Store
}


type EventKind string

const (
	Join  EventKind = "join"
	Leave EventKind = "leave"
	Msg   EventKind = "message"
)

type Event struct {
	Kind     EventKind
	Node   	 *Node
	Payload  Payload
}

type Payload interface {
	isPayload()
}

type Hello struct{}

func (Hello) isPayload()     {}
func (Migration) isPayload() {}
func (End) isPayload()       {}

func newHub(strategy Strategy, job Job, store *Store) *hub{
	if job == nil {
		panic("hub: nil job")
	}
	return &hub{
		nodes: make(map[NodeID]*Node),
		inited: make(map[NodeID]bool),
		topo: newTopology(strategy),
		job: job,
		events: make(chan Event),
		store: store,
	}
}

// sendMsg 编码并发送一条消息；encodeMessage 的结果一律是二进制帧
func (h *hub) sendMsg(n *Node, m Message) error {
	data, err := encodeMessage(m)
	if err != nil {
		return err
	}
	if !n.Send(Frame{Kind: websocket.BinaryMessage, Data: data}) {
		return errors.New("node closed")
	}
	return nil
}

// initNode 把当前任务的初始化消息依次发给节点
func (h *hub) initNode(n *Node) error {
	for _, m := range h.job.InitMessages(n.ID()) {
		if err := h.sendMsg(n, m); err != nil {
			return fmt.Errorf("init node %d: %w", n.ID(), err)
		}
	}
	return nil
}

func (h *hub) run() {
	for e := range h.events{
		switch e.Kind {
		case Join:
			h.nodes[e.Node.ID()] = e.Node
			//h.topo.Add(e.Node.ID()) node is not initrialised at this time
		case Leave:
			delete(h.nodes, e.Node.ID())
			delete(h.inited, e.Node.ID())
			h.topo.Remove(e.Node.ID())
		case Msg:
			switch p := e.Payload.(type) {
			case Hello:
				if h.inited[e.Node.ID()] {
					log.Printf("node %d: duplicate hello ignored", e.Node.ID())
					continue
				}
				err := h.initNode(e.Node); if err != nil {
					log.Println(err)
					e.Node.Close()
					continue
				}
				h.inited[e.Node.ID()] = true
				h.topo.Add(e.Node.ID())
			case Migration:
				msg := InjectMsg{Vec: p.indv, Fitness: p.fitness}

				for _, to := range h.topo.Targets(e.Node.ID()) {
					err := h.sendMsg(h.nodes[to], msg); if err != nil {
						log.Printf("failed to inject %d -> %d: %v", e.Node.ID(), to, err)
					}
				}
			case End:
				h.topo.Remove(e.Node.ID())

				go func ()  {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()

					if err := h.store.SaveResult(ctx, e.Node.ID(), p); err != nil {
						log.Println(err)
					}
				}()
			}
		}
	}

}


type Topology struct {
	nodes    []NodeID
	migTo    map[NodeID][]NodeID
	strategy Strategy
}

func newTopology(s Strategy) *Topology {
	if s == nil {
		panic("topology: nil strategy")
	}

	return &Topology{
		strategy: s,
		migTo:    make(map[NodeID][]NodeID),
	}
}
func (t *Topology) Add(id NodeID) {
	t.nodes = append(t.nodes, id)
	t.rebuild()
}
func (t *Topology) Remove(id NodeID) {
	t.nodes = slices.DeleteFunc(t.nodes, func(x NodeID) bool {return x==id})
	t.rebuild()
}
func (t *Topology) Targets(id NodeID) []NodeID {
	return t.migTo[id]
}

// rebuild 按当前节点重新计算迁移关系。
// 传给策略的是副本，策略打乱或修改它都不会影响 t.nodes；
// 结果再经过 sanitize，策略写错也不会把迁移发给自己或已离开的节点。
func (t *Topology) rebuild() {
	adj := t.strategy.Build(slices.Clone(t.nodes))

	t.migTo = make(map[NodeID][]NodeID, len(t.nodes))
	for _, id := range t.nodes {
		t.migTo[id] = t.sanitize(id, adj[id])
	}
}

// sanitize 去掉指向自己、不在拓扑中以及重复的目标
func (t *Topology) sanitize(from NodeID, targets []NodeID) []NodeID {
	out := make([]NodeID, 0, len(targets))
	for _, to := range targets {
		if to == from || !slices.Contains(t.nodes, to) || slices.Contains(out, to) {
			continue
		}
		out = append(out, to)
	}
	return out
}

type Strategy interface {
	Build(ids []NodeID) map[NodeID][]NodeID
}


type RandomK struct {
	K   int
	rng *rand.Rand
}

var _ Strategy = (*RandomK)(nil)

func NewRandomK(k int, seed uint64) *RandomK {
	if k < 1 {
		panic("RandomK: k must be >= 1")
	}
	return &RandomK{K: k, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

func (r *RandomK) Build(ids []NodeID) map[NodeID][]NodeID {
	adj := make(map[NodeID][]NodeID, len(ids))
	for i, id := range ids {
		others := make([]NodeID, 0, len(ids)-1)
		others = append(others, ids[:i]...)
		others = append(others, ids[i+1:]...)
		adj[id] = r.sample(others, r.K)
	}
	return adj
}

func (r *RandomK) sample(pool []NodeID, k int) []NodeID {
	if k >= len(pool) {
		return pool
	}
	for i := 0; i < k; i++ {
		j := i + r.rng.IntN(len(pool)-i)
		pool[i], pool[j] = pool[j], pool[i]
	}
	return pool[:k]
}
