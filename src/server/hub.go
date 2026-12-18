package main

import (
	"math/rand/v2"
	"slices"
)

type hub struct {
	nodes  []Node
	topo   *Topology
	events chan Event
}
type EventKind string

const (
	Join  EventKind = "join"
	Leave EventKind = "leave"
	Msg   EventKind = "message"
)

type Event struct {
	Kind     EventKind
	Node     *Node
	MsgType  string
	MsgFrame string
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
