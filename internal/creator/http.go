package creator

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"turtle-soup/internal/account"
	"turtle-soup/internal/harness"
)

type Handler struct {
	Auth    *account.Handler
	Service Service
	Runs    RunStore
}

func (h Handler) Register(router *gin.Engine) {
	router.GET("/api/creator/capabilities", h.capabilities)
	router.POST("/api/creator/runs", h.run)
	router.GET("/api/admin/harness/runs", h.recent)
	router.GET("/api/admin/harness/learning", h.learningLab)
	router.POST("/api/admin/harness/learning", h.learningLab)
	router.GET("/api/creator/feedback", h.feedbackHistory)
	router.PUT("/api/creator/feedback/:run/:soup", h.feedback)
	router.DELETE("/api/creator/feedback/:run/:soup", h.feedback)
}

func (h Handler) account(c *gin.Context) (account.User, bool) {
	c.Header("Cache-Control", "private, no-store")
	user, err := h.Auth.CurrentUser(c)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, account.ErrNotFound) {
			code = http.StatusUnauthorized
		}
		c.JSON(code, gin.H{"error": "无法确认登录状态"})
	}
	return user, err == nil
}

func (h Handler) ready() bool { return h.Service.Model != nil && h.Service.Model.Ready() }

func (h Handler) capabilities(c *gin.Context) {
	if _, ok := h.account(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"ready": h.ready(), "semanticSearch": h.Service.Search.Embedding != nil,
		"mcpSearch": h.Service.Search.MCP != nil, "skills": skills})
}

func (h Handler) run(c *gin.Context) {
	user, ok := h.account(c)
	if !ok {
		return
	}
	if !h.ready() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "创作助手尚未配置"})
		return
	}
	ctx := c.Request.Context()
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	var input Input
	if err != nil || harness.DecodeObject(body, &input) != nil || !boundedText(input.Task, 1, 1000) ||
		!boundedText(input.Draft.Title, 0, 80) || !boundedText(input.Draft.Surface, 0, 2000) ||
		!boundedText(input.Draft.Answer, 0, 5000) || !boundedText(input.PublicQuery, 0, 160) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请检查创作任务与草稿长度"})
		return
	}
	if _, ok := findSkill(input.Skill); !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择创作技能"})
		return
	}
	if truth := input.Draft.Truth; truth != nil && truth.Normalize() != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请先修正草稿的事实表"})
		return
	}
	input.PublicQuery = strings.TrimSpace(input.PublicQuery)
	admission, cancel := context.WithTimeout(ctx, 3*time.Second)
	id, err := h.Runs.Start(admission, user.ID, input.Skill, c.Writer.Header().Get("X-Trace-ID"))
	cancel()
	if err != nil {
		if errors.Is(err, errQuota) || errors.Is(err, errBusy) {
			if errors.Is(err, errBusy) {
				c.Header("Retry-After", "3")
			}
			c.JSON(http.StatusTooManyRequests, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "任务暂时无法受理"})
		return
	}
	result, err := h.Service.Run(ctx, input, func(event harness.Event) {
		logCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer stop()
		if h.Runs.Append(logCtx, id, event) != nil {
			log.Printf("creator run %d: trace write failed", id)
		}
	})
	status, reason, code := runStatus(ctx, err)
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer stop()
	if finishErr := h.Runs.Finish(finish, id, status, reason); finishErr != nil {
		log.Printf("creator run %d: final status write failed", id)
		if errors.Is(finishErr, errClosed) && err == nil {
			c.JSON(http.StatusConflict, gin.H{"error": errClosed.Error(), "runId": id})
			return
		}
	}
	if err != nil {
		c.JSON(code, gin.H{"error": publicFailure(reason), "runId": id})
		return
	}
	if input.Skill == "reference" && input.PublicQuery != "" && len(result.References) != 0 {
		ids, receiptErr := h.Runs.RecordCitations(finish, id, input.PublicQuery, result.References)
		if receiptErr == nil {
			result.FeedbackIDs = ids
		} else {
			log.Printf("creator run %d: citation receipt unavailable", id)
		}
	}
	c.JSON(http.StatusOK, gin.H{"runId": id, "result": result})
}

func runStatus(ctx context.Context, err error) (string, string, int) {
	switch {
	case err == nil:
		return "completed", "", http.StatusOK
	case errors.Is(ctx.Err(), context.Canceled):
		return "canceled", "canceled", http.StatusRequestTimeout
	case errors.Is(err, context.DeadlineExceeded):
		return "failed", "timeout", http.StatusGatewayTimeout
	case errors.Is(err, harness.ErrBudget):
		return "failed", "budget", http.StatusUnprocessableEntity
	case errors.Is(err, harness.ErrProtocol):
		return "failed", "invalid_output", http.StatusBadGateway
	default:
		return "failed", "unavailable", http.StatusServiceUnavailable
	}
}

func publicFailure(reason string) string {
	switch reason {
	case "canceled":
		return "任务已取消"
	case "timeout":
		return "任务超时，请缩小任务范围后重试"
	case "budget":
		return "任务达到执行上限，请缩小任务范围"
	case "invalid_output":
		return "模型结果未通过校验，请重试"
	default:
		return "创作助手暂不可用"
	}
}

func (h Handler) recent(c *gin.Context) {
	user, ok := h.account(c)
	if !ok {
		return
	}
	if !user.IsAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "需要管理员权限"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	runs, err := h.Runs.Recent(ctx)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "暂时无法读取运行记录"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"runs": runs, "ready": h.ready(), "semanticSearch": h.Service.Search.Embedding != nil})
}
