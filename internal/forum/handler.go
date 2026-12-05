// Package forum 提供汤题广场和用户互动接口。
package forum

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"turtle-soup/internal/account"
	"turtle-soup/internal/puzzletruth"
)

type Handler struct {
	store      *Store
	auth       *account.Handler
	notifyRoom func(int64)
}

func NewHandler(store *Store, auth *account.Handler) *Handler {
	return &Handler{store: store, auth: auth}
}

// SetRoomNotifier 在删除提交后通知被关闭的房间刷新状态。
func (h *Handler) SetRoomNotifier(notify func(int64)) { h.notifyRoom = notify }

// Register 集中注册汤题与用户互动接口。
func (h *Handler) Register(router *gin.Engine) {
	router.GET("/api/soups", h.list)
	router.GET("/api/soups/:id", h.get)
	router.POST("/api/soups", h.create)
	router.PATCH("/api/soups/:id", h.update)
	router.DELETE("/api/soups/:id", h.delete)
	router.POST("/api/soups/:id/answer", h.answer)
	router.PUT("/api/soups/:id/like", h.like)
	router.DELETE("/api/soups/:id/like", h.unlike)
	router.PUT("/api/soups/:id/bookmark", h.bookmark)
	router.DELETE("/api/soups/:id/bookmark", h.unbookmark)
	router.GET("/api/soups/:id/comments", h.comments)
	router.POST("/api/soups/:id/comments", h.addComment)
	router.POST("/api/soups/:id/comments/:commentId/spoiler", h.commentSpoiler)
	router.GET("/api/users/:id", h.profile)
	router.PATCH("/api/users/:id/profile", h.updateProfile)
	router.PUT("/api/users/:id/follow", h.follow)
	router.DELETE("/api/users/:id/follow", h.unfollow)
}

func (h *Handler) viewer(ctx *gin.Context) int64 {
	user, err := h.auth.CurrentUser(ctx)
	if err != nil {
		return 0
	}
	return user.ID
}

func (h *Handler) requiredUser(ctx *gin.Context) (int64, bool) {
	user, err := h.auth.CurrentUser(ctx)
	if err == nil {
		return user.ID, true
	}
	if errors.Is(err, account.ErrNotFound) {
		ctx.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
	} else {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "读取登录状态失败"})
	}
	return 0, false
}

func idParam(ctx *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(ctx.Param("id"), 10, 64)
	if err != nil || id < 1 {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ID"})
		return 0, false
	}
	return id, true
}

