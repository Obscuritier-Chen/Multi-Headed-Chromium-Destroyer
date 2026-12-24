package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	defaultMongoURI = "mongodb://127.0.0.1:27017"
	defaultMongoDB  = "evo_rs"
)

// Store 负责把训练结果写入 MongoDB，可被多个 goroutine 同时使用
type Store struct {
	client  *mongo.Client
	results *mongo.Collection
	covars  *mongo.GridFSBucket // 协方差矩阵按 dim² 增长，单独存放以绕开单文档 16MB 上限
	runID   bson.ObjectID       // 每次启动生成一个：NodeID 重启后会从头计数，单靠它无法区分
}

// ResultDoc 是 results 集合中的一条记录，对应一个节点的 end 消息
type ResultDoc struct {
	RunID       bson.ObjectID `bson:"run_id"`
	NodeID      int64         `bson:"node_id"`
	CreatedAt   time.Time     `bson:"created_at"`
	Dim         int64         `bson:"dim"`
	BestFitness float64       `bson:"best_fitness"`
	Best        []float64     `bson:"best"`
	Mean        []float64     `bson:"mean"`
	CovarID     bson.ObjectID `bson:"covar_id"` // GridFS 文件 id，内容为 dim*dim 个小端 f64
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// OpenStore 连接 MongoDB 并确认可用。
// 地址和库名可用环境变量 MONGODB_URI、MONGODB_DB 覆盖。
func OpenStore(ctx context.Context) (*Store, error) {
	opts := options.Client().
		ApplyURI(envOr("MONGODB_URI", defaultMongoURI)).
		SetServerSelectionTimeout(5 * time.Second)

	client, err := mongo.Connect(opts)
	if err != nil {
		return nil, fmt.Errorf("mongodb connect: %w", err)
	}

	db := client.Database(envOr("MONGODB_DB", defaultMongoDB))
	s := &Store{
		client:  client,
		results: db.Collection("results"),
		covars:  db.GridFSBucket(options.GridFSBucket().SetName("covar")),
		runID:   bson.NewObjectID(),
	}

	// Connect 不会真正建立连接，靠 Ping 发现数据库没启动的情况
	if err := client.Ping(ctx, nil); err != nil {
		client.Disconnect(ctx)
		return nil, fmt.Errorf("mongodb ping: %w", err)
	}

	_, err = s.results.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "run_id", Value: 1}, {Key: "best_fitness", Value: 1}},
	})
	if err != nil {
		client.Disconnect(ctx)
		return nil, fmt.Errorf("mongodb create index: %w", err)
	}
	return s, nil
}

// SaveResult 保存一个节点的训练结果。会等待数据库返回，不要在 hub 的事件循环里直接调用
func (s *Store) SaveResult(ctx context.Context, id NodeID, e End) error {
	covar := make([]byte, 0, len(e.covar.data)*8)
	for _, v := range e.covar.data {
		covar = binary.LittleEndian.AppendUint64(covar, math.Float64bits(v))
	}

	// 先传文件再写记录：中途失败最多留下无人引用的文件，不会有记录指向不存在的文件
	name := fmt.Sprintf("%s/%d", s.runID.Hex(), id)
	covarID, err := s.covars.UploadFromStream(ctx, name, bytes.NewReader(covar))
	if err != nil {
		return fmt.Errorf("upload covar of node %d: %w", id, err)
	}

	_, err = s.results.InsertOne(ctx, ResultDoc{
		RunID:       s.runID,
		NodeID:      int64(id),
		CreatedAt:   time.Now(),
		Dim:         int64(e.covar.dim),
		BestFitness: e.best.fitness,
		Best:        e.best.indv,
		Mean:        e.mean,
		CovarID:     covarID,
	})
	if err != nil {
		// ctx 可能已超时，清理用独立的超时
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return errors.Join(
			fmt.Errorf("save result of node %d: %w", id, err),
			s.covars.Delete(cleanCtx, covarID),
		)
	}
	return nil
}

// LoadCovar 读取 ResultDoc.CovarID 指向的协方差矩阵
func (s *Store) LoadCovar(ctx context.Context, doc ResultDoc) (Matrix, error) {
	var buf bytes.Buffer
	if _, err := s.covars.DownloadToStream(ctx, doc.CovarID, &buf); err != nil {
		return Matrix{}, fmt.Errorf("load covar: %w", err)
	}

	n := int(doc.Dim * doc.Dim)
	if buf.Len() != n*8 {
		return Matrix{}, fmt.Errorf("load covar: got %d bytes, want %d", buf.Len(), n*8)
	}

	data, err := fromBytes[float64](buf.Bytes(), uint32(n))
	if err != nil {
		return Matrix{}, fmt.Errorf("load covar: %w", err)
	}
	return Matrix{dim: uint32(doc.Dim), data: data}, nil
}

func (s *Store) Close(ctx context.Context) error {
	return s.client.Disconnect(ctx)
}
