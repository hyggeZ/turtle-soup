package puzzleqa

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"turtle-soup/internal/telemetry"
)

const jobPath = "/api/soups/qa/jobs/"

var operationKey = regexp.MustCompile(`^[A-Za-z0-9_-]{8,80}$`)

// RegisterJobs 开启异步处理。未配置队列时，原审题接口保持同步。
func (h *Handler) RegisterJobs(router *gin.Engine, jobs *Jobs, wake func()) {
	h.jobs = jobs
	h.wake = wake
	router.GET(jobPath+":id", h.job)
}

func prefersAsync(header string) bool {
	for value := range strings.SplitSeq(header, ",") {
		if strings.EqualFold(strings.TrimSpace(value), "respond-async") {
			return true
		}
	}
	return false
}

func (h *Handler) enqueue(c *gin.Context, owner int64, draft Draft) {
	key := c.GetHeader("Idempotency-Key")
	if !operationKey.MatchString(key) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少有效的检查操作编号"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	ctx, end := telemetry.StartStage(ctx, "ai.qa.enqueue")
	job, err := h.jobs.Enqueue(ctx, owner, key, draft, func() bool { return h.allowReview(owner) })
	end(err)
	switch {
	case err == nil:
		if h.wake != nil {
			h.wake()
		}
		c.Header("Preference-Applied", "respond-async")
		c.Header("Location", jobPath+strconv.FormatInt(job.ID, 10))
		c.JSON(http.StatusAccepted, job)
	case errors.Is(err, errJobConflict):
		c.JSON(http.StatusConflict, gin.H{"error": errJobConflict.Error()})
	case errors.Is(err, errDailyQuota):
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "今日审题次数已达上限，请明天再试"})
	case errors.Is(err, errQueueFull):
		c.JSON(http.StatusTooManyRequests, gin.H{"error": errQueueFull.Error()})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "审题服务暂不可用，请稍后再试"})
	}
}

func (h *Handler) job(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	owner, ok := h.owner(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": errJobNotFound.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	ctx, end := telemetry.StartStage(ctx, "ai.qa.status")
	job, err := h.jobs.Get(ctx, owner, id)
	if errors.Is(err, errJobNotFound) {
		end(nil)
		c.JSON(http.StatusNotFound, gin.H{"error": errJobNotFound.Error()})
		return
	}
	end(err)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "暂时无法读取检查状态，请稍后再试"})
		return
	}
	c.JSON(http.StatusOK, job)
}