func replyError(ctx *gin.Context, err error) {
	var limited *PublishLimitError
	if errors.As(err, &limited) {
		seconds := limited.RetrySeconds
		if seconds < 1 {
			seconds = 1
		}
		ctx.Header("Retry-After", strconv.Itoa(seconds))
		ctx.JSON(http.StatusTooManyRequests, gin.H{"error": "发布过于频繁，请在 " + strconv.Itoa(seconds) + " 秒后重试"})
		return
	}
	if errors.Is(err, ErrNotFound) {
		ctx.JSON(http.StatusNotFound, gin.H{"error": "内容不存在"})
		return
	}
	if errors.Is(err, ErrForbidden) {
		ctx.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	if errors.Is(err, ErrActiveGame) {
		ctx.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	if errors.Is(err, ErrRoomBusy) {
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	if errors.Is(err, ErrModerated) {
		ctx.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	if errors.Is(err, ErrVersionConflict) {
		ctx.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "SOUP_VERSION_CONFLICT"})
		return
	}
	ctx.JSON(http.StatusInternalServerError, gin.H{"error": "服务器暂时无法处理请求"})
}

func (h *Handler) list(ctx *gin.Context) {
	var err error
	filter := ListFilter{Horror: -1}
	if raw := ctx.Query("author"); raw != "" {
		filter.AuthorID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || filter.AuthorID < 1 {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "作者 ID 无效"})
			return
		}
	}
	filter.Genre = ctx.Query("genre")
	if filter.Genre != "" && filter.Genre != "本格" && filter.Genre != "变格" {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "题目类型无效"})
		return
	}
	if raw := ctx.Query("difficulty"); raw != "" {
		filter.Difficulty, err = strconv.Atoi(raw)
		if err != nil || filter.Difficulty < 1 || filter.Difficulty > 5 {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "难度无效"})
			return
		}
	}
	if raw := ctx.Query("horror"); raw != "" {
		filter.Horror, err = strconv.Atoi(raw)
		if err != nil || filter.Horror < 0 || filter.Horror > 5 {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "恐怖程度无效"})
			return
		}
	}
	viewer := h.viewer(ctx)
	_, hasPage := ctx.GetQuery("page")
	before, hasBefore := ctx.GetQuery("before")
	beforeID, hasBeforeID := ctx.GetQuery("beforeId")
	if hasPage || hasBefore != hasBeforeID {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "分页参数无效"})
		return
	}
	var cursor *ListCursor
	if hasBefore {
		created, timeErr := time.Parse(time.RFC3339Nano, before)
		id, idErr := strconv.ParseInt(beforeID, 10, 64)
		if timeErr != nil || idErr != nil || id < 1 {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "题目游标无效"})
			return
		}
		cursor = &ListCursor{CreatedAt: created, ID: id}
	}
	var items []Soup
	if viewer == 0 && cursor == nil && filter == (ListFilter{Horror: -1}) &&
		ctx.Request.Header.Get("Cookie") == "" && ctx.Request.Header.Get("Authorization") == "" {
		items, err = h.store.publicFeed(ctx.Request.Context())
	} else {
		items, err = h.store.ListAfter(ctx.Request.Context(), viewer, filter, publicFeedLimit, cursor)
	}
	if err != nil {
		replyError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, items)
}

func (h *Handler) get(ctx *gin.Context) {
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	item, err := h.store.Get(ctx.Request.Context(), h.viewer(ctx), id)
	if err != nil {
		replyError(ctx, err)
		return
	}
	if item.Version > 0 {
		// 作者详情含汤底和编辑版本，每次打开编辑器都应读取当前值。
		ctx.Header("Cache-Control", "private, no-store")
	}
	ctx.JSON(http.StatusOK, item)
}

// SoupDraft 是发布和编辑共用的请求，Truth 只对作者可见。
type SoupDraft struct {
	Title      string             `json:"title"`
	Surface    string             `json:"surface"`
	Answer     string             `json:"answer"`
	Genre      string             `json:"genre"`
	Difficulty int                `json:"difficulty"`
	Horror     int                `json:"horror"`
	Truth      *puzzletruth.Truth `json:"truth"`
}

func (input *SoupDraft) valid() bool {
	input.Title = strings.TrimSpace(input.Title)
	input.Surface = strings.TrimSpace(input.Surface)
	input.Answer = strings.TrimSpace(input.Answer)
	input.Genre = strings.TrimSpace(input.Genre)
	for _, text := range []string{input.Title, input.Surface, input.Answer} {
		if strings.ContainsRune(text, 0) {
			return false
		}
	}
	return len([]rune(input.Title)) >= 2 && len([]rune(input.Title)) <= 80 &&
		len([]rune(input.Surface)) >= 5 && len([]rune(input.Surface)) <= 2000 &&
		len([]rune(input.Answer)) >= 5 && len([]rune(input.Answer)) <= 5000 &&
		(input.Genre == "本格" || input.Genre == "变格") &&
		input.Difficulty >= 1 && input.Difficulty <= 5 && input.Horror >= 0 && input.Horror <= 5
}

func (h *Handler) create(ctx *gin.Context) {
	user, ok := h.requiredUser(ctx)
	if !ok {
		return
	}
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 64<<10)
	var input SoupDraft
	if ctx.ShouldBindJSON(&input) != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "请填写完整题目"})
		return
	}
	if !input.valid() {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "请检查标题、汤面、汤底及分类评分"})
		return
	}
	if err := input.Truth.Normalize(); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	id, err := h.store.Create(ctx.Request.Context(), user, input)
	if err != nil {
		replyError(ctx, err)
		return
	}
	ctx.JSON(http.StatusCreated, gin.H{"id": id})
}

