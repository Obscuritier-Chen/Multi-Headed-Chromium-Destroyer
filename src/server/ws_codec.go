package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"reflect"

	"github.com/gorilla/websocket"
)

// 帧格式（与 src/web_node/ws_codec.js 一致）：
//   [ 4B uint32 LE: JSON 头长度 H ]
//   [ H 字节 JSON 头：{ type, data: {...占位符...} } ]
//   [ 补齐到 8 字节 ]
//   [ 依次拼接的二进制块，每块起始按 8 字节对齐 ]

type JsonType struct {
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

type BestP struct {
	Vec     PlaceHolder `json:"vec"`
	Fitness *float64    `json:"fitness"`
}

type EndP struct {
	Mean  PlaceHolder `json:"mean"`
	Covar PlaceHolder `json:"covar"`
	Best  *BestP      `json:"best"`
}

type Migration struct {
	indv    Vector
	fitness float64
}

type Best struct {
	indv    Vector
	fitness float64
}

type End struct {
	mean  Vector
	covar Matrix
	best  Best
}

// decodeMessage 按 WebSocket 帧类型解码：
//   - 文本帧：整帧就是 JSON（JS 端不含 TypedArray 的消息，如 hello）
//   - 二进制帧：[头长度][JSON 头][补齐][二进制块]
func decodeMessage(kind int, frame []byte) (string, any, error) {
	switch kind {
	case websocket.TextMessage:
		return decodeBody(frame, nil)
	case websocket.BinaryMessage:
		return decodeBinary(frame)
	}
	return "", nil, fmt.Errorf("unsupported frame kind %d", kind)
}

func decodeBinary(frame []byte) (string, any, error) {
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

	return decodeBody(header, payload)
}

// decodeBody 解析 JSON 头并按 type 分发；payload 为二进制块区域，文本帧为 nil
func decodeBody(header []byte, payload []byte) (string, any, error) {
	var h JsonType
	if err := json.Unmarshal(header, &h); err != nil {
		return "", nil, err
	}

	switch h.Type {
	case "hello":
		return h.Type, Hello{}, nil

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
		if v.Best == nil || v.Best.Fitness == nil {
			return h.Type, nil, errors.New("end: missing best or best.fitness")
		}
		chunks, err := sliceChunks(payload, v.Mean, v.Covar, v.Best.Vec)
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
		bestVec, err := resolveF64(chunks, v.Best.Vec)
		if err != nil {
			return h.Type, nil, err
		}
		if len(mean) != dim || len(bestVec) != dim {
			return h.Type, nil, fmt.Errorf("end: dim mismatch: mean %d, covar %d, best %d", len(mean), dim, len(bestVec))
		}
		covar := Matrix{dim: uint32(dim), data: covarFlat}
		best := Best{indv: bestVec, fitness: *v.Best.Fitness}
		return h.Type, End{mean: mean, covar: covar, best: best}, nil
	}

	return h.Type, nil, fmt.Errorf("unknown type: %q", h.Type)
}



type CmaInitialArgsJ struct {
	Dim 	uint64  	`json:"dim"`
	Sigma 	float64 	`json:"sigma"`
	Mean 	PlaceHolder `json:"m"`
	Seed 	uint32  	`json:"seed"`
	MigK	uint64 		`json:"migK"`
}
type CmaTrainingParamsJ struct {
	MaxGen	uint32 `json:"maxGen"`
	Tmig	uint32 `json:"tMig"`
}
type CmaInitJ struct {
	CmaInitialArgs 		CmaInitialArgsJ `json:"cmaInitialArgs"`
	CmaTrainingParams	CmaTrainingParamsJ `json:"cmaTrainingParams"`
}

type EvalCoreParamsJ struct {
	URL string `json:"url"`
}
type GraphParamsJ struct {
	K uint32 `json:"K"`
	W uint32 `json:"W"`
	H uint32 `json:"H"`
}
type EvalTargetParamsJ struct {
	Graph GraphParamsJ `json:"graph"`
}
type EvalInitJ struct {
	CoreParams   EvalCoreParamsJ `json:"coreParams"`
	TargetParams EvalTargetParamsJ   `json:"targetParams"`
}


type InjectJ struct {
	Indv MigrationP `json:"indv"`
}

type Message interface {
	typeName() string
	encodeData(chunks *[][]byte) (any, error)
}

type CmaInitMsg struct {
	Dim 	uint64
	Sigma 	float64
	Mean 	[]float64
	Seed 	uint32
	MigK	uint64

	MaxGen	uint32
	Tmig	uint32 
}
func (m CmaInitMsg) typeName() string {return "cma_init"}
type EvalInitMsg struct {
	URL string

	K 	uint32
	W 	uint32
	H	uint32
}
func (m EvalInitMsg) typeName() string {return "eval_init"}
type InjectMsg struct {
	Vec 	[]float64
	Fitness float64
}
func (m InjectMsg) typeName() string {return "inject"}

func (m CmaInitMsg) encodeData(chunks *[][]byte) (any, error) {
	MeanP, err := encodeChunck[float64](&m.Mean, chunks)
	if err != nil {
		return CmaInitJ{}, err
	}
	return CmaInitJ{
		CmaInitialArgsJ{
			m.Dim,
			m.Sigma,
			MeanP,
			m.Seed,
			m.MigK,
		},
		CmaTrainingParamsJ{
			m.MaxGen,
			m.Tmig,
		},
	}, nil
}

func (m EvalInitMsg) encodeData(chunks *[][]byte) (any, error) {
	return  EvalInitJ{
		EvalCoreParamsJ{
			m.URL,
		},
		EvalTargetParamsJ{
			GraphParamsJ{
				m.K,
				m.W,
				m.H,
			},
		},
	}, nil
}

func (m InjectMsg) encodeData(chunks *[][]byte) (any, error) {
	VecP, err := encodeChunck[float64](&m.Vec, chunks)
	if err != nil {
		return InjectJ{}, err
	}

	return InjectJ{
		MigrationP{
			VecP,
			m.Fitness,
		},
	}, nil
}

// envelope 是下行消息 JSON 头的外层结构
type envelope struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

func padTo8(b []byte) []byte {
	return append(b, make([]byte, align8(len(b))-len(b))...)
}

func encodeMessage(m Message) ([]byte, error){
	var chunks [][]byte

	messageJson, err := m.encodeData(&chunks); if err != nil {
		return  nil, fmt.Errorf("encode %s data: %w", m.typeName(), err)
	}
	// 外层与 JS 端约定一致：{ type, data }
	jsonChunks, err := json.Marshal(envelope{Type: m.typeName(), Data: messageJson}); if err != nil {
		return nil, err
	}

	var headerChunk []byte
	headerChunk = binary.LittleEndian.AppendUint32(headerChunk, uint32(len(jsonChunks)))
	headerChunk = append(headerChunk, jsonChunks...)

	msg := padTo8(headerChunk) // 头部之后补齐
	for _, c := range chunks {
		msg = append(msg, c...)
		msg = padTo8(msg)      // 每块之后补齐，下一块起点自然对齐
	}

	return msg, nil
}

func dtypeOf[T fixed]() (string, error) {
	var zero T
	switch reflect.ValueOf(zero).Kind() {
	case reflect.Float64:
		return "f64", nil
	case reflect.Float32:
		return "f32", nil
	case reflect.Uint8:
		return "u8", nil
	case reflect.Uint32:
		return "u32", nil
	case reflect.Int32:
		return "i32", nil
	}
	return "", fmt.Errorf("unsupported type %T", zero)
}

func encodeChunck[T fixed](data *[]T ,chunks *[][]byte) (PlaceHolder, error) {
	dtype, err := dtypeOf[T]()
	if err != nil {
		return PlaceHolder{}, err
	}

	var buf bytes.Buffer

	if err := binary.Write(&buf, binary.LittleEndian, data); err != nil {
		return PlaceHolder{}, err
	}

	*chunks = append(*chunks, buf.Bytes())

	return PlaceHolder{Idx: uint32(len(*chunks)-1), Dtype: dtype, Length: uint32(len(*data))}, nil
}