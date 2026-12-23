package main

import (
	"errors"
	"math"
)

// Job 描述一种训练任务。hub 只依赖这个接口，不关心任务的具体内容；
// 新增任务种类时实现它即可，不需要改 hub。
type Job interface {
	// InitMessages 返回节点开始训练前需要依次下发的消息
	InitMessages(id NodeID) []Message
}

// 每个三角形的决策变量个数，与 triangle-fitness 的 GENES_PER_TRI 一致
const genesPerTri = 10

// TriangleConfig 是三角形拟合任务的参数，所有节点共用
type TriangleConfig struct {
	EvalURL string // 适应度 wasm 的地址
	K       uint32 // 三角形个数，决策维度为 10K
	W, H    uint32 // 目标图尺寸

	Sigma    float64
	MigK     uint64 // 每代最多接收的迁入个体数
	MaxGen   uint32
	TMig     uint32 // 每隔多少代发出一次迁移
	BaseSeed uint32
}

func (c TriangleConfig) validate() error {
	switch {
	case c.EvalURL == "":
		return errors.New("triangle job: EvalURL is empty")
	case c.K == 0 || c.W == 0 || c.H == 0:
		return errors.New("triangle job: K, W and H must be >= 1")
	case !(c.Sigma > 0) || math.IsInf(c.Sigma, 1): // !(x > 0) 同时排除 NaN
		return errors.New("triangle job: Sigma must be positive and finite")
	case c.MigK == 0: // 为 0 时 wasm 端会 panic
		return errors.New("triangle job: MigK must be >= 1")
	case c.MaxGen == 0 || c.TMig == 0: // TMig 为 0 时前端永远不会迁移
		return errors.New("triangle job: MaxGen and TMig must be >= 1")
	}
	return nil
}

// TriangleJob 用 K 个半透明三角形拟合目标图
type TriangleJob struct {
	cfg TriangleConfig
}

var _ Job = (*TriangleJob)(nil)

func NewTriangleJob(cfg TriangleConfig) (*TriangleJob, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &TriangleJob{cfg: cfg}, nil
}

func (j *TriangleJob) InitMessages(id NodeID) []Message {
	c := j.cfg

	mean := make([]float64, int(c.K)*genesPerTri)
	for i := range mean {
		mean[i] = 0.5 // 变量取值范围 [0, 1]，从中点开始
	}

	return []Message{
		EvalInitMsg{URL: c.EvalURL, K: c.K, W: c.W, H: c.H},
		CmaInitMsg{
			Dim:    uint64(len(mean)),
			Sigma:  c.Sigma,
			Mean:   mean,
			Seed:   c.BaseSeed + uint32(id), // 各节点种子不同，否则搜索过程完全一样
			MigK:   c.MigK,
			MaxGen: c.MaxGen,
			Tmig:   c.TMig,
		},
	}
}