// 编辑题目需要提交完整内容，避免局部字段被无意清空。
func (h *Handler) update(ctx *gin.Context) {
	user, ok := h.requiredUser(ctx)
	if !ok {
		return
	}
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 64<<10)
	var input struct {
		SoupDraft
		Version json.RawMessage `json:"version"`
	}
	if ctx.ShouldBindJSON(&input) != nil || !input.valid() {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "请检查标题、汤面、汤底及分类评分"})
		return
	}
	if input.Version == nil {
		ctx.JSON(http.StatusPreconditionRequired, gin.H{"error": "请保留草稿并重新打开编辑器后再保存", "code": "SOUP_VERSION_REQUIRED"})
		return
	}
	var version int64
	if json.Unmarshal(input.Version, &version) != nil || version < 1 {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "题目版本必须是正整数"})
		return
	}
	if err := input.Truth.Normalize(); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	item, err := h.store.Update(ctx.Request.Context(), user, id, version, input.SoupDraft)
	if err != nil {
		replyError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, item)
}

func (h *Handler) delete(ctx *gin.Context) {
	user, ok := h.requiredUser(ctx)
	if !ok {
		return
	}
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	closed, err := h.store.Delete(ctx.Request.Context(), user, id)
	if err != nil {
		replyError(ctx, err)
		return
	}
	for _, roomID := range closed {
		if h.notifyRoom != nil {
			h.notifyRoom(roomID)
		}
	}
	ctx.Status(http.StatusNoContent)
}

func (h *Handler) answer(ctx *gin.Context) {
	user, ok := h.requiredUser(ctx)
	if !ok {
		return
	}
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	answer, err := h.store.RevealAnswer(ctx.Request.Context(), user, id)
	if errors.Is(err, ErrPlaying) {
		ctx.JSON(http.StatusForbidden, gin.H{"error": "正在参与此题对局，不能查看汤底"})
		return
	}
	if err != nil {
		replyError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"answer": answer})
}

func (h *Handler) relation(ctx *gin.Context, table string, add bool) {
	user, ok := h.requiredUser(ctx)
	if !ok {
		return
	}
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	if err := h.store.SetRelation(ctx.Request.Context(), table, user, id, add); err != nil {
		replyError(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}
func (h *Handler) like(ctx *gin.Context)       { h.relation(ctx, "soup_likes", true) }
func (h *Handler) unlike(ctx *gin.Context)     { h.relation(ctx, "soup_likes", false) }
func (h *Handler) bookmark(ctx *gin.Context)   { h.relation(ctx, "soup_bookmarks", true) }
func (h *Handler) unbookmark(ctx *gin.Context) { h.relation(ctx, "soup_bookmarks", false) }

func (h *Handler) comments(ctx *gin.Context) {
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	var before int64
	if raw := ctx.Query("before"); raw != "" {
		var err error
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before < 1 {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "评论游标无效"})
			return
		}
	}
	if _, err := h.store.Get(ctx.Request.Context(), h.viewer(ctx), id); err != nil {
		replyError(ctx, err)
		return
	}
	items, err := h.store.ListComments(ctx.Request.Context(), id, before)
	if err != nil {
		replyError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, items)
}

func (h *Handler) addComment(ctx *gin.Context) {
	user, ok := h.requiredUser(ctx)
	if !ok {
		return
	}
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 4<<10)
	var input struct {
		Body    string `json:"body"`
		Spoiler bool   `json:"spoiler"`
	}
	if ctx.ShouldBindJSON(&input) != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "评论内容不能为空"})
		return
	}
	input.Body = strings.TrimSpace(input.Body)
	if len([]rune(input.Body)) < 1 || len([]rune(input.Body)) > 500 {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "评论须为 1–500 字"})
		return
	}
	if _, err := h.store.Get(ctx.Request.Context(), user, id); err != nil {
		replyError(ctx, err)
		return
	}
	if err := h.store.AddComment(ctx.Request.Context(), id, user, input.Body, input.Spoiler); err != nil {
		replyError(ctx, err)
		return
	}
	ctx.Status(http.StatusCreated)
}

