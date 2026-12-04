package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
)

// 帧格式（与 src/web_node/ws_codec.js 一致）：
//   [ 4B uint32 LE: JSON 头长度 H ]
//   [ H 字节 JSON 头：{ type, data: {...占位符...} } ]
//   [ 补齐到 8 字节 ]
//   [ 依次拼接的二进制块，每块起始按 8 字节对齐 ]

type jsonType struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// PlaceHolder 对应 JSON 中的 { __bin, dtype, len }
type PlaceHolder struct {
	Idx    uint32 `json:"__bin"` // 块编号，按编码顺序从 0 递增
	Dtype  string `json:"dtype"`
	Length uint32 `json:"len"` // 元素个数，不是字节数
}

type Matrix struct {
	dim  uint32
	data []float64
}

type Vector []float64

type fixed interface {
	~uint8 | ~int32 | ~uint32 | ~float32 | ~float64
}

func fromBytes[T fixed](b []byte, n uint32) ([]T, error) {
	out := make([]T, n)
	if err := binary.Read(bytes.NewReader(b), binary.LittleEndian, out); err != nil {
		return nil, err
	}
	return out, nil
}

func elemSize(dtype string) (int, error) {
	switch dtype {
	case "f64":
		return 8, nil
	case "f32", "u32", "i32":
		return 4, nil
	case "u8":
		return 1, nil
	}
	return 0, fmt.Errorf("unknown dtype %q", dtype)
}

func align8(n int) int {
	return (n + 7) &^ 7
}

// sliceChunks 按 Idx 顺序在 payload 中累加偏移，切出每个占位符对应的字节。
// 返回值的 key 是 Idx。
func sliceChunks(payload []byte, ps ...PlaceHolder) (map[uint32][]byte, error) {
	sorted := append([]PlaceHolder(nil), ps...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Idx < sorted[j].Idx })

	chunks := make(map[uint32][]byte, len(sorted))
	cursor := 0
	for _, p := range sorted {
		if _, dup := chunks[p.Idx]; dup {
			return nil, fmt.Errorf("duplicate chunk index %d", p.Idx)
		}
		size, err := elemSize(p.Dtype)
		if err != nil {
			return nil, err
		}
		cursor = align8(cursor)
		end := cursor + int(p.Length)*size
		if end > len(payload) {
			return nil, fmt.Errorf("chunk %d: need bytes [%d,%d), payload has %d",
				p.Idx, cursor, end, len(payload))
		}
		chunks[p.Idx] = payload[cursor:end]
		cursor = end
	}
	return chunks, nil
}

// decodeChunk 按 dtype 把字节解码成对应的切片，返回值的动态类型是 []float64 / []uint8 等
func decodeChunk(dtype string, b []byte, n uint32) (any, error) {
	switch dtype {
	case "f64":
		return fromBytes[float64](b, n)
	case "f32":
		return fromBytes[float32](b, n)
	case "u8":
		return fromBytes[uint8](b, n)
	case "u32":
		return fromBytes[uint32](b, n)
	case "i32":
		return fromBytes[int32](b, n)
	}
	return nil, fmt.Errorf("unknown dtype %q", dtype)
}

// resolveF64 取出占位符对应的数据，并要求它是 f64
func resolveF64(chunks map[uint32][]byte, p PlaceHolder) ([]float64, error) {
	v, err := decodeChunk(p.Dtype, chunks[p.Idx], p.Length)
	if err != nil {
		return nil, err
	}
	f, ok := v.([]float64)
	if !ok {
		return nil, fmt.Errorf("expected f64 for chunk %d, got %s", p.Idx, p.Dtype)
	}
	return f, nil
}

type MigrationP struct {
	Vec     PlaceHolder `json:"vec"`
	Fitness float64     `json:"fitness"`
}

type EndP struct {
	Mean  PlaceHolder `json:"mean"`
	Covar PlaceHolder `json:"covar"`
}

type Migration struct {
	indv    Vector
	fitness float64
}

type End struct {
	mean  Vector
	covar Matrix
}

func decodeMessage(frame []byte) (string, any, error) {
	if len(frame) < 4 {
		return "", nil, errors.New("frame too short")
	}
	hlen := int(binary.LittleEndian.Uint32(frame[0:4]))
	if hlen > len(frame)-4 {
		return "", nil, errors.New("header length out of range")
	}
	header := frame[4 : 4+hlen]

	start := align8(4 + hlen)
	if start > len(frame) {
		return "", nil, errors.New("payload start out of range")
	}
	payload := frame[start:]

	var h jsonType
	if err := json.Unmarshal(header, &h); err != nil {
		return "", nil, err
	}

	switch h.Type {
	case "migration":
		var v MigrationP
		if err := json.Unmarshal(h.Data, &v); err != nil {
			return h.Type, nil, err
		}
		chunks, err := sliceChunks(payload, v.Vec)
		if err != nil {
			return h.Type, nil, err
		}
		vec, err := resolveF64(chunks, v.Vec)
		if err != nil {
			return h.Type, nil, err
		}
		return h.Type, Migration{indv: vec, fitness: v.Fitness}, nil

	case "end":
		var v EndP
		if err := json.Unmarshal(h.Data, &v); err != nil {
			return h.Type, nil, err
		}
		chunks, err := sliceChunks(payload, v.Mean, v.Covar)
		if err != nil {
			return h.Type, nil, err
		}
		mean, err := resolveF64(chunks, v.Mean)
		if err != nil {
			return h.Type, nil, err
		}
		covarFlat, err := resolveF64(chunks, v.Covar)
		if err != nil {
			return h.Type, nil, err
		}
		dim := int(math.Sqrt(float64(len(covarFlat))))
		if dim*dim != len(covarFlat) {
			return h.Type, nil, fmt.Errorf("covar length %d is not a square", len(covarFlat))
		}
		covar := Matrix{dim: uint32(dim), data: covarFlat}
		return h.Type, End{mean: mean, covar: covar}, nil
	}

	return h.Type, nil, fmt.Errorf("unknown type: %q", h.Type)
}
