package creator

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"turtle-soup/internal/harness"
	"turtle-soup/internal/learning"
)

func (h Handler) learningLab(c *gin.Context) {
	u, ok := h.account(c)
	if !ok {
		return
	}
	if !u.IsAdmin {
		c.JSON(403, gin.H{"error": "需要管理员权限"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 4*time.Second)
	defer cancel()
	store := learning.Store{DB: h.Runs.DB}
	if c.Request.Method == http.MethodGet {
		d, err := store.Dashboard(ctx, u.ID)
		if err != nil {
			c.JSON(503, gin.H{"error": "暂时无法加载学习实验室"})
			return
		}
		c.JSON(200, d)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	raw, err := c.GetRawData()
	var action learning.Action
	if err != nil || harness.DecodeObject(raw, &action) != nil || action.Name == "" {
		c.JSON(400, gin.H{"error": "请检查操作参数"})
		return
	}
	switch err := store.Apply(ctx, u.ID, action); {
	case err == nil:
		c.Status(204)
	case errors.Is(err, learning.ErrConflict):
		c.JSON(409, gin.H{"error": err.Error()})
	default:
		c.JSON(503, gin.H{"error": "操作未完成"})
	}
}

// Keep the first hit and original order. The optional model can only remove
// secondary results after retrieval has already enforced its own gates.
func applyLearning(ctx context.Context, model ReferenceFilter, query string, result SearchResult) SearchResult {
	if model == nil || len(result.References) < 2 || ctx.Err() != nil {
		return result
	}
	weights, ok := model.Live(ctx)
	if !ok {
		return result
	}
	refs := []Reference{result.References[0]}
	for _, r := range result.References[1:] {
		if weights.Keep(query, r.Title, r.Surface) {
			refs = append(refs, r)
		}
	}
	result.References = refs
	return result
}

type ReferenceFilter interface {
	Live(context.Context) (learning.Weights, bool)
}