// 主动展开任意评论都视作可能看底；正在推理同题的玩家不能读取正文。
func (h *Handler) commentSpoiler(ctx *gin.Context) {
	user, ok := h.requiredUser(ctx)
	if !ok {
		return
	}
	soup, ok := idParam(ctx)
	if !ok {
		return
	}
	comment, err := strconv.ParseInt(ctx.Param("commentId"), 10, 64)
	if err != nil || comment < 1 {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "评论 ID 无效"})
		return
	}
	body, err := h.store.CommentBody(ctx.Request.Context(), soup, comment)
	if err != nil {
		replyError(ctx, err)
		return
	}
	_, err = h.store.RevealAnswer(ctx.Request.Context(), user, soup)
	if errors.Is(err, ErrPlaying) {
		ctx.JSON(http.StatusForbidden, gin.H{"error": "正在参与此题对局，不能查看剧透"})
		return
	}
	if err != nil {
		replyError(ctx, err)
		return
	}
	ctx.Header("Cache-Control", "private, no-store")
	ctx.JSON(http.StatusOK, gin.H{"body": body})
}

func (h *Handler) profile(ctx *gin.Context) {
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	item, err := h.store.GetProfile(ctx.Request.Context(), h.viewer(ctx), id)
	if err != nil {
		replyError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, item)
}

// 本人只能编辑公开展示名和简介；额外字段一律拒绝。
func (h *Handler) updateProfile(ctx *gin.Context) {
	user, ok := h.requiredUser(ctx)
	if !ok {
		return
	}
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	if id != user {
		ctx.JSON(http.StatusForbidden, gin.H{"error": "只能修改自己的资料"})
		return
	}
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 2<<10)
	var input struct {
		DisplayName *string `json:"displayName"`
		Bio         *string `json:"bio"`
	}
	decoder := json.NewDecoder(ctx.Request.Body)
	decoder.DisallowUnknownFields()
	var extra any
	if decoder.Decode(&input) != nil || decoder.Decode(&extra) != io.EOF || input.DisplayName == nil && input.Bio == nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "请填写展示名或简介"})
		return
	}
	if input.DisplayName != nil {
		value := strings.TrimSpace(*input.DisplayName)
		input.DisplayName = &value
		if len([]rune(value)) > 40 || strings.ContainsRune(value, 0) {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "展示名不能超过 40 字"})
			return
		}
	}
	if input.Bio != nil {
		value := strings.TrimSpace(*input.Bio)
		input.Bio = &value
		if len([]rune(value)) > 300 || strings.ContainsRune(value, 0) {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "简介不能超过 300 字"})
			return
		}
	}
	if err := h.store.UpdateProfile(ctx.Request.Context(), user, input.DisplayName, input.Bio); err != nil {
		replyError(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}

func (h *Handler) setFollow(ctx *gin.Context, add bool) {
	user, ok := h.requiredUser(ctx)
	if !ok {
		return
	}
	id, ok := idParam(ctx)
	if !ok {
		return
	}
	if user == id {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "不能关注自己"})
		return
	}
	if _, err := h.store.GetProfile(ctx.Request.Context(), user, id); err != nil {
		replyError(ctx, err)
		return
	}
	if err := h.store.SetFollow(ctx.Request.Context(), user, id, add); err != nil {
		replyError(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}
func (h *Handler) follow(ctx *gin.Context)   { h.setFollow(ctx, true) }
func (h *Handler) unfollow(ctx *gin.Context) { h.setFollow(ctx, false) }
