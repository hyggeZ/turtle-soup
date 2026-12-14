package creator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"

	"github.com/jackc/pgx/v5/pgxpool"
)

type VectorIndex interface {
	Nearest(context.Context, []float64, int) ([]ScoredReference, error)
}

type ScoredReference struct {
	Reference
	Similarity float64
}

type ReferenceIndex struct {
	DB    *pgxpool.Pool
	Space string
}

func EmbeddingSpace(base, model string) string {
	sum := sha256.Sum256([]byte("title-surface600-v1\x00" + base + "\x00" + model))
	return hex.EncodeToString(sum[:])
}

type IndexItem struct {
	Reference
	Version int64
}

// Pending projects only public title and surface. A changed version invalidates old vectors.
func (s ReferenceIndex) Pending(ctx context.Context, limit int) ([]IndexItem, error) {
	rows, err := s.DB.Query(ctx, `SELECT s.id,s.title,left(s.surface,600),s.version
		FROM soups s LEFT JOIN creator_reference_embeddings e
		ON e.space=$1 AND e.soup_id=s.id AND e.version=s.version
		WHERE s.hidden_at IS NULL AND s.deleted_at IS NULL AND e.soup_id IS NULL
		ORDER BY s.id LIMIT $2`, s.Space, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]IndexItem, 0)
	for rows.Next() {
		var item IndexItem
		if err := rows.Scan(&item.ID, &item.Title, &item.Surface, &item.Version); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s ReferenceIndex) Put(ctx context.Context, items []IndexItem, vectors [][]float64) (int, error) {
	if len(items) != len(vectors) {
		return 0, errors.New("向量数量与题目数量不同")
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	written := 0
	for i, item := range items {
		vector, err := normalized(vectors[i])
		if err != nil {
			return 0, err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO creator_reference_embeddings (soup_id,space,version,vector)
			SELECT id,$1,version,$4 FROM soups WHERE id=$2 AND version=$3 AND hidden_at IS NULL AND deleted_at IS NULL
			ON CONFLICT(space,soup_id) DO UPDATE SET version=excluded.version,vector=excluded.vector
			WHERE creator_reference_embeddings.version<=excluded.version`, s.Space, item.ID, item.Version, vector)
		if err != nil {
			return 0, err
		}
		written += int(tag.RowsAffected())
	}
	return written, tx.Commit(ctx)
}

func (s ReferenceIndex) Nearest(ctx context.Context, query []float64, limit int) ([]ScoredReference, error) {
	vector, err := normalized(query)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT s.id,s.title,left(s.surface,600),similarity.score
		FROM creator_reference_embeddings e JOIN soups s ON s.id=e.soup_id AND s.version=e.version
		CROSS JOIN LATERAL (SELECT sum(a*b) AS score FROM unnest(e.vector,$2::float8[]) AS paired(a,b)) similarity
		WHERE e.space=$1 AND cardinality(e.vector)=cardinality($2::float8[])
		AND s.hidden_at IS NULL AND s.deleted_at IS NULL AND similarity.score>0
		ORDER BY similarity.score DESC,s.id LIMIT $3`, s.Space, vector, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ScoredReference, 0)
	for rows.Next() {
		var ref ScoredReference
		if err := rows.Scan(&ref.ID, &ref.Title, &ref.Surface, &ref.Similarity); err != nil {
			return nil, err
		}
		items = append(items, ref)
	}
	return items, rows.Err()
}

func normalized(vector []float64) ([]float64, error) {
	norm := 0.0
	for _, value := range vector {
		norm += value * value
	}
	if len(vector) == 0 || len(vector) > 4096 || norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return nil, errors.New("无效的索引向量")
	}
	out := make([]float64, len(vector))
	norm = math.Sqrt(norm)
	for i, value := range vector {
		out[i] = value / norm
	}
	return out, nil
}
