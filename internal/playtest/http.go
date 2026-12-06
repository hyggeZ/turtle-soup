package playtest

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/gin-gonic/gin"
	"turtle-soup/internal/account"
	"turtle-soup/internal/harness"
)

type Handler struct {
	Auth  *account.Handler
	Store Store
	Flow  Flow
}

var requestKey = regexp.MustCompile(`(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

func (h Handler) Register(router *gin.Engine) {
	routes := router.Group("/api/creator/playtests")
	routes.GET("", h.list)
	routes.POST("", h.create)
	routes.GET("/:id", h.get)
	routes.POST("/:id/:action", h.action)
	router.GET("/api/admin/harness/playtests", h.recent)
}

func (h Handler) current(c *gin.Context) (account.User, bool) {
	c.Header("Cache-Control", "private, no-store")
	user, err := h.Auth.CurrentUser(c)
	if err == nil {
		return user, true
	}
	code := http.StatusServiceUnavailable
	if errors.Is(err, account.ErrNotFound) {
		code = http.StatusUnauthorized
	}
	c.JSON(code, gin.H{"error": "无法确认登录状态"})
	return account.User{}, false
}

func jobID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "任务编号无效"})
		return 0, false
	}
	return id, true
}

func (h Handler) create(c *gin.Context) {
	user, ok := h.current(c)
	if !ok {
		return
	}
	if !h.Flow.Ready() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 试玩暂未启用"})
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	var draft Draft
	key := c.GetHeader("Idempotency-Key")
	if err != nil || !requestKey.MatchString(key) || harness.DecodeObject(raw, &draft) != nil || !ValidDraft(draft) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写完整的标题、汤面和汤底，再开始试玩"})
		return
	}
	job, err := h.Store.Create(c.Request.Context(), user.ID, key, draft)
	jobResponse(c, http.StatusAccepted, job, err)
}

func (h Handler) list(c *gin.Context) {
	user, ok := h.current(c)
	if !ok {
		return
	}
	jobs, err := h.Store.List(c.Request.Context(), user.ID)
	jobResponse(c, http.StatusOK, gin.H{"jobs": jobs, "ready": h.Flow.Ready()}, err)
}

func (h Handler) get(c *gin.Context) {
	user, ok := h.current(c)
	if !ok {
		return
	}
	id, ok := jobID(c)
	if !ok {
		return
	}
	job, err := h.Store.Get(c.Request.Context(), user.ID, id)
	jobResponse(c, http.StatusOK, job, err)
}

func (h Handler) action(c *gin.Context) {
	user, ok := h.current(c)
	if !ok {
		return
	}
	id, ok := jobID(c)
	if !ok {
		return
	}
	action := c.Param("action")
	if action == "resume" && !h.Flow.Ready() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 试玩暂未启用"})
		return
	}
	job, err := h.Store.Action(c.Request.Context(), user.ID, id, action)
	jobResponse(c, http.StatusOK, job, err)
}

func (h Handler) recent(c *gin.Context) {
	user, ok := h.current(c)
	if !ok {
		return
	}
	if !user.IsAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "需要管理员权限"})
		return
	}
	jobs, err := h.Store.Recent(c.Request.Context())
	jobResponse(c, http.StatusOK, jobs, err)
}

func jobResponse(c *gin.Context, status int, result any, err error) {
	switch {
	case err == nil:
		c.JSON(status, result)
	case errors.Is(err, ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": ErrNotFound.Error()})
	case errors.Is(err, ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": ErrConflict.Error()})
	case errors.Is(err, ErrLimit):
		c.JSON(http.StatusTooManyRequests, gin.H{"error": ErrLimit.Error()})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "暂时无法读取试玩任务"})
	}
}
