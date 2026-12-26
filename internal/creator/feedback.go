package creator

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"turtle-soup/internal/harness"
)

type Vote struct {
	Consent bool   `json:"consent"`
	RunID   int64  `json:"runId"`
	SoupID  int64  `json:"soupId"`
	Title   string `json:"title"`
	Label   string `json:"label"`
	Query   string `json:"query"`
}

// Retain a query digest and the public version actually returned. Never persist a
// raw search term until the author explicitly submits a vote.
func (s RunStore) RecordCitations(ctx context.Context, run int64, query string, refs []Reference) ([]int64, error) {
	payload, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(query))
	rows, err := s.DB.Query(ctx, `INSERT INTO creator_reference_feedback (run_id,soup_id,version,query_hash)
		SELECT r.id,s.id,s.version,$2 FROM creator_runs r
		CROSS JOIN jsonb_to_recordset($3::jsonb) AS item(id bigint,title text,surface text)
		JOIN soups s ON s.id=item.id AND s.title=item.title AND left(s.surface,600)=item.surface
		WHERE r.id=$1 AND r.skill='reference' AND r.status='completed'
		AND s.hidden_at IS NULL AND s.deleted_at IS NULL
		ON CONFLICT DO NOTHING RETURNING soup_id`, run, digest[:], string(payload))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s RunStore) SaveVote(ctx context.Context, owner int64, v Vote) error {

	if v.Label == "" {
		// Withdrawal remains available for changed and hidden references.
		_, err := s.DB.Exec(ctx, `UPDATE creator_reference_feedback f
			SET label=NULL,query_text=NULL,consent=false,updated_at=statement_timestamp(), revision=revision+1
			FROM creator_runs r WHERE f.run_id=r.id AND r.owner_id=$1 AND f.run_id=$2 AND f.soup_id=$3 AND f.label IS NOT NULL`, owner, v.RunID, v.SoupID)
		if err != nil {
			return err
		}

		return nil
	}
	if (v.Label != "helpful" && v.Label != "irrelevant") || !boundedText(v.Query, 1, 160) {
		return harness.ErrProtocol
	}
	digest := sha256.Sum256([]byte(v.Query))
	tag, err := s.DB.Exec(ctx, `UPDATE creator_reference_feedback f SET label=$4,query_text=$5,consent=$7,
		updated_at=CASE WHEN (f.label IS DISTINCT FROM $4 OR f.consent IS DISTINCT FROM $7) THEN statement_timestamp() ELSE f.updated_at END,
		revision=f.revision + CASE WHEN (f.label IS DISTINCT FROM $4 OR f.consent IS DISTINCT FROM $7) THEN 1 ELSE 0 END
		FROM creator_runs r,soups s WHERE f.run_id=r.id AND r.owner_id=$1 AND r.status='completed'
		AND r.created_at>=statement_timestamp()-interval '30 days' AND f.run_id=$2 AND f.soup_id=$3
		AND f.query_hash=$6 AND s.id=f.soup_id AND f.version=s.version
		AND s.hidden_at IS NULL AND s.deleted_at IS NULL`, owner, v.RunID, v.SoupID, v.Label, v.Query, digest[:], v.Consent)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errClosed
	}
	return nil
}

func (h Handler) feedback(c *gin.Context) {
	user, ok := h.account(c)
	if !ok {
		return
	}
	run, er := strconv.ParseInt(c.Param("run"), 10, 64)
	soup, es := strconv.ParseInt(c.Param("soup"), 10, 64)
	var input struct {
		Consent bool   `json:"consent"`
		Query   string `json:"query"`
		Label   string `json:"label"`
	}
	if er != nil || es != nil || run < 1 || soup < 1 {
		c.JSON(400, gin.H{"error": "反馈标识无效"})
		return
	}
	if c.Request.Method == http.MethodPut {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
		body, err := c.GetRawData()
		if err != nil || harness.DecodeObject(body, &input) != nil || input.Label == "" {
			c.JSON(400, gin.H{"error": "请选择反馈类型"})
			return
		}
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	err := h.Runs.SaveVote(ctx, user.ID, Vote{Consent: input.Consent, RunID: run, SoupID: soup, Query: strings.TrimSpace(input.Query), Label: input.Label})
	switch err {
	case nil:
		c.Status(http.StatusNoContent)
	case errClosed:
		c.JSON(404, gin.H{"error": "引用已失效，请重新检索"})
	case harness.ErrProtocol:
		c.JSON(400, gin.H{"error": "请检查检索词和反馈类型"})
	default:
		c.JSON(503, gin.H{"error": "无法保存反馈，请稍后重试"})
	}
}

func (h Handler) feedbackHistory(c *gin.Context) {
	user, ok := h.account(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	rows, err := h.Runs.DB.Query(ctx, `SELECT f.run_id,f.soup_id,coalesce(s.title,''),f.query_text,f.label,f.consent
		FROM creator_reference_feedback f JOIN creator_runs r ON r.id=f.run_id
		LEFT JOIN soups s ON s.id=f.soup_id AND s.version=f.version AND s.hidden_at IS NULL AND s.deleted_at IS NULL
		WHERE r.owner_id=$1 AND f.label IS NOT NULL ORDER BY f.updated_at DESC,f.run_id DESC,f.soup_id`, user.ID)
	if err != nil {
		c.JSON(503, gin.H{"error": "无法读取反馈"})
		return
	}
	defer rows.Close()
	votes := make([]Vote, 0)
	for rows.Next() {
		var v Vote
		if err := rows.Scan(&v.RunID, &v.SoupID, &v.Title, &v.Query, &v.Label, &v.Consent); err != nil {
			c.JSON(503, gin.H{"error": "无法读取反馈"})
			return
		}
		votes = append(votes, v)
	}
	if rows.Err() != nil {
		c.JSON(503, gin.H{"error": "无法读取反馈"})
		return
	}
	c.JSON(200, votes)
}
